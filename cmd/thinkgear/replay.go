package main

import (
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strings"
)

func printReplay(out io.Writer, explicitPath, lookup string) error {
	p, err := inspectionPolicy(explicitPath)
	if err != nil {
		return err
	}
	checkout, err := currentCheckoutDisclosure()
	if err != nil {
		return err
	}
	journal, err := decisionHistoryPath(checkout)
	if err != nil {
		return err
	}
	var records []decisionRecord
	if lookup != "" {
		record, err := readDecisionRecord(journal, lookup)
		if err != nil {
			return err
		}
		records = append(records, record)
	} else {
		lines, err := readDecisionHistory(journal)
		if err != nil {
			return err
		}
		for _, line := range lines {
			record, err := decodeDecisionRecord(line)
			if err != nil {
				return err
			}
			records = append(records, record)
		}
	}

	var result strings.Builder
	openCodeEnabled := false
	if p.OpenCode.Checkout != "" && p.Inspection.HistoryTurns > 0 && !slices.Contains(p.Router.Metrics, "privacy") {
		root, err := filepath.EvalSymlinks(p.OpenCode.Checkout)
		openCodeEnabled = err == nil && root == checkout.roots[len(checkout.roots)-1]
	}
	for _, record := range records {
		if record.Slot == "private" {
			continue
		}
		if result.Len() == 0 {
			fmt.Fprintf(&result, "Offline policy replay · %s\n", policyDigest(p.source))
		}
		label := "Recorded decision"
		if record.isShadow() {
			label = "Shadow recommendation"
		}
		fmt.Fprintf(&result, "\n%s · %s\n", label, record.id())
		printReplayChoice(&result, "Original", record.decision(), true)
		revised, first, gaps := replayDecision(p, record, openCodeEnabled)
		if len(gaps) == 0 || revised.ordinarySlot != "" {
			printReplayChoice(&result, "Replayed", revised, len(gaps) == 0)
			if first != "" {
				fmt.Fprintln(&result, "  First change · "+first)
			}
		}
		for _, gap := range gaps {
			fmt.Fprintln(&result, "  Unevaluable · "+gap)
		}
	}
	if result.Len() == 0 {
		fmt.Fprintln(&result, "No saved decisions for this checkout.")
	}
	_, err = io.WriteString(out, terminalText(result.String()))
	return err
}

func printReplayChoice(out io.Writer, label string, d routeDecision, complete bool) {
	scores := "C=unknown R=unknown"
	if d.weight > 0 {
		scores = fmt.Sprintf("C=%.6g R=%.6g", d.scores[0], d.scores[1])
	}
	if adjusted := d.routingScores(); adjusted != d.scores {
		scores += fmt.Sprintf(" · adjusted C=%.6g R=%.6g", adjusted[0], adjusted[1])
	}
	fmt.Fprintf(out, "  %s · %s · ordinary %s", label, scores, valueOrUnknown(historyIdentifier(d.ordinarySlot)))
	if complete {
		fmt.Fprintf(out, " · %s slot · %s · %s effort", valueOrUnknown(historyIdentifier(d.slot)),
			valueOrUnknown(historyIdentifier(d.model)), valueOrUnknown(historyIdentifier(d.effort)))
	}
	fmt.Fprintln(out)
}

