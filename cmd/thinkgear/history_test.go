package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionHistoryRetentionAndCheckoutScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	repo := filepath.Join(dir, "repo")
	child := filepath.Join(repo, "nested")
	other := filepath.Join(dir, "other")
	for _, path := range []string{filepath.Join(repo, ".git"), child, filepath.Join(other, ".git")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(repo)
	journal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	p, err := decodePolicy(bytes.Replace(defaultPolicy, []byte("history_turns = 100\n"), nil, 1))
	if err != nil || p.Inspection.HistoryTurns != 100 {
		t.Fatalf("omitted history limit: got %d, %v", p.Inspection.HistoryTurns, err)
	}
	record := func(session string, number int) decisionRecord {
		d, _ := p.rubrics.evaluate("Fix a typo in README.md.", repoFacts{}, taskState{}, p.Models.ordinaryBindings)
		d.id = number
		return makeDecisionRecord(p, d, session, "", nil, 0)
	}
	first, second := rand.Text(), rand.Text()
	evicted := record(first, 1)
	if err := saveDecisionHistory(journal, evicted, 2); errors.Is(err, errHistoryPlatform) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	for _, saved := range []decisionRecord{record(first, 2), record(second, 2)} {
		if err := saveDecisionHistory(journal, saved, 2); err != nil {
			t.Fatal(err)
		}
	}
	for name, mode := range map[string]os.FileMode{journal: 0600, filepath.Dir(journal): 0700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("expected owner-only mode %o for %s: %v, %v", mode, name, info, err)
		}
	}
	if _, err := readDecisionRecord(journal, evicted.id()); err == nil {
		t.Fatal("oldest record survived retention")
	}
	if _, err := readDecisionRecord(journal, "t2"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("short ID across sessions should be ambiguous: %v", err)
	}
	t.Chdir(child)
	var out, diagnostics bytes.Buffer
	if code := run([]string{"explain", "--last"}, &out, &diagnostics); code != 0 ||
		!strings.Contains(out.String(), record(second, 2).id()) {
		t.Fatalf("nested checkout history: %d %s %s", code, &out, &diagnostics)
	}
	t.Chdir(other)
	otherJournal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readDecisionRecord(otherJournal, "--last"); err == nil {
		t.Fatal("separate checkout read the first checkout's history")
	}
	if err := saveDecisionHistory(otherJournal, record(second, 1), 2); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	config := filepath.Join(dir, "disabled.toml")
	if err := os.WriteFile(config, bytes.Replace(defaultPolicy, []byte("history_turns = 100"), []byte("history_turns = 0"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"--config", config, "history", "clear"}, &out, &diagnostics); code != 0 {
		t.Fatalf("clear failed: %d %s", code, &diagnostics)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("clear left the checkout journal behind")
	}
	if _, err := readDecisionRecord(otherJournal, "--last"); err != nil {
		t.Fatalf("clear affected a separate checkout: %v", err)
	}
}

func TestDecisionHistoryRejectsCheckoutStorage(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	t.Setenv("XDG_STATE_HOME", filepath.Join(repo, "state"))
	if _, err := currentDecisionHistory(); err == nil {
		t.Fatal("history path was allowed inside the checkout")
	}
	link := filepath.Join(dir, "state")
	if err := os.Symlink(filepath.Join(repo, "state"), link); err != nil {
		t.Skip(err)
	}
	t.Setenv("XDG_STATE_HOME", link)
	if _, err := currentDecisionHistory(); err == nil {
		t.Fatal("history path resolved inside the checkout")
	}
}
