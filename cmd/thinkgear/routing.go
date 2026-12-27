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
	fencedCodeBlock    = regexp.MustCompile("(?s)(?:```|~~~)[^\\n]*\\n.*?(?:```|~~~)")
	inlineCodeSpan     = regexp.MustCompile("`[^`\n]+`")
	quotedLiteralSpan  = regexp.MustCompile(`"[^"\n]{1,64}"|'[^'\n]{1,64}'`)
	cliFlagToken       = regexp.MustCompile(`(?:^|[\s(\[,=])--[a-z0-9][\w-]*`)
	investigationText  = regexp.MustCompile(`\b(?:investigate|debug|diagnose|trace|root cause|find out why)\b|(?:^|[.!?\n]\s*)(?:why|what causes)\b`)
	questionText       = regexp.MustCompile(`(?:^|[.!?\n]\s*)(?:why|how (?:does|do|is|are|can|could|should|would)|what (?:causes|happens|makes|is causing|could cause|explains|about|if)|where (?:is|are|does|do)|when (?:does|do|is)|is (?:this|there|it) (?:a |possible|safe|expected|why|causing)|could (?:this|there|it) be|can you explain)\b|\bexplain (?:why|how)\b`)
	politeEditQuestion = regexp.MustCompile(`^(?:can|could|would) you (?:please )?(?:add|change|create|edit|fix|implement|remove|rename|replace|update)\b`)
	uncertaintyText    = regexp.MustCompile(`\b(?:not sure|unsure|unclear|no idea|don['’]t know|doesn['’]t make sense|weird|unexpectedly|intermittent(?:ly)?|flaky|sometimes fails?|randomly|race condition|deadlock|memory leak|hangs?|freezes?|silently (?:fails?|ignored|drops?))\b`)
	diagnosticsText    = regexp.MustCompile(`(?m)\b(?:traceback \(most recent call last\)|goroutine \d+|exception in thread|stack trace|nil pointer dereference|segmentation fault|exit status [1-9]\d*)\b|\b(?:panic|runtimeerror|typeerror|referenceerror):|--- fail:|^\s*at\s+\S+.*:\d+|\bfile "[^"]+", line \d+`)
	designText         = regexp.MustCompile(`\b(?:architect(?:ure|ural)?|redesign|design(?:ing)?|trade-?offs?|propose|migration (?:plan|strategy)|state machine|protocol|contract|data model|schema change|api design|public api|concurrency model|locking strategy|abstraction|rfc|adr)\b`)
	crossComponentText = regexp.MustCompile(`\b(?:across (?:all |multiple |the )?(?:packages?|modules?|services?|components?|adapters?|layers?|files?|codebase|repo)|end[- ]to[- ]end|cross[- ](?:component|cutting|service|module|provider)|throughout the (?:codebase|repo|project)|both (?:the )?(?:[a-z]+\s+)?(?:client|frontend|cli|parser|backend|server|plugin|adapter|store|loader) and (?:the )?(?:[a-z]+\s+)?(?:server|backend|api|plugin|store|loader|ui|adapter|cli|client|frontend)|every (?:caller|adapter|handler|endpoint)|all (?:callers|adapters|handlers|endpoints))\b`)
	compatText         = regexp.MustCompile(`\b(?:backwards?[- ]?compatib(?:le|ility)|non[- ]breaking|without breaking|preserve (?:existing|old|legacy) (?:behavior|format|schema|api|configs?|records?)|legacy (?:format|configs?|records?|clients?|support)|keep (?:existing|old) (?:behavior|format|schema|api|configs?)|compatib(?:le|ility) with (?:existing|older|previous|v\d+))\b`)
	multiVerbClause    = regexp.MustCompile(`\b(?:and also|also|then|plus|as well as|while also|in addition(?: to)?|after that|separately|second(?:ly)?)\s+(?:add|apply|build|change|create|debug|design|diagnose|edit|explain|extract|fix|implement|investigate|look|migrate|refactor|redesign|remove|rename|replace|rewrite|split|trace|update)\b`)
	substantiveVerb    = regexp.MustCompile(`\b(?:add|build|create|design|extract|implement|investigate|migrate|refactor|redesign|rewrite|split)\b`)
	listItemLine       = regexp.MustCompile(`(?m)^\s*(?:[-*]|\d+[.)])\s+\S`)
	distinctFileToken  = regexp.MustCompile(`\b[\w./-]+\.(?:go|md|toml|json|ya?ml|py|js|jsx|ts|tsx|rs|sh|java|c|cpp|h|sql)\b`)
	editText           = regexp.MustCompile(`\b(?:add|apply|build|change|create|edit|extract|fix|implement|migrate|refactor|redesign|remove|rename|replace|rewrite|split|update)\b`)
	narrowText         = regexp.MustCompile(`\b(?:typo|misspelling|spelling mistake)\b`)
	replacementText    = regexp.MustCompile(`(?:["'\x60][^"'\x60]+["'\x60]|\b\d+(?:\.\d+)?)\s+(?:to|with)\s+(?:["'\x60][^"'\x60]+["'\x60]|(?:--[\w-]+\s+)?\d+\b)`)
	readmeText         = regexp.MustCompile(`\b(?:readme(?:\.md)?|documented flag)\b`)
	planText           = regexp.MustCompile(`\b(?:plan\.md|todo\.md|[a-z]+-\d{2,})\b`)
	targetText         = regexp.MustCompile(`\b[\w-]+\.(?:go|md|toml|json|ya?ml|py|js|ts|rs|sh)\b|--[a-z][\w-]*|\b(?:so that|must|acceptance criteria)\b`)
	continuationText   = regexp.MustCompile(`^(?:(?:please|now|then|also|and|next|ok(?:ay)?,?|thanks,?)\s+)*(?:continue|keep going|go ahead|proceed|try again|fix it|do it|what next|follow up|what about|how about|what if|check|try|handle|update|apply|verify)\b|\b(?:that (?:flag|issue|error|bug|change|fix|case|edge case|path|behavior|timeout|crash|failure|lock|config)|the (?:case|issue|cause|behavior|fix) (?:you|we) (?:found|identified)|still fail(?:s|ing)|same error|not quite|as well|too[.!?]?$)\b`)
	knownText          = regexp.MustCompile(confirmedFixPattern + `|\bthe (?:case|fix) (?:you|we) (?:found|identified)\b`)
	unresolvedText     = regexp.MustCompile(`\b(?:(?:cause|fix) is (?:still )?(?:unknown|unclear|unresolved)|still fail(?:s|ing)|same error)\b`)
	newObjectiveCue    = regexp.MustCompile(`^(?:(?:now )?(?:switch to|moving on to|separate(?:ly)?|unrelated|new task)|(?:add|build|create|implement) a new )\b`)
)

