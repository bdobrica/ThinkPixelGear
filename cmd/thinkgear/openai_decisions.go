package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
)

const (
	openAIDecisionsEndpoint = "https://api.openai.com/v1/decisions"
	openAIDecisionsModel    = "gpt-6-luna"
	openAICredential        = "THINKGEAR_OPENAI_API_KEY"
	openAIMinConfidence     = 0.5
)

type openAIQuestion struct {
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	Instructions string         `json:"instructions"`
	Choices      []openAIChoice `json:"choices,omitempty"`
	Levels       []openAILevel  `json:"levels,omitempty"`
}

type openAIChoice struct {
	Value       string `json:"value"`
	Description string `json:"description"`
}

type openAILevel struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type openAIRequest struct {
	Model     string           `json:"model"`
	Input     string           `json:"input"`
	Questions []openAIQuestion `json:"questions"`
}

// Score levels follow increasing reasoning burden. Keep the order stable
// because the wire response assigns zero-based indices to these labels.
var openAIFollowupLevels = [...]string{"known_fix", "unclear", "investigation"}

func newOpenAIRequest(input string, ids []string) openAIRequest {
	request := openAIRequest{Model: openAIDecisionsModel, Input: input}
	for _, id := range ids {
		rule := classifierQuestions[id]
		q := openAIQuestion{Name: id, Instructions: rule.Instructions}
		switch id {
		case "scope":
			q.Type = "choice"
			for _, label := range localRuleSpecs[id].choices {
				q.Choices = append(q.Choices, openAIChoice{label, rule.Criteria[label]})
			}
		case "followup":
			q.Type = "score"
			q.Instructions = "How much investigation does the next step require? Use the unclear level when the supplied evidence does not establish the next step."
			for _, label := range openAIFollowupLevels {
				q.Levels = append(q.Levels, openAILevel{label, rule.Criteria[label]})
			}
		case "bootstrap":
			q.Type = "predicate"
		}
		request.Questions = append(request.Questions, q)
	}
	return request
}

func newOpenAIEvaluation(ctx context.Context, p policy, path string, disclosure disclosureCheck, out io.Writer, client *http.Client) *classifierEvaluation {
	e := &classifierEvaluation{
		provider: "openai", ctx: ctx, client: client, preview: out,
		fields: p.Sharing.OpenAI.RemoteFields, endpoint: openAIDecisionsEndpoint,
	}
	switch {
	case !disclosure.allowsDecisionPolicy(path, p.source):
		e.blocked = "OpenAI Decisions requires a trusted configuration outside the checkout"
	case len(e.fields) == 0:
		e.blocked = "no fields approved for OpenAI Decisions"
	default:
		e.key, _ = loadOpenAICredential(ctx, decisionStore)
		if e.key == "" {
			e.blocked = "OpenAI Decisions credential unavailable"
			if ctx.Err() != nil {
				e.blocked = e.contextReason()
			}
		}
	}
	return e
}

func openAIAnswers(data []byte, ids []string) (map[string]json.RawMessage, string) {
	var result struct {
		Answers []json.RawMessage `json:"answers"`
	}
	if json.Unmarshal(data, &result) != nil || result.Answers == nil {
		return nil, "invalid OpenAI Decisions response"
	}
	answers := make(map[string]json.RawMessage, len(ids))
	for _, raw := range result.Answers {
		var answer struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &answer) != nil || !slices.Contains(ids, answer.Name) {
			continue
		}
		if _, duplicate := answers[answer.Name]; duplicate {
			// A repeated name is ambiguous, including when one answer is a refusal.
			answers[answer.Name] = json.RawMessage("{}")
			continue
		}
		answers[answer.Name] = raw
	}
	return answers, ""
}

func readOpenAIJudgment(data json.RawMessage, id string) (*choiceJudgment, string) {
	const invalid = "invalid OpenAI Decisions judgment"
	if len(data) == 0 {
		return nil, "OpenAI Decisions judgment missing"
	}
	var answer struct {
		Type          string   `json:"type"`
		Choice        string   `json:"choice"`
		Score         *float64 `json:"score"`
		Probability   *float64 `json:"probability"`
		Confidence    *float64 `json:"confidence"`
		Probabilities []struct {
			Value       json.RawMessage `json:"value"`
			Label       string          `json:"label"`
			Probability *float64        `json:"probability"`
		} `json:"probabilities"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return nil, invalid
	}
	if answer.Type == "refusal" {
		return nil, "OpenAI Decisions declined the judgment"
	}

	if id == "bootstrap" && answer.Type == "predicate" {
		if answer.Probability == nil || !validScore(*answer.Probability) {
			return nil, invalid
		}
		p := *answer.Probability
		winner := "design_missing"
		if p > 0.5 {
			winner = "actionable"
		}
		return &choiceJudgment{choice: winner, probabilities: map[string]float64{
			"actionable": p, "design_missing": 1 - p,
		}}, ""
	}
	score := id == "followup" && answer.Type == "score"
	choice := id == "scope" && answer.Type == "choice"
	if !score && !choice {
		return nil, invalid
	}
	labels := localRuleSpecs[id].choices
	if score {
		labels = openAIFollowupLevels[:]
	}
	if len(answer.Probabilities) != len(labels) || answer.Confidence == nil || !validScore(*answer.Confidence) {
		return nil, invalid
	}
	probabilities := make(map[string]float64, len(labels))
	var mass, mean float64
	for _, p := range answer.Probabilities {
		if p.Probability == nil || !validScore(*p.Probability) || bytes.Equal(p.Value, []byte("null")) {
			return nil, invalid
		}
		var label string
		if score {
			var index int
			if json.Unmarshal(p.Value, &index) != nil || index < 0 || index >= len(labels) || p.Label != labels[index] {
				return nil, invalid
			}
			label = labels[index]
			mean += float64(index) * *p.Probability
		} else if json.Unmarshal(p.Value, &label) != nil || !slices.Contains(labels, label) {
			return nil, invalid
		}
		if _, duplicate := probabilities[label]; duplicate {
			return nil, invalid
		}
		probabilities[label] = *p.Probability
		mass += *p.Probability
	}
	const tolerance = 1e-6
	if math.Abs(mass-1) > tolerance {
		return nil, invalid
	}
	winner := answer.Choice
	if score {
		if answer.Score == nil || *answer.Score < 0 || *answer.Score > float64(len(labels)-1) ||
			math.Abs(*answer.Score-mean/mass) > tolerance {
			return nil, invalid
		}
		winner = labels[0]
		for _, label := range labels[1:] {
			if probabilities[label] > probabilities[winner] {
				winner = label
			}
		}
	}
	if _, found := probabilities[winner]; !found {
		return nil, invalid
	}
	for _, label := range labels {
		if probabilities[label] > probabilities[winner]+tolerance*mass {
			return nil, invalid
		}
	}
	if *answer.Confidence < openAIMinConfidence {
		return nil, fmt.Sprintf("OpenAI Decisions confidence %g below %g", *answer.Confidence, openAIMinConfidence)
	}
	for _, label := range labels {
		probabilities[label] /= mass
	}
	return &choiceJudgment{winner, probabilities, answer.Confidence}, ""
}
