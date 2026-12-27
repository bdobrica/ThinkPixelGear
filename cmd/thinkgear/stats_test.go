package main

import (
	"bytes"
	"crypto/rand"
	"errors"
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
