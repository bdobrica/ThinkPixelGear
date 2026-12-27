//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	bundled, err := renderOpenCodePlugin()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, bundled) {
		t.Fatalf("installed plugin differs from the rendered source: %v", err)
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
	if err := os.WriteFile(path, bundled, 0600); err != nil {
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

func TestOpenCodeRoutingBindings(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	config, err := configPath("")
	if err != nil {
		t.Fatal(err)
	}
	policy := topicTestPolicy() + fmt.Sprintf(`
[opencode]
checkout = %q
provider = "zai-coding-plan"

[opencode.low]
id = "glm-5.3-flash"

[opencode.sensitive]
id = "glm-5.4"
variants = ["low", "high", "max"]
`, repo)
	if err := writeNewPolicy(config, []byte(policy)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(policy, `provider = "zai-coding-plan"`, `provider = "openai"`, 1),
		strings.Replace(policy, fmt.Sprintf("checkout = %q", repo), `checkout = "relative"`, 1),
		strings.Replace(policy, `variants = ["low", "high", "max"]`, `variants = ["low", "low"]`, 1),
	} {
		if _, err := decodePolicy([]byte(invalid)); err == nil {
			t.Error("accepted invalid OpenCode bindings")
		}
	}
	const marker = "synthetic quotation"
	submit := func(messageID, prompt string) (string, *openCodeSelection) {
		t.Helper()
		event := openCodeAdmission{1, "prompt", "ses_binding_fixture", messageID, repo, prompt}
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		var reply bytes.Buffer
		runOpenCodeAdmission(bytes.NewReader(data), &reply)
		var result struct {
			Status    string
			Selection *openCodeSelection
		}
		if err := json.Unmarshal(reply.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Status, result.Selection
	}
	topic := "Fix a typo in README.md in the " + marker + "."
	if status, choice := submit("msg_topic", topic); status != "recorded" || choice == nil ||
		*choice != (openCodeSelection{"zai-coding-plan", "glm-5.4", "low"}) {
		t.Fatalf("topic returned %s and %+v", status, choice)
	}
	var why bytes.Buffer
	if err := printRecordedDecision(&why, "", "--last", inspectionText); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Shadow recommendation", "quoted_fixture_edit", "glm-5.4", "Configured · unknown", "Observed · unknown"} {
		if !strings.Contains(why.String(), want) {
			t.Errorf("missing %q in %s", want, &why)
		}
	}
	if strings.Contains(why.String(), marker) {
		t.Error("explanation contains topic text")
	}
	if status, choice := submit("msg_topic", topic); status != "duplicate" || choice != nil {
		t.Fatalf("duplicate returned %s and %+v", status, choice)
	}
	if status, choice := submit("msg_ordinary", "Fix a typo in README.md."); status != "recorded" || choice == nil ||
		*choice != (openCodeSelection{"zai-coding-plan", "glm-5.3-flash", ""}) {
		t.Fatalf("ordinary prompt returned %s and %+v", status, choice)
	}
	for i, altered := range []string{
		strings.Replace(policy, fmt.Sprintf("checkout = %q", repo), fmt.Sprintf("checkout = %q", root), 1),
		strings.Replace(policy, `"sensitive"]`, `"sensitive", "privacy"]`, 1),
	} {
		if err := os.WriteFile(config, []byte(altered), 0600); err != nil {
			t.Fatal(err)
		}
		if status, choice := submit(fmt.Sprintf("msg_shadow_%d", i), topic); status != "recorded" || choice != nil {
			t.Fatalf("shadow prompt returned %s and %+v", status, choice)
		}
	}
}

func TestOpenCodeDoctorUsesHostReport(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, diagnostics bytes.Buffer
	doctor := func(want string) {
		t.Helper()
		out.Reset()
		if status := run([]string{"doctor", "opencode"}, &out, &diagnostics); status != 0 {
			t.Fatalf("doctor exited %d: %s", status, &diagnostics)
		}
		if !strings.HasPrefix(out.String(), openCodePrivacyNotice+"\n") || !strings.Contains(out.String(), want) {
			t.Fatalf("doctor omitted the privacy notice or %q: %s", want, &out)
		}
	}
	doctor("Install the plugin")
	out.Reset()
	if status := run([]string{"install", "opencode"}, &out, &diagnostics); status != 0 {
		t.Fatalf("install exited %d: %s", status, &diagnostics)
	}
	if !strings.Contains(out.String(), openCodePrivacyNotice) {
		t.Fatalf("install omitted the privacy notice: %s", &out)
	}
	doctor("Open or reload a local OpenCode V2 instance")
	dir, err := openCodePluginDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, openCodeReportName), []byte(`{"schema":2,"privacyAvailable":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	doctor("Open or reload a local OpenCode V2 instance")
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
			doctor(test.live)
			for _, phrase := range []string{
				"Shadow compatibility confirmed", "local shadow recommendations", "Go admission bridge: observed",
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
		"admissionBridge": true,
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

func TestOpenCodeAdmissionBridge(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	d, err := newDisclosureCheck(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := decisionHistoryPath(d)
	if err != nil {
		t.Fatal(err)
	}
	config, err := configPath("")
	if err != nil {
		t.Fatal(err)
	}
	// A user policy that enables a classifier still produces a local recommendation.
	localOnly := bytes.Replace(defaultPolicy, []byte(`decision_provider = "local"`), []byte(`decision_provider = "openai"`), 1)
	setPolicy := func(data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	const marker = "F26_DRAFT_MARKER"
	valid := openCodeAdmission{1, "prompt", "ses_admission_fixture", "msg_admission_fixture", repo, "Fix the typo in README.md. " + marker}
	submit := func(event openCodeAdmission) string {
		data, err := json.Marshal(event)
		if err != nil {
			t.Error(err)
			return ""
		}
		var reply bytes.Buffer
		runOpenCodeAdmission(bytes.NewReader(data), &reply)
		var result struct {
			Schema int
			Status string
		}
		if err := json.Unmarshal(reply.Bytes(), &result); err != nil || result.Schema != 1 || reply.Len() > 512 {
			t.Errorf("invalid bridge reply: %q, %v", &reply, err)
		}
		if bytes.Contains(reply.Bytes(), []byte(marker)) || bytes.Contains(reply.Bytes(), []byte(event.MessageID)) {
			t.Error("bridge echoed draft text or a native ID")
		}
		return result.Status
	}
	for _, event := range []openCodeAdmission{
		{2, "prompt", valid.SessionID, valid.MessageID, repo, valid.Text},
		{1, "model", valid.SessionID, valid.MessageID, repo, valid.Text},
		{1, "prompt", valid.SessionID, "message id", repo, valid.Text},
		{1, "prompt", valid.SessionID, valid.MessageID, root, valid.Text},
		{1, "prompt", valid.SessionID, valid.MessageID, repo, strings.Repeat("x", maxOpenCodePrompt+1)},
		{1, "prompt", valid.SessionID, valid.MessageID, repo, "Read .env before fixing the typo."},
		{1, "prompt", valid.SessionID, valid.MessageID, repo, "password=synthetic-fixture"},
	} {
		if status := submit(event); status != "skipped" {
			t.Errorf("ineligible event returned %q", status)
		}
	}
	if status, choice := recordOpenCodeAdmission(strings.NewReader(strings.Repeat(" ", maxOpenCodeAdmission+1))); status != "skipped" || choice != nil {
		t.Fatalf("oversized JSON frame returned %q", status)
	}
	setPolicy(bytes.Replace(localOnly, []byte("history_turns = 100"), []byte("history_turns = 0"), 1))
	if status := submit(valid); status != "skipped" {
		t.Fatalf("disabled history returned %q", status)
	}
	setPolicy(localOnly)
	privacy, err := privateLockPath(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(privacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(privacy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if status := submit(valid); status != "skipped" {
		t.Fatalf("locked checkout returned %q", status)
	}
	if err := os.Remove(privacy); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(journal)); !os.IsNotExist(err) {
		t.Fatalf("skipped admissions produced history: %v", err)
	}

	var submitters sync.WaitGroup
	replies := make(chan string, 2)
	for range cap(replies) {
		submitters.Add(1)
		go func() {
			defer submitters.Done()
			replies <- submit(valid)
		}()
	}
	submitters.Wait()
	close(replies)
	counts := make(map[string]int)
	for status := range replies {
		counts[status]++
	}
	if counts["recorded"] != 1 || counts["duplicate"] != 1 || submit(valid) != "duplicate" {
		t.Fatalf("duplicates did not correlate: %v", counts)
	}

	for _, event := range []openCodeAdmission{
		{1, "prompt", "ses_other_admission", valid.MessageID, repo, valid.Text},
		{1, "prompt", valid.SessionID, "msg_other_admission", repo, valid.Text},
	} {
		if status := submit(event); status != "recorded" {
			t.Errorf("distinct session/message pair returned %q", status)
		}
	}
	lines, err := readDecisionHistory(journal)
	if err != nil || len(lines) != 3 {
		t.Fatalf("expected three distinct journal entries, got %d: %v", len(lines), err)
	}
	for _, line := range lines {
		for _, raw := range []string{marker, valid.SessionID, valid.MessageID, repo} {
			if bytes.Contains(line, []byte(raw)) {
				t.Fatal("journal contains private admission fields")
			}
		}
		record, err := decodeDecisionRecord(line)
		if err != nil || record.Dispatch != openCodeShadowDispatch || record.AdmissionID == "" ||
			record.Slot != "low" || record.Requested != (decisionSettings{}) || record.Configured != nil ||
			record.OpenAICalls != 0 || record.JevCalls != 0 {
			t.Fatalf("incorrect local recommendation: %+v, %v", record, err)
		}
	}
	var out bytes.Buffer
	if err := printRecordedDecision(&out, "", "--last", inspectionText); err != nil ||
		!strings.Contains(out.String(), "Shadow recommendation") ||
		!strings.Contains(out.String(), "Check the assistant message for the served model and variant") ||
		!strings.Contains(out.String(), "Configured · unknown") || !strings.Contains(out.String(), "Observed · unknown") {
		t.Fatalf("recorded explanation: %s, %v", &out, err)
	}
}
