package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayUsesSavedJudgmentOffline(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("THINKGEAR_OPENAI_API_KEY", "synthetic-test-key")
	marker := filepath.Join(dir, "host-started")
	for _, host := range []string{"codex", "opencode"} {
		if err := os.WriteFile(filepath.Join(dir, host), []byte("#!/bin/sh\ntouch \"$THINKGEAR_TEST_HOST_MARKER\"\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("THINKGEAR_TEST_HOST_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	client := classifierHTTPClient
	t.Cleanup(func() { classifierHTTPClient = client })
	classifierHTTPClient = &http.Client{Transport: jevTransportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("replay attempted a classifier request")
		return nil, errors.New("classifier tripwire")
	})}

	base := []byte(strings.NewReplacer(
		`decision_provider = "local"`, `decision_provider = "openai"`,
		"[escalation]", "[sharing.openai]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\", \"specification_summary\"]\n\n[escalation]",
	).Replace(string(defaultPolicy)))
	p, err := decodePolicy(base)
	if err != nil {
		t.Fatal(err)
	}
	record := replayInvestigationRecord(t, p)
	journal, err := currentDecisionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if err := saveDecisionHistory(journal, record, 100); errors.Is(err, errHistoryPlatform) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}

	tuned := bytes.Replace(base, []byte("weight = 2.0"), []byte("weight = 1.0"), 1)
	config := filepath.Join(dir, "candidate.toml")
	if err := os.WriteFile(config, tuned, 0600); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	runCLI := func(args ...string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		if code := run(append([]string{"--config", config}, args...), &out, &diagnostics); code != 0 {
			t.Fatalf("exit %d: %s", code, &diagnostics)
		}
		return out.String()
	}
	before := read(journal)
	original := runCLI("explain", "--last")
	for _, args := range [][]string{{"replay", "--last"}, {"replay", record.id()}, {"replay"}} {
		result := runCLI(args...)
		for _, want := range []string{record.id(),
			"Original · C=0.7 R=0.7 · ordinary high · high slot · gpt-6.2-astra · high effort",
			"Replayed · C=0.575 R=0.6 · ordinary medium · medium slot · gpt-6.2-sol · medium effort",
			"First change · followup · weight 2 → 1",
		} {
			if !strings.Contains(result, want) {
				t.Fatalf("missing %q in %s", want, result)
			}
		}
	}
	if got := runCLI("explain", "--last"); got != original || !strings.Contains(got, "Original rule weights · scope 1 · followup 2") {
		t.Fatalf("original explanation changed: %s", got)
	}
	if !bytes.Equal(before, read(journal)) || !bytes.Equal(tuned, read(config)) {
		t.Fatal("replay wrote to history or the candidate policy")
	}

	// A second changed policy activates a branch skipped in the saved turn.
	bootstrap := bytes.Replace(tuned, []byte(bootstrapCondition), []byte("true"), 1)
	if err := os.WriteFile(config, bootstrap, 0600); err != nil {
		t.Fatal(err)
	}
	if got := runCLI("replay", "t1"); !strings.Contains(got, "Unevaluable · bootstrap · no saved judgment for the active branch") ||
		strings.Contains(got, "Replayed · C=") {
		t.Fatalf("replayed with missing judgment: %s", got)
	}

	// No persisted setup is needed when using embedded defaults.
	var out, diagnostics bytes.Buffer
	if code := run([]string{"replay", "--last"}, &out, &diagnostics); code != 0 {
		t.Fatalf("embedded policy: %s", &diagnostics)
	}
	for _, path := range []string{marker, filepath.Join(dir, "config")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected host start or configuration write: %v", err)
		}
	}
}

func replayInvestigationRecord(t *testing.T, p policy) decisionRecord {
	t.Helper()
	d, _ := p.rubrics.evaluate("Why does that flag still fail?", repoFacts{}, taskState{hasPriorTurn: true}, p.Models.ordinaryBindings)
	scope := &d.path[0]
	confidence := 0.95
	scope.judgment = &choiceJudgment{choice: "one_known_edit", confidence: &confidence, probabilities: map[string]float64{
		"one_known_edit": 0.75, "specified_implementation": 0.25, "open_investigation": 0, "unclear": 0,
	}}
	scope.choice = scope.judgment.choice
	scope.scores = [2]float64{}
	scope.applyVectors(p.rubrics.rules[0], false)
	d.id, d.recordedDispatch, d.classifierProvider, d.classifierCalls = 1, "finished", "openai", 1
	d.weight, d.scores, d.totals = 0, [2]float64{}, [2]float64{}
	d.selectModel(p.Models.ordinaryBindings, p.rubrics.defaultSlot)
	return makeDecisionRecord(p, d, rand.Text(), "", nil, 0)
}