func replayDecision(p policy, record decisionRecord, openCodeEnabled bool) (routeDecision, string, []string) {
	graph := p.rubrics
	d := routeDecision{cuts: graph.cuts}
	facts := make(map[string]any)
	if record.Task != nil {
		task := *record.Task
		facts["task.has_prior_turn"] = task.Reason != "no prior task"
		switch task.Reason {
		case "no prior task":
		case "new objective":
			facts["task.same_task"] = false
		default:
			facts["task.same_task"] = true
			d.sameTask = true
			task.applyFloors(p.Escalation)
		}
		d.taskAdjustment = &task
	}
	oldRules := make(map[string]decisionRule, len(record.Policy.Rules))
	for _, rule := range record.Policy.Rules {
		oldRules[rule.ID] = rule
	}
	oldSteps := make(map[string]decisionStep, len(record.Steps))
	var topicMatch *bool
	for _, step := range record.Steps {
		oldSteps[step.ID] = step
		switch {
		case step.Sensitivity != nil:
			match := true
			topicMatch = &match
		case topicMatch == nil && step.Skipped == "" && usesTopicChoice(step, oldRules[step.ID].Choices):
			match := false
			topicMatch = &match
		}
		if step.ID == "bootstrap" && step.Skipped == "repository is established" {
			facts["repo.is_new"] = false
		}
	}
	if graph.topic != nil {
		d.topicThreshold = &graph.topic.threshold
	}

	var first string
	var gaps []string
	missing := make(map[string]bool)
	for _, rule := range graph.rules {
		saved, oldRule := oldSteps[rule.id], oldRules[rule.id]
		step := ruleResult{id: rule.id, weight: rule.weight}
		skip, gap := replayCondition(rule, facts, missing, oldRule, saved)
		step.skipped = skip
		if gap == "" && skip == "" {
			choice := ordinaryReplayChoice(rule.id, saved.Choice)
			match := false
			switch {
			case saved.Skipped != "" || choice == "" || !validReplayDistribution(rule.id, saved, choice):
				gap = "no saved judgment for the active branch"
			case usesTopicChoice(saved, rule.choices) && topicMatch == nil:
				gap = "no saved topic match for the active branch"
			default:
				match = topicMatch != nil && *topicMatch
				facts[rule.id+".choice"] = choice
				step.choice = choice
				if saved.Probabilities != nil {
					step.judgment = &choiceJudgment{choice: choice, probabilities: saved.Probabilities}
				}
				step.applyVectors(rule, match)
			}
		}
		if gap != "" {
			gaps = append(gaps, rule.id+" · "+gap)
			missing[rule.id] = true
		}
		if first == "" && gap == "" {
			switch {
			case (skip == "") != (saved.Choice != "" && saved.Skipped == ""):
				first = rule.id + " · branch participation"
			case skip == "" && rule.weight != oldRule.Weight:
				first = fmt.Sprintf("%s · weight %g → %g", rule.id, oldRule.Weight, rule.weight)
			case skip == "" && (step.scores != saved.Scores || step.choice != saved.Choice):
				first = rule.id + " · choice vectors"
			}
		}
		d.path = append(d.path, step)
	}
	if len(gaps) > 0 {
		return d, first, gaps
	}
	for _, rule := range record.Policy.Rules {
		if first == "" && !slices.ContainsFunc(d.path, func(step ruleResult) bool { return step.id == rule.ID }) &&
			oldSteps[rule.ID].Choice != "" && oldSteps[rule.ID].Skipped == "" {
			first = historyIdentifier(rule.ID) + " · removed contributing branch"
		}
	}

	d.selectModel(p.Models.ordinaryBindings, graph.defaultSlot)
	floors := func(task *taskAdjustment) [2]float64 {
		if task == nil {
			return [2]float64{}
		}
		return task.Floors
	}
	if first == "" {
		switch {
		case d.scores != record.Scores:
			first = "rule order · weighted scores"
		case floors(d.taskAdjustment) != floors(record.Task):
			first = "task_escalation · score floors"
		case d.ordinarySlot != record.OrdinarySlot && d.cuts != record.Policy.Cuts:
			first = fmt.Sprintf("router · complexity cuts %v → %v", record.Policy.Cuts, d.cuts)
		case d.ordinarySlot != record.OrdinarySlot:
			first = "router · default slot"
		}
	}
	if gap := replaySelection(&d, p, record, openCodeEnabled); gap != "" {
		return d, first, []string{gap}
	}
	if first == "" {
		switch {
		case d.selectionSource != record.Source:
			first = "selection · topic preference"
		case d.slot != record.Slot:
			first = "cache_retention · selected slot"
		case historyIdentifier(d.provider) != record.Requested.Provider || historyIdentifier(d.model) != record.Requested.Model:
			first = "models · configured binding"
		case historyIdentifier(d.effort) != record.Requested.Effort:
			first = "models · effort ladder or default"
		}
	}
	return d, first, nil
}

func replayCondition(rule localRule, facts map[string]any, missing map[string]bool, old decisionRule, saved decisionStep) (skip, gap string) {
	waiting := false
	for _, dep := range rule.needs {
		if _, ok := facts[dep+".choice"]; !ok {
			if !missing[dep] {
				return "dependency skipped", ""
			}
			waiting = true
		}
	}
	if waiting {
		return "", "dependency judgment unavailable"
	}
	if rule.condition == nil {
		return "", ""
	}
	value, _, err := rule.condition.Eval(facts)
	if err == nil {
		if value.Value() == true {
			return "", ""
		}
		return "condition is false", ""
	}
	// The inputs are frozen, so an unchanged guard with available
	// dependencies can reuse its recorded result.
	if old.When == rule.when && slices.Equal(old.Needs, rule.needs) && saved.ID != "" &&
		!strings.HasPrefix(saved.Skipped, "missing decision from ") {
		return saved.Skipped, ""
	}
	return "", "condition needs facts absent from history"
}

