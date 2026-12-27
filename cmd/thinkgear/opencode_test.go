//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCodeInstallAndRemovePreserveConfig(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	config := filepath.Join(base, "opencode", "opencode.jsonc")
	dir, err := openCodePluginDir()
	if err != nil {
		t.Fatal(err)
	}
	neighbor := filepath.Join(filepath.Dir(dir), "reviewer.ts")
	if err := os.MkdirAll(filepath.Dir(neighbor), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		config:   "{\n  // User's formatting\n  \"plugins\": [\"-unrelated\"]\n}\n",
		neighbor: "export default { id: 'reviewer', setup() {} }\n",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var out, diagnostics bytes.Buffer
	for _, action := range []string{"install", "install"} {
		if status := run([]string{action, "opencode"}, &out, &diagnostics); status != 0 {
			t.Fatalf("%s exited %d: %s", action, status, &diagnostics)
		}
	}
	path := filepath.Join(dir, openCodePluginName)
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, openCodePlugin) {
		t.Fatalf("installed plugin differs from the embedded source: %v", err)
	}

	// Refuse to remove a user's replacement at the managed path.
	if err := os.WriteFile(path, []byte("user replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := configureOpenCodePlugin(&out, false); err == nil {
		t.Fatal("uninstall accepted a replacement plugin")
	}
	if err := configureOpenCodePlugin(&out, true); err == nil {
		t.Fatal("install accepted a replacement plugin")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "user replacement" {
		t.Fatalf("replacement plugin changed: %q, %v", data, err)
	}
	if err := os.WriteFile(path, openCodePlugin, 0600); err != nil {
		t.Fatal(err)
	}
	writeOpenCodeFixture(t, dir, "observed", "registered")
	for _, action := range []string{"uninstall", "uninstall"} {
		if status := run([]string{action, "opencode"}, &out, &diagnostics); status != 0 {
			t.Fatalf("%s exited %d: %s", action, status, &diagnostics)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("plugin directory still exists: %v", err)
	}
	for path, content := range files {
		if data, err := os.ReadFile(path); err != nil || string(data) != content {
			t.Errorf("%s changed: %v", path, err)
		}
	}
}

func TestOpenCodeDoctorUsesHostReport(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, diagnostics bytes.Buffer
	if status := run([]string{"install", "opencode"}, &out, &diagnostics); status != 0 {
		t.Fatalf("install exited %d: %s", status, &diagnostics)
	}
	dir, err := openCodePluginDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		resolve string
		live    string
	}{
		{"unavailable", "Live compatibility unavailable"},
		{"registered", "Live compatibility unverified"},
		{"observed", "Live compatibility confirmed"},
	} {
		t.Run(test.resolve, func(t *testing.T) {
			writeOpenCodeFixture(t, dir, "observed", test.resolve)
			out.Reset()
			if status := run([]string{"doctor", "opencode"}, &out, &diagnostics); status != 0 {
				t.Fatalf("doctor exited %d: %s", status, &diagnostics)
			}
			for _, phrase := range []string{
				test.live, "Shadow compatibility confirmed", "diagnostics only",
				"Catalog default: zai / glm-fixture", "Last primary provider: zai-coding-plan",
				"zai / glm-fixture (variants: none advertised)",
				"zai-coding-plan / glm-fixture (variants: low, high, max)",
			} {
				if !strings.Contains(out.String(), phrase) {
					t.Errorf("doctor omitted %q from %s", phrase, &out)
				}
			}
			if strings.Contains(out.String(), "FIXTURE_UNUSED_FIELD") {
				t.Fatal("doctor printed unrecognized report fields")
			}
		})
	}
}

func writeOpenCodeFixture(t *testing.T, dir, prompt, resolve string) {
	t.Helper()
	report := `{
		"schema": 1, "version": "2.6.7", "defaultProvider": "zai", "defaultModel": "glm-fixture",
		"primaryProvider": "zai-coding-plan", "catalogAvailable": true,
		"hooks": {"prompt": "` + prompt + `", "resolve": "` + resolve + `"},
		"models": [
			{"provider": "zai", "id": "glm-fixture", "variants": []},
			{"provider": "zai-coding-plan", "id": "glm-fixture", "variants": ["low", "high", "max"]}
		],
		"unused": "FIXTURE_UNUSED_FIELD"
	}`
	if err := os.WriteFile(filepath.Join(dir, openCodeReportName), []byte(report), 0600); err != nil {
		t.Fatal(err)
	}
}
