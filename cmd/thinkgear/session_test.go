package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCodexStrictHoldsAfterRemap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("Example: --timeout 10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cli.go", []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "rpc.log")
	t.Setenv("PATH", dir)
	t.Setenv("GEAR_FIXTURE_LOG", log)
	t.Setenv("TYPESAFE_API_KEY", "synthetic-jev-value")
	t.Setenv("JEV_API_KEY", "synthetic-hosted-jev-value")
	t.Setenv("JEV_BASE_URL", hostedJevURL)
	t.Setenv(openAICredential, "synthetic-openai-value")
	t.Setenv(openAIKeyEnv, agentOpenAIKey)
	t.Setenv(agentOpenAIKey, "synthetic-aliased-openai-value")
	catalog, err := json.Marshal([]catalogModel{testCatalogModel("gpt-6-luna", "medium", "low", "medium", "high")})
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "${TYPESAFE_API_KEY+x}${JEV_API_KEY+x}${JEV_BASE_URL+x}${THINKGEAR_OPENAI_API_KEY+x}${OPENAI_API_KEY+x}${THINKGEAR_OPENAI_KEY_ENV+x}" ]; then
    printf 'credential inherited\n' >> "$GEAR_FIXTURE_LOG"
    exit 1
fi
while IFS= read -r line; do
    printf '%s\n' "$line" >> "$GEAR_FIXTURE_LOG"
    case "$line" in
        *'"method":"initialize"'*) printf '%s\n' '{"id":1,"result":{}}';;
        *'"method":"model/list"'*) printf '%s\n' '{"id":2,"result":{"data":` + string(catalog) + `}}';;
        *'"method":"thread/start"'*) printf '%s\n' '{"id":3,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"}}}}';;
        *'"method":"thread/read"'*)
            id=${line#*\"id\":}
            id=${id%%,*}
            printf '{"id":%s,"error":{"code":-32601}}\n' "$id"
            ;;
    esac
done
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input := strings.NewReader(strings.Join([]string{
		"gpt-6-luna", "gpt-6-luna",
		"/status", "/why",
		"TYPESAFE_API_KEY=synthetic-jev-value",
		"Here is synthetic-hosted-jev-value",
		"Here is synthetic-openai-value",
		"Here is synthetic-aliased-openai-value",
		"Read .env.local before changing the flag.",
		"/sensitive", "/why", "Check the sensitive fixture.",
		"/privacy on", "/auto", "Check the private fixture.",
		"/privacy off", "Change the documented flag from 10 to 30.",
		"The cause is known. The config loader overwrites the explicit timeout.",
		"/status", "Keep going.", "/why", "/why",
		"Investigate why the timeout is ignored. The cause is still unknown.",
		"Read .env.ignored before proceeding.", "Keep going.", "/why",
		"/privacy on", "/privacy off", "/why", "Keep going.", "/why",
		"/exit", "This line is past exit.",
	}, "\n"))
	var out, diagnostics bytes.Buffer
	if err := runCommand("codex", filepath.Join(dir, "thinkgear.toml"), input, &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	journal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("held prompts created decision records")
	}
	disclosure, preflight, err := readOrdinaryBlocks(journal)
	if err != nil || disclosure != 6 || preflight != 7 {
		t.Fatalf("ordinary hold counts: %d disclosure, %d preflight: %v", disclosure, preflight, err)
	}
	for message, count := range map[string]int{
		"Ordinary session. No Codex thread or turn is active.":                         1,
		"Ordinary session. Codex thread fixture-thread is idle.":                       1,
		"No routing decision yet.":                                                     3,
		"Held locally. The prompt appears to contain a credential.":                    4,
		"Held locally. The prompt names a protected path.":                             2,
		"Held locally. " + sensitiveHold:                                               1,
		"Held locally. " + privateHold:                                                 4,
		"Prompt passed local checks.":                                                  6,
		"Held locally. Codex does not support thread/read for settings readback.":      10,
		"Configured · unknown":                                                         4,
		"Observed · unknown":                                                           4,
		"Recommendation · low slot · gpt-6-luna · low effort (scope · one_known_edit)": 1,
		"Decision t3 · medium slot · gpt-6-luna · medium effort (scope · unclear)":     2,
		"Decision t5 · medium slot · gpt-6-luna · medium effort (scope · unclear)":     1,
		"Recommendation · medium slot · gpt-6-luna · medium effort (scope · unclear)":  4,
		"Decision t6 · medium slot · gpt-6-luna · medium effort (scope · unclear)":     1,
		"followup · skipped (no prior turn)":                                           4,
		"C=0.5 / 1 = 0.5 · R=0.5 / 1 = 0.5":                                            4,
	} {
		if got := strings.Count(out.String(), message); got != count {
			t.Errorf("%q occurred %d times, want %d in %q", message, got, count, &out)
		}
	}
	for _, private := range []string{"synthetic-jev-value", "synthetic-hosted-jev-value", "synthetic-openai-value", ".env.local", ".env.ignored", "Check the private fixture.", "documented flag", "Keep going.", "past exit"} {
		if strings.Contains(out.String()+diagnostics.String(), private) {
			t.Error("prompt content appeared in output or diagnostics")
		}
	}
	sent, err := os.Open(log)
	if err != nil {
		t.Fatal(err)
	}
	defer sent.Close()
	var methods []string
	decoder := json.NewDecoder(sent)
	for {
		var request struct{ Method string }
		if err := decoder.Decode(&request); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("read fixture request: %v", err)
		}
		methods = append(methods, request.Method)
	}
	if !slices.Equal(methods, []string{"initialize", "initialized", "model/list",
		"initialize", "initialized", "model/list", "thread/start", "thread/read", "thread/read", "thread/read", "thread/read", "thread/read",
		"initialize", "initialized", "model/list", "thread/start", "thread/read"}) {
		t.Fatalf("unexpected App Server requests: %v", methods)
	}
}

