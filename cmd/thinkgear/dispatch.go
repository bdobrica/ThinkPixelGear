package main

import (
	"encoding/json"
	"errors"
	"fmt"
)

type codexThread struct {
	ID           string          `json:"id"`
	Provider     string          `json:"modelProvider"`
	CWD          string          `json:"cwd"`
	Parent       string          `json:"forkedFromId"`
	Ephemeral    *bool           `json:"ephemeral"`
	Environments json.RawMessage `json:"environments"`
	lastTurnID   string
	Status       struct {
		Type string `json:"type"`
	} `json:"status"`
}

func (s *appServer) openThread(method string, params map[string]any) (openedThread, error) {
	var result openedThread
	if err := s.call(method, params, &result); err != nil {
		return openedThread{}, err
	}
	thread := result.Thread
	if !validBindingValue(thread.ID) || !validBindingValue(thread.Provider) || thread.Status.Type != "idle" {
		return openedThread{}, errors.New(method + ": Codex did not return an idle thread with a provider")
	}
	return result, nil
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
		Thread struct {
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

func (s *promptSession) verifySettings(thread codexThread, want modelSettings) (bool, error) {
	current, err := s.server.readIdleSettings(thread)
	if err != nil {
		return false, err
	}
	if current == want {
		return false, nil
	}
	const updateMethod = "thread/settings/update"
	if s.settingsUpdateUnavailable {
		return false, errors.New("Codex does not support " + updateMethod)
	}
	params := map[string]string{"threadId": thread.ID, "effort": want.effort}
	if current.model != want.model {
		params["model"] = want.model
	}
	var result struct{}
	if err := s.server.call(updateMethod, params, &result); err != nil {
		if methodUnavailable(err) {
			s.settingsUpdateUnavailable = true
			return false, errors.New("Codex does not support " + updateMethod)
		}
		return false, err
	}
	configured, err := s.server.readIdleSettings(thread)
	if err != nil {
		return false, err
	}
	if configured != want {
		return false, errors.New("Codex settings readback did not match the requested model and effort")
	}
	return true, nil
}

func (s *promptSession) ensureIdleThread() error {
	if s.thread.ID == "" && s.threadStartErr == nil {
		p := s.currentPolicy
		switching := !s.singleRequest && p.rubrics.topic != nil && validateBinding(p.Models.Sensitive) == nil
		save := switching && p.Switching.CrossProviderHistory == "fork"
		params := map[string]any{"cwd": s.cwd, "ephemeral": !save}
		if switching {
			params["config"] = map[string]any{"memories": separateThreadMemory()}
		}
		started, err := s.server.openThread("thread/start", params)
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
		changed, err := s.verifySettings(thread, want)
		if err != nil {
			decision.providerChange = ""
			return turnStartParams{}, err
		}
		decision.configured = want
		decision.settingsChanged = changed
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
	status := "already matched"
	if decision.settingsChanged {
		status = "updated and verified"
	}
	return fmt.Sprintf("Codex settings %s · thread %s.", status, s.thread.ID)
}
