package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestDecisionsUseOpenAIRequiresFreshApproval(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	t.Setenv(openAICredential, openAISyntheticKey)
	t.Setenv(openAIKeyEnv, "")
	path := filepath.Join(root, "thinkgear.toml")
	base := bytes.Replace(defaultPolicy, []byte(`decision_provider = "local"`), []byte(`decision_provider = "jev" # Keep this comment`), 1)
	base = append(base, []byte("\n[sharing.jev]\nremote_fields = [\"specification_summary\"] # Jev only\n")...)
	if err := os.WriteFile(path, base, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	run := func(provider, reply string) {
		t.Helper()
		if err := runCommand("decisions use "+provider, path, strings.NewReader(reply), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	run("openai", "no\n")
	if !bytes.Equal(read(), base) || !strings.Contains(out.String(), "Activation canceled") ||
		!strings.Contains(out.String(), "Proposed fields · prompt_summary, repo_profile, task_state") {
		t.Fatal("declining altered the policy or reused Jev approval")
	}
	run("openai", "yes\n")
	enabled := read()
	want := bytes.Replace(base, []byte(`decision_provider = "jev"`), []byte("decision_provider = 'openai'"), 1)
	want = bytes.Replace(want, []byte("[sharing]\n"), []byte("[sharing]\nopenai.remote_fields = ['prompt_summary', 'repo_profile', 'task_state']\n"), 1)
	if !bytes.Equal(enabled, want) {
		t.Fatalf("activation changed unrelated policy:\n%s", enabled)
	}
	if err := runCommand("auth status", path, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Selected evaluator · openai", "credential · environment (" + openAICredential + ")", "allowed fields · prompt_summary, repo_profile, task_state"} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("missing %q in auth status", text)
		}
	}
	if strings.Contains(out.String(), openAISyntheticKey) || bytes.Contains(enabled, []byte(openAISyntheticKey)) {
		t.Fatal("credential printed or written to policy")
	}
	run("local", "")
	disabled := read()
	run("openai", "")
	if !bytes.Equal(disabled, read()) || !bytes.Contains(disabled, []byte("decision_provider = 'local'")) {
		t.Fatal("an existing OpenAI allowlist bypassed fresh confirmation")
	}
	run("openai", "yes\n")
	if !bytes.Equal(read(), enabled) {
		t.Fatal("re-activation changed unrelated settings")
	}
	for _, nested := range []string{filepath.Join(project, "thinkgear.toml"), filepath.Join(root, "link", "thinkgear.toml")} {
		if strings.Contains(nested, "link") {
			if err := os.Symlink(project, filepath.Dir(nested)); err != nil {
				t.Fatal(err)
			}
		}
		if err := useDecisions(nested, "openai", strings.NewReader("yes\n"), io.Discard, ""); err == nil {
			t.Fatal("allowed checkout configuration to approve a classifier")
		}
		if _, err := os.Stat(nested); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("checkout config was created")
		}
	}
}

func TestDecisionsUseOpenAIFirstRunAndTOMLShapes(t *testing.T) {
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	t.Setenv(openAICredential, openAISyntheticKey)
	t.Setenv(openAIKeyEnv, "")
	path := filepath.Join(t.TempDir(), "config", "thinkgear", "thinkgear.toml")
	for _, reply := range []string{"no\n", "yes\n"} {
		if err := useDecisions(path, "openai", strings.NewReader(reply), io.Discard, ""); err != nil {
			t.Fatal(err)
		}
		if reply == "no\n" {
			if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("declining created a config directory")
			}
		}
	}
	p, err := readPolicy(path)
	if err != nil || p.Router.DecisionProvider != "openai" || !slices.Equal(p.Sharing.OpenAI.RemoteFields, decisionFields[:3]) {
		t.Fatal("first-run config is invalid or missing approval", err)
	}
	for _, source := range []string{
		"[sharing.openai] # Section\nremote_fields=[\n 'task_state', # Existing comment\n 'repo_profile',\n]\n",
		"sharing = { openai = { remote_fields = ['repo_profile'] }, protected_paths = [] }",
		"sharing = { openai = {}, protected_paths = [] }",
		"sharing = { protected_paths = [] }",
		"sharing.openai.remote_fields = ['task_state']",
		"sharing.protected_paths = []\r\n[sharing.jev]\r\nremote_fields = []",
		"[sharing.openai] # Section without a trailing newline",
	} {
		config, err := patchDecisionSetting([]byte(source), []string{"sharing", "openai", "remote_fields"}, []string{"repo_profile"})
		if err != nil {
			t.Fatal(err)
		}
		// The sources here exercise only sections that can contain field approval.
		read, err := tomlSharing(config)
		if err != nil || !slices.Equal(read.OpenAI.RemoteFields, []string{"repo_profile"}) {
			t.Fatalf("invalid update of %q to %q: %v", source, config, err)
		}
	}
}

