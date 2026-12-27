package main

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

type escalationPolicy struct {
	FailedAttempts    int     `toml:"failed_attempts" json:"failed_attempts"`
	MinimumComplexity float64 `toml:"minimum_complexity" json:"minimum_complexity"`
	MinimumReasoning  float64 `toml:"minimum_reasoning" json:"minimum_reasoning"`
	Corrections       int     `toml:"corrections" json:"corrections"`
	CorrectionFloor   float64 `toml:"correction_reasoning" json:"correction_reasoning"`
	ActiveHours       float64 `toml:"active_hours" json:"active_hours"`
	ActiveFloor       float64 `toml:"active_reasoning" json:"active_reasoning"`
	DecayPerProgress  int     `toml:"decay_per_progress" json:"decay_per_progress"`
}

func (p escalationPolicy) validate() error {
	if p.FailedAttempts < 0 || p.Corrections < 0 || p.DecayPerProgress < 0 {
		return errors.New("escalation.failed_attempts, corrections and decay_per_progress must be nonnegative")
	}
	if !(p.ActiveHours >= 0) || math.IsInf(p.ActiveHours, 0) {
		return errors.New("escalation.active_hours must be finite and nonnegative")
	}
	return nil
}

// Task pressure uses only local elapsed work and user evidence. The latest
// host status, token usage and the age of the launcher are not task evidence.
type taskPressure struct {
	Attempts    int           `json:"attempts"`
	Failures    int           `json:"failures"`
	Corrections int           `json:"corrections"`
	Progress    int           `json:"progress"`
	Active      time.Duration `json:"active_ns"`
}

func (p taskPressure) valid() bool {
	return p.Attempts >= 0 && p.Failures >= 0 && p.Failures <= p.Attempts &&
		p.Corrections >= 0 && p.Corrections <= p.Attempts &&
		p.Progress >= 0 && p.Progress <= p.Attempts && p.Active >= 0
}

func (p *taskPressure) finishAttempt(elapsed time.Duration) {
	if p.Attempts < math.MaxInt {
		p.Attempts++
	}
	p.Active += min(elapsed, time.Duration(math.MaxInt64)-p.Active)
}

type taskAdjustment struct {
	Pressure   taskPressure `json:"pressure"`
	Correction bool         `json:"correction,omitempty"`
	Progress   bool         `json:"progress,omitempty"`
	Floors     [2]float64   `json:"floors"`
	Reason     string       `json:"reason"`
}

var (
	correctionCue = regexp.MustCompile(`^(?:(?:please|now|then)\s+)*(?:try (?:again|a different approach|another approach)|that(?: approach| fix| change)? (?:did not|didn['’]t) work|(?:(?:it|this) )?still fail(?:s|ed|ing)|same error)\b`)
	progressCue   = regexp.MustCompile(confirmedFixPattern + `|^the tests now pass\b`)
)

func (p escalationPolicy) assess(prior taskState, sameTask, correction, progress bool) taskAdjustment {
	if !prior.hasPriorTurn {
		return taskAdjustment{Reason: "no prior task"}
	}
	if !sameTask {
		return taskAdjustment{Reason: "new objective"}
	}
	pressure := prior.pressure
	if correction {
		// Assessment precedes the attempt. Commit this cue only if it finishes.
		// A correction can contribute to the choice for this next attempt.
		if pressure.Corrections < math.MaxInt {
			pressure.Corrections++
		}
	}
	if progress {
		if pressure.Progress < math.MaxInt {
			pressure.Progress++
		}
		pressure.Failures = max(0, pressure.Failures-p.DecayPerProgress)
		pressure.Corrections = max(0, pressure.Corrections-p.DecayPerProgress)
	}
	d := taskAdjustment{Pressure: pressure, Correction: correction, Progress: progress}
	d.applyFloors(p)
	return d
}

func (d *taskAdjustment) applyFloors(p escalationPolicy) {
	d.Floors = [2]float64{}
	pressure := d.Pressure
	var reasons []string
	if p.FailedAttempts > 0 && pressure.Failures >= p.FailedAttempts {
		d.Floors = [2]float64{p.MinimumComplexity, p.MinimumReasoning}
		reasons = append(reasons, "repeated failed attempts")
	}
	if p.Corrections > 0 && pressure.Corrections >= p.Corrections {
		d.Floors[1] = max(d.Floors[1], p.CorrectionFloor)
		reasons = append(reasons, "repeated corrections")
	}
	if p.ActiveHours > 0 && pressure.Active.Hours() >= p.ActiveHours && pressure.Failures > 0 {
		d.Floors[1] = max(d.Floors[1], p.ActiveFloor)
		reasons = append(reasons, "active time on an unresolved task")
	}
	d.Reason = strings.Join(reasons, ", ")
	if d.Reason == "" {
		d.Reason = "below escalation thresholds"
	}
}
