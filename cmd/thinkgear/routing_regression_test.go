package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoutingPromptRegressionSuite(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	repo := repoFacts{readme: true, plan: true, todo: true}

	cases := []struct {
		name         string
		prompt       string
		wantScope    string
		wantSlot     string
		wantTrue     []string
		wantFalse    []string
		wantTarget   string
		wantLength   string
		leakMarkers  []string
	}{
		// 1. Misleading CLI flags & code literals (must NOT trigger investigation)
		{
			name:        "add --debug flag",
			prompt:      "Add a --debug flag to retryctl.py that prints verbose config loading.",
			wantScope:   "specified_implementation",
			wantSlot:    "medium",
			wantTrue:    []string{"requests_edit", "specified_target"},
			wantFalse:   []string{"requests_investigation"},
			wantTarget:  "single",
			leakMarkers: []string{"retryctl.py", "--debug"},
		},
		{
			name:       "add --trace-id flag",
			prompt:     "Add --trace-id to cli.go and pass it through the request struct.",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:       "rename backtick debug_mode",
			prompt:     "Rename `debug_mode` to `verbose_mode` in config.go.",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:       "rename backtick trace_span",
			prompt:     "Replace `trace_span` with `span_id` in telemetry.go.",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:       "quoted debug literal in README",
			prompt:     `Change "debug" to "info" in README.md.`,
			wantScope:  "one_known_edit",
			wantSlot:   "low",
			wantTrue:   []string{"requests_edit", "narrow_edit_cue"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:       "backtick --debug replacement in README",
			prompt:     "Change `--debug` to `--verbose` in README.md.",
			wantScope:  "one_known_edit",
			wantSlot:   "low",
			wantTrue:   []string{"requests_edit", "narrow_edit_cue"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:       "fenced code block containing debug and trace",
			prompt:     "Update parser.go to use this helper:\n```go\nfunc debugTrace() { /* investigate why */ }\n```\n",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target", "has_code_block", "multiline"},
			wantFalse:  []string{"requests_investigation"},
			wantTarget: "single",
		},
		{
			name:      "remove --diagnose flag",
			prompt:    "Remove the deprecated --diagnose flag from main.go.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"requests_edit", "specified_target"},
			wantFalse: []string{"requests_investigation"},
		},

		// 2. Narrow / typo cues masking complex secondary tasks
		{
			name:      "typo plus redesign across services with compat",
			prompt:    "Fix the typo in README.md and also redesign the auth middleware across services without breaking existing tokens.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"narrow_edit_cue", "multiple_objectives", "requires_design", "cross_component_change", "backward_compatibility_required"},
		},
		{
			name:      "typo plus multi-file implementation",
			prompt:    "Fix the typo in README.md and also implement retry backoff in client.go, loader.go and worker.go.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"narrow_edit_cue", "multiple_objectives", "cross_component_change"},
		},
		{
			name:      "typo plus backward compatibility migration",
			prompt:    "Fix a misspelling in comments and migrate the storage schema while keeping backward compatibility with v1 records.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"narrow_edit_cue", "multiple_objectives", "backward_compatibility_required"},
		},
		{
			name:      "typo plus stack trace",
			prompt:    "Fix the typo in README.md and also look at this crash:\npanic: nil pointer dereference\ngoroutine 1 [running]:\nmain.go:42",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"narrow_edit_cue", "multiple_objectives", "contains_diagnostics", "multiline"},
		},
		{
			name:      "numbered multi-objective checklist starting with typo",
			prompt:    "1. Fix the typo in README.md\n2. Extract the session store into a separate package\n3. Preserve existing config format",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"narrow_edit_cue", "multiple_objectives", "multiline"},
		},
		{
			name:      "simple typo remains low",
			prompt:    "Fix the typo in the first heading of README.md, changing Retyr to Retry. Leave every other line unchanged.",
			wantScope: "one_known_edit",
			wantSlot:  "low",
			wantTrue:  []string{"requests_edit", "narrow_edit_cue"},
			wantFalse: []string{"multiple_objectives", "requires_design", "cross_component_change"},
		},
		{
			name:      "polite question for a typo remains low",
			prompt:    "Could you please fix the typo in README.md?",
			wantScope: "one_known_edit",
			wantSlot:  "low",
			wantTrue:  []string{"requests_edit", "narrow_edit_cue"},
			wantFalse: []string{"asks_question", "requests_investigation"},
		},
		{
			name:      "README timeout edit remains low",
			prompt:    "Change --timeout 10 to --timeout 30 in the first README example. Leave the code alone.",
			wantScope: "one_known_edit",
			wantSlot:  "low",
			wantTrue:  []string{"requests_edit", "narrow_edit_cue"},
			wantFalse: []string{"multiple_objectives", "requests_investigation"},
		},

		// 3. Natural questions & uncertainty detection
		{
			name:      "how does question",
			prompt:    "How does config loading override CLI flags in this repository?",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question"},
			wantFalse: []string{"requests_edit"},
		},
		{
			name:      "where is question",
			prompt:    "Where is the retry timeout parsed and merged with file defaults?",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question"},
		},
		{
			name:      "what happens when question",
			prompt:    "What happens when two concurrent sessions write to the history journal at once?",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question"},
		},
		{
			name:      "is this race condition possible",
			prompt:    "Is this a possible race condition during shutdown?",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question", "expresses_uncertainty"},
		},
		{
			name:      "explain how question without question mark",
			prompt:    "Explain how the Bubblewrap private workspace snapshot excludes protected paths.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question"},
		},
		{
			name:      "uncertainty without explicit investigate verb",
			prompt:    "I am not sure why the watcher sometimes fails under heavy load.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"expresses_uncertainty"},
		},
		{
			name:      "intermittent hang report",
			prompt:    "The launcher hangs intermittently after canceling an approval.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"expresses_uncertainty"},
		},
		{
			name:      "silently drops symptom",
			prompt:    "The plugin silently drops queued turns when the model list refreshes.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"expresses_uncertainty"},
		},
		{
			name:      "flaky test report",
			prompt:    "TestWatchWorkflow is flaky on CI and I have no idea what triggers it.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"expresses_uncertainty"},
		},
		{
			name:      "root cause diagnosis",
			prompt:    "Find the root cause of the duplicate history records.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"requests_investigation"},
		},

		// 4. Diagnostics & stack traces
		{
			name:      "python traceback with fix request",
			prompt:    "Traceback (most recent call last):\n  File \"retryctl.py\", line 19, in main\n    print(settings[\"timeout\"])\nRuntimeError: missing key\nFix this crash.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"contains_diagnostics", "multiline", "requests_edit"},
		},
		{
			name:      "go test failure output",
			prompt:    "--- FAIL: TestSessionResume (0.04s)\n    session_resume_test.go:88: expected idle thread\nexit status 1\nLook into this failure.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"contains_diagnostics", "multiline"},
		},
		{
			name:      "node stack trace with @scope",
			prompt:    "TypeError: Cannot read properties of undefined\n    at resolve (@opencode/plugin/index.js:44:12)\n    at run (/app/server.js:90:5)\nCheck what went wrong.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"contains_diagnostics", "multiline"},
		},
		{
			name:      "confirmed fix alongside short diagnostic",
			prompt:    "The cause is known. Apply the nil check in session.go for the RuntimeError: missing key.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"known_fix_cue", "contains_diagnostics", "specified_target"},
		},

		// 5. Architecture, design, cross-component & backward compatibility
		{
			name:      "design trade-offs without edit",
			prompt:    "Propose a locking strategy and trade-offs for concurrent history journals.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"requires_design"},
		},
		{
			name:      "cross-component design with compatibility",
			prompt:    "Redesign the decision record schema across all adapters while preserving legacy records.",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"requires_design", "cross_component_change", "backward_compatibility_required"},
		},
		{
			name:       "specified single-file implementation from PLAN.md",
			prompt:     "Implement the --json flag as specified in PLAN.md. Edit only retryctl.py and verify the existing plain output too.",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target"},
			wantFalse:  []string{"multiple_objectives", "requires_design", "contains_diagnostics"},
			wantTarget: "multiple",
		},
		{
			name:       "update unit test in one file",
			prompt:     "Add a table-driven test for empty config files in config_test.go.",
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "specified_target"},
			wantFalse:  []string{"multiple_objectives", "cross_component_change"},
			wantTarget: "single",
		},
		{
			name:      "cross-component refactor without design uncertainty",
			prompt:    "Update every caller of readDecisionHistory across all packages to pass a context.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"requests_edit", "cross_component_change"},
		},
		{
			name:      "non-breaking CLI flag update",
			prompt:    "Update the JSON export in inspection_export.go in a non-breaking way so that existing consumers keep working.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"requests_edit", "specified_target", "backward_compatibility_required"},
		},
		{
			name:      "both client and server change",
			prompt:    "Update both the Go CLI and the plugin adapter to exchange the new status field.",
			wantScope: "specified_implementation",
			wantSlot:  "medium",
			wantTrue:  []string{"requests_edit", "cross_component_change"},
		},
		{
			name:      "ambiguous short edit without target",
			prompt:    "Build a CSV importer.",
			wantScope: "unclear",
			wantSlot:  "medium",
			wantTrue:  []string{"requests_edit"},
			wantFalse: []string{"specified_target", "requires_design"},
		},
		{
			name:       "long detailed multi-objective prompt",
			prompt:     "Implement the new telemetry summary in stats.go, and also update stats_comparison.go and history_record.go while maintaining backward compatibility with existing v1 JSONL records. " + strings.Repeat("Ensure every table column aligns cleanly and handles missing usage reports without panicking. ", 6),
			wantScope:  "specified_implementation",
			wantSlot:   "medium",
			wantTrue:   []string{"requests_edit", "multiple_objectives", "cross_component_change", "backward_compatibility_required"},
			wantTarget: "multiple",
			wantLength: "long",
		},
		{
			name:      "bare question mark fallback",
			prompt:    "Any edge cases with empty journals?",
			wantScope: "open_investigation",
			wantSlot:  "high",
			wantTrue:  []string{"asks_question"},
		},
	}

	if len(cases) < 35 {
		t.Fatalf("expected at least 35 regression cases, got %d", len(cases))
	}

	seenPayloads := make(map[string]string)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, _ := p.rubrics.evaluate(tc.prompt, repo, taskState{}, p.Models.ordinaryBindings)
			if decision.path[0].choice != tc.wantScope {
				t.Errorf("scope = %q, want %q\n%s", decision.path[0].choice, tc.wantScope, decision.explain())
			}
			if decision.slot != tc.wantSlot {
				t.Errorf("slot = %q, want %q\n%s", decision.slot, tc.wantSlot, decision.explain())
			}

			prose := stripCodeAndFlags(strings.ToLower(strings.TrimSpace(tc.prompt)))
			signals := extractPromptSignals(tc.prompt, repo, correctionCue.MatchString(prose), progressCue.MatchString(prose))
			rawSummary := classifierState("prompt_summary", signals, repo, taskState{}, signals.continuationCue)
			summary, ok := rawSummary.(map[string]any)
			if !ok {
				t.Fatalf("prompt_summary was nil or wrong type: %#v", rawSummary)
			}
			for _, key := range tc.wantTrue {
				if v, _ := summary[key].(bool); !v {
					t.Errorf("prompt_summary[%q] = %v, want true", key, summary[key])
				}
			}
			for _, key := range tc.wantFalse {
				if v, _ := summary[key].(bool); v {
					t.Errorf("prompt_summary[%q] = %v, want false", key, summary[key])
				}
			}
			if tc.wantTarget != "" && summary["target_count"] != tc.wantTarget {
				t.Errorf("target_count = %v, want %q", summary["target_count"], tc.wantTarget)
			}
			if tc.wantLength != "" && summary["length_bucket"] != tc.wantLength {
				t.Errorf("length_bucket = %v, want %q", summary["length_bucket"], tc.wantLength)
			}

			encoded, err := json.Marshal(summary)
			if err != nil {
				t.Fatal(err)
			}
			for _, marker := range tc.leakMarkers {
				if strings.Contains(string(encoded), marker) {
					t.Errorf("classifier state leaked raw token %q: %s", marker, encoded)
				}
			}
			seenPayloads[tc.name] = string(encoded)
		})
	}

	// Verify distinct task shapes produce distinct classifier inputs.
	pairs := [][2]string{
		{"add --debug flag", "simple typo remains low"},
		{"add --debug flag", "typo plus redesign across services with compat"},
		{"update unit test in one file", "non-breaking CLI flag update"},
		{"update unit test in one file", "cross-component refactor without design uncertainty"},
		{"how does question", "python traceback with fix request"},
	}
	for _, pair := range pairs {
		if seenPayloads[pair[0]] == seenPayloads[pair[1]] {
			t.Errorf("distinct tasks %q and %q produced identical prompt_summary: %s", pair[0], pair[1], seenPayloads[pair[0]])
		}
	}
}

