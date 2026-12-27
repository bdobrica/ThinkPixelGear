package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type localRubrics struct {
	cuts            [2]float64
	scope, followup rulePolicy
}

func bundledRubrics() (localRubrics, error) {
	var bundled struct {
		Router struct {
			Cuts []float64 `toml:"complexity_cuts"`
		} `toml:"router"`
		Rules []rulePolicy `toml:"rules"`
	}
	if err := toml.Unmarshal(defaultPolicy, &bundled); err != nil {
		return localRubrics{}, errors.New("invalid bundled routing policy")
	}
	cuts := bundled.Router.Cuts
	if len(cuts) != 2 || !(0 < cuts[0] && cuts[0] < cuts[1] && cuts[1] < 1) {
		return localRubrics{}, errors.New("invalid bundled complexity cuts")
	}
	rubrics := localRubrics{cuts: [2]float64(cuts)}
	for _, rule := range bundled.Rules {
		switch rule.ID {
		case "scope":
			rubrics.scope = rule
		case "followup":
			rubrics.followup = rule
		}
	}
	if !rubrics.scope.supports("one_known_edit", "specified_implementation", "open_investigation", "unclear") ||
		!rubrics.followup.supports("known_fix", "investigation", "unclear") {
		return localRubrics{}, errors.New("invalid bundled scope or follow-up rubric")
	}
	return rubrics, nil
}

func (r rulePolicy) supports(choices ...string) bool {
	if !(r.Weight > 0) || math.IsInf(r.Weight, 0) {
		return false
	}
	for _, choice := range choices {
		vector := r.Choices[choice]
		if len(vector) != 2 || !(0 <= vector[0] && vector[0] <= 1 && 0 <= vector[1] && vector[1] <= 1) {
			return false
		}
	}
	return true
}

type repoFacts struct {
	readme, plan, todo bool
}

func (d disclosureCheck) repoFacts() repoFacts {
	present := func(name string) bool {
		for _, root := range d.roots {
			if d.protects(filepath.Join(root, name)) {
				return false
			}
		}
		path := filepath.Join(d.roots[len(d.roots)-1], name)
		info, err := os.Lstat(path)
		return err == nil && info.Mode().IsRegular()
	}
	return repoFacts{readme: present("README.md"), plan: present("PLAN.md"), todo: present("TODO.md")}
}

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
	weight              float64
	scores              [2]float64
}

type routeDecision struct {
	id int
	routeChoice
	path            [2]ruleResult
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

const followupCondition = "same task with a prior turn"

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
	followup := prior.hasPriorTurn && continuationText.MatchString(text)
	next := taskState{hasPriorTurn: true}
	switch {
	case scope == "open_investigation" || unresolvedText.MatchString(text):
		next.resolution = openInvestigation
	case scope == "one_known_edit" || knownText.MatchString(text):
		next.resolution = knownFix
	case followup:
		next.resolution = prior.resolution
	}

	decision := routeDecision{
		cuts: r.cuts,
		path: [2]ruleResult{
			{id: r.scope.ID, weight: r.scope.Weight, choice: scope, scores: [2]float64(r.scope.Choices[scope])},
			{id: r.followup.ID, weight: r.followup.Weight},
		},
	}
	followupResult := &decision.path[1]
	decisiveRule, decisiveChoice := r.scope.ID, scope
	switch {
	case !prior.hasPriorTurn:
		followupResult.skipped = "no prior turn"
	case !followup:
		followupResult.skipped = "no same-task cue"
	default:
		choice := "unclear"
		switch next.resolution {
		case knownFix:
			choice = "known_fix"
		case openInvestigation:
			choice = "investigation"
		}
		followupResult.choice = choice
		followupResult.scores = [2]float64(r.followup.Choices[choice])
		if scope == "unclear" || (choice != "unclear" && r.followup.Weight >= r.scope.Weight) {
			decisiveRule, decisiveChoice = r.followup.ID, choice
		}
	}
	for _, step := range decision.path {
		if step.skipped != "" {
			continue
		}
		decision.weight += step.weight
		for i, score := range step.scores {
			decision.totals[i] += score * step.weight
		}
	}
	for i, total := range decision.totals {
		decision.scores[i] = total / decision.weight
	}
	complexity, reasoning := decision.scores[0], decision.scores[1]
	slot := 0
	switch {
	case complexity >= r.cuts[1]:
		slot = 2
	case complexity >= r.cuts[0]:
		slot = 1
	}
	binding := models.inOrder()[slot]
	effort := binding.DefaultReasoning
	if n := len(binding.ReasoningLevels); n > 0 {
		decision.effortIndex, decision.effortCount = min(n-1, int(reasoning*float64(n))), n
		effort = binding.ReasoningLevels[decision.effortIndex]
	}
	decision.routeChoice = routeChoice{slot: ordinarySlots[slot], provider: binding.Provider, model: binding.ID, effort: effort, rule: decisiveRule, choice: decisiveChoice}
	return decision, next
}
