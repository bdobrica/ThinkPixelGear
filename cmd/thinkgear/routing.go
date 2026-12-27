package main

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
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
	pressure     taskPressure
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
	sensitivity         *float64
	judgment            *choiceJudgment
	classifierFallback  string
	elapsed             time.Duration
}

type routeDecision struct {
	id int
	routeChoice
	path                []ruleResult
	cuts                [2]float64
	totals              [2]float64
	weight              float64
	scores              [2]float64
	ordinarySlot        string
	selectionSource     string
	fallback            string
	topicThreshold      *float64
	topicResult         ruleResult
	effortIndex         int
	effortCount         int
	effortPinned        bool
	providerChange      string
	providerHistoryMode string
	dispatch            string
	configured          modelSettings
	settingsStatus      string
	turn                hostTurn
	classifierProvider  string
	classifierCalls     int
	classifierTime      time.Duration
	recordedDispatch    string
	recordID            string
	historyGap          bool
	outcome             taskOutcome
	taskAdjustment      *taskAdjustment
	sameTask            bool
	cacheAdjustment     *cacheAdjustment
}

type topicPolicy struct {
	threshold float64
	phrases   *regexp.Regexp
}

func compileTopicPolicy(threshold float64, phrases []string) (*topicPolicy, error) {
	topic := &topicPolicy{threshold: threshold}
	if len(phrases) == 0 {
		return topic, nil
	}
	terms := make([]string, 0, len(phrases))
	for _, phrase := range phrases {
		normalized := strings.Join(strings.Fields(phrase), " ")
		if normalized == "" {
			return nil, errors.New("router.sensitive_phrases must contain nonempty phrases")
		}
		terms = append(terms, regexp.QuoteMeta(normalized))
	}
	pattern := `(?i)(?:^|[^\pL\pN_])(?:` + strings.Join(terms, "|") + `)(?:$|[^\pL\pN_])`
	var err error
	topic.phrases, err = regexp.Compile(pattern)
	if err != nil {
		return nil, errors.New("router.sensitive_phrases could not be compiled")
	}
	return topic, nil
}

func (r routeChoice) String() string {
	return fmt.Sprintf("%s slot · %s · %s effort (%s · %s)", r.slot, r.model, r.effort, r.rule, r.choice)
}

const confirmedFixPattern = `^(?:the (?:cause|fix) is (?:known|confirmed)|(?:we|i) (?:found|confirmed|identified) the (?:cause|fix))\b`

var (
	investigationText = regexp.MustCompile(`\b(?:investigate|debug|diagnose|trace|find out why)\b|(?:^|[.!?]\s+)(?:why|what causes)\b`)
	editText          = regexp.MustCompile(`\b(?:add|build|change|create|edit|fix|implement|remove|rename|replace|update)\b`)
	narrowText        = regexp.MustCompile(`\b(?:typo|misspelling|spelling mistake)\b`)
	replacementText   = regexp.MustCompile(`(?:["'\x60][^"'\x60]+["'\x60]|\b\d+(?:\.\d+)?)\s+(?:to|with)\s+(?:["'\x60][^"'\x60]+["'\x60]|(?:--[\w-]+\s+)?\d+\b)`)
	readmeText        = regexp.MustCompile(`\b(?:readme(?:\.md)?|documented flag)\b`)
	planText          = regexp.MustCompile(`\b(?:plan\.md|todo\.md|[a-z]+-\d{2,})\b`)
	targetText        = regexp.MustCompile(`\b[\w-]+\.(?:go|md|toml|json|ya?ml|py|js|ts|rs|sh)\b|--[a-z][\w-]*|\b(?:so that|must|acceptance criteria)\b`)
	continuationText  = regexp.MustCompile(`^(?:(?:please|now|then|also|and)\s+)*(?:continue|keep going|try again|fix it|do it|what next|follow up)\b|\b(?:that (?:flag|issue|error|bug|change|fix)|the (?:case|issue|cause|behavior|fix) (?:you|we) (?:found|identified)|still fail(?:s|ing)|same error)\b`)
	knownText         = regexp.MustCompile(confirmedFixPattern + `|\bthe (?:case|fix) (?:you|we) (?:found|identified)\b`)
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
	return r.evaluateWithClassifier(prompt, repo, prior, models, nil)
}

