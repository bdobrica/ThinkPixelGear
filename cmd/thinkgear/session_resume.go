package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
)

func savedThreadConfig() map[string]any {
	return map[string]any{
		"memories": separateThreadMemory(),
		"features": map[string]bool{"goals": false},
	}
}

func sessionDisclosure(p policy) string {
	data, _ := json.Marshal([]any{p.Sharing.ProtectedPaths, p.Switching.CrossProviderHistory})
	return policyDigest(data)
}

func sessionAccess(access threadAccess, environments json.RawMessage) string {
	// Normalize object key order before comparing equivalent host replies.
	data, _ := json.Marshal([]any{access, environments})
	var normalized any
	if json.Unmarshal(data, &normalized) != nil {
		return ""
	}
	data, _ = json.Marshal(normalized)
	return policyDigest(data)
}

func (s *promptSession) savedHostScope() (string, error) {
	home := s.server.codexHome
	if !filepath.IsAbs(home) {
		return "", errors.New("Codex did not report its state directory")
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", errors.New("could not verify the Codex state directory")
	}
	for _, checkout := range s.disclosure.roots {
		if !stateOutsideCheckout(home, checkout) {
			return "", errors.New("Codex state must be outside the checkout to save a session")
		}
	}

	var account struct {
		Account struct {
			Type, Email, WorkspaceName string
		}
		UserID           string
		WorkspaceRouting struct {
			ChatGPTAccountID, BackendOrigin string
		}
		RequiresOpenAIAuth *bool
	}
	if err := s.server.call("account/read", map[string]bool{"refreshToken": false}, &account); err != nil || account.RequiresOpenAIAuth == nil {
		return "", errors.New("could not verify the Codex account scope")
	}
	type providerRoute struct {
		BaseURL  string `json:"base_url"`
		WireAPI  string `json:"wire_api"`
		Project  string `json:"project_id"`
		Location string `json:"location"`
	}
	var result struct {
		Config *struct {
			DefaultProvider string                   `json:"model_provider"`
			OpenAIBaseURL   string                   `json:"openai_base_url"`
			Providers       map[string]providerRoute `json:"model_providers"`
			ApprovalPolicy  any                      `json:"approval_policy"`
			Reviewer        string                   `json:"approvals_reviewer"`
			SandboxMode     string                   `json:"sandbox_mode"`
			WorkspaceWrite  any                      `json:"sandbox_workspace_write"`
			DefaultProfile  string                   `json:"default_permissions"`
			Profiles        any                      `json:"permissions"`
		}
	}
	params := map[string]any{"cwd": s.cwd, "includeLayers": false, "excludeOrigins": true}
	if err := s.server.call("config/read", params, &result); err != nil || result.Config == nil {
		return "", errors.New("could not verify the Codex provider configuration")
	}
	cfg := result.Config
	ordinary := cfg.DefaultProvider
	if ordinary == "" {
		ordinary = "openai"
	}
	sensitive := s.currentPolicy.Models.Sensitive.Provider
	routes := map[string]providerRoute{}
	for _, id := range []string{ordinary, sensitive} {
		if route, ok := cfg.Providers[id]; ok {
			route.BaseURL = providerEndpoint(route.BaseURL)
			routes[id] = route
		}
	}
	// The RPC reports account metadata and configuration, never the active
	// identity behind a provider API key. Keep only a digest of routing scope.
	data, _ := json.Marshal([]any{home, account, ordinary, sensitive, routes,
		providerEndpoint(cfg.OpenAIBaseURL), providerEndpoint(os.Getenv("OPENAI_BASE_URL")),
		cfg.ApprovalPolicy, cfg.Reviewer, cfg.SandboxMode, cfg.WorkspaceWrite, cfg.DefaultProfile, cfg.Profiles})
	return policyDigest(data), nil
}

func providerEndpoint(value string) string {
	endpoint, err := url.Parse(value)
	if err != nil {
		return ""
	}
	return endpoint.Scheme + "://" + endpoint.Host + endpoint.EscapedPath()
}

