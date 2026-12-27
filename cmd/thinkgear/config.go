package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pelletier/go-toml/v2"
)

//go:embed defaults/thinkgear.toml
var defaultPolicy []byte

type modelBinding struct {
	Provider         string   `toml:"provider" json:"provider"`
	ID               string   `toml:"id" json:"id"`
	ReasoningLevels  []string `toml:"reasoning_levels" json:"reasoning_levels"`
	DefaultReasoning string   `toml:"default_reasoning" json:"default_reasoning"`
}

type ordinaryBindings struct {
	Low    modelBinding `toml:"low"`
	Medium modelBinding `toml:"medium"`
	High   modelBinding `toml:"high"`
}

type modelPolicy struct {
	ordinaryBindings
	Sensitive modelBinding `toml:"sensitive"`
	Private   modelBinding `toml:"private"`
}

type serviceSharing struct {
	RemoteFields []string `toml:"remote_fields"`
}

type sharingPolicy struct {
	ProtectedPaths []string       `toml:"protected_paths"`
	Jev            serviceSharing `toml:"jev"`
	OpenAI         serviceSharing `toml:"openai"`
}

// Keep the default activation fields first, followed by the optional bootstrap input.
var decisionFields = []string{"prompt_summary", "repo_profile", "task_state", "specification_summary"}

func (s sharingPolicy) remoteFields(provider string) []string {
	if provider == "openai" {
		return s.OpenAI.RemoteFields
	}
	return s.Jev.RemoteFields
}

type rulePolicy struct {
	ID        string               `toml:"id"`
	Evaluator string               `toml:"evaluator"`
	Needs     []string             `toml:"needs"`
	When      string               `toml:"when"`
	Inputs    []string             `toml:"inputs"`
	Question  string               `toml:"question"`
	Weight    float64              `toml:"weight"`
	Choices   map[string][]float64 `toml:"choices"`
}

type policy struct {
	source        []byte
	rubrics       localRubrics
	SchemaVersion int `toml:"schema_version"`
	Router        struct {
		Metrics           []string  `toml:"metrics"`
		ComplexityCuts    []float64 `toml:"complexity_cuts"`
		SensitiveAt       float64   `toml:"sensitive_at"`
		SensitivePhrases  []string  `toml:"sensitive_phrases"`
		DefaultSlot       string    `toml:"default_slot"`
		DecisionProvider  string    `toml:"decision_provider"`
		DecisionTimeoutMS int       `toml:"decision_timeout_ms"`
	} `toml:"router"`
	Models     modelPolicy           `toml:"models"`
	OpenCode   openCodeRoutingPolicy `toml:"opencode"`
	Sharing    sharingPolicy         `toml:"sharing"`
	Rules      []rulePolicy          `toml:"rules"`
	Inspection struct {
		HistoryTurns int `toml:"history_turns"`
	} `toml:"inspection"`
	Escalation escalationPolicy `toml:"escalation"`
	Switching  switchingPolicy  `toml:"switching"`
	Privacy    struct {
		OnExit           string `toml:"on_exit"`
		OllamaModels     string `toml:"ollama_models"`
		ArchiveRecipient string `toml:"archive_recipient"`
	} `toml:"privacy"`
}

var ordinarySlots = [...]string{"low", "medium", "high"}

func (b *ordinaryBindings) inOrder() [3]*modelBinding {
	return [3]*modelBinding{&b.Low, &b.Medium, &b.High}
}

func configPath(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate user config: %w", err)
		}
		if !filepath.IsAbs(home) {
			return "", errors.New("home directory must be absolute")
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "thinkgear", "thinkgear.toml"), nil
}

func initializePolicy(path string) (policy, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := decodePolicy(defaultPolicy); err != nil {
			return policy{}, fmt.Errorf("invalid bundled policy: %w", err)
		}
		if err := writeNewPolicy(path, defaultPolicy); err != nil && !errors.Is(err, os.ErrExist) {
			return policy{}, fmt.Errorf("initialize config: %w", err)
		}
		data, err = os.ReadFile(path)
	}
	return decodePolicyFile(path, data, err)
}

func readPolicy(path string) (policy, error) {
	data, err := os.ReadFile(path)
	return decodePolicyFile(path, data, err)
}

func decodePolicyFile(path string, data []byte, err error) (policy, error) {
	if err != nil {
		return policy{}, fmt.Errorf("read config: %w", err)
	}
	loaded, err := decodePolicy(data)
	if err != nil {
		return policy{}, fmt.Errorf("config %s: %w", path, err)
	}
	return loaded, nil
}