type promptSignals struct {
	rawLower                    string
	prose                       string
	requestsEdit                bool
	narrowEditCue               bool
	specifiedTarget             bool
	requestsInvestigation       bool
	asksQuestion                bool
	expressesUncertainty        bool
	knownFixCue                 bool
	unresolvedCauseCue          bool
	continuationCue             bool
	multipleObjectives          bool
	requiresDesign              bool
	crossComponentChange        bool
	backwardCompatibilityReq    bool
	containsDiagnostics         bool
	hasCodeBlock                bool
	multiline                   bool
	targetCountBucket           string
	lengthBucket                string
	newObjective                bool
}

func stripCodeAndFlags(text string) string {
	prose := fencedCodeBlock.ReplaceAllString(text, " ")
	prose = inlineCodeSpan.ReplaceAllString(prose, " ")
	prose = quotedLiteralSpan.ReplaceAllString(prose, " ")
	prose = cliFlagToken.ReplaceAllString(prose, " ")
	return strings.TrimSpace(prose)
}

func distinctTargetCount(text string) int {
	matches := distinctFileToken.FindAllString(text, -1)
	if len(matches) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		seen[m] = struct{}{}
	}
	return len(seen)
}

func extractPromptSignals(prompt string, repo repoFacts, correction, progress bool) promptSignals {
	raw := strings.TrimSpace(prompt)
	rawLower := strings.ToLower(raw)
	prose := stripCodeAndFlags(rawLower)

	hasCodeBlock := fencedCodeBlock.MatchString(rawLower)
	multiline := strings.Contains(raw, "\n")
	containsDiagnostics := diagnosticsText.MatchString(rawLower)
	requestsEdit := editText.MatchString(prose)
	narrowCue := narrowText.MatchString(prose) || repo.readme && readmeText.MatchString(prose) && replacementText.MatchString(rawLower)
	specifiedTarget := targetText.MatchString(rawLower) || (repo.plan || repo.todo) && planText.MatchString(rawLower)
	requestsInvestigation := investigationText.MatchString(prose)
	asksQuestion := !politeEditQuestion.MatchString(prose) && (questionText.MatchString(prose) || (!requestsEdit && strings.HasSuffix(prose, "?")))
	expressesUncertainty := uncertaintyText.MatchString(prose)
	knownFixCue := knownText.MatchString(prose)
	unresolvedCauseCue := unresolvedText.MatchString(prose)
	requiresDesign := designText.MatchString(prose)

	fileCount := distinctTargetCount(rawLower)
	targetCountBucket := "none"
	if fileCount == 1 {
		targetCountBucket = "single"
	} else if fileCount > 1 {
		targetCountBucket = "multiple"
	}
	crossComponentChange := crossComponentText.MatchString(prose) || fileCount >= 3
	backwardCompat := compatText.MatchString(prose)

	listItems := len(listItemLine.FindAllString(prose, -1))
	multipleObjectives := multiVerbClause.MatchString(prose) ||
		listItems >= 2 ||
		(narrowCue && (requiresDesign || crossComponentChange || backwardCompat || containsDiagnostics || requestsInvestigation || substantiveVerb.MatchString(prose)))

	newObjective := newObjectiveCue.MatchString(prose)
	continuationCue := !newObjective && (continuationText.MatchString(prose) || correction || progress)

	lengthBucket := "short"
	switch {
	case len(raw) > 600:
		lengthBucket = "long"
	case len(raw) >= 120:
		lengthBucket = "medium"
	}

	return promptSignals{
		rawLower:                 rawLower,
		prose:                    prose,
		requestsEdit:             requestsEdit,
		narrowEditCue:            narrowCue,
		specifiedTarget:          specifiedTarget,
		requestsInvestigation:    requestsInvestigation,
		asksQuestion:             asksQuestion,
		expressesUncertainty:     expressesUncertainty,
		knownFixCue:              knownFixCue,
		unresolvedCauseCue:       unresolvedCauseCue,
		continuationCue:          continuationCue,
		multipleObjectives:       multipleObjectives,
		requiresDesign:           requiresDesign,
		crossComponentChange:     crossComponentChange,
		backwardCompatibilityReq: backwardCompat,
		containsDiagnostics:      containsDiagnostics,
		hasCodeBlock:             hasCodeBlock,
		multiline:                multiline,
		targetCountBucket:        targetCountBucket,
		lengthBucket:             lengthBucket,
		newObjective:             newObjective,
	}
}

