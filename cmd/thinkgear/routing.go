package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

type taskResolution uint8

const (
	resolutionUnknown taskResolution = iota
	knownFix
	openInvestigation
)

type taskState struct {
	hasPriorTurn bool
	resolution   taskResolution
}

type routeChoice struct {
	slot, provider, model, effort string
	rule, choice                  string
}

type ruleResult struct {
	id, choice, skipped string
	evidence            string
	needs               []string
	when                string
	weight              float64
	scores              [2]float64
}

type routeDecision struct {
	id int
	routeChoice
	path            []ruleResult
	cuts            [2]float64
	totals          [2]float64
	weight          float64
	scores          [2]float64
	effortIndex     int
	effortCount     int
	dispatch        string
	configured      modelSettings
	settingsChanged bool
	turn            hostTurn
}

func (r routeChoice) String() string {
	return fmt.Sprintf("%s slot · %s · %s effort (%s · %s)", r.slot, r.model, r.effort, r.rule, r.choice)
}

var (
	investigationText = regexp.MustCompile(`\b(?:investigate|debug|diagnose|trace|find out why)\b|(?:^|[.!?]\s+)(?:why|what causes)\b`)
	editText          = regexp.MustCompile(`\b(?:add|build|change|create|edit|fix|implement|remove|rename|replace|update)\b`)
	narrowText        = regexp.MustCompile(`\b(?:typo|misspelling|spelling mistake)\b`)
	replacementText   = regexp.MustCompile(`(?:["'\x60][^"'\x60]+["'\x60]|\b\d+(?:\.\d+)?)\s+(?:to|with)\s+(?:["'\x60][^"'\x60]+["'\x60]|\d+\b)`)
	readmeText        = regexp.MustCompile(`\b(?:readme(?:\.md)?|documented flag)\b`)
	planText          = regexp.MustCompile(`\b(?:plan\.md|todo\.md|[a-z]+-\d{2,})\b`)
	targetText        = regexp.MustCompile(`\b[\w-]+\.(?:go|md|toml|json|ya?ml|py|js|ts|rs|sh)\b|--[a-z][\w-]*|\b(?:so that|must|acceptance criteria)\b`)
	continuationText  = regexp.MustCompile(`^(?:(?:please|now|then|also|and)\s+)*(?:continue|keep going|try again|fix it|do it|what next|follow up)\b|\b(?:that (?:flag|issue|error|bug|change|fix)|the (?:case|issue|cause|behavior|fix) (?:you|we) (?:found|identified)|still fail(?:s|ing)|same error)\b`)
	knownText         = regexp.MustCompile(`^(?:(?:the (?:cause|fix) is (?:known|confirmed))|(?:(?:we|i) (?:found|confirmed|identified) the (?:cause|fix)))\b|\bthe (?:case|fix) (?:you|we) (?:found|identified)\b`)
	unresolvedText    = regexp.MustCompile(`\b(?:(?:cause|fix) is (?:still )?(?:unknown|unclear|unresolved)|still fail(?:s|ing)|same error)\b`)
)

func scopeChoice(text string, repo repoFacts) string {
	switch {
	case investigationText.MatchString(text):
		return "open_investigation"
	case !editText.MatchString(text):
		return "unclear"
	case narrowText.MatchString(text), repo.readme && readmeText.MatchString(text) && replacementText.MatchString(text):
		return "one_known_edit"
	case targetText.MatchString(text), (repo.plan || repo.todo) && planText.MatchString(text):
		return "specified_implementation"
	default:
		return "unclear"
	}
}

