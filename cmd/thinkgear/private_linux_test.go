//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateModelPreflight(t *testing.T) {
	for _, trial := range []struct {
		name, show string
		status     int
		installed  bool
	}{
		{"missing", `{"error":"model not found"}`, 404, false},
		{"cloud alias", `{"remote_host":"https://ollama.com","remote_model":"fixture","details":{"format":"gguf"},"capabilities":["completion","tools"]}`, 200, false},
		{"no tools", `{"details":{"format":"gguf"},"capabilities":["completion"]}`, 200, false},
		{"local GGUF", `{"details":{"format":"gguf"},"capabilities":["completion","tools"]}`, 200, true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != privateOllama+"/api/show" || req.Method != http.MethodPost {
					t.Fatalf("unexpected request %s %s", req.Method, req.URL)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != `{"model":"fixture"}` {
					t.Fatalf("probe body = %q, %v", body, err)
				}
				return &http.Response{StatusCode: trial.status, Body: io.NopCloser(strings.NewReader(trial.show))}, nil
			})}
			ok, reachable := verifyOllamaModel(context.Background(), client, privateOllama, "fixture")
			if !reachable || ok != trial.installed || calls != 1 {
				t.Fatalf("model installed = %t, reachable = %t, calls = %d", ok, reachable, calls)
			}
		})
	}
}

func TestPrivacyLockPersistsWithoutGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "privacy", "checkout.lock")
	guard, err := acquirePrivacyGuard(path)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	if err := setPrivacyLock(path); err != nil {
		t.Fatal(err)
	}
	if other, err := acquirePrivacyGuard(path); err == nil {
		other.Close()
		t.Fatal("a second session acquired an active guard")
	}
	if err := guard.Close(); err != nil {
		t.Fatal(err)
	}
	if locked, err := privateLockPresent(path); !locked || err != nil {
		t.Fatalf("persisted lock = %v, %v", locked, err)
	}
	next, err := acquirePrivacyGuard(path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := clearPrivacyLock(path); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateStateCannotResolveInsideCheckout(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(repo, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{repo, alias} {
		if err := verifyPrivateStateLocation(filepath.Join(path, "new", "project.lock"), repo); err == nil {
			t.Fatalf("accepted private state under %s", path)
		}
	}
	if err := verifyPrivateStateLocation(filepath.Join(dir, "new", "project.lock"), repo); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateSnapshotLeavesCredentialsAndSymlinksOut(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(dir, "repo")
	for _, sub := range []string{".git", ".codex", "secrets"} {
		if err := os.MkdirAll(filepath.Join(cwd, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"cli.go", ".env", ".git/config", ".codex/config.toml", "secrets/log"} {
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(cwd, ".env"), filepath.Join(cwd, "alias")); err != nil {
		t.Fatal(err)
	}
	d, err := newDisclosureCheck(cwd, []string{"**/.env*", "**/secrets/**"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := snapshotPrivateCheckout(privateProfile{checkout: cwd}, d)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(snapshot)
	entries, err := os.ReadDir(snapshot)
	if err != nil || len(entries) != 1 || entries[0].Name() != "cli.go" {
		t.Fatalf("snapshot contents = %v, %v", entries, err)
	}
}

func TestInterruptedPrivacyExitStaysLockedOnRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("PATH", dir)
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	policyPath := filepath.Join(dir, "thinkgear.toml")
	enabled := strings.Replace(string(defaultPolicy), `metrics = ["complexity", "reasoning"]`,
		`metrics = ["complexity", "reasoning", "privacy"]`, 1)
	if err := os.WriteFile(policyPath, []byte(enabled), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := newDisclosureCheck(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := privateLockPath(d)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := acquirePrivacyGuard(lock)
	if err != nil {
		t.Fatal(err)
	}
	s := promptSession{privateRequested: true, privateLock: lock, privateGuard: guard}
	defer s.releasePrivacyGuard()
	if err := setPrivacyLock(lock); err != nil {
		t.Fatal(err)
	}
	s.pendingSummary = "unsent draft marker"
	s.privateConversation = &privateConversation{finish: func() (string, error) {
		return "", errors.New("interrupted archive")
	}}
	if message := s.resetPrivacy(); !strings.Contains(message, "Held locally") || !s.privateRequested || s.pendingSummary != "" {
		t.Fatalf("interrupted reset = %s", message)
	}
	s.releasePrivacyGuard()

	var out bytes.Buffer
	run := func(input io.Reader) {
		t.Helper()
		if err := runCommand("codex", policyPath, input, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	run(io.MultiReader(strings.NewReader("/model low high\n"),
		inputAfterPolicyEdit(policyPath, string(defaultPolicy), "/auto\n/model sensitive\nKeep this recovery marker private.\n/why\n/exit\n")))
	if !strings.Contains(out.String(), "No routing decision yet.") ||
		strings.Count(out.String(), "thinkgear> Held locally.") != 4 ||
		strings.Contains(out.String(), "recovery marker") || strings.Contains(out.String(), "unsent draft marker") {
		t.Fatal(out.String())
	}
	if active, err := privateLockPresent(lock); err != nil || !active {
		t.Fatalf("restart lock = %t, %v", active, err)
	}
	run(strings.NewReader("/privacy off\n/exit\n"))
	if active, err := privateLockPresent(lock); err != nil || active {
		t.Fatalf("explicit reset lock = %t, %v", active, err)
	}
}
