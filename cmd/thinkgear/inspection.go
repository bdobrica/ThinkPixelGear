package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

func printTree(out io.Writer, explicitPath string) error {
	p, err := inspectionPolicy(explicitPath)
	if err != nil {
		return err
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	provider := p.Router.DecisionProvider
	service := classifierName(provider)
	allowed := p.Sharing.remoteFields(provider)
	if provider != "local" {
		fmt.Fprintf(table, "Configured routing tree (%s with local fallback)\n", service)
		fields := strings.Join(allowed, ", ")
		if fields == "" {
			fields = "none"
		}
		minConfidence := jevMinConfidence
		if provider == "openai" {
			minConfidence = openAIMinConfidence
			fmt.Fprintf(table, "OpenAI Decisions model · %s\n", openAIDecisionsModel)
		}
		fmt.Fprintf(table, "%s allowed fields · %s\n", service, fields)
		fmt.Fprintf(table, "%s deadline · %d ms per decision · minimum confidence %g\n", service, p.Router.DecisionTimeoutMS, minConfidence)
	} else {
		fmt.Fprintln(table, "Configured routing tree (local)")
	}
	for _, rule := range p.rubrics.rules {
		fmt.Fprintf(table, "  %s · %s · weight %g\n", rule.id, ruleCondition(rule.when), rule.weight)
		if len(rule.needs) > 0 {
			fmt.Fprintf(table, "    Needs %s\n", strings.Join(rule.needs, ", "))
		}
		fmt.Fprintf(table, "    Inputs %s\n", strings.Join(rule.inputs, ", "))
		if provider != "local" {
			evaluator := "local"
			if rule.configured {
				evaluator = service + " when eligible"
				if field := rule.missingRemoteField(allowed); field != "" {
					evaluator = "local · " + service + " field not approved · " + field
				}
			}
			fmt.Fprintf(table, "    Evaluator · %s\n", evaluator)
		}
		for _, label := range slices.Sorted(maps.Keys(rule.choices)) {
			vector := rule.choices[label]
			fmt.Fprintf(table, "    %s\tC=%g R=%g", label, vector[0], vector[1])
			if p.rubrics.topic != nil {
				fmt.Fprintf(table, " S=%g", vector[2])
			}
			fmt.Fprintln(table)
		}
	}
	fmt.Fprintf(table, "Skipped rules add zero weight. Default slot with no contributing rules · %s\n", ordinarySlots[p.rubrics.defaultSlot])
	fmt.Fprintln(table, cutSummary(p.rubrics.cuts))
	e := p.Escalation
	fmt.Fprintf(table, "Task escalation · %d tagged failures floor C=%g R=%g · %d corrections floor R=%g\n", e.FailedAttempts, e.MinimumComplexity, e.MinimumReasoning, e.Corrections, e.CorrectionFloor)
	fmt.Fprintf(table, "  %g active hours with failures floor R=%g · progress decays each counter by %d\n", e.ActiveHours, e.ActiveFloor, e.DecayPerProgress)
	switching := p.Switching
	if switching.MinimumCachedTokens == 0 || switching.DowngradeMargin == 0 {
		fmt.Fprintln(table, "cache_retention · disabled by policy")
	} else {
		fmt.Fprintf(table, "cache_retention · same-task adjacent downgrade within %g of its cut · at least %d cached input tokens under %s old\n",
			switching.DowngradeMargin, switching.MinimumCachedTokens, cacheMaxAge)
	}
	for i, binding := range p.Models.inOrder() {
		printTreeBinding(table, ordinarySlots[i], *binding)
	}
	if topic := p.rubrics.topic; topic != nil {
		fmt.Fprintf(table, "Sensitive slot · max S >= %g · %d configured phrases\n", topic.threshold, len(p.Router.SensitivePhrases))
		if validateBinding(p.Models.Sensitive) == nil {
			printTreeBinding(table, "sensitive", p.Models.Sensitive)
		} else {
			fmt.Fprintln(table, "  sensitive binding unavailable")
		}
		fmt.Fprintf(table, "Cross-provider history · %s\n", p.Switching.CrossProviderHistory)
	}
	return table.Flush()
}

func inspectionPolicy(explicitPath string) (policy, error) {
	path, err := configPath(explicitPath)
	if err != nil {
		return policy{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && explicitPath == "" {
		data, err = defaultPolicy, nil
	}
	return decodePolicyFile(path, data, err)
}

func printTreeBinding(out io.Writer, slot string, binding modelBinding) {
	efforts := strings.Join(binding.ReasoningLevels, ", ")
	if efforts == "" {
		efforts = binding.DefaultReasoning
		if efforts == "" {
			efforts = "catalog default"
		}
	}
	fmt.Fprintf(out, "  %s\t%s/%s\t%s\n", slot, binding.Provider, binding.ID, efforts)
}

func ruleCondition(when string) string {
	if when == "" {
		return "always"
	}
	return when
}

func cutSummary(cuts [2]float64) string {
	return fmt.Sprintf("Complexity cuts · low < %g · medium [%g, %g) · high >= %g", cuts[0], cuts[0], cuts[1], cuts[1])
}

func (d routeDecision) printClassifierFallbacks(out io.Writer) error {
	seen := make(map[string]bool)
	for _, step := range d.path {
		reason := step.classifierFallback
		if reason == "" || seen[reason] {
			continue
		}
		if _, err := fmt.Fprintf(out, "Classifier fallback · %s. Using local scoring for affected rules.\n", reason); err != nil {
			return err
		}
		seen[reason] = true
	}
	return nil
}

func (d routeDecision) explain() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Decision t%d · %s", d.id, d.String())
	for _, step := range d.path {
		if step.skipped != "" {
			fmt.Fprintf(&out, "\n  %s · skipped (%s) · weight 0", step.id, step.skipped)
		} else {
			fmt.Fprintf(&out, "\n  %s · %s · weight %g · C=%g R=%g", step.id, step.choice, step.weight, step.scores[0], step.scores[1])
			if step.sensitivity != nil {
				fmt.Fprintf(&out, " S=%g", *step.sensitivity)
			}
		}
		if len(step.needs) > 0 {
			fmt.Fprintf(&out, " · needs %s", strings.Join(step.needs, ", "))
		}
		if step.when != "" {
			fmt.Fprintf(&out, " · when %s", step.when)
		}
		if step.evidence != "" {
			fmt.Fprintf(&out, " · %s", step.evidence)
		}
		if step.judgment != nil {
			fmt.Fprintf(&out, " · evaluator %s", classifierName(d.classifierProvider))
			if confidence := step.judgment.confidence; confidence != nil {
				fmt.Fprintf(&out, " · confidence %.6g", *confidence)
			}
			for _, label := range localRuleSpecs[step.id].choices {
				fmt.Fprintf(&out, " · P(%s)=%.6g", label, step.judgment.probabilities[label])
			}
		} else if step.classifierFallback != "" {
			fmt.Fprintf(&out, " · evaluator local (%s)", step.classifierFallback)
		} else if step.skipped == "" {
			fmt.Fprint(&out, " · evaluator local")
		}
		if step.elapsed > 0 {
			fmt.Fprintf(&out, " · %s", step.elapsed)
		}
	}
	if d.classifierCalls > 0 {
		fmt.Fprintf(&out, "\n  %s requests · %d · latency %s", classifierName(d.classifierProvider), d.classifierCalls, d.classifierTime.Round(time.Microsecond))
	}
	if d.weight == 0 {
		fmt.Fprint(&out, "\n  C=unknown · R=unknown · total weight 0")
	} else {
		fmt.Fprintf(&out, "\n  C=%.6g / %g = %.6g · R=%.6g / %g = %.6g", d.totals[0], d.weight, d.scores[0], d.totals[1], d.weight, d.scores[1])
	}
	if a := d.taskAdjustment; a != nil {
		p := a.Pressure
		fmt.Fprintf(&out, "\n  task_escalation · %s · %d prior attempts · %d failures · %d corrections · %d progress cues · active %s",
			a.Reason, p.Attempts, p.Failures, p.Corrections, p.Progress, p.Active.Round(time.Millisecond))
		if a.Progress {
			fmt.Fprint(&out, " · progress in this prompt")
		}
		if a.Correction {
			fmt.Fprint(&out, " · correction in this prompt")
		}
		if a.Floors != [2]float64{} {
			scores := d.routingScores()
			fmt.Fprintf(&out, "\n  Floors C=%.6g R=%.6g · adjusted C=%.6g R=%.6g", a.Floors[0], a.Floors[1], scores[0], scores[1])
		}
	}
	fmt.Fprintf(&out, "\n  %s", cutSummary(d.cuts))
	if d.topicThreshold != nil {
		score := d.topicResult.sensitivity
		switch {
		case score == nil:
			fmt.Fprintf(&out, "\n  S=unknown · cutoff %g · no active topic choice", *d.topicThreshold)
		case *score < *d.topicThreshold:
			fmt.Fprintf(&out, "\n  S=%g (%s) < %g", *score, d.topicResult.id, *d.topicThreshold)
		default:
			fmt.Fprintf(&out, "\n  S=%g (%s) >= %g", *score, d.topicResult.id, *d.topicThreshold)
		}
	}
	if a := d.cacheAdjustment; a != nil {
		fmt.Fprintf(&out, "\n  cache_retention · %s", a.Reason)
		if a.PreviousSlot != "" {
			fmt.Fprintf(&out, " · previous %s", a.PreviousSlot)
		}
		if a.Boundary > 0 {
			fmt.Fprintf(&out, " · cut %g · margin %g", a.Boundary, a.Margin)
		}
		if reading := a.Reading; reading != nil {
			fmt.Fprintf(&out, " · %d cached input tokens (minimum %d) · age %s (limit %s) · %s",
				reading.Tokens, a.Minimum, reading.Age.Truncate(time.Millisecond), a.MaxAge, reading.Source)
		}
	}
	fmt.Fprintf(&out, "\n  Selection source · %s", d.selectionSource)
	if d.slot != d.ordinarySlot || d.fallback != "" {
		fmt.Fprintf(&out, " · ordinary candidate %s", d.ordinarySlot)
	}
	if d.fallback != "" {
		fmt.Fprintf(&out, "\n  Fallback · %s", d.fallback)
	}
	if d.effortCount > 0 {
		fmt.Fprintf(&out, "\n  Effort ladder index %d (zero-based, %d levels)", d.effortIndex, d.effortCount)
	} else if d.effort == "unknown" {
		fmt.Fprint(&out, "\n  Effort unavailable")
	} else if d.effortPinned {
		fmt.Fprint(&out, "\n  Pinned effort")
	} else if d.weight == 0 {
		fmt.Fprint(&out, "\n  Default effort")
	} else {
		fmt.Fprint(&out, "\n  Fixed or catalog-default effort")
	}
	if d.dispatch != "" {
		if d.providerChange != "" {
			fmt.Fprintf(&out, "\n  %s", d.providerChange)
		}
		fmt.Fprintf(&out, "\n  %s", d.dispatch)
		if d.turn.Status != "" {
			fmt.Fprintf(&out, "\n  %s", d.turn)
		}
		if d.configured.model == "" {
			fmt.Fprint(&out, "\n  Configured · unknown")
		} else {
			fmt.Fprintf(&out, "\n  Configured · %s · %s effort", d.configured.model, d.configured.effort)
		}
		if d.turn.reroute.To == "" {
			fmt.Fprint(&out, "\n  Observed · unknown")
		} else {
			fmt.Fprintf(&out, "\n  Observed · %s (Codex reported a reroute from %s; effort unknown)", d.turn.reroute.To, d.turn.reroute.From)
		}
		if usage := d.turn.usage; usage == nil {
			fmt.Fprint(&out, "\n  Latest token usage · unknown")
		} else {
			fmt.Fprintf(&out, "\n  Latest token usage · %d input (%d cached) · %d output", usage.Input, usage.Cached, usage.Output)
		}
	}
	if d.historyGap {
		fmt.Fprint(&out, "\n  Decision history could not be saved.")
	} else if d.recordID != "" {
		fmt.Fprintf(&out, "\n  Saved as %s", d.recordID)
	}
	if d.outcome != "" {
		fmt.Fprintf(&out, "\n  User outcome · %s", d.outcome)
	}
	return out.String()
}