func (r localRubrics) evaluate(prompt string, repo repoFacts, prior taskState, models ordinaryBindings) (routeDecision, taskState) {
	text := strings.ToLower(strings.TrimSpace(prompt))
	scope := scopeChoice(text, repo)
	sameTask := continuationText.MatchString(text)
	next := taskState{hasPriorTurn: true}
	switch {
	case scope == "open_investigation" || unresolvedText.MatchString(text):
		next.resolution = openInvestigation
	case scope == "one_known_edit" || knownText.MatchString(text):
		next.resolution = knownFix
	case sameTask && prior.hasPriorTurn:
		next.resolution = prior.resolution
	}

	facts := map[string]any{
		"task.same_task": sameTask, "task.has_prior_turn": prior.hasPriorTurn,
	}
	if !repo.profileMissing {
		facts["repo.is_new"] = repo.isNew
	}
	decision := routeDecision{cuts: r.cuts, path: make([]ruleResult, 0, len(r.rules))}
	var decisive ruleResult
	for _, rule := range r.rules {
		step := ruleResult{id: rule.id, needs: rule.needs, when: rule.when, weight: rule.weight}
		step.skipped = rule.skipReason(facts, repo, prior)
		if step.skipped != "" {
			decision.path = append(decision.path, step)
			continue
		}
		switch rule.id {
		case "scope":
			step.choice = scope
		case "followup":
			step.choice = "unclear"
			switch next.resolution {
			case knownFix:
				step.choice = "known_fix"
			case openInvestigation:
				step.choice = "investigation"
			}
		case "bootstrap":
			step.choice, step.evidence = repo.bootstrapChoice()
		}
		step.scores = rule.choices[step.choice]
		facts[rule.id+".choice"] = step.choice
		decision.path = append(decision.path, step)
		if decisive.id == "" || step.choice != "unclear" &&
			(decisive.choice == "unclear" || step.weight >= decisive.weight) {
			decisive = step
		}
	}
	decision.routeChoice = routeChoice{rule: decisive.id, choice: decisive.choice}
	decision.selectModel(models, r.defaultSlot)
	return decision, next
}

func (r localRule) skipReason(facts map[string]any, repo repoFacts, prior taskState) string {
	for _, dep := range r.needs {
		if _, ok := facts[dep+".choice"]; !ok {
			return "missing decision from " + dep
		}
	}
	if r.condition == nil {
		return ""
	}
	value, _, err := r.condition.Eval(facts)
	if err != nil {
		return "condition input unavailable"
	}
	if value.Value() == true {
		return ""
	}
	if r.defaultCondition {
		switch r.id {
		case "followup":
			if !prior.hasPriorTurn {
				return "no prior turn"
			}
			return "no same-task cue"
		case "bootstrap":
			if !repo.isNew && !repo.profileMissing {
				return "repository is established"
			}
			return "scope is one known edit"
		}
	}
	return "condition is false"
}

func (d *routeDecision) selectModel(models ordinaryBindings, defaultSlot int) {
	for _, step := range d.path {
		if step.skipped != "" {
			continue
		}
		priorWeight := d.weight
		d.weight += step.weight
		fraction := min(step.weight, priorWeight) / d.weight
		for i, score := range step.scores {
			d.totals[i] += score * step.weight
			// A running weighted mean keeps a single score, or matching
			// scores at a cut point, unchanged even with fractional weights.
			base, other := d.scores[i], score
			if step.weight > priorWeight {
				base, other = other, base
			}
			d.scores[i] = math.FMA(fraction, other-base, base)
		}
	}
	complexity, reasoning := d.scores[0], d.scores[1]
	slot := defaultSlot
	switch {
	case d.weight == 0:
		d.rule, d.choice = "router", "default_slot"
	case complexity >= d.cuts[1]:
		slot = 2
	case complexity >= d.cuts[0]:
		slot = 1
	default:
		slot = 0
	}
	binding := models.inOrder()[slot]
	effort := binding.DefaultReasoning
	if n := len(binding.ReasoningLevels); d.weight > 0 && n > 0 {
		d.effortIndex, d.effortCount = min(n-1, int(reasoning*float64(n))), n
		effort = binding.ReasoningLevels[d.effortIndex]
	}
	d.slot, d.provider, d.model, d.effort = ordinarySlots[slot], binding.Provider, binding.ID, effort
}