func TestReplayPolicyEvidence(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	record := replayInvestigationRecord(t, p)
	t.Run("changed vectors and cuts", func(t *testing.T) {
		candidate, err := decodePolicy([]byte(strings.NewReplacer(
			"specified_implementation = [0.50, 0.60]", "specified_implementation = [0.70, 0.80]",
			"complexity_cuts = [0.33, 0.66]", "complexity_cuts = [0.33, 0.80]",
		).Replace(string(defaultPolicy))))
		if err != nil {
			t.Fatal(err)
		}
		d, first, gaps := replayDecision(candidate, record, false)
		if len(gaps) > 0 || first != "scope · choice vectors" || d.slot != "medium" || d.effort != "high" ||
			math.Abs(d.path[0].scores[0]-0.25) > 1e-14 || math.Abs(d.path[0].scores[1]-0.35) > 1e-14 {
			t.Fatalf("revised vectors: %s, %q, %v", d.explain(), first, gaps)
		}
	})
	t.Run("changed guard needs a missing fact", func(t *testing.T) {
		saved := record
		saved.Steps = append([]decisionStep(nil), record.Steps...)
		saved.Steps[len(saved.Steps)-1].Skipped = "condition input unavailable"
		candidate, err := decodePolicy(bytes.Replace(defaultPolicy, []byte(followupCondition), []byte("repo.is_new"), 1))
		if err != nil {
			t.Fatal(err)
		}
		_, _, gaps := replayDecision(candidate, saved, false)
		if len(gaps) != 1 || gaps[0] != "followup · condition needs facts absent from history" {
			t.Fatalf("missing condition evidence: %v", gaps)
		}
	})
	t.Run("cache threshold with saved reading", func(t *testing.T) {
		candidate, err := decodePolicy(bytes.Replace(defaultPolicy, []byte("weight = 2.0"), []byte("weight = 1.0"), 1))
		if err != nil {
			t.Fatal(err)
		}
		saved := replayInvestigationRecord(t, candidate)
		saved.Slot = "high"
		saved.Requested.Model = p.Models.High.ID
		saved.Cache = &cacheAdjustment{PreviousSlot: "high", Reading: &cacheReading{Source: cacheSource, Tokens: 20000}}
		// The same reading first retains High and then fails the revised threshold.
		d, _, gaps := replayDecision(candidate, saved, false)
		if d.slot != "high" || d.ordinarySlot != "medium" || len(gaps) > 0 {
			t.Fatalf("original retained slot: %s, %v", d.explain(), gaps)
		}
		candidate.Switching.MinimumCachedTokens = 24000
		d, first, gaps := replayDecision(candidate, saved, false)
		if d.slot != "medium" || first != "cache_retention · selected slot" || len(gaps) > 0 {
			t.Fatalf("revised cache threshold: %s, %q, %v", d.explain(), first, gaps)
		}
		saved.Cache.Reading = nil
		saved.Cache.Reason = "outside the downgrade margin"
		d, _, gaps = replayDecision(candidate, saved, false)
		if d.ordinarySlot != "medium" || len(gaps) != 1 || !strings.HasPrefix(gaps[0], "cache_retention · ") {
			t.Fatalf("missing cache reading: %s, %v", d.explain(), gaps)
		}
	})
	t.Run("explicit pin", func(t *testing.T) {
		candidate, err := decodePolicy(bytes.Replace(defaultPolicy, []byte("weight = 2.0"), []byte("weight = 1.0"), 1))
		if err != nil {
			t.Fatal(err)
		}
		saved := record
		saved.Source, saved.EffortPinned = "pin", true
		d, _, gaps := replayDecision(candidate, saved, false)
		if len(gaps) > 0 || d.ordinarySlot != "medium" || d.slot != "high" || d.effort != "high" {
			t.Fatalf("replayed pin: %s, %v", d.explain(), gaps)
		}
	})
	t.Run("recorded topic choice", func(t *testing.T) {
		data := strings.NewReplacer(
			`metrics = ["complexity", "reasoning"]`, "metrics = [\"complexity\", \"reasoning\", \"sensitive\"]\nsensitive_phrases = [\"fixture identifier\"]",
			`unclear = [0.50, 0.50]`, "unclear = [0.50, 0.50]\nquoted_fixture_edit = [0.10, 0.20, 0.80]",
		).Replace(string(defaultPolicy))
		data = strings.Replace(data, "[[rules]]", "[models.sensitive]\nprovider = \"ZAI\"\nid = \"glm-5.4\"\nreasoning_levels = [\"low\", \"high\", \"max\"]\n\n[[rules]]", 1)
		withTopic, err := decodePolicy([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		d, _ := withTopic.rubrics.evaluate("Fix a typo in the fixture identifier.", repoFacts{}, taskState{}, withTopic.Models.ordinaryBindings)
		d.bind("sensitive", withTopic.Models.Sensitive, "")
		d.selectionSource = "topic"
		saved := makeDecisionRecord(withTopic, d, "", "", nil, 0)
		revised, _, gaps := replayDecision(withTopic, saved, false)
		if len(gaps) > 0 || revised.slot != "sensitive" || revised.model != "glm-5.4" || revised.effort != "low" {
			t.Fatalf("replayed topic selection: %s, %v", revised.explain(), gaps)
		}
		threshold := *withTopic.rubrics.topic
		threshold.threshold = 0.90
		withTopic.rubrics.topic = &threshold
		revised, first, gaps := replayDecision(withTopic, saved, false)
		if len(gaps) > 0 || revised.slot != "low" || first != "selection · topic preference" {
			t.Fatalf("revised topic threshold: %s, %q, %v", revised.explain(), first, gaps)
		}
	})
}
