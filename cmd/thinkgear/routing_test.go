package main

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestConfiguredRoutingWorkedExample(t *testing.T) {
	defaults, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	// Feed the worked example's mixed scope result into the ordinary scorer
	// through a named choice, using the two anchors from the bundled policy.
	choices := defaults.rubrics.rules[0].choices
	edit, implementation := choices["one_known_edit"], choices["specified_implementation"]
	mix := [2]float64{0.75*edit[0] + 0.25*implementation[0], 0.75*edit[1] + 0.25*implementation[1]}
	example := bytes.Replace(defaultPolicy, []byte("unclear = [0.50, 0.50]"), fmt.Appendf(nil, "unclear = [%.2f, %.2f]", mix[0], mix[1]), 1)
	tuned := bytes.Replace(example, []byte("weight = 2.0"), []byte("weight = 1.0"), 1)
	for _, trial := range []struct {
		name        string
		policy      []byte
		prior       taskResolution
		scores      [2]float64
		weight      float64
		model       string
		effort      string
		explanation string
	}{
		{"investigation", example, openInvestigation, [2]float64{0.70, 0.70}, 3, "gpt-6.2-astra", "high", "C=2.1 / 3 = 0.7 · R=2.1 / 3 = 0.7"},
		{"known fix", example, knownFix, [2]float64{0.4 / 3, 0.7 / 3}, 3, "gpt-6-luna", "low", "followup · known_fix · weight 2"},
		{"tuned weight", tuned, openInvestigation, [2]float64{0.575, 0.60}, 2, "gpt-6.2-sol", "medium", "C=1.15 / 2 = 0.575 · R=1.2 / 2 = 0.6"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			p, err := decodePolicy(trial.policy)
			if err != nil {
				t.Fatal(err)
			}
			decision, _ := p.rubrics.evaluate("Keep going.", repoFacts{}, taskState{hasPriorTurn: true, resolution: trial.prior}, p.Models.ordinaryBindings)
			for i, score := range decision.scores {
				if math.Abs(score-trial.scores[i]) > 1e-14 {
					t.Errorf("scores = %v, want %v", decision.scores, trial.scores)
				}
			}
			if decision.weight != trial.weight || decision.model != trial.model || decision.effort != trial.effort ||
				!strings.Contains(decision.explain(), trial.explanation) {
				t.Fatalf("unexpected route: %s", decision.explain())
			}
		})
	}
}

func TestConfiguredRoutingCutPoints(t *testing.T) {
	for _, trial := range []struct {
		name                  string
		complexity, reasoning float64
		slot, effort          string
	}{
		{"below medium", math.Nextafter(0.33, 0), math.Nextafter(1.0/3, 0), "low", "low"},
		{"exact medium", 0.33, 1.0 / 3, "medium", "medium"},
		{"below high", math.Nextafter(0.66, 0), math.Nextafter(2.0/3, 0), "medium", "medium"},
		{"exact high", 0.66, 2.0 / 3, "high", "high"},
		{"maximum score", 1, 1, "high", "high"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			// Give scope and follow-up the same scores with different
			// fractional weights. A skipped follow-up leaves scope alone.
			vector := fmt.Appendf(nil, "unclear = [%g, %g]", trial.complexity, trial.reasoning)
			data := bytes.ReplaceAll(defaultPolicy, []byte("unclear = [0.50, 0.50]"), vector)
			data = bytes.Replace(data, []byte("weight = 1.0"), []byte("weight = 1.75"), 1)
			p, err := decodePolicy(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, prior := range []taskState{{}, {hasPriorTurn: true}} {
				decision, _ := p.rubrics.evaluate("Keep going.", repoFacts{}, prior, p.Models.ordinaryBindings)
				weight := 1.75
				if prior.hasPriorTurn {
					weight += 2
				}
				if decision.slot != trial.slot || decision.effort != trial.effort || decision.weight != weight {
					t.Errorf("prior turn %t: got %s, want %s/%s and total weight %g", prior.hasPriorTurn, decision.explain(), trial.slot, trial.effort, weight)
				}
			}
		})
	}
}

func TestRuleGraphEvaluatesSharedDependenciesInOrder(t *testing.T) {
	// List the consumer first and require both direct and transitive access
	// to scope. A zero score still supplies a choice and contributes weight.
	base := string(defaultPolicy)
	start := strings.Index(base, "[[rules]]")
	bootstrap := strings.LastIndex(base, "[[rules]]")
	reordered := base[:start] + base[bootstrap:] + "\n" + base[start:bootstrap]
	updated := strings.NewReplacer(
		`needs = ["scope"]`, `needs = ["scope", "followup"]`,
		bootstrapCondition, "!task.has_prior_turn || (repo.is_new && followup.choice == 'unclear')",
		followupCondition, "scope.choice == 'unclear'",
		`id = "followup"`, "id = \"followup\"\n"+`needs = ["scope"]`,
		"unclear = [0.50, 0.50]", "unclear = [0.0, 0.0]",
	).Replace(reordered)
	p, err := decodePolicy([]byte(updated))
	if err != nil {
		t.Fatal(err)
	}
	decision, _ := p.rubrics.evaluate("Build a CSV importer", repoFacts{isNew: true}, taskState{}, p.Models.ordinaryBindings)
	if len(decision.path) != 3 || decision.path[0].id != "scope" || decision.path[1].id != "followup" ||
		decision.path[2].id != "bootstrap" || decision.path[2].choice != "design_missing" ||
		decision.weight != 5 || decision.totals != [2]float64{1.9, 1.8} {
		t.Fatalf("unexpected dependency order or scores: %s", decision.explain())
	}

	// Even a condition with a true branch requires all declared dependencies.
	withSkip := strings.Replace(updated, `id = "scope"`, "id = \"scope\"\nwhen = \"false\"", 1)
	withSkip = strings.Replace(withSkip, `default_slot = "medium"`, `default_slot = "high"`, 1)
	p, err = decodePolicy([]byte(withSkip))
	if err != nil {
		t.Fatal(err)
	}
	decision, _ = p.rubrics.evaluate("Build a CSV importer", repoFacts{isNew: true}, taskState{}, p.Models.ordinaryBindings)
	if decision.weight != 0 || decision.slot != "high" || decision.effort != "medium" || decision.path[2].scores != [2]float64{} ||
		!strings.Contains(decision.explain(), "bootstrap · skipped (missing decision from scope) · weight 0") ||
		!strings.Contains(decision.explain(), "C=unknown · R=unknown · total weight 0") {
		t.Fatalf("unexpected result with missing dependency: %s", decision.explain())
	}
}
