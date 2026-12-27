package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type codexThread struct {
	ID            string          `json:"id"`
	Provider      string          `json:"modelProvider"`
	CWD           string          `json:"cwd"`
	Parent        string          `json:"forkedFromId"`
	Ephemeral     *bool           `json:"ephemeral"`
	Environments  json.RawMessage `json:"environments"`
	Collaboration json.RawMessage `json:"collaborationMode"`
	lastTurnID    string
	usageTotal    *int64
	Status        struct {
		Type string `json:"type"`
	} `json:"status"`
}

func (s *appServer) openThread(method string, params map[string]any) (openedThread, error) {
	var result openedThread
	if err := s.call(method, params, &result); err != nil {
		return openedThread{}, err
	}
	thread := result.Thread
	err := checkCollaborationMode(thread.Collaboration)
	if err == nil && method == "thread/resume" {
		err = checkResumeCollaboration(result.Collaboration, result.Model, result.Effort)
	} else if err == nil {
		err = checkCollaborationMode(result.Collaboration)
	}
	if err != nil {
		return openedThread{}, err
	}
	if !validBindingValue(thread.ID) || !validBindingValue(thread.Provider) || thread.Status.Type != "idle" {
		return openedThread{}, errors.New(method + ": Codex did not return an idle thread with a provider")
	}
	if method == "thread/start" {
		result.Thread.usageTotal = new(int64)
	}
	return result, nil
}

// The stdio launcher owns its threads and never sends presets. If the
// host reports one, its instructions may apply even when the pair matches.
func checkCollaborationMode(modes ...json.RawMessage) error {
	for _, mode := range modes {
		if len(mode) != 0 && string(mode) != "null" {
			return errors.New("Codex reported a conflicting collaboration preset")
		}
	}
	return nil
}

type textInput struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type turnStartParams struct {
	ThreadID string       `json:"threadId"`
	Model    string       `json:"model"`
	Effort   string       `json:"effort,omitempty"`
	Input    [1]textInput `json:"input"`
}

type modelSettings struct {
	model, effort string
}

func (s *appServer) readIdleSettings(expected codexThread) (modelSettings, error) {
	var result struct {
		Collaboration json.RawMessage `json:"collaborationMode"`
		Thread        struct {
			codexThread
			Model  json.RawMessage `json:"model"`
			Effort json.RawMessage `json:"reasoningEffort"`
		}
	}
	params := map[string]any{"threadId": expected.ID, "includeTurns": false}
	if err := s.call("thread/read", params, &result); err != nil {
		if methodUnavailable(err) {
			return modelSettings{}, errors.New("Codex does not support thread/read for settings readback")
		}
		return modelSettings{}, err
	}
	thread := result.Thread
	if err := checkCollaborationMode(result.Collaboration, thread.Collaboration); err != nil {
		return modelSettings{}, err
	}
	if thread.ID != expected.ID || thread.Provider != expected.Provider {
		return modelSettings{}, errors.New("settings readback identified a different thread or provider")
	}
	if thread.Status.Type != "idle" {
		return modelSettings{}, errors.New("settings readback did not confirm an idle thread")
	}
	if expected.CWD != "" && !thread.sameBranch(expected) {
		return modelSettings{}, errors.New("settings readback did not confirm the expected checkout and branch")
	}
	// Explicit null means unset. A missing field means we cannot verify it
	// on this host even if an update succeeds.
	var current modelSettings
	if json.Unmarshal(thread.Model, &current.model) != nil || json.Unmarshal(thread.Effort, &current.effort) != nil {
		return modelSettings{}, errors.New("Codex did not expose model and effort settings for readback")
	}
	return current, nil
}

