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
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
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
		"--ro-bind", r.launcher, "/gear/thinkgear", "--ro-bind", r.ollama, "/gear/bin/ollama",
		"--ro-bind", r.codex, "/gear/codex", "--ro-bind", r.age, "/gear/age",
		"--ro-bind", filepath.Join(r.profile.models, "manifests"), "/models/manifests",
		"--ro-bind", filepath.Join(r.profile.models, "blobs"), "/models/blobs",
		"--ro-bind-try", filepath.Join(filepath.Dir(filepath.Dir(r.ollama)), "lib", "ollama"), "/gear/lib/ollama",
		"--setenv", "HOME", "/state", "--setenv", "CODEX_HOME", "/state/codex",
		"--setenv", "PATH", "/gear:/usr/bin:/bin", "--setenv", "SHELL", "/bin/sh",
		"--setenv", "TMPDIR", "/tmp", "--setenv", "OLLAMA_HOST", "127.0.0.1:11434",
		"--setenv", "OLLAMA_MODELS", "/models", "--setenv", "OLLAMA_NO_CLOUD", "1",
		"--chdir", privateWorkdir,
	}
	args = append(args, mounts...)
	args = append(args, "--", "/gear/thinkgear", "__private-runtime", mode, r.profile.model, r.profile.recipient, r.profile.effort)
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
	if os.Getpid() != 1 || len(args) != 4 {
		return 1
	}
	// Protect the archive descriptor from processes launched as the runtime UID.
	const prSetDumpable = 4
	if _, _, err := syscall.Syscall6(syscall.SYS_PRCTL, prSetDumpable, 0, 0, 0, 0, 0); err != 0 {
		return 1
	}
	syscall.Umask(0077)
	var ready func() int
	switch args[0] {
	case "check":
	case "serve":
		ready = func() int { return runPrivateCodex(args[1], args[2], args[3]) }
	default:
		return 1
	}
	code := checkRuntimeProcess(args[1], args[2], ready)
	if args[0] == "check" {
		fmt.Fprintln(os.Stdout, code)
	}
	if code != "ready" {
		return 1
	}
	return 0
}

func runPrivateCodex(model, recipient, effort string) int {
	if err := exec.Command("/usr/bin/cp", "-R", "/seed/.", privateWorkdir).Run(); err != nil {
		return 1
	}
	config := map[string]any{
		"model": model, "model_provider": privateProvider,
		"approval_policy": "never", "sandbox_mode": "danger-full-access", "web_search": "disabled",
		"model_providers": map[string]any{privateProvider: map[string]string{
			"name": "Offline Ollama", "base_url": privateOllama + "/v1", "wire_api": "responses",
		}},
		"memories": separateThreadMemory(),
		"history":  map[string]string{"persistence": "none"},
		"features": map[string]bool{"apps": false, "hooks": false, "multi_agent": false, "memories": false},
		"feedback": map[string]bool{"enabled": false}, "analytics": map[string]bool{"enabled": false},
		"otel": map[string]any{"log_user_prompt": false, "exporter": "none", "trace_exporter": "none", "metrics_exporter": "none"},
	}
	if effort != "" {
		config["model_reasoning_effort"] = effort
	}
	data, err := toml.Marshal(config)
	if err != nil || os.WriteFile("/state/codex/config.toml", data, 0600) != nil {
		return 1
	}
	codex := exec.Command("/gear/codex", "app-server", "--stdio")
	codex.Stdin, codex.Stdout = os.Stdin, os.Stdout
	hostErr := codex.Run()
	// The runtime is PID 1 of a fresh PID namespace. Settle any surviving
	// tools and inference workers before taking the workspace snapshot.
	if !settlePrivateProcesses() {
		return 1
	}
	if err := encryptPrivateWorkspace(recipient); err != nil || hostErr != nil {
		return 1
	}
	return 0
}