func writeNewPolicy(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".thinkgear-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	// Link publishes the completed file only if no concurrent writer won.
	return os.Link(file.Name(), path)
}

func decodePolicy(data []byte) (policy, error) {
	var p policy
	p.Router.SensitiveAt = 0.70
	p.Router.DecisionProvider = "local"
	p.Router.DecisionTimeoutMS = 1000
	p.Inspection.HistoryTurns = 100
	p.Switching = switchingPolicy{MinimumCachedTokens: 16000, DowngradeMargin: 0.15, CrossProviderHistory: "fresh"}
	p.Escalation = escalationPolicy{
		FailedAttempts: 2, MinimumComplexity: 0.75, MinimumReasoning: 0.80,
		Corrections: 2, CorrectionFloor: 0.75, ActiveHours: 6, ActiveFloor: 0.70, DecayPerProgress: 1,
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&p); err != nil {
		var unknown *toml.StrictMissingError
		if errors.As(err, &unknown) && len(unknown.Errors) > 0 {
			// A key or value in an invalid policy may contain private text.
			line, column := unknown.Errors[0].Position()
			return policy{}, fmt.Errorf("unknown TOML field at line %d, column %d", line, column)
		}
		var decodeErr *toml.DecodeError
		if errors.As(err, &decodeErr) {
			line, column := decodeErr.Position()
			return policy{}, fmt.Errorf("invalid TOML at line %d, column %d", line, column)
		}
		return policy{}, errors.New("invalid TOML policy")
	}
	if p.SchemaVersion != 1 {
		return p, errors.New("schema_version must be 1")
	}
	if p.Inspection.HistoryTurns < 0 || p.Inspection.HistoryTurns > maxHistoryTurns {
		return p, fmt.Errorf("inspection.history_turns must be between 0 and %d", maxHistoryTurns)
	}
	if err := p.validateDecisionPolicy(); err != nil {
		return p, err
	}
	if err := p.Escalation.validate(); err != nil {
		return p, err
	}
	if !slices.Contains([]string{"fresh", "fork"}, p.Switching.CrossProviderHistory) {
		return p, errors.New("switching.cross_provider_history must be fresh or fork")
	}
	if p.Switching.MinimumCachedTokens < 0 {
		return p, errors.New("switching.minimum_cached_tokens must be nonnegative")
	}
	if p.Router.Metrics == nil {
		p.Router.Metrics = []string{"complexity", "reasoning"}
	}
	seen := make(map[string]bool)
	for _, metric := range p.Router.Metrics {
		if seen[metric] || !slices.Contains([]string{"complexity", "reasoning", "sensitive", "privacy"}, metric) {
			return p, errors.New("router.metrics contains a duplicate or unknown metric")
		}
		seen[metric] = true
	}
	if !seen["complexity"] || !seen["reasoning"] {
		return p, errors.New("router.metrics must include complexity and reasoning")
	}
	if p.Sharing.ProtectedPaths == nil || p.Router.ComplexityCuts == nil || p.Rules == nil {
		var defaults policy
		if err := toml.Unmarshal(defaultPolicy, &defaults); err != nil {
			return p, errors.New("invalid bundled policy")
		}
		if p.Sharing.ProtectedPaths == nil {
			p.Sharing.ProtectedPaths = defaults.Sharing.ProtectedPaths
		}
		if p.Router.ComplexityCuts == nil {
			p.Router.ComplexityCuts = defaults.Router.ComplexityCuts
		}
		if p.Rules == nil {
			p.Rules = defaults.Rules
		}
	}
	if _, err := protectedPathPatterns(p.Sharing.ProtectedPaths); err != nil {
		return p, err
	}
	for i, binding := range p.Models.inOrder() {
		if err := validateBinding(*binding); err != nil {
			return p, fmt.Errorf("models.%s.%w", ordinarySlots[i], err)
		}
	}
	if err := p.OpenCode.validate(); err != nil {
		return p, err
	}
	cuts := p.Router.ComplexityCuts
	if len(cuts) != 2 || !(0 < cuts[0] && cuts[0] < cuts[1] && cuts[1] < 1) {
		return p, errors.New("router.complexity_cuts must contain two increasing scores strictly between 0 and 1")
	}
	if p.Router.DefaultSlot == "" {
		p.Router.DefaultSlot = "medium"
	}
	defaultSlot := slices.Index(ordinarySlots[:], p.Router.DefaultSlot)
	if defaultSlot < 0 {
		return p, errors.New("router.default_slot must be low, medium or high")
	}
	for _, field := range []struct {
		name  string
		value float64
	}{
		{"router.sensitive_at", p.Router.SensitiveAt},
		{"escalation.minimum_complexity", p.Escalation.MinimumComplexity},
		{"escalation.minimum_reasoning", p.Escalation.MinimumReasoning},
		{"escalation.correction_reasoning", p.Escalation.CorrectionFloor},
		{"escalation.active_reasoning", p.Escalation.ActiveFloor},
		{"switching.downgrade_margin", p.Switching.DowngradeMargin},
	} {
		if !validScore(field.value) {
			return p, fmt.Errorf("%s must be in [0, 1]", field.name)
		}
	}
	ruleIDs := make(map[string]bool, len(p.Rules))
	for i, rule := range p.Rules {
		if !validBindingValue(rule.ID) || ruleIDs[rule.ID] {
			return p, fmt.Errorf("rules entry %d must have a unique, nonempty id", i+1)
		}
		if !(rule.Weight > 0) || math.IsInf(rule.Weight, 0) {
			return p, fmt.Errorf("rules entry %d weight must be finite and positive", i+1)
		}
		if len(rule.Choices) == 0 {
			return p, fmt.Errorf("rules entry %d must have named choices", i+1)
		}
		for label, vector := range rule.Choices {
			if !validBindingValue(label) {
				return p, fmt.Errorf("rules entry %d must have nonempty choice names", i+1)
			}
			if len(vector) != 2 && len(vector) != 3 {
				return p, fmt.Errorf("rules entry %d has a choice with the wrong number of scores", i+1)
			}
			for _, score := range vector {
				if !validScore(score) {
					return p, fmt.Errorf("rules entry %d has a choice score outside [0, 1]", i+1)
				}
			}
		}
		ruleIDs[rule.ID] = true
	}
	for _, id := range []string{"scope", "followup"} {
		if !ruleIDs[id] {
			return p, fmt.Errorf("rules must include %s", id)
		}
	}
	var err error
	var topic *topicPolicy
	if seen["sensitive"] {
		topic, err = compileTopicPolicy(p.Router.SensitiveAt, p.Router.SensitivePhrases)
		if err != nil {
			return p, err
		}
	}
	p.rubrics, err = compileLocalRubrics([2]float64(cuts), defaultSlot, p.Rules, topic)
	if err != nil {
		return p, err
	}
	p.rubrics.escalation = p.Escalation
	p.source = data
	return p, nil
}