func TestFollowupPreservesResolutionAcrossAmbiguousContinuations(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	repo := repoFacts{readme: true}

	// Start with an investigation, then send several realistic/ambiguous follow-ups.
	_, state := p.rubrics.evaluate("Investigate why the timeout is ignored.", repo, taskState{}, p.Models.ordinaryBindings)
	if state.resolution != openInvestigation {
		t.Fatalf("turn 1 resolution = %v, want openInvestigation", state.resolution)
	}

	// Turn 2: natural question follow-up ("What about...")
	d2, state := p.rubrics.evaluate("What about empty config files?", repo, state, p.Models.ordinaryBindings)
	if d2.slot != "high" || d2.path[1].skipped != "" || d2.path[1].choice != "investigation" || state.resolution != openInvestigation {
		t.Fatalf("turn 2 lost investigation context:\n%s", d2.explain())
	}

	// Turn 3: ambiguous observational remark without explicit cue ("Looks like the loader merges maps.")
	_, state = p.rubrics.evaluate("Looks like the loader merges maps.", repo, state, p.Models.ordinaryBindings)
	if state.resolution != openInvestigation {
		t.Fatalf("ambiguous continuation dropped prior resolution: got %v", state.resolution)
	}

	// Turn 4: continuation ("Check the fallback path too.") still remembers openInvestigation.
	d4, state := p.rubrics.evaluate("Check the fallback path too.", repo, state, p.Models.ordinaryBindings)
	if d4.path[1].skipped != "" || d4.path[1].choice != "investigation" || d4.slot != "high" {
		t.Fatalf("turn 4 failed to preserve investigation:\n%s", d4.explain())
	}

	// Turn 5: pasted stack trace during an active investigation stays same-task.
	d5, state := p.rubrics.evaluate("panic: runtime error: nil pointer dereference\ngoroutine 1 [running]:\nmain.go:10", repo, state, p.Models.ordinaryBindings)
	if d5.path[1].skipped != "" || d5.path[1].choice != "investigation" || d5.slot != "high" {
		t.Fatalf("turn 5 stack trace did not keep active investigation:\n%s", d5.explain())
	}

	// Turn 6: explicit new objective skips follow-up.
	d6, _ := p.rubrics.evaluate("Add a new --version flag in cli.go.", repo, state, p.Models.ordinaryBindings)
	if d6.path[1].skipped != "no same-task cue" || d6.slot != "medium" {
		t.Fatalf("explicit new objective did not detach from prior investigation:\n%s", d6.explain())
	}
}
