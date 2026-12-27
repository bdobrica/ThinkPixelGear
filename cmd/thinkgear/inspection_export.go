package main

import (
	"encoding/json"
	"io"
	"slices"
	"time"
)

type inspectionFormat string

const (
	inspectionText    inspectionFormat = ""
	inspectionJSON    inspectionFormat = "--json"
	inspectionMermaid inspectionFormat = "--mermaid"
	inspectionVersion                  = 1
)

// Leave unsupported or repeated options in the arguments for the normal usage
// error. The format can appear before or after a saved decision selector.
func inspectionArguments(args []string) ([]string, inspectionFormat) {
	if len(args) == 0 || !slices.Contains([]string{"tree", "explain", "watch"}, args[0]) {
		return args, inspectionText
	}
	var format inspectionFormat
	var index int
	for i, arg := range args[1:] {
		flag := inspectionFormat(arg)
		if flag != inspectionJSON && flag != inspectionMermaid {
			continue
		}
		if format != inspectionText || flag == inspectionMermaid && args[0] == "watch" {
			return args, inspectionText
		}
		format, index = flag, i+1
	}
	if format != inspectionText {
		args = slices.Delete(slices.Clone(args), index, index+1)
	}
	return args, format
}

type treeInspection struct {
	Version              int                     `json:"version"`
	Policy               decisionPolicy          `json:"policy"`
	Bindings             map[string]modelBinding `json:"bindings"`
	DecisionProvider     string                  `json:"decision_provider"`
	DecisionModel        string                  `json:"decision_model,omitempty"`
	AllowedFields        []string                `json:"allowed_fields,omitempty"`
	TimeoutMS            int                     `json:"decision_timeout_ms,omitempty"`
	MinimumConfidence    float64                 `json:"minimum_confidence,omitempty"`
	Evaluators           map[string]string       `json:"evaluators"`
	Escalation           escalationPolicy        `json:"task_escalation"`
	Switching            switchingPolicy         `json:"switching"`
	CacheMaxAge          time.Duration           `json:"cache_max_age_ns"`
	SensitivePhraseCount int                     `json:"sensitive_phrase_count"`
}

func configuredTree(p policy) treeInspection {
	provider := p.Router.DecisionProvider
	tree := treeInspection{
		Version: inspectionVersion, Policy: p.decisionSnapshot(), DecisionProvider: provider,
		Bindings: make(map[string]modelBinding), Evaluators: make(map[string]string),
		Escalation: p.Escalation, Switching: p.Switching, CacheMaxAge: cacheMaxAge,
	}
	if provider != "local" {
		tree.AllowedFields, tree.TimeoutMS = p.Sharing.remoteFields(provider), p.Router.DecisionTimeoutMS
		tree.MinimumConfidence = jevMinConfidence
		if provider == "openai" {
			tree.DecisionModel, tree.MinimumConfidence = openAIDecisionsModel, openAIMinConfidence
		}
	}
	for _, rule := range p.rubrics.rules {
		evaluator := "local"
		if provider != "local" && rule.configured {
			service := classifierName(provider)
			evaluator = service + " when eligible"
			if field := rule.missingRemoteField(tree.AllowedFields); field != "" {
				evaluator = "local · " + service + " field not approved · " + field
			}
		}
		tree.Evaluators[rule.id] = evaluator
	}
	for i, binding := range p.Models.inOrder() {
		tree.Bindings[ordinarySlots[i]] = bindingForInspection(*binding)
	}
	if tree.Policy.TopicThreshold != nil {
		tree.SensitivePhraseCount = len(p.Router.SensitivePhrases)
		if validateBinding(p.Models.Sensitive) == nil {
			tree.Bindings["sensitive"] = bindingForInspection(p.Models.Sensitive)
		}
	}
	return tree
}

func bindingForInspection(binding modelBinding) modelBinding {
	binding.Provider = valueOrUnknown(historyIdentifier(binding.Provider))
	binding.ID = valueOrUnknown(historyIdentifier(binding.ID))
	if binding.DefaultReasoning != "" {
		binding.DefaultReasoning = valueOrUnknown(historyIdentifier(binding.DefaultReasoning))
	}
	binding.ReasoningLevels = slices.Clone(binding.ReasoningLevels)
	for i, effort := range binding.ReasoningLevels {
		binding.ReasoningLevels[i] = valueOrUnknown(historyIdentifier(effort))
	}
	return binding
}

type exportedDecision struct {
	decisionRecord
	DecisionID    string `json:"decision_id"`
	ObservedModel string `json:"observed_model"`
}

func decisionForExport(record decisionRecord) exportedDecision {
	// AdmissionID is internal OpenCode deduplication state.
	record.AdmissionID = ""
	observed := "unknown"
	if record.Reroute != nil {
		observed = valueOrUnknown(record.Reroute.To)
	}
	return exportedDecision{record, record.id(), observed}
}

func writeInspectionJSON(out io.Writer, value any) error {
	return json.NewEncoder(out).Encode(value)
}

type watchSelectionInfo struct {
	Slot         string           `json:"slot"`
	OrdinarySlot string           `json:"ordinary_slot,omitempty"`
	Source       string           `json:"selection_source,omitempty"`
	Rule         string           `json:"decisive_rule"`
	Choice       string           `json:"decisive_choice"`
	Requested    decisionSettings `json:"requested"`
}

type watchHostInfo struct {
	TurnID        string            `json:"turn_id"`
	Configured    *decisionSettings `json:"configured"`
	SettingsCheck string            `json:"settings_check,omitempty"`
}

func writeWatchJSON(out io.Writer, event string, record decisionRecord) error {
	row := struct {
		Version    int                 `json:"version"`
		Event      string              `json:"event"`
		DecisionID string              `json:"decision_id"`
		Selection  *watchSelectionInfo `json:"selection,omitempty"`
		Host       *watchHostInfo      `json:"host,omitempty"`
		Decision   *exportedDecision   `json:"decision,omitempty"`
	}{Version: inspectionVersion, Event: event, DecisionID: record.id()}
	switch event {
	case watchSelection:
		row.Selection = &watchSelectionInfo{
			Slot: record.Slot, OrdinarySlot: record.OrdinarySlot, Source: record.Source,
			Rule: record.Rule, Choice: record.Choice, Requested: record.Requested,
		}
	case watchConfirmation:
		row.Host = &watchHostInfo{TurnID: valueOrUnknown(record.TurnID), Configured: record.Configured, SettingsCheck: record.SettingsCheck}
	default:
		decision := decisionForExport(record)
		row.Decision = &decision
	}
	return writeInspectionJSON(out, row)
}