func (p policy) validateDecisionPolicy() error {
	switch p.Router.DecisionProvider {
	case "local", "jev", "openai":
	default:
		return errors.New("router.decision_provider must be local, jev or openai")
	}
	if p.Router.DecisionProvider != "local" {
		ms := int64(p.Router.DecisionTimeoutMS)
		if ms <= 0 || ms > math.MaxInt64/int64(time.Millisecond) {
			return errors.New("router.decision_timeout_ms must be a positive duration in milliseconds")
		}
	}
	for _, provider := range []string{"jev", "openai"} {
		fields := p.Sharing.remoteFields(provider)
		for i, field := range fields {
			if !slices.Contains(decisionFields, field) || slices.Contains(fields[:i], field) {
				return fmt.Errorf("sharing.%s.remote_fields contains an unknown or duplicate field", provider)
			}
		}
	}
	return nil
}

func validScore(score float64) bool {
	return 0 <= score && score <= 1
}

func validateBinding(binding modelBinding) error {
	if !validBindingValue(binding.Provider) {
		return errors.New("provider must be a nonempty name")
	}
	if !validBindingValue(binding.ID) {
		return errors.New("id must be a nonempty catalog ID")
	}
	for i, level := range binding.ReasoningLevels {
		if !validBindingValue(level) || slices.Contains(binding.ReasoningLevels[:i], level) {
			return errors.New("reasoning_levels must contain unique, nonempty effort names")
		}
	}
	if binding.DefaultReasoning != "" && !validBindingValue(binding.DefaultReasoning) {
		return errors.New("default_reasoning must be an effort name")
	}
	return nil
}

func validBindingValue(value string) bool {
	return value != "" && strings.IndexFunc(value, func(r rune) bool {
		return !unicode.IsGraphic(r) || unicode.IsSpace(r)
	}) < 0
}
