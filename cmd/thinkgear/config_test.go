package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestConfigValidateIsOfflineAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PATH", dir)
	var out, diagnostics bytes.Buffer
	if code := run([]string{"config", "validate"}, &out, &diagnostics); code != 1 || out.Len() != 0 {
		t.Fatalf("validation with missing config returned %d, output %q, diagnostics %q", code, &out, &diagnostics)
	}
	if _, err := os.Stat(filepath.Join(dir, "thinkgear")); !os.IsNotExist(err) {
		t.Fatalf("validation created a config directory: %v", err)
	}

	path := filepath.Join(dir, "custom.toml")
	edited := bytes.Replace(defaultPolicy, []byte("weight = 2.0"), []byte("weight = 1.0 # custom follow-up"), 1)
	args := []string{"--config", path, "config", "validate"}
	for _, trial := range []struct {
		data []byte
		code int
	}{
		{edited, 0},
		{append(bytes.Clone(edited), []byte("\n[unexpected]\nvalue = 'synthetic-private-marker'\n")...), 1},
	} {
		if err := os.WriteFile(path, trial.data, 0600); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		diagnostics.Reset()
		if code := run(args, &out, &diagnostics); code != trial.code {
			t.Fatalf("validation returned %d, want %d. Output %q, diagnostics %q", code, trial.code, &out, &diagnostics)
		}
		if trial.code == 0 && !strings.Contains(out.String(), path) ||
			trial.code != 0 && (!strings.Contains(diagnostics.String(), "unknown TOML field at line") ||
				strings.Contains(diagnostics.String(), "synthetic-private-marker")) {
			t.Fatalf("unexpected validation output %q, diagnostics %q", &out, &diagnostics)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, trial.data) {
			t.Fatalf("validation changed config contents: %v", err)
		}
	}
}

func TestPolicyRejectsInvalidRoutingConfig(t *testing.T) {
	const cuts = "complexity_cuts = [0.33, 0.66]"
	const anchor = "one_known_edit = [0.10, 0.20]"
	for _, trial := range []struct {
		name, from, to, diagnostic string
	}{
		{"unknown router field", cuts, "complexity_cut = [0.33, 0.66]", "unknown TOML field at line"},
		{"unknown rule field", "weight = 1.0", "weights = 1.0", "unknown TOML field at line"},
		{"unknown nested field", "provider = \"openai\"", "provider = \"openai\"\napi_key = 'private'", "unknown TOML field at line"},
		{"wrong type", cuts, "complexity_cuts = '0.33, 0.66'", "invalid TOML at line"},
		{"empty cuts", cuts, "complexity_cuts = []", "router.complexity_cuts"},
		{"extra cut", cuts, "complexity_cuts = [0.25, 0.5, 0.75]", "router.complexity_cuts"},
		{"reversed cuts", cuts, "complexity_cuts = [0.66, 0.33]", "router.complexity_cuts"},
		{"equal cuts", cuts, "complexity_cuts = [0.33, 0.33]", "router.complexity_cuts"},
		{"endpoint cut", cuts, "complexity_cuts = [0.33, 1.0]", "router.complexity_cuts"},
		{"NaN cut", cuts, "complexity_cuts = [nan, 0.66]", "router.complexity_cuts"},
		{"infinite threshold", cuts, cuts + "\nsensitive_at = inf", "router.sensitive_at"},
		{"wrong vector size", anchor, "one_known_edit = [0.10]", "wrong number of scores"},
		{"too many coordinates", anchor, "one_known_edit = [0.10, 0.20, 0.30, 0.40]", "wrong number of scores"},
		{"invalid vector score", anchor, "one_known_edit = [0.10, -0.20]", "score outside [0, 1]"},
		{"NaN vector score", anchor, "one_known_edit = [nan, 0.20]", "score outside [0, 1]"},
		{"positive sensitive base choice", anchor, "one_known_edit = [0.10, 0.20, 1.0]", "ordinary vector for one_known_edit"},
		{"missing choice", anchor, "simple_edit = [0.10, 0.20]", "ordinary vector for one_known_edit"},
		{"missing scope", "id = \"scope\"", "id = \"other\"", "rules must include scope"},
		{"duplicate ID", "id = \"followup\"", "id = \"scope\"", "unique, nonempty id"},
		{"zero weight", "weight = 1.0", "weight = 0", "weight must be finite and positive"},
		{"negative weight", "weight = 1.0", "weight = -1", "weight must be finite and positive"},
		{"infinite weight", "weight = 1.0", "weight = inf", "weight must be finite and positive"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			data := bytes.Replace(defaultPolicy, []byte(trial.from), []byte(trial.to), 1)
			if _, err := decodePolicy(data); err == nil || !strings.Contains(err.Error(), trial.diagnostic) {
				t.Fatalf("validation returned %v, want %q", err, trial.diagnostic)
			}
		})
	}
	largeWeights := strings.NewReplacer("weight = 1.0", "weight = 1.7e308", "weight = 2.0", "weight = 1.7e308")
	if _, err := decodePolicy([]byte(largeWeights.Replace(string(defaultPolicy)))); err == nil || !strings.Contains(err.Error(), "weights must have a finite sum") {
		t.Fatalf("validation of overflowing weights returned %v", err)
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