func (s *promptSession) verifySettings(thread codexThread, want modelSettings) (string, error) {
	current, err := s.server.readIdleSettings(thread)
	if err != nil {
		return "", err
	}
	if current == want {
		return "already matched", nil
	}
	const updateMethod = "thread/settings/update"
	if s.settingsUpdateUnavailable {
		return "", errors.New("Codex does not support " + updateMethod)
	}
	params := map[string]string{"threadId": thread.ID, "effort": want.effort}
	if current.model != want.model {
		params["model"] = want.model
	}
	s.server.startReading()
	id, err := s.server.send(updateMethod, params)
	if err != nil {
		return "", err
	}
	// A missing update reply does not mean the settings were unchanged.
	// Leave the connection open for readback and ignore a late reply by ID.
	timer := time.NewTimer(s.server.replyTimeout)
	var result struct{}
	updateErr := s.server.awaitReply(updateMethod, id, &result, timer.C)
	timer.Stop()
	replyLost := errors.Is(updateErr, errRPCReplyTimeout)
	if updateErr != nil && !replyLost {
		if methodUnavailable(updateErr) {
			s.settingsUpdateUnavailable = true
			return "", errors.New("Codex does not support " + updateMethod)
		}
		return "", updateErr
	}
	configured, err := s.server.readIdleSettings(thread)
	if err == nil && configured != want {
		err = errors.New("Codex settings readback did not match the requested model and effort")
	}
	if err != nil {
		if replyLost {
			return "", fmt.Errorf("Codex settings update reply timed out and readback failed: %w", err)
		}
		return "", err
	}
	if replyLost {
		return "verified by readback after the update reply timed out", nil
	}
	return "updated and verified", nil
}

func (s *promptSession) ensureIdleThread() error {
	if s.thread.ID == "" && s.threadStartErr == nil {
		p := s.currentPolicy
		switching := !s.singleRequest && p.rubrics.topic != nil && validateBinding(p.Models.Sensitive) == nil
		save := s.saveSession || switching && p.Switching.CrossProviderHistory == "fork"
		params := map[string]any{"cwd": s.cwd, "ephemeral": !save}
		if switching {
			params["config"] = map[string]any{"memories": separateThreadMemory()}
		}
		if s.saveSession {
			if err := s.startCheckpoint(); err != nil {
				s.threadStartErr = err
				return err
			}
			params["config"] = savedThreadConfig()
		}
		started, err := s.server.openThread("thread/start", params)
		if err == nil && s.checkpoint != nil {
			branch := savedBranch{ID: started.Thread.ID, Provider: started.Thread.Provider}
			if !nativeTurnID.MatchString(branch.ID) || !s.matchesSavedBranch(started.Thread, branch) ||
				started.Provider != branch.Provider || !started.threadAccess.complete() {
				err = errors.New("Codex did not open a saved ordinary thread with verifiable permissions")
			} else {
				s.checkpoint.record.OriginalProvider = branch.Provider
				s.checkpoint.record.Access = sessionAccess(started.threadAccess, started.Thread.Environments)
			}
		}
		s.threadStartErr = err
		if err == nil {
			s.thread, s.originalAccess = started.Thread, started.threadAccess
			s.originalProvider = s.thread.Provider
		}
	}
	return s.threadStartErr
}

func (s *promptSession) prepareTurn(prompt string, decision *routeDecision) (turnStartParams, error) {
	choice := decision.routeChoice
	if err := s.ensureIdleThread(); err != nil {
		return turnStartParams{}, err
	}
	thread := s.thread
	if thread.Provider != choice.provider {
		var err error
		thread, err = s.switchProvider(prompt, decision)
		if err != nil {
			return turnStartParams{}, err
		}
	}
	if !s.singleRequest {
		want := modelSettings{model: choice.model, effort: choice.effort}
		status, err := s.verifySettings(thread, want)
		if err != nil {
			decision.providerChange = ""
			return turnStartParams{}, err
		}
		decision.configured = want
		decision.settingsStatus = status
	}
	if thread.ID != s.thread.ID {
		s.activateBranch(thread)
	}
	return turnStartParams{
		ThreadID: thread.ID,
		Model:    choice.model,
		Effort:   choice.effort,
		Input:    [1]textInput{{Type: "text", Text: prompt}},
	}, nil
}

func (s *promptSession) dispatchSettings(decision routeDecision) string {
	if s.singleRequest {
		return fmt.Sprintf("Single-request mode · thread %s. No separate settings acknowledgment.", s.thread.ID)
	}
	return fmt.Sprintf("Codex settings %s · thread %s.", decision.settingsStatus, s.thread.ID)
}
