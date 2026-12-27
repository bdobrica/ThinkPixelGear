package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"
)

//go:embed defaults/thinkgear.toml
var defaultPolicy []byte

type modelBinding struct {
	Provider         string   `toml:"provider"`
	ID               string   `toml:"id"`
	ReasoningLevels  []string `toml:"reasoning_levels"`
	DefaultReasoning string   `toml:"default_reasoning"`
}

type ordinaryBindings struct {
	Low    modelBinding `toml:"low"`
	Medium modelBinding `toml:"medium"`
	High   modelBinding `toml:"high"`
}

type sharingPolicy struct {
	ProtectedPaths []string `toml:"protected_paths"`
}

type rulePolicy struct {
	ID      string               `toml:"id"`
	Weight  float64              `toml:"weight"`
	Choices map[string][]float64 `toml:"choices"`
}

type policy struct {
	source        []byte
	SchemaVersion int `toml:"schema_version"`
	Router        struct {
		Metrics []string `toml:"metrics"`
	} `toml:"router"`
	Models  ordinaryBindings `toml:"models"`
	Sharing sharingPolicy    `toml:"sharing"`
	Rules   []rulePolicy     `toml:"rules"`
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
		if err := writeInitialPolicy(path); err != nil {
			return policy{}, fmt.Errorf("initialize config: %w", err)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return policy{}, fmt.Errorf("read config: %w", err)
	}
	loaded, err := decodePolicy(data)
	if err != nil {
		return policy{}, fmt.Errorf("config %s: %w", path, err)
	}
	return loaded, nil
}

func writeInitialPolicy(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".thinkgear-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(defaultPolicy)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	// Link publishes the completed file only if no concurrent writer won.
	if err := os.Link(file.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func decodePolicy(data []byte) (policy, error) {
	var p policy
	if err := toml.Unmarshal(data, &p); err != nil {
		var decodeErr *toml.DecodeError
		if errors.As(err, &decodeErr) {
			line, column := decodeErr.Position()
			return p, fmt.Errorf("invalid TOML at line %d, column %d", line, column)
		}
		return p, errors.New("invalid TOML policy")
	}
	if p.SchemaVersion != 1 {
		return p, errors.New("schema_version must be 1")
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
	if p.Sharing.ProtectedPaths == nil {
		var defaults struct {
			Sharing sharingPolicy `toml:"sharing"`
		}
		if err := toml.Unmarshal(defaultPolicy, &defaults); err != nil {
			return p, errors.New("invalid bundled sharing policy")
		}
		p.Sharing = defaults.Sharing
	}
	for i, binding := range p.Models.inOrder() {
		if err := validateBinding(*binding); err != nil {
			return p, fmt.Errorf("models.%s.%w", ordinarySlots[i], err)
		}
	}
	for i, rule := range p.Rules {
		for _, vector := range rule.Choices {
			if len(vector) != 2 && !(seen["sensitive"] && len(vector) == 3) {
				return p, fmt.Errorf("rules entry %d has a choice with the wrong number of scores", i+1)
			}
			for _, score := range vector {
				if !(score >= 0 && score <= 1) {
					return p, fmt.Errorf("rules entry %d has a choice score outside [0, 1]", i+1)
				}
			}
		}
	}
	p.source = data
	return p, nil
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
