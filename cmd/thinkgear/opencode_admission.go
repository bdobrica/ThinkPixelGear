package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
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

func runOpenCodeAdmission(in io.Reader, out io.Writer) {
	status := recordOpenCodeAdmission(in)
	_ = json.NewEncoder(out).Encode(struct {
		Schema int    `json:"schema"`
		Status string `json:"status"`
	}{1, status})
}

func recordOpenCodeAdmission(in io.Reader) string {
	const skipped = "skipped"
	var event openCodeAdmission
	data, err := io.ReadAll(io.LimitReader(in, maxOpenCodeAdmission+1))
	if err != nil || len(data) > maxOpenCodeAdmission || !utf8.Valid(data) ||
		json.Unmarshal(data, &event) != nil || event.Schema != 1 || event.Event != "prompt" ||
		!openCodeID.MatchString(event.SessionID) || !openCodeID.MatchString(event.MessageID) ||
		!filepath.IsAbs(event.Directory) || len(event.Text) > maxOpenCodePrompt || strings.TrimSpace(event.Text) == "" {
		return skipped
	}
	cwd, err := os.Getwd()
	if err != nil {
		return skipped
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return skipped
	}
	dir, err := filepath.EvalSymlinks(event.Directory)
	if err != nil || dir != cwd {
		return skipped
	}
	config, err := configPath("")
	if err != nil {
		return skipped
	}
	d, err := newDisclosureCheck(dir, nil)
	if err != nil || !stateOutsideCheckout(config, d.roots[len(d.roots)-1]) {
		return skipped
	}
	p, err := readPolicy(config)
	if errors.Is(err, os.ErrNotExist) {
		p, err = decodePolicy(defaultPolicy)
	}
	if err != nil || p.Inspection.HistoryTurns == 0 {
		return skipped
	}
	d.patterns, err = protectedPathPatterns(p.Sharing.ProtectedPaths)
	if err != nil || d.checkCheckout() != "" || d.checkPrompt(event.Text) != "" {
		return skipped
	}
	privacy, err := privateLockPath(d)
	if err != nil {
		return skipped
	}
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped
	}
	journal, err := decisionHistoryPath(d)
	if err != nil || checkHistoryDirectory(filepath.Dir(journal), true) != nil {
		return skipped
	}
	lock, err := lockHistory(journal)
	if err != nil {
		return skipped
	}
	defer lock.Close()
	lines, err := readDecisionHistory(journal)
	if err != nil {
		return skipped
	}
	// The journal lock covers both evaluation and publication across helper processes.
	// A digest correlates retries without saving native IDs or the prompt.
	sum := sha256.Sum256([]byte(event.SessionID + "\x00" + event.MessageID))
	admissionID := hex.EncodeToString(sum[:])
	for _, line := range lines {
		record, err := decodeDecisionRecord(line)
		if err != nil {
			return skipped
		}
		if record.Dispatch == openCodeShadowDispatch && record.AdmissionID == admissionID {
			return "duplicate"
		}
	}
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped
	}
	start := time.Now()
	decision, _ := p.rubrics.evaluate(event.Text, d.repoFacts(&specificationCache{}), taskState{}, p.Models.ordinaryBindings)
	if decision.prefersSensitive() {
		decision.slot, decision.selectionSource = "sensitive", "topic"
		decision.rule, decision.choice = decision.topicResult.id, decision.topicResult.choice
	}
	// OpenCode bindings and model application belong to a later step.
	decision.provider, decision.model, decision.effort = "", "", ""
	decision.effortIndex, decision.effortCount = 0, 0
	decision.id, decision.recordedDispatch = 1, openCodeShadowDispatch
	record := makeDecisionRecord(p, decision, rand.Text(), "", nil, time.Since(start))
	record.AdmissionID = admissionID
	if locked, _ := privateLockPresent(privacy); locked {
		return skipped
	}
	if appendDecisionHistory(journal, lines, record, p.Inspection.HistoryTurns) != nil {
		return skipped
	}
	return "recorded"
}
