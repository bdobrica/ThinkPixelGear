//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const privateOllama = "http://127.0.0.1:11434"

type privateRuntime struct {
	profile                                  privateProfile
	bubblewrap, launcher, ollama, codex, age string
}

func findPrivateRuntime(profile privateProfile) (privateRuntime, error) {
	r := privateRuntime{profile: profile}
	for _, binary := range []struct {
		name string
		dest *string
	}{{"bwrap", &r.bubblewrap}, {"ollama", &r.ollama}, {"codex", &r.codex}, {"age", &r.age}} {
		name := binary.name
		executable, err := exec.LookPath(name)
		if err == nil {
			executable, err = filepath.EvalSymlinks(executable)
		}
		if err != nil || !filepath.IsAbs(executable) {
			return privateRuntime{}, fmt.Errorf("install %s on a trusted PATH", name)
		}
		if rel, err := filepath.Rel(profile.checkout, executable); err == nil && filepath.IsLocal(rel) {
			return privateRuntime{}, fmt.Errorf("%s must be installed outside the checkout", name)
		}
		*binary.dest = executable
	}
	launcher, err := os.Executable()
	if err != nil {
		return privateRuntime{}, errors.New("could not locate the ThinkPixelGear binary")
	}
	r.launcher = launcher
	for _, dir := range []string{"manifests", "blobs"} {
		info, err := os.Lstat(filepath.Join(profile.models, dir))
		if err != nil || !info.IsDir() {
			return privateRuntime{}, errors.New("the local Ollama store needs manifests and blobs directories")
		}
	}
	return r, nil
}

func (r privateRuntime) command(ctx context.Context, mounts []string, mode string) *exec.Cmd {
	args := []string{
		"--unshare-user", "--unshare-all", "--disable-userns", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--as-pid-1",
		"--clearenv", "--proc", "/proc", "--dev", "/dev", "--ro-bind", "/usr", "/usr",
		"--ro-bind-try", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
		"--symlink", "usr/bin", "/bin", "--symlink", "usr/sbin", "/sbin",
		"--tmpfs", "/tmp", "--tmpfs", "/state", "--tmpfs", privateWorkdir,
		"--ro-bind", r.launcher, "/gear/thinkgear", "--ro-bind", r.ollama, "/gear/ollama",
		"--ro-bind", r.codex, "/gear/codex", "--ro-bind", r.age, "/gear/age",
		"--ro-bind", r.profile.models, "/models",
		"--ro-bind-try", filepath.Join(filepath.Dir(filepath.Dir(r.ollama)), "lib", "ollama"), "/ollama-lib",
		"--setenv", "HOME", "/state", "--setenv", "CODEX_HOME", "/state/codex",
		"--setenv", "PATH", "/gear:/usr/bin:/bin", "--setenv", "SHELL", "/bin/sh",
		"--setenv", "TMPDIR", "/tmp", "--setenv", "OLLAMA_HOST", "127.0.0.1:11434",
		"--setenv", "OLLAMA_MODELS", "/models", "--setenv", "OLLAMA_NO_CLOUD", "1",
		"--chdir", privateWorkdir,
	}
	args = append(args, mounts...)
	args = append(args, "--", "/gear/thinkgear", "__private-runtime", mode, r.profile.model, r.profile.recipient)
	cmd := exec.CommandContext(ctx, r.bubblewrap, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	return cmd
}

func checkPrivateRuntime(ctx context.Context, profile privateProfile) error {
	r, err := findPrivateRuntime(profile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	output, err := r.command(ctx, nil, "check").Output()
	if err == nil && string(output) == "ready\n" {
		return nil
	}
	// The child prints only fixed status codes. Ignore tool and model diagnostics.
	switch strings.TrimSpace(string(output)) {
	case "model":
		return errors.New("Ollama did not verify an installed local model with tool support")
	case "storage":
		return errors.New("the workspace or age recipient did not pass the offline storage check")
	case "tool":
		return errors.New("Codex and the local shell did not pass the offline tool check")
	default:
		return errors.New("could not start the offline Bubblewrap and Ollama runtime")
	}
}

func privateRuntimeMain(args []string) int {
	if os.Getpid() != 1 || len(args) != 3 || args[0] != "check" {
		return 1
	}
	code := checkRuntimeProcess(args[1], args[2], nil)
	fmt.Fprintln(os.Stdout, code)
	if code != "ready" {
		return 1
	}
	return 0
}

func checkRuntimeProcess(model, recipient string, ready func() int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || interfaces[0].Flags&net.FlagUp == 0 {
		return "network"
	}
	if _, err := exec.CommandContext(ctx, "/bin/sh", "-c", "test -w /work && test -w /state").Output(); err != nil {
		return "storage"
	}
	if err := exec.CommandContext(ctx, "/gear/age", "-r", recipient).Run(); err != nil {
		return "storage"
	}
	if err := os.Mkdir("/state/codex", 0700); err != nil {
		return "storage"
	}
	if err := exec.CommandContext(ctx, "/gear/codex", "--version").Run(); err != nil {
		return "tool"
	}
	service := exec.Command("/gear/ollama", "serve")
	if err := service.Start(); err != nil {
		return "runtime"
	}
	defer func() {
		_ = service.Process.Kill()
		_ = service.Wait()
	}()
	client := &http.Client{Transport: &http.Transport{}, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	defer client.CloseIdleConnections()
	for {
		verified, reachable := verifyOllamaModel(ctx, client, privateOllama, model)
		if reachable {
			if !verified {
				return "model"
			}
			break
		}
		select {
		case <-ctx.Done():
			return "runtime"
		case <-time.After(100 * time.Millisecond):
		}
	}
	if ready != nil && ready() != 0 {
		return "session"
	}
	return "ready"
}

func verifyOllamaModel(ctx context.Context, client *http.Client, origin, model string) (verified, reachable bool) {
	body, err := json.Marshal(map[string]string{"model": model})
	if err != nil {
		return false, true
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/show", bytes.NewReader(body))
	if err != nil {
		return false, true
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false, false
	}
	defer resp.Body.Close()
	var info struct {
		Capabilities []string `json:"capabilities"`
		RemoteHost   string   `json:"remote_host"`
		RemoteModel  string   `json:"remote_model"`
		Details      struct {
			Format string `json:"format"`
		} `json:"details"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&info) != nil {
		return false, true
	}
	return info.RemoteHost == "" && info.RemoteModel == "" && info.Details.Format == "gguf" &&
		slices.Contains(info.Capabilities, "completion") && slices.Contains(info.Capabilities, "tools"), true
}