func TestDecisionsUseJev(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	const key = "synthetic-jev-activation-key"
	t.Setenv(jevBaseURLEnv, "")
	t.Setenv(jevCredential, key)
	t.Setenv(hostedJevKey, "")
	path := filepath.Join(root, "thinkgear.toml")
	base := bytes.Replace(defaultPolicy, []byte(`decision_provider = "local"`), []byte(`decision_provider = "openai" # Keep this comment`), 1)
	base = append(base, []byte("\n[sharing.openai]\nremote_fields = [\"specification_summary\"] # OpenAI only\n")...)
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	run := func(provider, reply string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runCommand("decisions use "+provider, path, strings.NewReader(reply), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), key) || bytes.Contains(read(), []byte(key)) {
			t.Fatal("credential printed or written to policy")
		}
		return out.String()
	}
	write(base)
	out := run("jev", "no\n")
	if !bytes.Equal(read(), base) || !strings.Contains(out, "Activation canceled") ||
		!strings.Contains(out, "Jev · "+jevEndpoint+"\nProposed fields · prompt_summary, repo_profile, task_state\n") {
		t.Fatalf("declining altered the policy or showed an incorrect proposal: %s", out)
	}
	run("jev", "yes\n")
	enabled := bytes.Replace(base, []byte(`decision_provider = "openai"`), []byte("decision_provider = 'jev'"), 1)
	enabled = bytes.Replace(enabled, []byte("[sharing]\n"), []byte("[sharing]\njev.remote_fields = ['prompt_summary', 'repo_profile', 'task_state']\n"), 1)
	if !bytes.Equal(read(), enabled) {
		t.Fatal("Jev activation changed unrelated policy or failed to save its field list")
	}
	run("local", "")
	disabled := bytes.Replace(enabled, []byte("decision_provider = 'jev'"), []byte("decision_provider = 'local'"), 1)
	if !bytes.Equal(read(), disabled) {
		t.Fatal("switching to local changed settings other than the evaluator")
	}

	t.Setenv(jevBaseURLEnv, hostedJevOrigin)
	store := filepath.Join(root, "missing-secret-tool")
	err := useDecisions(path, "jev", strings.NewReader("yes\n"), io.Discard, store)
	if err == nil || !strings.Contains(err.Error(), hostedJevKey) || !bytes.Equal(read(), disabled) {
		t.Fatal("hosted activation borrowed the direct credential or changed policy without its own")
	}
	t.Setenv(hostedJevKey, key)
	narrow := bytes.Replace(disabled, []byte("['prompt_summary', 'repo_profile', 'task_state']"), []byte("['repo_profile'] # Custom Jev list"), 1)
	write(narrow)
	out = run("jev", "")
	if !bytes.Equal(read(), narrow) || !strings.Contains(out, "Jev · "+hostedJevURL+"\nProposed fields · repo_profile\n") {
		t.Fatalf("hosted activation skipped approval or expanded the custom list: %s", out)
	}
	run("jev", "yes\n")
	if !bytes.Equal(read(), bytes.Replace(narrow, []byte("decision_provider = 'local'"), []byte("decision_provider = 'jev'"), 1)) {
		t.Fatal("hosted activation changed the custom list or unrelated settings")
	}
	err = useDecisions(filepath.Join(project, "thinkgear.toml"), "jev", strings.NewReader("yes\n"), io.Discard, store)
	if err == nil || !strings.Contains(err.Error(), "outside the checkout") {
		t.Fatal("Jev activation accepted a policy path inside the checkout")
	}
}

func TestOpenAIDecisionCredentialSources(t *testing.T) {
	t.Setenv(openAIKeyEnv, "")
	t.Setenv(agentOpenAIKey, "synthetic-agent-key")
	t.Setenv(openAICredential, "")
	missing := filepath.Join(t.TempDir(), "secret-tool")
	if key, _ := loadOpenAICredential(t.Context(), missing); key != "" {
		t.Fatal("implicitly borrowed coding or Jev credentials")
	}
	if err := manageDecisionCredential("auth set openai", strings.NewReader(openAISyntheticKey), io.Discard, missing); err == nil ||
		!strings.Contains(err.Error(), openAICredential) {
		t.Fatal("missing OS credential store did not explain the environment option")
	}
	t.Setenv(openAIKeyEnv, agentOpenAIKey)
	if key, _ := loadOpenAICredential(t.Context(), missing); key != "synthetic-agent-key" {
		t.Fatal("explicit OPENAI_API_KEY selection was ignored")
	}
	t.Setenv(openAIKeyEnv, "")
	if runtime.GOOS != "linux" {
		return
	}
	store := filepath.Join(t.TempDir(), "secret-tool")
	fixture := `#!/bin/sh
[ -z "${THINKGEAR_OPENAI_API_KEY+x}${OPENAI_API_KEY+x}" ] || exit 1
case "$*" in
  'lookup application thinkgear service openai') printf '%s' 'synthetic-os-store-key';;
  'clear application thinkgear service openai') exit 0;;
  *) exit 1;;
esac
`
	if err := os.WriteFile(store, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	if key, source := loadOpenAICredential(t.Context(), store); key != "synthetic-os-store-key" || source != "OS credential store" {
		t.Fatal("failed to read the separate OS-store entry")
	}
	t.Setenv(openAICredential, openAISyntheticKey)
	if key, _ := loadOpenAICredential(t.Context(), store); key != openAISyntheticKey {
		t.Fatal("environment did not take precedence")
	}
	var out bytes.Buffer
	if err := manageDecisionCredential("auth set openai", strings.NewReader(openAISyntheticKey), &out, store); err == nil ||
		!strings.Contains(err.Error(), "requires a terminal") {
		t.Fatal("credential entry accepted piped input")
	}
	if err := manageDecisionCredential("auth remove openai", nil, &out, store); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "environment override is still set") || strings.Contains(out.String(), openAISyntheticKey) {
		t.Fatal("incorrect credential removal report")
	}
}

func tomlSharing(data []byte) (sharingPolicy, error) {
	var p struct {
		Sharing sharingPolicy `toml:"sharing"`
	}
	err := toml.Unmarshal(data, &p)
	return p.Sharing, err
}
