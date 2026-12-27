//go:build linux

package main

import (
	"context"
	"io"
	"net/http"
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
