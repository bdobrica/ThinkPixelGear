package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConfigCommandsPreserveUserPolicy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("TYPESAFE_API_KEY", "")
	t.Setenv("THINKGEAR_OPENAI_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("PATH", "")
	path := filepath.Join(home, "thinkgear", "thinkgear.toml")
	for _, command := range []string{"path", "init"} {
		var out, diagnostics bytes.Buffer
		if code := run([]string{"config", command}, &out, &diagnostics); code != 0 || out.String() != path+"\n" {
			t.Fatalf("config %s returned %d, output %q, diagnostics %q", command, code, &out, &diagnostics)
		}
		if command == "path" {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("config path should leave the file absent, stat returned %v", err)
			}
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := decodePolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Router.Metrics, []string{"complexity", "reasoning"}) {
		t.Fatalf("default metrics = %v", p.Router.Metrics)
	}
	for i, binding := range p.Models.inOrder() {
		if binding.ID == "" || !reflect.DeepEqual(binding.ReasoningLevels, []string{"low", "medium", "high"}) {
			t.Fatalf("invalid bundled binding for %s: %+v", ordinarySlots[i], binding)
		}
	}
	if len(p.Rules) != 3 || !reflect.DeepEqual(p.Rules[0].Choices["one_known_edit"], []float64{0.10, 0.20}) {
		t.Fatalf("unexpected bundled rules: %+v", p.Rules)
	}

	edited := bytes.Replace(data, []byte("weight = 1.0"), []byte("weight = 1.75 # local preference"), 1)
	if err := os.WriteFile(path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	p, err = initializePolicy(path)
	if err != nil || p.Rules[0].Weight != 1.75 {
		t.Fatalf("reinitialize config: weight changed or load failed: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, edited) {
		t.Fatalf("reinitialize changed config contents: %v", err)
	}
}

func TestConcurrentPolicyInitialization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "thinkgear", "thinkgear.toml")
	for range 4 {
		t.Run("initialize", func(t *testing.T) {
			t.Parallel()
			if _, err := initializePolicy(path); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(defaultPolicy, data) {
				t.Fatalf("initialized policy differs from bundle: %v", err)
			}
		})
	}
}
