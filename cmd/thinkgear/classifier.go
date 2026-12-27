package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const classifierResponseLimit = 64 << 10

var classifierHTTPClient = &http.Client{
	Transport: &http.Transport{ForceAttemptHTTP2: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type classifierBatch struct {
	State map[string]any
	Rules []string
}

func classifierName(provider string) string {
	if provider == "openai" {
		return "OpenAI Decisions"
	}
	return "Jev"
}

type choiceJudgment struct {
	choice        string
	probabilities map[string]float64
	confidence    *float64
}

type classifierEvaluation struct {
	provider string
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
func (e *classifierEvaluation) evaluateWave(rules []localRule, wave []int, path []ruleResult, stateValue func(string) any) {
	batches := make(map[string]classifierBatch)
	service := classifierName(e.provider)
	var order []string
	for _, i := range wave {
		rule, step := rules[i], &path[i]
		if !rule.configured || step.skipped != "" {
			continue
		}
		if e.blocked != "" {
			step.classifierFallback = e.blocked
			continue
		}
		if field := rule.missingRemoteField(e.fields); field != "" {
			step.classifierFallback = service + " field not approved · " + field
			continue
		}
		fields := slices.Clone(rule.inputs)
		slices.Sort(fields)
		key := strings.Join(fields, ",")
		batch, exists := batches[key]
		if !exists {
			batch.State = make(map[string]any, len(fields))
			for _, field := range fields {
				value := stateValue(field)
				if value == nil {
					step.classifierFallback = service + " field unavailable · " + field
					break
				}
				batch.State[field] = value
			}
			if step.classifierFallback != "" {
				continue
			}
			order = append(order, key)
		}
		batch.Rules = append(batch.Rules, rule.id)
		batches[key] = batch
	}
	for _, key := range order {
		if e.err != nil {
			return
		}
		batch := batches[key]
		var answers map[string]json.RawMessage
		var elapsed time.Duration
		if e.blocked == "" {
			start := time.Now()
			answers, e.blocked = e.ask(batch)
			elapsed = time.Since(start)
		}
		for _, i := range wave {
			step := &path[i]
			if !slices.Contains(batch.Rules, step.id) {
				continue
			}
			step.elapsed += elapsed
			if e.blocked != "" {
				step.classifierFallback = e.blocked
			} else if e.provider == "openai" {
				step.judgment, step.classifierFallback = readOpenAIJudgment(answers[step.id], step.id)
			} else {
				step.judgment, step.classifierFallback = readJevChoice(answers[step.id], step.id)
			}
		}
	}
}

func (r localRule) missingRemoteField(allowed []string) string {
	for _, field := range r.inputs {
		if !slices.Contains(allowed, field) {
			return field
		}
	}
	return ""
}

func (d disclosureCheck) allowsDecisionPolicy(path string, source []byte) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if !d.outsideCheckout(path, resolved) {
		return false
	}
	// Verify the approved bytes against the resolved path as well, so a
	// change during policy loading cannot enable a classifier for this turn.
	data, err := os.ReadFile(resolved)
	return err == nil && bytes.Equal(data, source)
}

func (d disclosureCheck) outsideCheckout(names ...string) bool {
	for _, root := range d.roots {
		for _, name := range names {
			rel, err := filepath.Rel(root, name)
			if err == nil && filepath.IsLocal(rel) {
				return false
			}
		}
	}
	return true
}

// Build only fixed, coarse facts. No token, file name, path, user-authored
// wording or assistant output from the task is copied into classifier state.
func classifierState(field string, signals promptSignals, repo repoFacts, prior taskState, sameTask bool) any {
	switch field {
	case "prompt_summary":
		if signals.rawLower == "" {
			return nil
		}
		return map[string]any{
			"requests_edit":                   signals.requestsEdit,
			"narrow_edit_cue":                 signals.narrowEditCue,
			"specified_target":                signals.specifiedTarget,
			"requests_investigation":          signals.requestsInvestigation,
			"asks_question":                   signals.asksQuestion,
			"expresses_uncertainty":           signals.expressesUncertainty,
			"known_fix_cue":                   signals.knownFixCue,
			"unresolved_cause_cue":            signals.unresolvedCauseCue,
			"continuation_cue":                sameTask,
			"multiple_objectives":             signals.multipleObjectives,
			"requires_design":                 signals.requiresDesign,
			"cross_component_change":          signals.crossComponentChange,
			"backward_compatibility_required": signals.backwardCompatibilityReq,
			"contains_diagnostics":            signals.containsDiagnostics,
			"has_code_block":                  signals.hasCodeBlock,
			"multiline":                       signals.multiline,
			"target_count":                    signals.targetCountBucket,
			"length_bucket":                   signals.lengthBucket,
		}
	case "repo_profile":
		if !repo.profileMissing {
			return map[string]bool{"is_new": repo.isNew}
		}
	case "task_state":
		resolution := "unknown"
		if prior.hasPriorTurn && (sameTask || !signals.newObjective) {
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

func (e *classifierEvaluation) ask(batch classifierBatch) (map[string]json.RawMessage, string) {
	service := classifierName(e.provider)
	if e.ctx.Err() != nil {
		return nil, e.contextReason()
	}
	// Preview the exact state and question IDs before constructing the
	// authenticated request. The TOML allowlist supplies field permission.
	slices.Sort(batch.Rules)
	state, err := json.Marshal(batch.State)
	if err != nil {
		return nil, "could not encode " + service + " state"
	}
	_, e.err = fmt.Fprintf(e.preview, "%s disclosure preview · %s · rules %s\n  State %s\n", service,
		e.endpoint, strings.Join(batch.Rules, ", "), state)
	if e.err != nil {
		return nil, "could not show " + service + " disclosure preview"
	}
	var request any
	if e.provider == "openai" {
		request = newOpenAIRequest(string(state), batch.Rules)
	} else {
		questions := make(map[string]jevQuestion, len(batch.Rules))
		for _, id := range batch.Rules {
			questions[id] = classifierQuestions[id]
		}
		request = jevRequest{Model: "jev-latest", State: batch.State, Questions: questions}
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, "could not encode " + service + " request"
	}
	req, err := http.NewRequestWithContext(e.ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "could not prepare " + service + " request"
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+e.key)
	req.Header.Set("Content-Type", "application/json")
	if e.ctx.Err() != nil {
		return nil, e.contextReason()
	}
	start := time.Now()
	e.calls++
	defer func() { e.elapsed += time.Since(start) }()
	response, err := e.client.Do(req)
	if err != nil {
		if e.ctx.Err() != nil {
			return nil, e.contextReason()
		}
		return nil, service + " request failed"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, service + " rejected the credential"
	default:
		return nil, service + " declined the request"
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, classifierResponseLimit+1))
	if e.ctx.Err() != nil {
		return nil, e.contextReason()
	}
	if err != nil || len(data) > classifierResponseLimit {
		return nil, "invalid " + service + " response"
	}
	if e.provider == "openai" {
		return openAIAnswers(data, batch.Rules)
	}
	var result struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if json.Unmarshal(data, &result) != nil || result.Answers == nil {
		return nil, "invalid Jev response"
	}
	return result.Answers, ""
}

func (e *classifierEvaluation) contextReason() string {
	if errors.Is(e.ctx.Err(), context.DeadlineExceeded) {
		return classifierName(e.provider) + " deadline exceeded"
	}
	return classifierName(e.provider) + " request canceled"
}
