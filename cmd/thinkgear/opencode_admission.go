package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	openCodeAdmissionCommand = "__opencode-admission"
	openCodeShadowDispatch   = "opencode_shadow"
	maxOpenCodeAdmission     = 512 << 10
	maxOpenCodePrompt        = 64 << 10
)

type openCodeAdmission struct {
	Schema    int    `json:"schema"`
	Event     string `json:"event"`
	SessionID string `json:"sessionID"`
	MessageID string `json:"messageID"`
	Directory string `json:"directory"`
	Text      string `json:"text"`
}

type openCodeRoutingPolicy struct {
	Checkout  string              `toml:"checkout"`
	Provider  string              `toml:"provider"`
	Low       openCodeSlotBinding `toml:"low"`
	Medium    openCodeSlotBinding `toml:"medium"`
	High      openCodeSlotBinding `toml:"high"`
	Sensitive openCodeSlotBinding `toml:"sensitive"`
}

type openCodeSlotBinding struct {
	ID       string   `toml:"id"`
	Variants []string `toml:"variants"`
}

type openCodeSelection struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

func openCodeZaiProvider(provider string) bool {
	return provider == "zai" || provider == "zai-coding-plan"
}

func (p openCodeRoutingPolicy) validate() error {
	if p.Provider != "" && !openCodeZaiProvider(p.Provider) {
		return errors.New("opencode.provider must be zai or zai-coding-plan")
	}
	if p.Checkout != "" && !filepath.IsAbs(p.Checkout) {
		return errors.New("opencode.checkout must be an absolute path")
	}
	for _, slot := range []string{"low", "medium", "high", "sensitive"} {
		b := p.binding(slot)
		if b.ID == "" && b.ReasoningLevels == nil {
			continue
		}
		if p.Provider == "" || p.Checkout == "" {
			return errors.New("OpenCode bindings require opencode.checkout and a Z.ai opencode.provider")
		}
		if !openCodeID.MatchString(b.ID) {
			return fmt.Errorf("opencode.%s.id must be a catalog ID", slot)
		}
		for i, variant := range b.ReasoningLevels {
			if !openCodeID.MatchString(variant) || slices.Contains(b.ReasoningLevels[:i], variant) {
				return fmt.Errorf("opencode.%s.variants must contain unique catalog variant IDs", slot)
			}
		}
	}
	return nil
}

func (p openCodeRoutingPolicy) binding(slot string) modelBinding {
	var b openCodeSlotBinding
	switch slot {
	case "low":
		b = p.Low
	case "medium":
		b = p.Medium
	case "high":
		b = p.High
	case "sensitive":
		b = p.Sensitive
	}
	binding := modelBinding{Provider: p.Provider, ID: b.ID, ReasoningLevels: b.Variants}
	if len(b.Variants) > 0 {
		binding.DefaultReasoning = b.Variants[0]
	}
	return binding
}

func runOpenCodeAdmission(in io.Reader, out io.Writer) {
	status, selection := recordOpenCodeAdmission(in)
	_ = json.NewEncoder(out).Encode(struct {
		Schema    int                `json:"schema"`
		Status    string             `json:"status"`
		Selection *openCodeSelection `json:"selection,omitempty"`
	}{1, status, selection})
}

func recordOpenCodeAdmission(in io.Reader) (string, *openCodeSelection) {
	const skipped = "skipped"
	var event openCodeAdmission
	data, err := io.ReadAll(io.LimitReader(in, maxOpenCodeAdmission+1))
	if err != nil || len(data) > maxOpenCodeAdmission || !utf8.Valid(data) ||
		json.Unmarshal(data, &event) != nil || event.Schema != 1 || event.Event != "prompt" ||
		!openCodeID.MatchString(event.SessionID) || !openCodeID.MatchString(event.MessageID) ||
		!filepath.IsAbs(event.Directory) || len(event.Text) > maxOpenCodePrompt || strings.TrimSpace(event.Text) == "" {
		return skipped, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return skipped, nil
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return skipped, nil
	}
	dir, err := filepath.EvalSymlinks(event.Directory)
	if err != nil || dir != cwd {
		return skipped, nil
	}
	config, err := configPath("")
	if err != nil {
		return skipped, nil
	}
	d, err := newDisclosureCheck(dir, nil)
	if err != nil || !stateOutsideCheckout(config, d.roots[len(d.roots)-1]) {
		return skipped, nil
	}
	p, err := readPolicy(config)
	if errors.Is(err, os.ErrNotExist) {
		p, err = decodePolicy(defaultPolicy)
	}
	if err != nil || p.Inspection.HistoryTurns == 0 {
		return skipped, nil
	}
	d.patterns, err = protectedPathPatterns(p.Sharing.ProtectedPaths)
	if err != nil || d.checkCheckout() != "" || d.checkPrompt(event.Text) != "" {
		return skipped, nil
	}
	privacy, err := privateLockPath(d)
	if err != nil {
		return skipped, nil
	}
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped, nil
	}
	journal, err := decisionHistoryPath(d)
	if err != nil || checkHistoryDirectory(filepath.Dir(journal), true) != nil {
		return skipped, nil
	}
	lock, err := lockHistory(journal)
	if err != nil {
		return skipped, nil
	}
	defer lock.Close()
	lines, err := readDecisionHistory(journal)
	if err != nil {
		return skipped, nil
	}
	// The journal lock covers both evaluation and publication across helper processes.
	// A digest correlates retries without saving native IDs or the prompt.
	sum := sha256.Sum256([]byte(event.SessionID + "\x00" + event.MessageID))
	admissionID := hex.EncodeToString(sum[:])
	for _, line := range lines {
		record, err := decodeDecisionRecord(line)
		if err != nil {
			return skipped, nil
		}
		if record.Dispatch == openCodeShadowDispatch && record.AdmissionID == admissionID {
			return "duplicate", nil
		}
	}
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped, nil
	}
	start := time.Now()
	decision, _ := p.rubrics.evaluate(event.Text, d.repoFacts(&specificationCache{}), taskState{}, p.Models.ordinaryBindings)
	if decision.prefersSensitive() {
		decision.slot, decision.selectionSource = "sensitive", "topic"
		decision.rule, decision.choice = decision.topicResult.id, decision.topicResult.choice
	}
	decision.provider, decision.model, decision.effort = "", "", ""
	decision.effortIndex, decision.effortCount = 0, 0
	var selection *openCodeSelection
	if binding := p.OpenCode.binding(decision.slot); binding.ID != "" && !slices.Contains(p.Router.Metrics, "privacy") {
		if checkout, err := filepath.EvalSymlinks(p.OpenCode.Checkout); err == nil && checkout == d.roots[len(d.roots)-1] {
			decision.bind(decision.slot, binding, "")
			selection = &openCodeSelection{decision.provider, decision.model, decision.effort}
		}
	}
	decision.id, decision.recordedDispatch = 1, openCodeShadowDispatch
	record := makeDecisionRecord(p, decision, rand.Text(), "", nil, time.Since(start))
	record.AdmissionID = admissionID
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped, nil
	}
	if appendDecisionHistory(journal, lines, record, p.Inspection.HistoryTurns) != nil {
		return skipped, nil
	}
	return "recorded", selection
}