func (s *promptSession) startCheckpoint() error {
	host, err := s.savedHostScope()
	if err != nil {
		return err
	}
	id := "s-" + rand.Text()
	c, err := lockSessionCheckpoint(s.disclosure, id, true)
	if err != nil {
		return err
	}
	c.record = sessionRecord{Version: 1, ID: id, Host: host, Disclosure: sessionDisclosure(s.currentPolicy)}
	s.checkpoint = c
	return nil
}

func (s *promptSession) saveCheckpoint(out io.Writer) {
	c := s.checkpoint
	if c == nil {
		return
	}
	r := &c.record
	r.Active = saveBranch(s.thread)
	if r.Independent == nil {
		r.Independent = make(map[string]savedBranch)
	}
	for provider, thread := range s.independentThreads {
		if branch := saveBranch(thread); branch.valid() {
			r.Independent[provider] = branch
		}
	}
	if r.Independent[s.thread.Provider].ID == s.thread.ID {
		delete(r.Independent, s.thread.Provider)
	}
	r.HasTask, r.Resolution, r.Pressure = s.task.hasPriorTurn, s.task.resolution, s.task.pressure
	first := !c.published
	if err := c.save(); err != nil {
		fmt.Fprintln(out, "Could not save the ordinary session checkpoint. This task state remains in memory.")
	} else if first {
		fmt.Fprintln(out, "Saved ordinary session "+r.ID+". Use /resume "+r.ID+" in a new launch.")
	}
}

func (s *promptSession) resetTask() string {
	s.checkPrivacyLock()
	if reason := s.holdReason(); reason != "" {
		return "Held locally. " + reason
	}
	s.task = taskState{}
	s.pressureBeforeOutcome = taskPressure{}
	s.cacheObservation = cacheObservation{}
	if err := s.saveCheckpointTask(); err != nil {
		return "Task reset in this session. Could not save the reset."
	}
	return "Task state reset. Continue in the current conversation."
}

func (s *promptSession) saveCheckpointTask() error {
	if c := s.checkpoint; c != nil && c.published {
		c.record.HasTask, c.record.Resolution, c.record.Pressure = s.task.hasPriorTurn, s.task.resolution, s.task.pressure
		return c.save()
	}
	return nil
}

