package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

func printConfiguredMermaid(out io.Writer, tree treeInspection) error {
	var graph mermaidGraph
	graph.WriteString("flowchart TD\n")
	graph.node("policy", "Configured routing tree", "Policy "+tree.Policy.Hash, "Decision provider · "+tree.DecisionProvider)
	graph.node("scores", policyScoreLabels(tree.Policy)...)
	graph.rules(tree.Policy.Rules, tree.Policy.TopicThreshold != nil, tree.Evaluators, nil)
	for i, slot := range append(ordinarySlots[:], "sensitive") {
		binding, ok := tree.Bindings[slot]
		if !ok {
			if slot == "sensitive" && tree.Policy.TopicThreshold != nil {
				graph.node("sensitive", "sensitive binding unavailable")
				graph.edge("scores", "sensitive", false)
			}
			continue
		}
		id := fmt.Sprintf("slot%d", i)
		graph.node(id, slot, binding.Provider+"/"+binding.ID, bindingEfforts(binding))
		graph.edge("scores", id, false)
	}
	_, err := io.WriteString(out, graph.String())
	return err
}

func printRecordedMermaid(out io.Writer, record decisionRecord, policyStatus string) error {
	var graph mermaidGraph
	graph.WriteString("flowchart TD\n")
	heading := "Recorded decision"
	if record.isShadow() {
		heading = "Shadow recommendation"
	}
	graph.node("policy", heading+" · "+record.id(), "Policy "+record.Policy.Hash, policyStatus)

	d := record.decision()
	scores := policyScoreLabels(record.Policy)
	if d.weight == 0 {
		scores = append(scores, "C=unknown · R=unknown · total weight 0")
	} else {
		scores = append(scores, fmt.Sprintf("C=%.6g / %g = %.6g · R=%.6g / %g = %.6g",
			d.totals[0], d.weight, d.scores[0], d.totals[1], d.weight, d.scores[1]))
	}
	if adjusted := d.routingScores(); adjusted != d.scores {
		scores = append(scores, fmt.Sprintf("Adjusted C=%.6g R=%.6g", adjusted[0], adjusted[1]))
	}
	if d.topicResult.sensitivity != nil {
		scores = append(scores, fmt.Sprintf("S=%g (%s)", *d.topicResult.sensitivity, d.topicResult.id))
	}
	graph.node("scores", scores...)

	steps := make(map[string]decisionStep, len(record.Steps))
	for _, step := range record.Steps {
		steps[step.ID] = step
	}
	graph.rules(record.Policy.Rules, record.Policy.TopicThreshold != nil, nil, steps)

	request := "Requested"
	if record.isShadow() {
		request = "Recommended"
	}
	selection := []string{
		"Selection source · " + d.selectionSource,
		"Ordinary candidate · " + d.ordinarySlot,
		fmt.Sprintf("%s · %s · %s/%s · %s effort", request, d.slot, d.provider, d.model, d.effort),
		fmt.Sprintf("Decisive rule · %s · %s", d.rule, d.choice),
	}
	if d.fallback != "" {
		selection = append(selection, "Fallback · "+d.fallback)
	}
	if d.cacheAdjustment != nil {
		selection = append(selection, "cache_retention · "+d.cacheAdjustment.Reason)
	}
	graph.node("selection", selection...)
	graph.edge("scores", "selection", false)
	if !record.isShadow() {
		host := []string{d.dispatch, "Turn status · " + valueOrUnknown(record.TurnStatus)}
		if d.configured.model == "" {
			host = append(host, "Configured · unknown")
		} else {
			host = append(host, fmt.Sprintf("Configured · %s · %s effort", d.configured.model, d.configured.effort))
		}
		host = append(host, "Observed · "+decisionForExport(record).ObservedModel)
		graph.node("host", host...)
		graph.edge("selection", "host", false)
	}
	_, err := io.WriteString(out, graph.String())
	return err
}

func policyScoreLabels(policy decisionPolicy) []string {
	labels := []string{cutSummary(policy.Cuts), "Default slot · " + policy.DefaultSlot, "Skipped rules add zero weight"}
	if policy.TopicThreshold != nil {
		labels = append(labels, fmt.Sprintf("Sensitive slot · max S >= %g", *policy.TopicThreshold))
	}
	return labels
}

type mermaidGraph struct{ strings.Builder }

// Mermaid entity escapes keep syntax characters and HTML out of label content.
// Join escaped lines with renderer-owned line breaks.
var mermaidLabelEscapes = strings.NewReplacer(
	"#", "#35;", "\"", "#quot;", "'", "#39;", "&", "#38;", "<", "#60;", ">", "#62;",
	"[", "#91;", "]", "#93;", "{", "#123;", "}", "#125;", "|", "#124;", ";", "#59;",
	"\x60", "#96;", "\\", "#92;", "%", "#37;", "\n", " ", "\r", " ", "\t", " ",
)

func (g *mermaidGraph) node(id string, lines ...string) {
	fmt.Fprintf(g, "  %s[\"", id)
	for i, line := range lines {
		if i != 0 {
			g.WriteString("<br/>")
		}
		g.WriteString(mermaidLabelEscapes.Replace(terminalText(line)))
	}
	g.WriteString("\"]\n")
}

func (g *mermaidGraph) edge(from, to string, skipped bool) {
	arrow := "-->"
	if skipped {
		arrow = "-.->"
	}
	fmt.Fprintf(g, "  %s %s %s\n", from, arrow, to)
}

func (g *mermaidGraph) rules(rules []decisionRule, topic bool, evaluators map[string]string, steps map[string]decisionStep) {
	ids := make(map[string]string, len(rules))
	for i, rule := range rules {
		ids[rule.ID] = fmt.Sprintf("rule%d", i)
	}
	if len(rules) == 0 {
		g.edge("policy", "scores", false)
	}
	for _, rule := range rules {
		id := ids[rule.ID]
		lines := []string{rule.ID, ruleCondition(rule.When), fmt.Sprintf("Weight %g", rule.Weight)}
		skipped := false
		if steps == nil {
			lines = append(lines, "Evaluator · "+evaluators[rule.ID])
			for _, label := range slices.Sorted(maps.Keys(rule.Choices)) {
				v := rule.Choices[label]
				choice := fmt.Sprintf("%s · C=%g R=%g", label, v[0], v[1])
				if topic {
					choice += fmt.Sprintf(" S=%g", v[2])
				}
				lines = append(lines, choice)
			}
		} else if step, ok := steps[rule.ID]; !ok {
			skipped = true
			lines = append(lines, "No recorded result")
		} else if step.Skipped != "" {
			skipped = true
			lines = append(lines, "Skipped · "+step.Skipped, "Weight contributed · 0")
		} else {
			lines = append(lines, fmt.Sprintf("%s · C=%g R=%g", step.Choice, step.Scores[0], step.Scores[1]),
				fmt.Sprintf("Weighted · C=%.6g R=%.6g", step.Weighted[0], step.Weighted[1]),
				"Evaluator · "+valueOrUnknown(step.Evaluator))
			if step.Fallback != "" {
				lines = append(lines, "Fallback · "+step.Fallback)
			}
		}
		g.node(id, lines...)
		if len(rule.Needs) == 0 {
			g.edge("policy", id, false)
		}
		for _, dep := range rule.Needs {
			if from, ok := ids[dep]; ok {
				g.edge(from, id, false)
			}
		}
		g.edge(id, "scores", skipped)
	}
}
