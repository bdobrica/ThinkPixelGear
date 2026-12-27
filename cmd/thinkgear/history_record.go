package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const decisionRecordVersion = 1

// Only these projections enter the journal. In particular, the live display
// strings for dispatch and provider changes can embed host-supplied values.
type decisionRecord struct {
	Version       int               `json:"version"`
	Session       string            `json:"session"`
	Number        int               `json:"number"`
	Policy        decisionPolicy    `json:"policy"`
	Steps         []decisionStep    `json:"steps"`
	Weight        float64           `json:"total_weight"`
	Totals        [2]float64        `json:"weighted_totals"`
	Scores        [2]float64        `json:"scores"`
	OrdinarySlot  string            `json:"ordinary_slot"`
	Slot          string            `json:"slot"`
	Source        string            `json:"selection_source"`
	Rule          string            `json:"decisive_rule"`
	Choice        string            `json:"decisive_choice"`
	Fallback      string            `json:"sensitive_fallback,omitempty"`
	Requested     decisionSettings  `json:"requested"`
	Configured    *decisionSettings `json:"configured,omitempty"`
	SettingsCheck string            `json:"settings_check,omitempty"`
	ProviderFrom  string            `json:"provider_from,omitempty"`
	HistoryMode   string            `json:"provider_history,omitempty"`
	Dispatch      string            `json:"dispatch"`
	AdmissionID   string            `json:"admission_id,omitempty"`
	TurnID        string            `json:"turn_id,omitempty"`
	TurnStatus    string            `json:"turn_status,omitempty"`
	Outcome       taskOutcome       `json:"outcome,omitempty"`
	Task          *taskAdjustment   `json:"task_escalation,omitempty"`
	Cache         *cacheAdjustment  `json:"cache_retention,omitempty"`
	Reroute       *modelReroute     `json:"observed_reroute,omitempty"`
	Usage         *turnUsage        `json:"usage,omitempty"`
	EffortIndex   int               `json:"effort_index"`
	EffortCount   int               `json:"effort_levels"`
	EffortPinned  bool              `json:"effort_pinned,omitempty"`
	JevCalls      int               `json:"jev_calls,omitempty"`
	JevElapsed    time.Duration     `json:"jev_elapsed_ns,omitempty"`
	OpenAICalls   int               `json:"openai_calls,omitempty"`
	OpenAIElapsed time.Duration     `json:"openai_elapsed_ns,omitempty"`
	Elapsed       time.Duration     `json:"elapsed_ns"`
	Evaluation    *turnEvaluation   `json:"evaluation,omitempty"`
}

// Optional measurements for ordinary launcher turns. Absence preserves
// the distinction between an older record and a measured zero.
type turnEvaluation struct {
	DecisionProvider string        `json:"decision_provider"`
	DecisionTime     time.Duration `json:"decision_ns"`
	Activity         *turnActivity `json:"activity,omitempty"`
	Quota            quotaReading  `json:"quota,omitzero"`
}

type taskOutcome string

const (
	outcomeAccepted  taskOutcome = "accepted"
	outcomeStuck     taskOutcome = "stuck"
	outcomeCorrected taskOutcome = "corrected"
	outcomeAbandoned taskOutcome = "abandoned"
)

func encodeDecisionRecord(record decisionRecord) ([]byte, error) {
	line, err := json.Marshal(record)
	if err != nil || len(line)+1 >= maxHistoryRecord {
		return nil, errHistoryFormat
	}
	return line, nil
}

func decodeDecisionRecord(line []byte) (decisionRecord, error) {
	var record decisionRecord
	if err := json.Unmarshal(line, &record); err != nil || record.Version != decisionRecordVersion ||
		record.Number < 1 || !historyLookupID.MatchString(record.id()) {
		return decisionRecord{}, errHistoryFormat
	}
	switch record.Outcome {
	case "", outcomeAccepted, outcomeStuck, outcomeCorrected, outcomeAbandoned:
	default:
		return decisionRecord{}, errHistoryFormat
	}
	return record, nil
}

type decisionSettings struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

type decisionPolicy struct {
	Hash           string         `json:"hash"`
	Cuts           [2]float64     `json:"complexity_cuts"`
	DefaultSlot    string         `json:"default_slot"`
	TopicThreshold *float64       `json:"sensitive_at,omitempty"`
	Rules          []decisionRule `json:"rules"`
}

type decisionRule struct {
	ID      string                `json:"id"`
	Needs   []string              `json:"needs,omitempty"`
	When    string                `json:"when,omitempty"`
	Inputs  []string              `json:"inputs"`
	Weight  float64               `json:"weight"`
	Choices map[string][3]float64 `json:"choices"`
}