func (s *promptSession) resumeOrdinary(id string) error {
	if !savedSessionID.MatchString(id) {
		return errors.New("use /resume <saved-session-id> with an ordinary s- ID")
	}
	s.checkPrivacyLock()
	if reason := s.holdReason(); reason != "" {
		return errors.New(reason)
	}
	if s.resumeBlocked || s.singleRequest || s.thread.ID != "" || s.threadStartErr != nil || s.pendingSummary != "" {
		return errors.New("resume requires a fresh ordinary launcher in strict mode")
	}
	current, err := s.reloadPolicy()
	if err != nil {
		return err
	}
	d, err := newDisclosureCheck(s.cwd, current.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	if reason := d.checkCheckout(); reason != "" {
		return errors.New(reason)
	}
	s.disclosure = d
	c, err := lockSessionCheckpoint(d, id, false)
	if err != nil {
		return err
	}
	accepted := false
	defer func() {
		if !accepted {
			c.lock.Close()
		}
	}()
	r := c.record
	if sessionDisclosure(current) != r.Disclosure {
		return errors.New("the checkout's protected paths or history policy changed. Start a fresh session")
	}
	if err := s.setupOrdinary(current); err != nil {
		return err
	}
	host, err := s.savedHostScope()
	if err != nil {
		return err
	}
	if host != r.Host {
		return errors.New("the Codex home, account scope, provider configuration or permissions changed")
	}
	opened, err := s.reopenBranch(r, r.Active)
	if err != nil {
		s.closeOrdinary()
		return err
	}
	s.thread, s.originalProvider, s.originalAccess = opened.Thread, r.OriginalProvider, opened.threadAccess
	s.task = taskState{hasPriorTurn: r.HasTask, resolution: r.Resolution, pressure: r.Pressure}
	s.pin, s.sensitiveOnce, s.historyGrant = modelPin{}, false, historyGrant{}
	s.lastDecision, s.historySession = routeDecision{}, ""
	s.checkpoint, s.saveSession, accepted = c, true, true
	return nil
}

func (s *promptSession) reopenBranch(r sessionRecord, branch savedBranch) (openedThread, error) {
	if branch.Provider != r.OriginalProvider {
		p := s.currentPolicy
		if p.rubrics.topic == nil || p.Models.Sensitive.Provider != branch.Provider || validateBinding(p.Models.Sensitive) != nil {
			return openedThread{}, errors.New("the saved thread's provider is no longer enabled")
		}
	}
	var before struct {
		Thread codexThread
	}
	if err := s.server.call("thread/read", map[string]any{"threadId": branch.ID, "includeTurns": false}, &before); err != nil {
		return openedThread{}, err
	}
	if !s.matchesSavedBranch(before.Thread, branch) || before.Thread.Status.Type != "notLoaded" {
		return openedThread{}, errors.New("Codex did not confirm the saved inactive ordinary branch and working directory")
	}
	params := map[string]any{
		"threadId": branch.ID, "cwd": s.cwd, "modelProvider": branch.Provider,
		"excludeTurns": true, "config": savedThreadConfig(),
		"initialTurnsPage": map[string]any{"limit": 1, "sortDirection": "desc", "itemsView": "notLoaded"},
	}
	opened, err := s.server.openThread("thread/resume", params)
	if err != nil {
		return openedThread{}, err
	}
	if !s.matchesSavedBranch(opened.Thread, branch) || opened.Provider != branch.Provider ||
		!opened.threadAccess.complete() || sessionAccess(opened.threadAccess, opened.Thread.Environments) != r.Access {
		return openedThread{}, errors.New("Codex did not preserve the saved branch, checkout, approvals and sandbox")
	}
	if len(opened.InitialTurnsPage.Data) != 1 || opened.InitialTurnsPage.Data[0].ID != branch.LastTurn {
		return openedThread{}, errors.New("the saved branch has changed since its last checkpoint")
	}
	switch opened.InitialTurnsPage.Data[0].Status {
	case "completed", "failed", "interrupted":
	default:
		return openedThread{}, errors.New("Codex did not confirm a finished turn at the saved checkpoint")
	}
	opened.Thread.lastTurnID = branch.LastTurn
	return opened, nil
}

func (s *promptSession) matchesSavedBranch(t codexThread, b savedBranch) bool {
	return t.ID == b.ID && t.Provider == b.Provider && t.Parent == b.Parent &&
		t.Ephemeral != nil && !*t.Ephemeral && t.CWD != "" && filepath.Clean(t.CWD) == filepath.Clean(s.cwd)
}

func checkResumeCollaboration(wire json.RawMessage, model, effort string) error {
	if len(wire) == 0 || string(wire) == "null" {
		return nil
	}
	// Codex 0.180 reports the default mode explicitly on resume. It may
	// describe the effective pair but cannot carry a preset or instructions.
	var mode struct {
		Mode     string
		Settings struct {
			Model        string
			Effort       json.RawMessage `json:"reasoning_effort"`
			Instructions *string         `json:"developer_instructions"`
		}
	}
	var reportedEffort string
	if json.Unmarshal(wire, &mode) == nil && mode.Mode == "default" && mode.Settings.Model == model &&
		model != "" && mode.Settings.Instructions == nil &&
		json.Unmarshal(mode.Settings.Effort, &reportedEffort) == nil && reportedEffort == effort {
		return nil
	}
	return errors.New("Codex reported a conflicting collaboration preset on resume")
}

func (s *promptSession) resumeStatus() string {
	return fmt.Sprintf("Resumed ordinary session %s · %s · thread %s.", s.checkpoint.record.ID, s.thread.Provider, s.thread.ID)
}