func TestTreeRunsOffline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PATH", dir)
	var out bytes.Buffer
	if err := runCommand("tree", "", strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"scope · always · weight 1", "followup · task.same_task && task.has_prior_turn · weight 2",
		"bootstrap · repo.is_new && scope.choice !=", "Needs scope", "Inputs prompt_summary, specification_summary",
		"Skipped rules add zero weight.",
		"one_known_edit", "C=0.1 R=0.2", "high >= 0.66", "openai/gpt-6-luna",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q from tree", line)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "thinkgear")); !os.IsNotExist(err) {
		t.Fatalf("tree initialized user config: %v", err)
	}
	path := filepath.Join(dir, "custom.toml")
	edits := strings.NewReplacer(
		"weight = 2.0", "weight = 1.5",
		"one_known_edit = [0.10, 0.20]", "one_known_edit = [0.25, 0.40, 0.0]\nquoted_fixture_edit = [0.10, 0.20, 1.0]",
		"complexity_cuts = [0.33, 0.66]", "complexity_cuts = [0.25, 0.75]",
	)
	if err := os.WriteFile(path, []byte(edits.Replace(string(defaultPolicy))), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCommand("tree", path, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"followup · task.same_task && task.has_prior_turn · weight 1.5", "C=0.25 R=0.4", "medium [0.25, 0.75) · high >= 0.75"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q from configured tree", line)
		}
	}
	if strings.Contains(out.String(), "quoted_fixture_edit") {
		t.Fatalf("disabled choice appeared in configured tree: %s", &out)
	}
}