type decisionStep struct {
	ID            string             `json:"id"`
	Choice        string             `json:"choice,omitempty"`
	Skipped       string             `json:"skipped,omitempty"`
	Evidence      string             `json:"evidence,omitempty"`
	Evaluator     string             `json:"evaluator,omitempty"`
	Scores        [2]float64         `json:"scores"`
	Weighted      [2]float64         `json:"weighted_scores"`
	Sensitivity   *float64           `json:"sensitivity,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Fallback      string             `json:"classifier_fallback,omitempty"`
	Elapsed       time.Duration      `json:"elapsed_ns"`
}

func policyDigest(source []byte) string { return fmt.Sprintf("%x", sha256.Sum256(source)) }

// The live and final records use the same safe selection and host settings.
func decisionReceipt(d routeDecision, session string) decisionRecord {
	record := decisionRecord{
		Version: decisionRecordVersion, Session: session, Number: d.id,
		Slot: d.slot, Rule: d.rule, Choice: d.choice, Source: d.selectionSource, OrdinarySlot: d.ordinarySlot,
		Requested: decisionSettings{historyIdentifier(d.provider), historyIdentifier(d.model), historyIdentifier(d.effort)},
		Dispatch:  d.recordedDispatch, SettingsCheck: d.settingsStatus,
	}
	if d.configured.model != "" {
		record.Configured = &decisionSettings{record.Requested.Provider, historyIdentifier(d.configured.model), historyIdentifier(d.configured.effort)}
	}
	if nativeTurnID.MatchString(d.turn.ID) && historyIdentifier(d.turn.ID) != "" {
		record.TurnID = d.turn.ID
	}
	return record
}

func (p policy) decisionSnapshot() decisionPolicy {
	snapshot := decisionPolicy{
		Hash: policyDigest(p.source), Cuts: p.rubrics.cuts, DefaultSlot: ordinarySlots[p.rubrics.defaultSlot],
		Rules: make([]decisionRule, 0, len(p.rubrics.rules)),
	}
	if p.rubrics.topic != nil {
		snapshot.TopicThreshold = &p.rubrics.topic.threshold
	}
	for _, rule := range p.rubrics.rules {
		// Compiled predicates accept only the fixed facts, dependency IDs and
		// choice names in the evaluator. Omit questions and phrase matchers.
		snapshot.Rules = append(snapshot.Rules, decisionRule{
			rule.id, rule.needs, rule.when, rule.inputs, rule.weight, rule.choices,
		})
	}
	return snapshot
}

func makeDecisionRecord(p policy, d routeDecision, session, from string, catalog []catalogModel, elapsed time.Duration) decisionRecord {
	record := decisionReceipt(d, session)
	record.Policy = p.decisionSnapshot()
	record.Policy.Cuts, record.Policy.TopicThreshold = d.cuts, d.topicThreshold
	record.Weight, record.Totals, record.Scores = d.weight, d.totals, d.scores
	record.Fallback, record.HistoryMode = recordedSensitiveFallback(d.fallback), d.providerHistoryMode
	record.TurnStatus, record.Usage = d.turn.Status, d.turn.usage
	record.EffortIndex, record.EffortCount, record.EffortPinned = d.effortIndex, d.effortCount, d.effortPinned
	record.Elapsed, record.Task, record.Cache = elapsed, d.taskAdjustment, d.cacheAdjustment
	if d.classifierProvider == "openai" {
		record.OpenAICalls, record.OpenAIElapsed = d.classifierCalls, d.classifierTime
	} else {
		record.JevCalls, record.JevElapsed = d.classifierCalls, d.classifierTime
	}
	if d.providerHistoryMode != "" {
		record.ProviderFrom = historyIdentifier(from)
	}
	if d.turn.reroute.To != "" {
		// Reports can carry arbitrary strings. Keep the event but identify
		// models only when they were advertised in this provider's catalog.
		record.Reroute = &modelReroute{
			From: historyIdentifier(findCatalogModel(catalog, d.turn.reroute.From).ID),
			To:   historyIdentifier(findCatalogModel(catalog, d.turn.reroute.To).ID),
		}
	}
	for _, step := range d.path {
		// These reasons are generated by the evaluator from fixed messages,
		// approved field names and validated scores.
		item := decisionStep{
			ID: step.id, Choice: step.choice, Skipped: step.skipped, Evidence: step.evidence,
			Scores: step.scores, Sensitivity: step.sensitivity, Fallback: step.classifierFallback, Elapsed: step.elapsed,
		}
		if step.skipped == "" {
			item.Evaluator = "local"
			item.Weighted = [2]float64{step.scores[0] * step.weight, step.scores[1] * step.weight}
		}
		if step.judgment != nil {
			item.Evaluator = "jev"
			if d.classifierProvider == "openai" {
				item.Evaluator = "openai"
			}
			item.Probabilities, item.Confidence = step.judgment.probabilities, step.judgment.confidence
		}
		record.Steps = append(record.Steps, item)
	}
	return record
}

var (
	historyModelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]*(?:/[a-zA-Z0-9][a-zA-Z0-9_.:-]*)?$`)
	nativeTurnID   = regexp.MustCompile(`(?i)^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func historyIdentifier(id string) string {
	if !validReportedModel(id) || !historyModelID.MatchString(id) {
		return ""
	}
	for _, names := range [][]string{decisionCredentialNames, {"OPENAI_API_KEY", "ZAI_API_KEY", "ANTHROPIC_API_KEY"}} {
		for _, name := range names {
			if value := os.Getenv(name); value != "" && strings.Contains(id, value) {
				return ""
			}
		}
	}
	return id
}

func (r decisionRecord) id() string { return fmt.Sprintf("t%d-%s", r.Number, r.Session) }

func (r decisionRecord) isShadow() bool {
	return r.Dispatch == shadowDispatch || r.Dispatch == openCodeShadowDispatch
}

func (p decisionPolicy) weights() string {
	weights := make([]string, 0, len(p.Rules))
	for _, rule := range p.Rules {
		weights = append(weights, fmt.Sprintf("%s %g", rule.ID, rule.Weight))
	}
	return strings.Join(weights, " · ")
}

func (r decisionRecord) decision() routeDecision {
	d := routeDecision{
		id: r.Number,
		routeChoice: routeChoice{r.Slot, valueOrUnknown(r.Requested.Provider), valueOrUnknown(r.Requested.Model),
			valueOrUnknown(r.Requested.Effort), r.Rule, r.Choice},
		cuts: r.Policy.Cuts, totals: r.Totals, weight: r.Weight, scores: r.Scores, ordinarySlot: r.OrdinarySlot,
		selectionSource: r.Source, topicThreshold: r.Policy.TopicThreshold, effortIndex: r.EffortIndex,
		effortCount: r.EffortCount, effortPinned: r.EffortPinned, classifierCalls: r.JevCalls, classifierTime: r.JevElapsed,
		turn:            hostTurn{ID: valueOrUnknown(r.TurnID), Status: r.TurnStatus, usage: r.Usage},
		outcome:         r.Outcome,
		taskAdjustment:  r.Task,
		cacheAdjustment: r.Cache,
	}
	if r.OpenAICalls > 0 {
		d.classifierProvider = "openai"
		d.classifierCalls, d.classifierTime = r.OpenAICalls, r.OpenAIElapsed
	}
	d.fallback = r.Fallback
	if r.Configured != nil {
		d.configured = modelSettings{valueOrUnknown(r.Configured.Model), valueOrUnknown(r.Configured.Effort)}
	}
	if r.Reroute != nil {
		d.turn.reroute = modelReroute{From: valueOrUnknown(r.Reroute.From), To: valueOrUnknown(r.Reroute.To)}
	}
	if r.HistoryMode != "" {
		d.providerChange = fmt.Sprintf("Provider %s → %s · %s", valueOrUnknown(r.ProviderFrom), d.provider, r.HistoryMode)
	}
	d.dispatch = savedDispatchText(r.Dispatch, r.SettingsCheck)
	rules := make(map[string]decisionRule, len(r.Policy.Rules))
	for _, rule := range r.Policy.Rules {
		rules[rule.ID] = rule
	}
	for _, item := range r.Steps {
		rule := rules[item.ID]
		step := ruleResult{
			id: item.ID, choice: item.Choice, skipped: item.Skipped, evidence: item.Evidence, needs: rule.Needs,
			when: rule.When, weight: rule.Weight, scores: item.Scores, sensitivity: item.Sensitivity,
			classifierFallback: item.Fallback, elapsed: item.Elapsed,
		}
		if item.Probabilities != nil {
			step.judgment = &choiceJudgment{probabilities: item.Probabilities, confidence: item.Confidence}
		}
		d.path = append(d.path, step)
		if step.sensitivity != nil && (d.topicResult.sensitivity == nil || *step.sensitivity > *d.topicResult.sensitivity) {
			d.topicResult = step
		}
	}
	return d
}

func valueOrUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func recordedSensitiveFallback(reason string) string {
	switch strings.TrimPrefix(reason, sensitiveHold+" ") {
	case "":
		return ""
	case "Configure models.sensitive with a provider, model ID and supported effort names.",
		"Provider switching requires strict Codex settings readback.",
		"Codex could not list the configured provider's models.",
		"Codex did not advertise the configured model.",
		"Codex did not advertise the configured effort ladder.",
		"Codex did not advertise the configured default effort.":
		return reason
	default:
		return "Sensitive route unavailable during preflight."
	}
}

func savedDispatchText(status, settings string) string {
	switch status {
	case shadowDispatch:
		return "Stock Codex hook · local recommendation only. Codex controls delivery and model settings."
	case openCodeShadowDispatch:
		return "OpenCode prompt hook · local recommendation. Check the assistant message for the served model and variant."
	case "finished":
		if settings != "" {
			return "Codex settings " + settings + "."
		}
		return "Single-request mode. No separate settings acknowledgment."
	case "delivery_unknown":
		return "Codex delivery unknown."
	case "turn_outcome_unknown":
		return "Codex turn outcome unknown."
	default:
		return "Submission status unknown."
	}
}
