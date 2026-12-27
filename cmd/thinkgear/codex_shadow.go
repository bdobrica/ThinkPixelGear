package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	codexShadowCommand = "__codex-shadow-hook"
	codexLauncherEnv   = "THINKGEAR_CODEX_LAUNCHER"
	codexPromptEvent   = "UserPromptSubmit"
	shadowDispatch     = "shadow"
)

// Codex interprets hook output as instructions or a delivery decision.
// The command's only effect is a best-effort, local journal write.
func recordCodexShadow(in io.Reader) {
	if os.Getenv(codexLauncherEnv) == "1" {
		return
	}
	const maxEvent = 512 << 10
	var event struct {
		Event  string `json:"hook_event_name"`
		Dir    string `json:"cwd"`
		TurnID string `json:"turn_id"`
		Prompt string `json:"prompt"`
	}
	data, err := io.ReadAll(io.LimitReader(in, maxEvent+1))
	if err != nil || len(data) > maxEvent || json.Unmarshal(data, &event) != nil ||
		event.Event != codexPromptEvent || !nativeTurnID.MatchString(event.TurnID) ||
		!filepath.IsAbs(event.Dir) || strings.TrimSpace(event.Prompt) == "" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	reported, err := filepath.EvalSymlinks(event.Dir)
	if err != nil {
		return
	}
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil || dir != reported {
		return
	}
	path, err := configPath("")
	if err != nil {
		return
	}
	p, err := readPolicy(path)
	if errors.Is(err, os.ErrNotExist) {
		p, err = decodePolicy(defaultPolicy)
	}
	if err != nil || p.Inspection.HistoryTurns == 0 {
		return
	}
	d, err := newDisclosureCheck(dir, p.Sharing.ProtectedPaths)
	if err != nil || d.checkCheckout() != "" || d.checkPrompt(event.Prompt) != "" {
		return
	}
	privacy, err := privateLockPath(d)
	if err != nil {
		return
	}
	if locked, _ := privateLockPresent(privacy); locked {
		return
	}
	journal, err := decisionHistoryPath(d)
	if err != nil || checkHistoryDirectory(filepath.Dir(journal), true) != nil {
		return
	}
	lock, err := lockHistory(journal)
	if err != nil {
		return
	}
	defer lock.Close()
	lines, err := readDecisionHistory(journal)
	if err != nil {
		return
	}
	for _, line := range lines {
		record, err := decodeDecisionRecord(line)
		if err != nil || record.Dispatch == shadowDispatch && record.TurnID == event.TurnID {
			return
		}
	}

	start := time.Now()
	decision, _ := p.rubrics.evaluate(event.Prompt, d.repoFacts(&specificationCache{}), taskState{}, p.Models.ordinaryBindings)
	if decision.prefersSensitive() {
		if validateBinding(p.Models.Sensitive) == nil {
			decision.selectionSource, decision.rule, decision.choice = "topic", decision.topicResult.id, decision.topicResult.choice
			decision.bind("sensitive", p.Models.Sensitive, "")
		} else {
			decision.fallback = "Configure models.sensitive with a provider, model ID and supported effort names."
		}
	}
	decision.id, decision.recordedDispatch, decision.turn.ID = 1, shadowDispatch, event.TurnID
	record := makeDecisionRecord(p, decision, rand.Text(), "", nil, time.Since(start))
	if locked, _ := privateLockPresent(privacy); !locked {
		_ = appendDecisionHistory(journal, lines, record, p.Inspection.HistoryTurns)
	}
}
