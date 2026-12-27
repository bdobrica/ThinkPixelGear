package main

import (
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

func (s *promptSession) prepareTurn(prompt string, choice routeChoice) (turnStartParams, error) {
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
		return turnStartParams{}, errors.New("strict mode requires settings readback, which is unavailable")
	}
	return turnStartParams{
		ThreadID: s.thread.ID,
		Model:    choice.model,
		Effort:   choice.effort,
		Input:    [1]textInput{{Type: "text", Text: prompt}},
	}, nil
}

func (s *promptSession) previewDispatch(prompt string, decision routeDecision) string {
	params, err := s.prepareTurn(prompt, decision.routeChoice)
	if err != nil {
		return "Held locally. " + err.Error() + "."
	}
	return fmt.Sprintf("Single-request preview · thread %s · %s · %s effort. Codex would receive the pair with the input, without a separate pre-submit acknowledgment.",
		params.ThreadID, params.Model, params.Effort)
}