func settlePrivateProcesses() bool {
	if os.Getpid() != 1 {
		return false
	}
	end := time.Now().Add(2 * time.Second)
	for {
		if err := syscall.Kill(-1, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
			return true
		} else if err != nil {
			return false
		}
		// Inference and tool reaping must not race with Go's wait for direct
		// children. A zombie cannot write to the snapshot.
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return false
		}
		active := false
		for _, entry := range entries {
			pid := entry.Name()
			if pid == "1" || strings.Trim(pid, "0123456789") != "" {
				continue
			}
			data, err := os.ReadFile(filepath.Join("/proc", pid, "stat"))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			endName := bytes.LastIndexByte(data, ')')
			if err != nil || endName < 0 || len(data) <= endName+2 || data[endName+2] != 'Z' {
				active = true
				break
			}
		}
		if !active {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func encryptPrivateWorkspace(recipient string) error {
	tar := exec.Command("/usr/bin/tar", "-C", privateWorkdir, "-cf", "-", ".")
	plain, err := tar.StdoutPipe()
	if err != nil {
		return err
	}
	if err := tar.Start(); err != nil {
		return err
	}
	age := exec.Command("/gear/age", "-r", recipient)
	age.Stdin, age.Stdout = plain, os.Stderr
	ageErr := age.Run()
	plain.Close()
	return errors.Join(ageErr, tar.Wait())
}

func startPrivateRuntime(ctx context.Context, profile privateProfile, d disclosureCheck, archiveDir string) (*privateConversation, error) {
	r, err := findPrivateRuntime(profile)
	if err != nil {
		return nil, err
	}
	snapshot, err := snapshotPrivateCheckout(profile, d)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(snapshot)
	archive, err := os.CreateTemp(archiveDir, "workspace-*.tar.age.partial")
	if err != nil {
		return nil, errors.New("could not create the encrypted workspace archive")
	}
	archivePath := archive.Name()
	preserveArchive := false
	defer func() {
		if !preserveArchive {
			_ = archive.Close()
			_ = os.Remove(archivePath)
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	cmd := r.command(ctx, []string{"--ro-bind", snapshot, "/seed"}, "serve")
	cmd.Stderr = archive
	isolateInterrupts(cmd)
	server, err := launchAppServer(ctx, cancel, cmd, true, 30*time.Second)
	if err != nil {
		return nil, errors.New("offline Codex startup failed; run thinkgear doctor to check the private profile")
	}
	conversation, err := openPrivateConversation(server, profile)
	if err != nil {
		server.close()
		return nil, err
	}
	conversation.finish = func() (string, error) {
		// Only the supervisor writes an age archive. Crash artifacts keep
		// their partial suffix and are never handed to the ordinary session.
		exitErr := server.closeChecked()
		syncErr := archive.Sync()
		closeErr := archive.Close()
		if exitErr != nil || syncErr != nil || closeErr != nil {
			return "", errors.New("private workspace export was interrupted")
		}
		if err := checkPrivateArchive(archivePath); err != nil {
			return "", err
		}
		final := strings.TrimSuffix(archivePath, ".partial")
		if err := os.Rename(archivePath, final); err != nil {
			return "", errors.New("could not finalize the encrypted workspace archive")
		}
		if err := syncPrivacyState(final); err != nil {
			return "", errors.New("could not synchronize the encrypted workspace archive")
		}
		return final, nil
	}
	preserveArchive = true
	return conversation, nil
}

func checkPrivateArchive(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("could not open the encrypted workspace archive")
	}
	defer f.Close()
	const header = "age-encryption.org/v1\n"
	var prefix [len(header)]byte
	if _, err := io.ReadFull(f, prefix[:]); err != nil || string(prefix[:]) != header {
		return errors.New("the private runtime did not produce an age archive")
	}
	return nil
}

func checkRuntimeProcess(model, recipient string, ready func() int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || interfaces[0].Flags&net.FlagUp == 0 {
		return "network"
	}
	if _, err := exec.CommandContext(ctx, "/bin/sh", "-c", "test -w /work && test -w /state && test -x /usr/bin/cp && test -x /usr/bin/tar").Output(); err != nil {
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
	service := exec.Command("/gear/bin/ollama", "serve")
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