func scopeChoice(signals promptSignals) string {
	conflictingComplexity := signals.multipleObjectives || signals.requiresDesign ||
		signals.crossComponentChange || signals.backwardCompatibilityReq ||
		signals.containsDiagnostics || signals.expressesUncertainty
	switch {
	case signals.requestsInvestigation,
		signals.expressesUncertainty,
		signals.containsDiagnostics && !signals.knownFixCue,
		signals.asksQuestion && (!signals.requestsEdit || conflictingComplexity),
		signals.requiresDesign && (!signals.requestsEdit || signals.crossComponentChange || signals.backwardCompatibilityReq || signals.multipleObjectives):
		return "open_investigation"
	case !signals.requestsEdit:
		return "unclear"
	case signals.narrowEditCue && !conflictingComplexity:
		return "one_known_edit"
	case signals.specifiedTarget || conflictingComplexity:
		return "specified_implementation"
	default:
		return "unclear"
	}
}

func (r localRubrics) evaluate(prompt string, repo repoFacts, prior taskState, models ordinaryBindings) (routeDecision, taskState) {
	return r.evaluateWithClassifier(prompt, repo, prior, models, nil)
}

func (r localRubrics) evaluateWithClassifier(prompt string, repo repoFacts, prior taskState, models ordinaryBindings, evaluator *classifierEvaluation) (routeDecision, taskState) {
	prose := stripCodeAndFlags(strings.ToLower(strings.TrimSpace(prompt)))
	correction, progress := correctionCue.MatchString(prose), progressCue.MatchString(prose)
	signals := extractPromptSignals(prompt, repo, correction, progress)
	scope := scopeChoice(signals)
	sameTask := signals.continuationCue || (prior.hasPriorTurn && signals.containsDiagnostics && prior.resolution == openInvestigation)
	next := taskState{hasPriorTurn: true}
	adjustment := r.escalation.assess(prior, sameTask, correction, progress)
	next.pressure = adjustment.Pressure
	switch {
	case scope == "open_investigation" || signals.unresolvedCauseCue:
		next.resolution = openInvestigation
	case scope == "one_known_edit" || signals.knownFixCue:
		next.resolution = knownFix
	case prior.hasPriorTurn && (sameTask || (scope == "unclear" && !signals.newObjective)):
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
			state[field] = classifierState(field, signals, repo, prior, sameTask)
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
