package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type localRule struct {
	id      string
	weight  float64
	choices map[string][2]float64
}

type localRubrics struct {
	cuts            [2]float64
	scope, followup localRule
}

func compileLocalRubrics(cuts [2]float64, rules map[string]rulePolicy) (localRubrics, error) {
	scope, err := compileLocalRule(rules, "scope", "one_known_edit", "specified_implementation", "open_investigation", "unclear")
	if err != nil {
		return localRubrics{}, err
	}
	followup, err := compileLocalRule(rules, "followup", "known_fix", "investigation", "unclear")
	if err != nil {
		return localRubrics{}, err
	}
	if math.IsInf(scope.weight+followup.weight, 0) {
		return localRubrics{}, errors.New("scope and followup weights must have a finite sum")
	}
	return localRubrics{cuts: cuts, scope: scope, followup: followup}, nil
}

func compileLocalRule(rules map[string]rulePolicy, id string, labels ...string) (localRule, error) {
	rule, ok := rules[id]
	if !ok {
		return localRule{}, fmt.Errorf("rules must include %s", id)
	}
	result := localRule{id: id, weight: rule.Weight, choices: make(map[string][2]float64, len(labels))}
	for _, label := range labels {
		vector := rule.Choices[label]
		if len(vector) < 2 || len(vector) == 3 && vector[2] > 0 {
			return localRule{}, fmt.Errorf("rules.%s.choices must include an ordinary vector for %s", id, label)
		}
		result.choices[label] = [2]float64{vector[0], vector[1]}
	}
	return result, nil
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
			{id: r.scope.id, weight: r.scope.weight, choice: scope, scores: r.scope.choices[scope]},
			{id: r.followup.id, weight: r.followup.weight},
		},
	}
	followupResult := &decision.path[1]
	decisiveRule, decisiveChoice := r.scope.id, scope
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
		followupResult.scores = r.followup.choices[choice]
		if scope == "unclear" || (choice != "unclear" && r.followup.weight >= r.scope.weight) {
			decisiveRule, decisiveChoice = r.followup.id, choice
		}
	}
	decision.routeChoice = routeChoice{rule: decisiveRule, choice: decisiveChoice}
	decision.selectModel(models)
	return decision, next
}

func (d *routeDecision) selectModel(models ordinaryBindings) {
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
	slot := 0
	switch {
	case complexity >= d.cuts[1]:
		slot = 2
	case complexity >= d.cuts[0]:
		slot = 1
	}
	binding := models.inOrder()[slot]
	effort := binding.DefaultReasoning
	if n := len(binding.ReasoningLevels); n > 0 {
		d.effortIndex, d.effortCount = min(n-1, int(reasoning*float64(n))), n
		effort = binding.ReasoningLevels[d.effortIndex]
	}
	d.slot, d.provider, d.model, d.effort = ordinarySlots[slot], binding.Provider, binding.ID, effort
}