func TestFollowupUsesPriorTask(t *testing.T) {
	policy, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	rubrics, models := policy.rubrics, policy.Models.ordinaryBindings
	repo := repoFacts{readme: true}
	for _, trial := range []struct {
		prompt   string
		slot     string
		followup string
	}{
		{"Change the documented flag from 10 to 30.", "low", "known_fix"},
		{"Investigate why the timeout is ignored.", "high", "investigation"},
	} {
		_, prior := rubrics.evaluate(trial.prompt, repo, taskState{}, models)
		decision, _ := rubrics.evaluate("Keep going.", repo, prior, models)
		if decision.slot != trial.slot || decision.rule != "followup" || decision.choice != trial.followup {
			t.Errorf("same-task continuation after %q: got %s, want %s via %s", trial.prompt, decision.String(), trial.slot, trial.followup)
		}
		decision, _ = rubrics.evaluate("Add a new flag in cli.go.", repo, prior, models)
		if decision.path[1].skipped != "no same-task cue" {
			t.Errorf("new objective after %q: %s", trial.prompt, decision.explain())
		}
	}
}

func TestCodexSessionSkipsCatalogForHeldCheckoutOrMode(t *testing.T) {
	base := t.TempDir()
	t.Setenv("PATH", filepath.Join(base, "no-executables"))
	config := filepath.Join(base, "thinkgear.toml")
	for _, trial := range []struct {
		command string
		dir     string
		reason  string
	}{
		{"codex --private", base, privateHold},
		{"codex", filepath.Join(base, "secrets", "project"), "The checkout matches a protected path."},
	} {
		t.Run(trial.command, func(t *testing.T) {
			if err := os.MkdirAll(trial.dir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(trial.dir)
			var out bytes.Buffer
			input := strings.NewReader("/why\nCheck the working tree.\n/exit\n")
			if err := runCommand(trial.command, config, input, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			if strings.Count(out.String(), "Held locally. "+trial.reason) != 2 || strings.Contains(out.String(), "passed local checks") {
				t.Fatalf("unexpected held session output: %q", &out)
			}
		})
	}
}

func TestPromptDisclosureChecksResolvedAndRepositoryPaths(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "repo")
	cwd := filepath.Join(project, "docs")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".git"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	protectedFile := filepath.Join(project, "config key.pem")
	if err := os.WriteFile(protectedFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	haveSymlink := os.Symlink(protectedFile, filepath.Join(cwd, "alias")) == nil
	internal := filepath.Join(project, "internal")
	if err := os.Mkdir(internal, 0700); err != nil {
		t.Fatal(err)
	}
	haveDirSymlink := os.Symlink(internal, filepath.Join(cwd, "linked")) == nil
	check, err := newDisclosureCheck(cwd, []string{"**/.env*", "**/*.pem", "**/secrets/**", "internal/**"})
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range []struct{ input, want string }{
		{"Read --file=../.env.local", "protected path"},
		{`Read @"../config key.pem"`, "protected path"},
		{"Read ../internal/new.txt", "protected path"},
		{"Read @missing.txt", "could not be verified"},
		{"Read config.go and update the CLI timeout.", ""},
		{"Describe how this project manages secrets.", ""},
		{"See https://example.com/usage", ""},
		{"OPENAI_API_KEY=dummy-local-value", "credential"},
		{"Authorization: Bearer synthetic", "credential"},
	} {
		if got := check.checkPrompt(trial.input); (trial.want == "" && got != "") || !strings.Contains(got, trial.want) {
			t.Errorf("checkPrompt(%q) = %q, want %q", trial.input, got, trial.want)
		}
	}
	if haveSymlink && !strings.Contains(check.checkPrompt("Read alias"), "protected path") {
		t.Error("prompt naming a symlink to a protected file was admitted")
	}
	if haveDirSymlink && !strings.Contains(check.checkPrompt("Create linked/new.txt"), "protected path") {
		t.Error("prompt naming a new file under a protected symlink was admitted")
	}
	if _, err := newDisclosureCheck(cwd, []string{"**/[bad"}); err == nil {
		t.Error("invalid protected-path glob was accepted")
	}
	protectedRepo, err := newDisclosureCheck(cwd, []string{filepath.ToSlash(project)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(protectedRepo.checkCheckout(), "protected path") {
		t.Error("a subdirectory of the protected checkout was admitted")
	}
}