func (r localRubrics) evaluateWithClassifier(prompt string, repo repoFacts, prior taskState, models ordinaryBindings, evaluator *classifierEvaluation) (routeDecision, taskState) {
	text := strings.ToLower(strings.TrimSpace(prompt))
	scope := scopeChoice(text, repo)
	correction, progress := correctionCue.MatchString(text), progressCue.MatchString(text)
	sameTask := continuationText.MatchString(text) || correction || progress
	next := taskState{hasPriorTurn: true}
	adjustment := r.escalation.assess(prior, sameTask, correction, progress)
	next.pressure = adjustment.Pressure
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
	decision := routeDecision{cuts: r.cuts, path: make([]ruleResult, len(r.rules)), taskAdjustment: &adjustment, sameTask: sameTask && prior.hasPriorTurn}
	topicMatch := false
	if r.topic != nil {
		decision.topicThreshold = &r.topic.threshold
		topicMatch = r.topic.phrases != nil && r.topic.phrases.MatchString(strings.Join(strings.Fields(prompt), " "))
	}
	if repo.specification != nil {
		repo.specification = sync.OnceValue(repo.specification)
	}
	state := make(map[string]any)
	stateValue := func(field string) any {
		if _, ok := state[field]; !ok {
			state[field] = classifierState(field, text, repo, prior, sameTask)
		}
		return state[field]
	}
	for _, wave := range r.waves {
		for _, i := range wave {
			start := time.Now()
			rule := r.rules[i]
			decision.path[i] = ruleResult{
				id: rule.id, needs: rule.needs, when: rule.when, weight: rule.weight,
				skipped: rule.skipReason(facts, repo, prior),
			}
			decision.path[i].elapsed = time.Since(start)
		}
		if evaluator != nil {
			evaluator.evaluateWave(r.rules, wave, decision.path, stateValue)
		}
		for _, i := range wave {
			rule, step := r.rules[i], &decision.path[i]
			if step.skipped != "" {
				continue
			}
			start := time.Now()
			if step.judgment != nil {
				step.choice = step.judgment.choice
			} else {
				step.choice, step.evidence = localChoice(rule.id, scope, next, repo)
			}
			// Dependencies test the winning ordinary label before topic mapping.
			facts[rule.id+".choice"] = step.choice
			step.applyVectors(rule, topicMatch)
			step.elapsed += time.Since(start)
		}
	}
	if evaluator != nil {
		decision.classifierProvider = evaluator.provider
		decision.classifierCalls, decision.classifierTime = evaluator.calls, evaluator.elapsed
	}
	decision.selectModel(models, r.defaultSlot)
	return decision, next
}

func (d *routeDecision) rankRules() {
	var decisive ruleResult
	for _, step := range d.path {
		if step.skipped != "" {
			continue
		}
		if step.sensitivity != nil && (d.topicResult.sensitivity == nil ||
			*step.sensitivity > *d.topicResult.sensitivity) {
			d.topicResult = step
		}
		if decisive.id == "" || step.choice != "unclear" &&
			(decisive.choice == "unclear" || step.weight >= decisive.weight) {
			decisive = step
		}
	}
	d.rule, d.choice = decisive.id, decisive.choice
}

func localChoice(id, scope string, next taskState, repo repoFacts) (string, string) {
	switch id {
	case "scope":
		return scope, ""
	case "followup":
		switch next.resolution {
		case knownFix:
			return "known_fix", ""
		case openInvestigation:
			return "investigation", ""
		default:
			return "unclear", ""
		}
	default:
		return repo.bootstrapChoice()
	}
}

func (s *ruleResult) applyVectors(rule localRule, topicMatch bool) {
	mapped := func(label string) (string, [3]float64, bool) {
		alias := localRuleSpecs[rule.id].topicChoices[label]
		if vector, ok := rule.choices[alias]; topicMatch && ok {
			return alias, vector, true
		}
		return label, rule.choices[label], false
	}
	label, vector, topic := mapped(s.choice)
	s.choice = label
	if s.judgment == nil {
		s.scores = [2]float64{vector[0], vector[1]}
		if topic {
			s.sensitivity = &vector[2]
		}
		return
	}
	var sensitivity float64
	for _, label := range localRuleSpecs[rule.id].choices {
		probability := s.judgment.probabilities[label]
		_, vector, topic := mapped(label)
		s.scores[0] += probability * vector[0]
		s.scores[1] += probability * vector[1]
		if topic && probability > 0 {
			sensitivity += probability * vector[2]
			s.sensitivity = &sensitivity
		}
	}
	// Normalization can leave one last rounding error at an endpoint.
	s.scores[0], s.scores[1] = min(s.scores[0], 1), min(s.scores[1], 1)
	if s.sensitivity != nil {
		sensitivity = min(sensitivity, 1)
	}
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
	d.rankRules()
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
	adjusted := d.routingScores()
	complexity := adjusted[0]
	slot := defaultSlot
	switch {
	case d.weight == 0 && complexity == 0:
		d.rule, d.choice = "router", "default_slot"
	case complexity >= d.cuts[1]:
		slot = 2
	case complexity >= d.cuts[0]:
		slot = 1
	default:
		slot = 0
	}
	if adjusted != d.scores {
		d.rule, d.choice = "task_escalation", d.taskAdjustment.Reason
	}
	d.ordinarySlot, d.selectionSource = ordinarySlots[slot], "automatic"
	d.bind(d.ordinarySlot, *models.inOrder()[slot], "")
}

func (d routeDecision) routingScores() [2]float64 {
	scores := d.scores
	if d.taskAdjustment != nil {
		for i, floor := range d.taskAdjustment.Floors {
			scores[i] = max(scores[i], floor)
		}
	}
	return scores
}

func (d *routeDecision) bind(slot string, binding modelBinding, explicitEffort string) {
	d.effortIndex, d.effortCount = 0, 0
	d.effortPinned = explicitEffort != ""
	effort := binding.DefaultReasoning
	if explicitEffort != "" {
		effort = explicitEffort
	} else if n, score := len(binding.ReasoningLevels), d.routingScores()[1]; n > 0 && (d.weight > 0 || score > 0) {
		d.effortIndex, d.effortCount = min(n-1, int(score*float64(n))), n
		effort = binding.ReasoningLevels[d.effortIndex]
	}
	d.slot, d.provider, d.model, d.effort = slot, binding.Provider, binding.ID, effort
}