func ordinaryReplayChoice(id, choice string) string {
	spec := localRuleSpecs[id]
	if slices.Contains(spec.choices, choice) {
		return choice
	}
	for label, alias := range spec.topicChoices {
		if alias == choice {
			return label
		}
	}
	return ""
}

func usesTopicChoice(step decisionStep, vectors map[string][3]float64) bool {
	for ordinary, alias := range localRuleSpecs[step.ID].topicChoices {
		if _, ok := vectors[alias]; ok &&
			(step.Choice == ordinary || step.Choice == alias || step.Probabilities[ordinary] > 0) {
			return true
		}
	}
	return false
}

func validReplayDistribution(id string, step decisionStep, choice string) bool {
	if step.Probabilities == nil {
		return step.Evaluator != "openai" && step.Evaluator != "jev"
	}
	labels := localRuleSpecs[id].choices
	if len(step.Probabilities) != len(labels) {
		return false
	}
	var mass float64
	for _, label := range labels {
		p, ok := step.Probabilities[label]
		if !ok || !validScore(p) || p > step.Probabilities[choice]+1e-6 {
			return false
		}
		mass += p
	}
	return math.Abs(mass-1) <= 1e-6
}

func replaySelection(d *routeDecision, p policy, record decisionRecord, openCodeEnabled bool) string {
	slot, source := d.slot, d.selectionSource
	switch {
	case record.Source == "pin" || record.Source == "one-shot":
		slot, source = record.Slot, record.Source
	case d.prefersSensitive() && (record.Dispatch == openCodeShadowDispatch || validateBinding(p.Models.Sensitive) == nil):
		slot, source = "sensitive", "topic"
	}
	d.selectionSource = source
	var binding modelBinding
	switch {
	case record.Dispatch == openCodeShadowDispatch:
		if openCodeEnabled {
			binding = p.OpenCode.binding(slot)
		}
	case slot == "sensitive":
		if d.topicThreshold == nil || validateBinding(p.Models.Sensitive) != nil {
			return "selection · saved override needs a configured sensitive slot"
		}
		binding = p.Models.Sensitive
	default:
		i := slices.Index(ordinarySlots[:], slot)
		if i < 0 {
			return "selection · saved override has an unknown slot"
		}
		binding = *p.Models.inOrder()[i]
	}
	explicitEffort := ""
	if record.EffortPinned {
		if record.Requested.Effort == "" {
			return "selection · saved pin has no effort"
		}
		explicitEffort = record.Requested.Effort
	}
	d.bind(slot, binding, explicitEffort)
	return replayCache(d, p, record)
}

func replayCache(d *routeDecision, p policy, record decisionRecord) string {
	saved := record.Cache
	switching := p.Switching
	if saved == nil || switching.MinimumCachedTokens == 0 || switching.DowngradeMargin == 0 ||
		d.selectionSource != "automatic" || d.taskAdjustment != nil && d.taskAdjustment.Floors != [2]float64{} ||
		d.taskAdjustment != nil && !d.sameTask {
		return ""
	}
	previous := slices.Index(ordinarySlots[:], saved.PreviousSlot)
	candidate := slices.Index(ordinarySlots[:], d.ordinarySlot)
	if candidate < 0 || previous-candidate != 1 {
		return ""
	}
	binding := *p.Models.inOrder()[previous]
	a := cacheAdjustment{
		PreviousSlot: saved.PreviousSlot, Boundary: d.cuts[candidate],
		Margin: switching.DowngradeMargin, Minimum: switching.MinimumCachedTokens, MaxAge: cacheMaxAge,
		Reading: saved.Reading,
	}
	if binding.Provider != d.provider || !a.withinMargin(*d) {
		return ""
	}
	if saved.Reading == nil {
		switch saved.Reason {
		case "no same-task evidence", "no previous ordinary request on the active branch",
			"previous binding is no longer comparable", "previous turn did not complete successfully",
			"previous turn compacted the context", "Codex rerouted the previous turn":
			return ""
		}
		return "cache_retention · no comparable cached-input reading was saved"
	}
	// A saved reading passed the original provider check. When retention
	// selected the previous slot, the original request also names its model.
	if record.Requested.Provider != "" && d.provider != record.Requested.Provider ||
		record.Slot == saved.PreviousSlot && record.Requested.Model != "" && binding.ID != record.Requested.Model {
		return ""
	}
	a.applyReading(d, binding)
	return ""
}
