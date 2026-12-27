package main

import (
	"strings"
	"testing"
	"time"
)

func TestTaskEscalation(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	const (
		edit         = "Fix a typo in README.md."
		continuation = "Continue and " + edit
	)
	for _, trial := range []struct {
		name, prompt string
		pressure     taskPressure
		slot, effort string
		floors       [2]float64
		reason       string
	}{
		{"productive eight-hour session", edit, taskPressure{Attempts: 8, Active: 8 * time.Hour}, "low", "low", [2]float64{}, "new objective"},
		{"same task with no failed result", continuation, taskPressure{Attempts: 8, Active: 8 * time.Hour}, "low", "low", [2]float64{}, "below escalation thresholds"},
		{"one failed attempt", continuation, taskPressure{Attempts: 1, Failures: 1}, "low", "low", [2]float64{}, "below escalation thresholds"},
		{"two failed approaches", continuation, taskPressure{Attempts: 2, Failures: 2}, "high", "high", [2]float64{0.75, 0.80}, "repeated failed attempts"},
		{"unrelated edit after failures", edit, taskPressure{Attempts: 2, Failures: 2}, "low", "low", [2]float64{}, "new objective"},
		{"brevity alone", "Continue.", taskPressure{Attempts: 1}, "low", "low", [2]float64{}, "below escalation thresholds"},
		{"progress decays failure and correction pressure", "We found the cause. " + edit, taskPressure{Attempts: 2, Failures: 2, Corrections: 2}, "low", "low", [2]float64{}, "below escalation thresholds"},
		{"second correction raises effort", "That approach didn’t work. " + edit, taskPressure{Attempts: 2, Corrections: 1}, "low", "high", [2]float64{0, 0.75}, "repeated corrections"},
		{"just below active-time threshold", continuation, taskPressure{Attempts: 1, Failures: 1, Active: 6*time.Hour - time.Nanosecond}, "low", "low", [2]float64{}, "below escalation thresholds"},
		{"active-time threshold", continuation, taskPressure{Attempts: 1, Failures: 1, Active: 6 * time.Hour}, "low", "high", [2]float64{0, 0.70}, "active time on an unresolved task"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			prior := taskState{hasPriorTurn: true, resolution: knownFix, pressure: trial.pressure}
			d, next := p.rubrics.evaluate(trial.prompt, repoFacts{}, prior, p.Models.ordinaryBindings)
			if d.slot != trial.slot || d.effort != trial.effort ||
				d.taskAdjustment.Floors != trial.floors || d.taskAdjustment.Reason != trial.reason {
				t.Fatal(d.explain())
			}
			if d.taskAdjustment.Progress && (next.pressure.Progress != 1 || next.pressure.Failures != 1 || next.pressure.Corrections != 1) {
				t.Fatalf("progress produced %+v", next.pressure)
			}
			if trial.reason == "new objective" && next.pressure != (taskPressure{}) {
				t.Fatalf("a new objective inherited %+v", next.pressure)
			}
			d.id = 1
			record := makeDecisionRecord(p, d, "test", "", nil, 0)
			if after := record.decision(); after.routingScores() != d.routingScores() ||
				!strings.Contains(after.explain(), "task_escalation · "+trial.reason) {
				t.Fatal(after.explain())
			}
		})
	}
}

func TestConfiguredTaskFloorsAndExplicitPin(t *testing.T) {
	data := strings.NewReplacer(
		"failed_attempts = 2", "failed_attempts = 1",
		"minimum_complexity = 0.75", "minimum_complexity = 0.55",
		"minimum_reasoning = 0.80", "minimum_reasoning = 0.50",
		"decay_per_progress = 1", "decay_per_progress = 0",
	).Replace(string(defaultPolicy))
	p, err := decodePolicy([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	s := promptSession{bindings: p.Models.ordinaryBindings}
	s.catalog = []catalogModel{testCatalogModel(s.bindings.Low.ID, "low", "low", "medium", "high")}
	prior := taskState{hasPriorTurn: true, resolution: knownFix, pressure: taskPressure{Attempts: 1, Failures: 1}}
	const edit = "The cause is known. Fix a typo in README.md."
	d, next := p.rubrics.evaluate(edit, repoFacts{}, prior, s.bindings)
	if d.slot != "medium" || d.effort != "medium" || d.routingScores() != [2]float64{0.55, 0.50} ||
		next.pressure.Failures != 1 || next.pressure.Progress != 1 {
		t.Fatal(d.explain())
	}
	if reason := s.selectRoute(&d, modelBinding{}, modelPin{slot: "low", effort: "low"}, "pin"); reason != "" ||
		d.slot != "low" || d.effort != "low" || d.ordinarySlot != "medium" {
		t.Fatalf("%s\n%s", reason, d.explain())
	}
}
