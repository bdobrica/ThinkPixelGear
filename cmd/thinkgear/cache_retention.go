package main

import (
	"slices"
	"time"
)

const (
	cacheMaxAge = 5 * time.Minute
	cacheSource = "Codex tokenUsage.last.cachedInputTokens"
)

type switchingPolicy struct {
	MinimumCachedTokens  int     `toml:"minimum_cached_tokens" json:"minimum_cached_tokens"`
	DowngradeMargin      float64 `toml:"downgrade_margin" json:"downgrade_margin"`
	CrossProviderHistory string  `toml:"cross_provider_history" json:"cross_provider_history"`
}

// Keep only the latest finished turn in the active conversation. An older
// reading cannot establish what the most recent request reused.
type cacheObservation struct {
	threadID string
	choice   routeChoice
	turn     hostTurn
}

type cacheAdjustment struct {
	Reason       string        `json:"reason"`
	PreviousSlot string        `json:"previous_slot,omitempty"`
	Boundary     float64       `json:"boundary,omitempty"`
	Margin       float64       `json:"margin"`
	Minimum      int           `json:"minimum_cached_tokens"`
	MaxAge       time.Duration `json:"max_age_ns"`
	Reading      *cacheReading `json:"reading,omitempty"`
}

type cacheReading struct {
	Source string        `json:"source"`
	Tokens int64         `json:"cached_tokens"`
	Age    time.Duration `json:"age_ns"`
}

func (s *promptSession) applyCacheRetention(d *routeDecision, p switchingPolicy, now time.Time) {
	observation := s.cacheObservation
	a := cacheAdjustment{Margin: p.DowngradeMargin, Minimum: p.MinimumCachedTokens, MaxAge: cacheMaxAge}
	d.cacheAdjustment = &a
	previous := slices.Index(ordinarySlots[:], observation.choice.slot)
	candidate := slices.Index(ordinarySlots[:], d.ordinarySlot)
	if previous >= 0 {
		a.PreviousSlot = ordinarySlots[previous]
	}
	switch {
	case p.MinimumCachedTokens == 0 || p.DowngradeMargin == 0:
		a.Reason = "disabled by policy"
	case d.selectionSource != "automatic":
		a.Reason = "explicit or topic selection"
	case !d.sameTask:
		a.Reason = "no same-task evidence"
	case d.taskAdjustment != nil && d.taskAdjustment.Floors != [2]float64{}:
		a.Reason = "task escalation active"
	case previous < 0 || observation.threadID != s.thread.ID || observation.turn.ID != s.thread.lastTurnID:
		a.Reason = "no previous ordinary request on the active branch"
	case candidate < 0 || previous-candidate != 1:
		a.Reason = "no adjacent downgrade"
	default:
		a.Boundary = d.cuts[candidate]
	}
	if a.Reason != "" {
		return
	}

	binding := *s.bindings.inOrder()[previous]
	switch {
	case binding.ID != observation.choice.model || binding.Provider != s.thread.Provider ||
		binding.Provider != observation.choice.provider || binding.Provider != d.provider:
		a.Reason = "previous binding is no longer comparable"
	case !a.withinMargin(*d):
		a.Reason = "outside the downgrade margin"
	case observation.turn.Status != "completed":
		a.Reason = "previous turn did not complete successfully"
	case observation.turn.compacted:
		a.Reason = "previous turn compacted the context"
	case observation.turn.rerouted:
		a.Reason = "Codex rerouted the previous turn"
	case observation.turn.usageAt.IsZero() || observation.turn.usage == nil:
		a.Reason = "latest cached-input usage unknown"
	default:
		a.Reading = &cacheReading{Source: cacheSource, Tokens: observation.turn.usage.Cached, Age: now.Sub(observation.turn.usageAt)}
		a.applyReading(d, binding)
	}
}

func (a cacheAdjustment) withinMargin(d routeDecision) bool {
	return d.weight > 0 && d.routingScores()[0] >= a.Boundary-a.Margin
}

func (a *cacheAdjustment) applyReading(d *routeDecision, binding modelBinding) {
	switch {
	case a.Reading.Age < 0 || a.Reading.Age >= a.MaxAge:
		a.Reason = "cached-input usage is stale"
	case a.Reading.Tokens < int64(a.Minimum):
		a.Reason = "cached input below threshold"
	default:
		a.Reason = "retained the previous slot"
		d.rule, d.choice = "cache_retention", "adjacent_downgrade"
		d.bind(a.PreviousSlot, binding, "")
	}
}
