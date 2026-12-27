package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatsReadsOrdinaryCheckoutHistory(t *testing.T) {
	temp := t.TempDir()
	repo := filepath.Join(temp, "repo")
	child := filepath.Join(repo, "nested")
	other := filepath.Join(temp, "other")
	for _, path := range []string{filepath.Join(repo, ".git"), child, filepath.Join(other, ".git")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	t.Setenv("XDG_STATE_HOME", filepath.Join(temp, "state"))
	t.Setenv("PATH", temp)
	// A policy lookup would fail. Stats uses only the existing journal.
	if err := os.WriteFile(filepath.Join(temp, "not-a-directory"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(temp, "not-a-directory"))
	journal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	records := []decisionRecord{
		{Source: "automatic", Dispatch: "finished", TurnStatus: "failed", Elapsed: 2 * time.Second, Usage: &turnUsage{Input: 90, Cached: 35, Output: 10}},
		{Source: "automatic", Dispatch: "finished", TurnStatus: "completed", Elapsed: time.Second, Usage: &turnUsage{Input: 43, Output: 7},
			Task: &taskAdjustment{Correction: true, Pressure: taskPressure{Corrections: 8}}},
		{Source: "automatic", Dispatch: "finished", TurnStatus: "completed", Elapsed: 3 * time.Second, Usage: &turnUsage{Input: 200, Output: 50},
			Task: &taskAdjustment{Pressure: taskPressure{Corrections: 8}}},
		{Source: "pin", Dispatch: "finished", Elapsed: time.Second, Outcome: outcomeAccepted, Usage: &turnUsage{}},
		{Source: "pin", Dispatch: "turn_outcome_unknown", Elapsed: 4 * time.Second},
		{Source: "topic", Dispatch: "finished", Elapsed: time.Second, Usage: &turnUsage{Input: 60, Output: 40}},
		{Source: "DO_NOT_PRINT_SOURCE", Dispatch: "delivery_unknown", Elapsed: time.Second},
		{Source: "automatic", Dispatch: shadowDispatch, Elapsed: time.Hour},
		{Source: "automatic", Dispatch: openCodeShadowDispatch, Elapsed: time.Hour},
		{Source: "automatic", Dispatch: "finished", Slot: "private", Elapsed: time.Hour},
	}
	session := rand.Text()
	for i := range records {
		record := &records[i]
		record.Version, record.Session, record.Number = decisionRecordVersion, session, i+1
		if err := saveDecisionHistory(journal, *record, 20); errors.Is(err, errHistoryPlatform) {
			t.Skip(err)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	for _, record := range records[:2] {
		if err := tagDecisionHistory(journal, record.id(), outcomeAccepted); err != nil {
			t.Fatal(err)
		}
	}
	if err := tagDecisionHistory(journal, records[1].id(), outcomeStuck); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(child)
	var out, diagnostics bytes.Buffer
	if code := run([]string{"stats"}, &out, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("stats failed (%d): %s", code, &diagnostics)
	}
	rows := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"automatic accepted 1 0 2.000 100 1/1",
		"automatic stuck 1 1 1.000 50 1/1",
		"automatic unknown 1 0 3.000 250 1/1",
		"pin accepted 1 0 1.000 0 1/1",
		"pin unknown 1 0 4.000 unknown 0/1",
		"unknown unknown 1 0 1.000 unknown 0/1",
		"automatic 1 6.000 400.0",
		"pin 1 5.000 unknown",
		"topic 0 unknown unknown",
	} {
		if !strings.Contains(rows, want) {
			t.Errorf("missing row %q in:\n%s", want, &out)
		}
	}
	if strings.Contains(rows, "DO_NOT_PRINT_SOURCE") {
		t.Fatal("stats echoed an unrecognized source")
	}
	after, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("stats changed the journal: %v", err)
	}

	t.Chdir(other)
	out.Reset()
	if code := run([]string{"stats"}, &out, &diagnostics); code != 0 ||
		out.String() != "No saved ordinary turns for this checkout.\n" {
		t.Fatalf("unexpected stats from another checkout (%d): %s %s", code, &out, &diagnostics)
	}
	if err := os.WriteFile(journal, []byte(`{"version":99,"prompt":"DO_NOT_PRINT_PROMPT"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	out.Reset()
	if code := run([]string{"stats"}, &out, &diagnostics); code != 1 || out.Len() != 0 ||
		!strings.Contains(diagnostics.String(), errHistoryFormat.Error()) || strings.Contains(diagnostics.String(), "DO_NOT_PRINT_PROMPT") {
		t.Fatalf("unsupported history result (%d): %s %s", code, &out, &diagnostics)
	}
}

func TestStatsComparesMeasuredBaselines(t *testing.T) {
	temp := t.TempDir()
	repo := filepath.Join(temp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_STATE_HOME", filepath.Join(temp, "state"))
	t.Setenv("PATH", temp)
	journal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	percent := 43
	local, routed, fallbackSession, low, mediumAuto, mediumFixed, high, mixed := rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text()
	measure := func(provider string) *turnEvaluation {
		return &turnEvaluation{DecisionProvider: provider, DecisionTime: 50 * time.Millisecond, Activity: &turnActivity{}}
	}
	m1 := decisionSettings{Provider: "DO_NOT_PRINT_PROVIDER", Model: "DO_NOT_PRINT_MODEL", Effort: "medium"}
	m2 := decisionSettings{Provider: m1.Provider, Model: "other", Effort: "high"}
	usage := &turnUsage{Input: 200, Cached: 80, Output: 20}
	records := []decisionRecord{
		{Session: local, Number: 1, Source: "automatic", Slot: "low", Outcome: outcomeCorrected, Requested: m1, Usage: usage,
			Evaluation: &turnEvaluation{DecisionProvider: "local", DecisionTime: 30 * time.Millisecond, Activity: &turnActivity{Retries: 2, Tools: 3}}},
		{Session: low, Number: 1, Source: "pin", Slot: "low", Outcome: outcomeAccepted, Usage: usage, Evaluation: measure("local")},
		{Session: local, Number: 2, Source: "automatic", Slot: "high", Outcome: outcomeAccepted, Requested: m2, Usage: &turnUsage{},
			Evaluation: &turnEvaluation{DecisionProvider: "local", DecisionTime: 70 * time.Millisecond, Activity: &turnActivity{Tools: 2}},
			Task:       &taskAdjustment{Correction: true}},
		{Session: local, Number: 4, Source: "automatic", Slot: "low", Requested: m1, Dispatch: "delivery_unknown", Evaluation: measure("local")},
		{Session: mediumAuto, Number: 1, Source: "pin", Slot: "medium", Outcome: outcomeAbandoned, Requested: m1, Evaluation: measure("local")},
		{Session: mediumFixed, Number: 1, Source: "pin", Slot: "medium", EffortPinned: true, Outcome: outcomeAccepted, Requested: m1, Usage: usage, Evaluation: measure("local")},
		{Session: mediumFixed, Number: 2, Source: "pin", Slot: "medium", EffortPinned: true, Outcome: outcomeAccepted, Requested: m1, Usage: usage, Evaluation: measure("local")},
		{Session: high, Number: 1, Source: "pin", Slot: "high", Outcome: outcomeAccepted, Usage: usage}, // Legacy pin (auto effort).
		{Session: mixed, Number: 1, Source: "pin", Slot: "low", Outcome: outcomeAccepted, Usage: usage, Evaluation: measure("local")},
		{Session: mixed, Number: 2, Source: "topic", Slot: "sensitive", Outcome: outcomeAccepted, Usage: usage, Evaluation: measure("jev")},
		{Session: routed, Number: 1, Source: "automatic", Slot: "medium", Outcome: outcomeAccepted, JevCalls: 2, OpenAICalls: 1, Usage: usage,
			Steps: []decisionStep{{ID: "scope", Choice: "specified_implementation", Evaluator: "jev"}},
			Evaluation: &turnEvaluation{DecisionProvider: "jev", DecisionTime: 50 * time.Millisecond, Activity: &turnActivity{},
				Quota: quotaReading{Primary: &quotaWindow{UsedPercent: &percent, Minutes: 300}}}},
		{Session: fallbackSession, Number: 1, Source: "automatic", Slot: "low", Outcome: outcomeAccepted, JevCalls: 1, Usage: usage,
			Steps:      []decisionStep{{ID: "scope", Choice: "one_known_edit", Evaluator: "local", Fallback: "Jev deadline exceeded"}},
			Evaluation: &turnEvaluation{DecisionProvider: "jev", DecisionTime: 1000 * time.Millisecond, Activity: &turnActivity{}}},
		{Session: routed, Number: 2, Source: "automatic", Slot: "sensitive", Dispatch: shadowDispatch, Evaluation: measure("jev")},
		{Session: local, Number: 5, Source: "automatic", Slot: "private", Evaluation: measure("local")},
	}
	for _, record := range records {
		record.Version, record.Elapsed = decisionRecordVersion, 2*time.Second
		if record.Dispatch == "" {
			record.Dispatch = "finished"
		}
		if err := saveDecisionHistory(journal, record, 20); errors.Is(err, errHistoryPlatform) {
			t.Skip(err)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	for _, reason := range []ordinaryBlock{blockPreflight, blockDisclosure, blockDisclosure} {
		if err := saveOrdinaryBlock(journal, reason, 2); err != nil {
			t.Fatal(err)
		}
	}
	var out, diagnostics bytes.Buffer
	if code := run([]string{"stats"}, &out, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("stats failed (%d): %s", code, &diagnostics)
	}
	rows := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"Automatic (external) 1 1 0 0 0 0 2.000 220.0",
		"Automatic (local fallback) 1 1 0 0 0 0 2.000 220.0",
		"Automatic (local) 3 1 1 0 0 1 6.000 unknown",
		"Always-low (auto effort) 1 1 0 0 0 0 2.000 220.0",
		"Always-medium (auto effort) 1 0 0 0 1 0 unknown unknown",
		"Always-medium (fixed effort) 2 2 0 0 0 0 2.000 220.0",
		"Always-high (auto effort) 1 1 0 0 0 0 2.000 220.0",
		"Fourth slot 1 1 0 0 0 0 2.000 220.0",
		"Manual overrides 1 1 0 0 0 0 2.000 220.0",
		"Automatic (external) 50.0 (1/1) unknown 1/1 80 3 0/1 (0.0%) 0 0 1/1 0 (0.000)",
		"Automatic (local fallback) 1000.0 (1/1) unknown 1/1 80 1 1/1 (100.0%) 0 0 1/1 0 (0.000)",
		"Automatic (local) 50.0 (3/3) 1/1 1/2 80 0 none 2 5 2/3 2 (4.000)",
		"Always-medium (fixed effort) 50.0 (2/2) 0/1 2/2 160 0 none 0 0 2/2 0 (0.000)",
		"Automatic (external) 43% / 300 min unknown",
		"Retained blocked ordinary requests · 2 (disclosure 2, preflight 0)",
	} {
		if !strings.Contains(rows, want) {
			t.Errorf("missing row %q in:\n%s", want, &out)
		}
	}
	if strings.Contains(rows, "DO_NOT_PRINT") {
		t.Fatal("stats echoed a saved model or provider identifier")
	}
	if err := clearDecisionHistory(&out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := printDecisionStats(&out); err != nil || out.String() != "No saved ordinary turns for this checkout.\n" {
		t.Fatalf("stats after clearing the journal: %s (%v)", &out, err)
	}
}

func TestFullyPinnedSessionSkipsExternalClassifier(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	t.Setenv(jevCredential, "synthetic-jev-key")
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cli.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	state := filepath.Join(root, "state")
	t.Setenv("XDG_STATE_HOME", state)

	policyPath := filepath.Join(root, "thinkgear.toml")
	config := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "jev"`, 1) +
		"\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n"
	if err := os.WriteFile(policyPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	disclosure, err := newDisclosureCheck(repo, p.Sharing.ProtectedPaths)
	if err != nil {
		t.Fatal(err)
	}

	calls := 0
	client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return jevFixtureResponse(`{"answers":{"scope":` + jevScopeAnswer + `}}`), nil
	})}

	runTurn := func(pinCmd string) {
		t.Helper()
		replies := fixtureThread(1, "gpt-6.2-sol", "medium", "idle") +
			"{\"id\":2,\"result\":{\"turn\":{\"id\":\"00000000-0000-4000-8000-000000000001\",\"status\":\"inProgress\"}}}\n" +
			`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"00000000-0000-4000-8000-000000000001","status":"completed"}}}` + "\n"
		var sent, out bytes.Buffer
		server := newAppServer(strings.NewReader(replies), &sent)
		defer func() {
			if server.stopReading != nil {
				close(server.stopReading)
			}
		}()
		s := promptSession{
			disclosure: disclosure, policyPath: policyPath, currentPolicy: p,
			bindings: p.Models.ordinaryBindings, cwd: repo,
			singleRequest: true, server: server, recordHistory: true, classifierClient: client,
			setupOrdinary: func(policy) error { return nil },
		}
		for _, binding := range s.bindings.inOrder() {
			s.catalog = append(s.catalog, testCatalogModel(binding.ID, binding.DefaultReasoning, binding.ReasoningLevels...))
		}
		input := pinCmd + "\nFix a typo in cli.go.\n/ok\n/exit\n"
		if err := s.run(bufio.NewScanner(strings.NewReader(input)), &out); err != nil {
			t.Fatal(err)
		}
		if pinCmd == "/model medium medium" && strings.Contains(out.String(), "Jev disclosure preview") {
			t.Fatalf("fully pinned turn leaked a Jev disclosure preview:\n%s", &out)
		}
	}

	// 1. Fully pinned (/model medium medium) must make ZERO external classifier calls.
	runTurn("/model medium medium")
	if calls != 0 {
		t.Fatalf("fully pinned session made %d external classifier calls, want 0", calls)
	}

	// 2. Slot-only pin (/model medium) still scores reasoning effort automatically.
	runTurn("/model medium")
	if calls != 1 {
		t.Fatalf("slot-only pinned session made %d external classifier calls, want 1", calls)
	}

	var statsOut, diagnostics bytes.Buffer
	if code := run([]string{"stats"}, &statsOut, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("stats failed (%d): %s", code, &diagnostics)
	}
	rows := strings.Join(strings.Fields(statsOut.String()), " ")
	for _, want := range []string{
		"Always-medium (fixed effort) 1 1 0 0 0 0",
		"Always-medium (auto effort) 1 1 0 0 0 0",
	} {
		if !strings.Contains(rows, want) {
			t.Errorf("missing row %q in:\n%s", want, &statsOut)
		}
	}
}
