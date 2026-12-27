package main

import (
	"encoding/json"
	"errors"
	"fmt"
)

type codexThread struct {
	ID       string `json:"id"`
	Provider string `json:"modelProvider"`
	Status   struct {
		Type string `json:"type"`
	} `json:"status"`
}

func (s *appServer) startIdleThread(cwd string) (codexThread, error) {
	var result struct{ Thread codexThread }
	params := map[string]any{"cwd": cwd, "ephemeral": true}
	if err := s.call("thread/start", params, &result); err != nil {
		return codexThread{}, err
	}
	thread := result.Thread
	if !validBindingValue(thread.ID) || !validBindingValue(thread.Provider) || thread.Status.Type != "idle" {
		return codexThread{}, errors.New("thread/start: Codex did not return an idle thread with a provider")
	}
	return thread, nil
}

type textInput struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type turnStartParams struct {
	ThreadID string       `json:"threadId"`
	Model    string       `json:"model"`
	Effort   string       `json:"effort"`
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
	// Explicit null means unset. A missing field means we cannot verify it
	// on this host even if an update succeeds.
	var current modelSettings
	if json.Unmarshal(thread.Model, &current.model) != nil || json.Unmarshal(thread.Effort, &current.effort) != nil {
		return modelSettings{}, errors.New("Codex did not expose model and effort settings for readback")
	}
	return current, nil
}

func (s *promptSession) verifySettings(want modelSettings) (bool, error) {
	current, err := s.server.readIdleSettings(s.thread)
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
	params := map[string]string{"threadId": s.thread.ID, "effort": want.effort}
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
	configured, err := s.server.readIdleSettings(s.thread)
	if err != nil {
		return false, err
	}
	if configured != want {
		return false, errors.New("Codex settings readback did not match the requested model and effort")
	}
	return true, nil
}

func (s *promptSession) prepareTurn(prompt string, decision *routeDecision) (turnStartParams, error) {
	choice := decision.routeChoice
	if s.thread.ID == "" && s.threadStartErr == nil {
		s.thread, s.threadStartErr = s.server.startIdleThread(s.cwd)
	}
	if s.threadStartErr != nil {
		return turnStartParams{}, s.threadStartErr
	}
	if s.thread.Provider != choice.provider {
		return turnStartParams{}, errors.New("the route uses a different provider from the Codex thread")
	}
	if !s.singleRequest {
		want := modelSettings{model: choice.model, effort: choice.effort}
		changed, err := s.verifySettings(want)
		if err != nil {
			return turnStartParams{}, err
		}
		decision.configured = want
		decision.settingsChanged = changed
	}
	return turnStartParams{
		ThreadID: s.thread.ID,
		Model:    choice.model,
		Effort:   choice.effort,
		Input:    [1]textInput{{Type: "text", Text: prompt}},
	}, nil
}

func (s *promptSession) previewDispatch(prompt string, decision *routeDecision) string {
	params, err := s.prepareTurn(prompt, decision)
	if err != nil {
		return "Held locally. " + err.Error() + "."
	}
	if s.singleRequest {
		return fmt.Sprintf("Single-request preview · thread %s · %s · %s effort. Codex would receive the pair with the input, without a separate pre-submit acknowledgment.",
			params.ThreadID, params.Model, params.Effort)
	}
	status := "already matched"
	if decision.settingsChanged {
		status = "updated and verified"
	}
	return fmt.Sprintf("Codex settings %s · thread %s.", status, params.ThreadID)
}
