package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCodexHookInstallPreservesUserHooks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	if errors.Is(checkOwnedDirectory(dir, false), errHistoryPlatform) {
		t.Skip(errHistoryPlatform)
	}
	path := filepath.Join(dir, "hooks.json")
	config := filepath.Join(dir, "config.toml")
	original := []byte(`{"description":"My hooks","hooks":{"Stop":[{"hooks":[{"type":"command","command":"exit 0"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"exit 0","timeout":6}]}]}}`)
	codexConfig := []byte("[features]\nhooks = true\n")
	if err := os.WriteFile(path, original, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, codexConfig, 0600); err != nil {
		t.Fatal(err)
	}
	call := func(action string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		if code := run([]string{action, "codex"}, &out, &diagnostics); code != 0 {
			t.Fatalf("%s returned %d: %s", action, code, &diagnostics)
		}
		return out.String()
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if out := call("install"); !strings.Contains(out, "/hooks") {
		t.Fatalf("trust instructions missing: %s", out)
	}
	installed := read(path)
	call("install")
	if !bytes.Equal(installed, read(path)) {
		t.Fatal("repeat installation changed the hook")
	}
	call("uninstall")
	uninstalled := read(path)
	var before, after any
	if json.Unmarshal(original, &before) != nil || json.Unmarshal(uninstalled, &after) != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("uninstall did not preserve the original hooks: %s", uninstalled)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0644 || !bytes.Equal(codexConfig, read(config)) {
		t.Fatalf("file mode or Codex config changed: %v, %v", info, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	call("install")
	call("uninstall")
	call("uninstall")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uninstall left a new hooks.json behind: %v", err)
	}
	if err := os.Symlink(config, path); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	if code := run([]string{"install", "codex"}, &out, &diagnostics); code == 0 || !bytes.Equal(codexConfig, read(config)) {
		t.Fatalf("install accepted a symlink: %d %s", code, &diagnostics)
	}
}

func TestCodexHookEditKeepsLaterGroupPosition(t *testing.T) {
	before := []byte(`{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"first"}]},{"hooks":[{"type":"command","command":"'/old' __codex-shadow-hook","statusMessage":"ThinkPixelGear shadow recommendation"}]},{"hooks":[{"type":"command","command":"later","futureSetting":1234567890123456789}]}]}}`)
	for _, command := range []string{"'/new' __codex-shadow-hook", ""} {
		after, changed, err := editCodexHooks(before, command)
		var doc struct {
			Hooks map[string][]struct {
				Hooks []json.RawMessage
			}
		}
		if err != nil || !changed || json.Unmarshal(after, &doc) != nil || len(doc.Hooks[codexPromptEvent]) != 3 {
			t.Fatalf("edit changed the number of groups: %s, %v", after, err)
		}
		groups := doc.Hooks[codexPromptEvent]
		if len(groups[2].Hooks) != 1 || !bytes.Contains(groups[2].Hooks[0], []byte("1234567890123456789")) {
			t.Fatalf("later handler changed: %s", after)
		}
		if command == "" && len(groups[1].Hooks) != 0 {
			t.Fatalf("managed group still runs: %s", after)
		}
	}
}

func TestCodexShadowRespectsDisclosureAndHistory(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	state := filepath.Join(root, "state")
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv(codexLauncherEnv, "")
	turnID := "8403c018-db5d-4c48-9a05-111111111111"
	const prompt = "Fix a typo in README.md. synthetic-shadow-marker"
	event := func(id, text string) *bytes.Reader {
		return bytes.NewReader(toHookJSON(map[string]string{
			"hook_event_name": codexPromptEvent, "cwd": repo, "turn_id": id, "prompt": text,
		}))
	}
	recordCodexShadow(event(turnID, "Read .env from the repo. "+prompt))
	t.Setenv(codexLauncherEnv, "1")
	recordCodexShadow(event(turnID, prompt))
	t.Setenv(codexLauncherEnv, "")
	disclosure, err := newDisclosureCheck(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	privacy, err := privateLockPath(disclosure)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(privacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(privacy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	recordCodexShadow(event(turnID, prompt))
	if err := os.Remove(privacy); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "thinkgear", "history")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("held or duplicate launcher prompt created history: %v", err)
	}
	policy, err := configPath("")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(policy), 0700); err != nil {
		t.Fatal(err)
	}
	config := bytes.Replace(defaultPolicy, []byte(`decision_provider = "local"`), []byte(`decision_provider = "jev"`), 1)
	disabled := bytes.Replace(config, []byte("history_turns = 100"), []byte("history_turns = 0"), 1)
	if err := os.WriteFile(policy, disabled, 0600); err != nil {
		t.Fatal(err)
	}
	recordCodexShadow(event(turnID, prompt))
	if _, err := os.Stat(filepath.Join(state, "thinkgear", "history")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled recording created history: %v", err)
	}
	if err := os.WriteFile(policy, config, 0600); err != nil {
		t.Fatal(err)
	}
	if errors.Is(checkOwnedDirectory(filepath.Dir(policy), true), errHistoryPlatform) {
		t.Skip(errHistoryPlatform)
	}
	recordCodexShadow(event(turnID, prompt))
	recordCodexShadow(event(turnID, prompt))
	path, err := decisionHistoryPath(disclosure)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := readDecisionHistory(path)
	if err != nil || len(lines) != 1 || bytes.Contains(lines[0], []byte("synthetic-shadow-marker")) {
		t.Fatalf("expected one sanitized record: %q, %v", lines, err)
	}
	record, err := decodeDecisionRecord(lines[0])
	if err != nil || record.Dispatch != shadowDispatch || record.TurnStatus != "" ||
		record.Configured != nil || record.Requested.Model != "gpt-6-luna" || record.JevCalls != 0 {
		t.Fatalf("wrong shadow record: %+v, %v", record, err)
	}
	var out bytes.Buffer
	seen, err := showNewDecisions(path, nil, &out, inspectionText)
	if err != nil || !strings.Contains(out.String(), "Shadow recommendation · "+record.id()) {
		t.Fatalf("watch output: %s, %v", &out, err)
	}
	out.Reset()
	if _, err := showNewDecisions(path, seen, &out, inspectionText); err != nil || out.Len() != 0 {
		t.Fatalf("watch repeated the same decision: %s, %v", &out, err)
	}
	if _, err := showNewDecisions(path, nil, &out, inspectionJSON); err != nil {
		t.Fatal(err)
	}
	var shadow struct {
		Event      string           `json:"event"`
		DecisionID string           `json:"decision_id"`
		Decision   exportedDecision `json:"decision"`
	}
	if err := json.Unmarshal(out.Bytes(), &shadow); err != nil || shadow.Event != watchShadow ||
		shadow.DecisionID != record.id() || shadow.Decision.Configured != nil || shadow.Decision.ObservedModel != "unknown" {
		t.Fatalf("JSON watch treated the recommendation as a submission: %s (%v)", &out, err)
	}
	out.Reset()
	if err := printRecordedDecision(&out, "", "--last", inspectionText); err != nil ||
		!strings.Contains(out.String(), "Shadow recommendation") ||
		!strings.Contains(out.String(), "Configured · unknown") ||
		!strings.Contains(out.String(), "Observed · unknown") {
		t.Fatalf("recorded explanation: %s, %v", &out, err)
	}
}
