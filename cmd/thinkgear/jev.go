package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
)

const (
	jevEndpoint      = "https://api.typesafe.ai/v1/systemone"
	jevCredential    = "TYPESAFE_API_KEY"
	hostedJevOrigin  = "https://jevtypesafeai.com"
	hostedJevURL     = hostedJevOrigin + "/api/v1/decide"
	hostedJevKey     = "JEV_API_KEY"
	jevBaseURLEnv    = "JEV_BASE_URL"
	jevMinConfidence = 0.5
)

type jevQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// Keep the wording fixed so that neither repository files nor custom policy
// prose can introduce additional fields into a classifier request.
var classifierQuestions = map[string]jevQuestion{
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

func jevDestination() (string, decisionCredential) {
	switch strings.TrimSpace(os.Getenv(jevBaseURLEnv)) {
	case "":
		return jevEndpoint, decisionCredential{"jev", "Direct Jev (TypeSafe)", jevCredential}
	case hostedJevOrigin, hostedJevOrigin + "/", hostedJevURL:
		return hostedJevURL, decisionCredential{"jev-hosted", "Hosted Jev", hostedJevKey}
	default:
		return "", decisionCredential{}
	}
}

func newJevEvaluation(ctx context.Context, p policy, path string, disclosure disclosureCheck, out io.Writer, client *http.Client, store string) *classifierEvaluation {
	jev := &classifierEvaluation{provider: "jev", ctx: ctx, client: client, preview: out, fields: p.Sharing.Jev.RemoteFields}
	switch {
	case !disclosure.allowsDecisionPolicy(path, p.source):
		jev.blocked = "Jev requires a trusted configuration outside the checkout"
	case len(jev.fields) == 0:
		jev.blocked = "no fields approved for Jev"
	default:
		endpoint, credential := jevDestination()
		if endpoint == "" {
			jev.blocked = "unsupported JEV_BASE_URL"
			break
		}
		jev.endpoint = endpoint
		jev.key, _ = credential.load(ctx, store)
		if jev.key == "" {
			jev.blocked = "Jev credential unavailable"
			if ctx.Err() != nil {
				jev.blocked = jev.contextReason()
			}
		}
	}
	return jev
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
	return &choiceJudgment{answer.Choice, probabilities, answer.Confidence}, ""
}
