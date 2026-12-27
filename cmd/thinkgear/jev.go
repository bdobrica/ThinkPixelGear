package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	jevEndpoint      = "https://api.typesafe.ai/v1/systemone"
	jevCredential    = "TYPESAFE_API_KEY"
	hostedJevOrigin  = "https://jevtypesafeai.com"
	hostedJevURL     = hostedJevOrigin + "/api/v1/decide"
	hostedJevKey     = "JEV_API_KEY"
	jevBaseURLEnv    = "JEV_BASE_URL"
	jevResponseLimit = 64 << 10
	jevMinConfidence = 0.5
)

var jevHTTPClient = &http.Client{
	Transport: &http.Transport{ForceAttemptHTTP2: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type jevQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// Keep the wording fixed so that neither repository files nor custom policy
// prose can introduce additional fields into a classifier request.
var jevQuestions = map[string]jevQuestion{
	"scope": {"choice", "What kind of change or investigation is required?", map[string]string{
		"one_known_edit":           "One narrow edit with a clear target and known behavior.",
		"specified_implementation": "A defined change with a target or acceptance criterion that needs implementation.",
		"open_investigation":       "The cause, affected area, or solution is unresolved and needs investigation.",
		"unclear":                  "The available evidence does not distinguish the scope.",
	}},
	"followup": {"choice", "Is the next step a known fix or an investigation?", map[string]string{
		"known_fix":     "The previous task context or current request establishes the next mechanical change.",
		"investigation": "An unresolved cause, recurring error, or explicitly requested investigation remains.",
		"unclear":       "The available evidence does not establish the next step.",
	}},
	"bootstrap": {"choice", "Does the available plan settle the design and name the next testable change?", map[string]string{
		"actionable":     "There is evidence of both a defined design and an observable acceptance check.",
		"design_missing": "The design or observable acceptance check is missing.",
	}},
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     map[string]any         `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevAnswer struct {
	Type          string              `json:"type"`
	Choice        string              `json:"choice"`
	Probabilities map[string]*float64 `json:"probabilities"`
	Confidence    *float64            `json:"confidence"`
}

type choiceJudgment struct {
	choice        string
	probabilities map[string]float64
	confidence    float64
}

type jevEvaluation struct {
	ctx      context.Context
	client   *http.Client
	preview  io.Writer
	fields   []string
	endpoint string
	key      string
	blocked  string
	err      error
	calls    int
	elapsed  time.Duration
}

// All questions in a batch see its entire state. Group only eligible rules
// with identical required fields after checking each rule's permissions.
func (jev *jevEvaluation) evaluateWave(rules []localRule, wave []int, path []ruleResult, stateValue func(string) any) {
	batches := make(map[string]jevRequest)
	var order []string
	for _, i := range wave {
		rule, step := rules[i], &path[i]
		if !rule.configured || step.skipped != "" {
			continue
		}
		if jev.blocked != "" {
			step.classifierFallback = jev.blocked
			continue
		}
		if field := rule.missingJevField(jev.fields); field != "" {
			step.classifierFallback = "Jev field not approved · " + field
			continue
		}
		fields := slices.Clone(rule.inputs)
		slices.Sort(fields)
		key := strings.Join(fields, ",")
		batch, exists := batches[key]
		if !exists {
			batch = jevRequest{
				Model: "jev-latest", State: make(map[string]any, len(fields)),
				Questions: make(map[string]jevQuestion),
			}
			for _, field := range fields {
				value := stateValue(field)
				if value == nil {
					step.classifierFallback = "Jev field unavailable · " + field
					break
				}
				batch.State[field] = value
			}
			if step.classifierFallback != "" {
				continue
			}
			batches[key] = batch
			order = append(order, key)
		}
		batch.Questions[rule.id] = jevQuestions[rule.id]
	}
	for _, key := range order {
		if jev.err != nil {
			return
		}
		batch := batches[key]
		var answers map[string]json.RawMessage
		var elapsed time.Duration
		if jev.blocked == "" {
			start := time.Now()
			answers, jev.blocked = jev.ask(batch)
			elapsed = time.Since(start)
		}
		for _, i := range wave {
			step := &path[i]
			if _, ok := batch.Questions[step.id]; !ok {
				continue
			}
			step.elapsed += elapsed
			if jev.blocked != "" {
				step.classifierFallback = jev.blocked
			} else {
				step.judgment, step.classifierFallback = readJevChoice(answers[step.id], step.id)
			}
		}
	}
}

func (r localRule) missingJevField(allowed []string) string {
	for _, field := range r.inputs {
		if !slices.Contains(allowed, field) {
			return field
		}
	}
	return ""
}

func newJevEvaluation(ctx context.Context, p policy, path string, disclosure disclosureCheck, out io.Writer, client *http.Client) *jevEvaluation {
	jev := &jevEvaluation{ctx: ctx, client: client, preview: out, fields: p.Sharing.Jev.RemoteFields}
	switch {
	case !disclosure.allowsDecisionPolicy(path, p.source):
		jev.blocked = "Jev requires a trusted configuration outside the checkout"
	case len(jev.fields) == 0:
		jev.blocked = "no fields approved for Jev"
	default:
		switch strings.TrimSpace(os.Getenv(jevBaseURLEnv)) {
		case "":
			jev.endpoint, jev.key = jevEndpoint, os.Getenv(jevCredential)
		case hostedJevOrigin, hostedJevOrigin + "/", hostedJevURL:
			jev.endpoint, jev.key = hostedJevURL, os.Getenv(hostedJevKey)
		default:
			jev.blocked = "unsupported JEV_BASE_URL"
		}
		if jev.blocked == "" && strings.TrimSpace(jev.key) == "" {
			jev.blocked = "Jev credential unavailable"
		}
	}
	return jev
}

func (d disclosureCheck) allowsDecisionPolicy(path string, source []byte) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, root := range d.roots {
		for _, name := range []string{path, resolved} {
			rel, err := filepath.Rel(root, name)
			if err == nil && filepath.IsLocal(rel) {
				return false
			}
		}
	}
	// Verify the approved bytes against the resolved path as well, so a
	// change during policy loading cannot enable a classifier for this turn.
	data, err := os.ReadFile(resolved)
	return err == nil && bytes.Equal(data, source)
}

// Build only fixed, coarse facts. No token, file name, path, user-authored
// wording or assistant output from the task is copied into classifier state.
func jevState(field, text string, repo repoFacts, prior taskState, sameTask bool) any {
	switch field {
	case "prompt_summary":
		facts := map[string]bool{
			"requests_edit":          editText.MatchString(text),
			"narrow_edit_cue":        narrowText.MatchString(text) || repo.readme && readmeText.MatchString(text) && replacementText.MatchString(text),
			"specified_target":       targetText.MatchString(text) || (repo.plan || repo.todo) && planText.MatchString(text),
			"requests_investigation": investigationText.MatchString(text),
			"known_fix_cue":          knownText.MatchString(text),
			"unresolved_cause_cue":   unresolvedText.MatchString(text),
			"continuation_cue":       sameTask,
		}
		for _, present := range facts {
			if present {
				return facts
			}
		}
	case "repo_profile":
		if !repo.profileMissing {
			return map[string]bool{"is_new": repo.isNew}
		}
	case "task_state":
		resolution := "unknown"
		if sameTask && prior.hasPriorTurn {
			switch prior.resolution {
			case knownFix:
				resolution = "known fix"
			case openInvestigation:
				resolution = "open investigation"
			}
		}
		return map[string]any{"same_task": sameTask, "has_prior_turn": prior.hasPriorTurn, "prior_resolution": resolution}
	case "specification_summary":
		if repo.specification != nil {
			if evidence := repo.specification(); evidence.readable {
				return map[string]bool{"has_design": evidence.design, "has_acceptance_check": evidence.test}
			}
		}
	}
	return nil
}

func (jev *jevEvaluation) ask(request jevRequest) (map[string]json.RawMessage, string) {
	if jev.ctx.Err() != nil {
		return nil, jevContextReason(jev.ctx)
	}
	// Preview the exact state and question IDs before constructing the
	// authenticated request. The TOML allowlist supplies field permission.
	state, err := json.Marshal(request.State)
	if err != nil {
		return nil, "could not encode Jev state"
	}
	_, jev.err = fmt.Fprintf(jev.preview, "Jev disclosure preview · %s · rules %s\n  State %s\n",
		jev.endpoint, strings.Join(slices.Sorted(maps.Keys(request.Questions)), ", "), state)
	if jev.err != nil {
		return nil, "could not show Jev disclosure preview"
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, "could not encode Jev request"
	}
	req, err := http.NewRequestWithContext(jev.ctx, http.MethodPost, jev.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "could not prepare Jev request"
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+jev.key)
	req.Header.Set("Content-Type", "application/json")
	if jev.ctx.Err() != nil {
		return nil, jevContextReason(jev.ctx)
	}
	start := time.Now()
	jev.calls++
	defer func() { jev.elapsed += time.Since(start) }()
	response, err := jev.client.Do(req)
	if err != nil {
		if jev.ctx.Err() != nil {
			return nil, jevContextReason(jev.ctx)
		}
		return nil, "Jev request failed"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, "Jev rejected the credential"
	default:
		return nil, "Jev declined the request"
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, jevResponseLimit+1))
	if jev.ctx.Err() != nil {
		return nil, jevContextReason(jev.ctx)
	}
	var result struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if err != nil || len(data) > jevResponseLimit || json.Unmarshal(data, &result) != nil || result.Answers == nil {
		return nil, "invalid Jev response"
	}
	return result.Answers, ""
}

func jevContextReason(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "Jev deadline exceeded"
	}
	return "Jev request canceled"
}

func readJevChoice(data json.RawMessage, ruleID string) (*choiceJudgment, string) {
	const invalid = "invalid Jev judgment"
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil, "Jev judgment missing"
	}
	var answer jevAnswer
	if json.Unmarshal(data, &answer) != nil {
		return nil, invalid
	}
	if answer.Type == "refusal" {
		return nil, "Jev declined the judgment"
	}
	labels := localRuleSpecs[ruleID].choices
	if answer.Type != "choice" ||
		len(answer.Probabilities) != len(labels) || !slices.Contains(labels, answer.Choice) ||
		answer.Confidence == nil || !validScore(*answer.Confidence) {
		return nil, invalid
	}
	winner := answer.Probabilities[answer.Choice]
	if winner == nil {
		return nil, invalid
	}
	var mass float64
	for _, label := range labels {
		p := answer.Probabilities[label]
		if p == nil || !validScore(*p) || *p > *winner {
			return nil, invalid
		}
		mass += *p
	}
	// Permit rounding noise and normalize once before applying the vectors.
	if math.Abs(mass-1) > 1e-6 {
		return nil, invalid
	}
	if *answer.Confidence < jevMinConfidence {
		return nil, fmt.Sprintf("Jev confidence %g below %g", *answer.Confidence, jevMinConfidence)
	}
	probabilities := make(map[string]float64, len(labels))
	for _, label := range labels {
		probabilities[label] = *answer.Probabilities[label] / mass
	}
	return &choiceJudgment{answer.Choice, probabilities, *answer.Confidence}, ""
}
