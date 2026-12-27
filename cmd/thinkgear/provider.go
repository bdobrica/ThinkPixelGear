package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
)

type openedThread struct {
	Thread           codexThread
	Model            string          `json:"model"`
	Provider         string          `json:"modelProvider"`
	Effort           string          `json:"reasoningEffort"`
	Collaboration    json.RawMessage `json:"collaborationMode"`
	InitialTurnsPage struct {
		Data []struct {
			ID, Status string
		}
	} `json:"initialTurnsPage"`
	threadAccess
}

// Keep the full sandbox and approval values. A sandbox mode alone omits
// writable roots and network access, and approvals can be granular.
type threadAccess struct {
	CWD               string          `json:"cwd"`
	ApprovalPolicy    json.RawMessage `json:"approvalPolicy"`
	ApprovalsReviewer string          `json:"approvalsReviewer"`
	Sandbox           json.RawMessage `json:"sandbox"`
	PermissionProfile json.RawMessage `json:"activePermissionProfile"`
	WorkspaceRoots    json.RawMessage `json:"runtimeWorkspaceRoots"`
	DisabledPlugins   json.RawMessage `json:"disabledPluginIds"`
	Instructions      json.RawMessage `json:"instructionSources"`
}

func sameJSON(left, right json.RawMessage) bool {
	if len(left) == 0 || len(right) == 0 {
		return len(left) == len(right)
	}
	var a, b any
	return json.Unmarshal(left, &a) == nil && json.Unmarshal(right, &b) == nil && reflect.DeepEqual(a, b)
}

func (a threadAccess) complete() bool {
	var sandbox struct{ Type string }
	var approval any
	return filepath.IsAbs(a.CWD) && validBindingValue(a.ApprovalsReviewer) &&
		json.Unmarshal(a.Sandbox, &sandbox) == nil && sandbox.Type != "" &&
		json.Unmarshal(a.ApprovalPolicy, &approval) == nil && approval != nil
}

func (a threadAccess) matches(b threadAccess) bool {
	return filepath.Clean(a.CWD) == filepath.Clean(b.CWD) && a.ApprovalsReviewer == b.ApprovalsReviewer &&
		sameJSON(a.ApprovalPolicy, b.ApprovalPolicy) && sameJSON(a.Sandbox, b.Sandbox) &&
		sameJSON(a.PermissionProfile, b.PermissionProfile) && sameJSON(a.WorkspaceRoots, b.WorkspaceRoots) &&
		sameJSON(a.DisabledPlugins, b.DisabledPlugins) && sameJSON(a.Instructions, b.Instructions)
}

func (t codexThread) sameBranch(expected codexThread) bool {
	return t.CWD != "" && filepath.Clean(t.CWD) == filepath.Clean(expected.CWD) &&
		t.Parent == expected.Parent && reflect.DeepEqual(t.Ephemeral, expected.Ephemeral) &&
		sameJSON(t.Environments, expected.Environments)
}

type historyGrant struct {
	mode, provider, source string
}

func separateThreadMemory() map[string]bool {
	return map[string]bool{"use_memories": false, "generate_memories": false}
}

func (s *promptSession) allowHistory(args string) string {
	s.historyGrant = historyGrant{}
	if reason := s.holdReason(); reason != "" {
		return "Held locally. " + reason
	}
	if s.singleRequest {
		return "Provider switching requires strict Codex settings readback."
	}
	fields := strings.Fields(args)
	if len(fields) != 2 || (fields[0] != "fresh" && fields[0] != "fork") || !validBindingValue(fields[1]) {
		return "Use /history <fresh|fork> <provider>."
	}
	if s.thread.lastTurnID == "" || fields[1] == s.thread.Provider {
		return "A history choice requires an active thread with a turn and a different destination provider."
	}
	s.historyGrant = historyGrant{fields[0], fields[1], s.thread.ID}
	if fields[0] == "fork" {
		return fmt.Sprintf("Next prompt may share the active thread's history with %s if the policy permits a fork.", fields[1])
	}
	return fmt.Sprintf("Next prompt may switch to %s with separate conversation history.", fields[1])
}

func (s *promptSession) catalogForProvider(provider string) ([]catalogModel, error) {
	if provider == s.originalProvider {
		return s.catalog, nil
	}
	if models, ok := s.providerCatalogs[provider]; ok {
		return models, nil
	}
	models, err := s.server.providerCatalog(provider)
	if err != nil {
		return nil, errors.New("Codex could not list the configured provider's models")
	}
	if s.providerCatalogs == nil {
		s.providerCatalogs = make(map[string][]catalogModel)
	}
	s.providerCatalogs[provider] = models
	return models, nil
}

func (s *promptSession) switchProvider(prompt string, decision *routeDecision) (codexThread, error) {
	if s.privateRequested || s.checkoutHold != "" {
		return codexThread{}, errors.New("provider switching is held by the local disclosure policy")
	}
	if s.singleRequest {
		return codexThread{}, errors.New("provider switching requires strict Codex settings readback")
	}
	source, dest := s.thread, decision.provider
	if !s.originalAccess.complete() || filepath.Clean(s.originalAccess.CWD) != filepath.Clean(s.cwd) ||
		source.CWD == "" || filepath.Clean(source.CWD) != filepath.Clean(s.cwd) {
		return codexThread{}, errors.New("Codex did not expose the original checkout, approval policy and sandbox")
	}
	catalog, err := s.catalogForProvider(dest)
	if err != nil {
		return codexThread{}, err
	}
	if !findCatalogModel(catalog, decision.model).supportsEffort(decision.effort) {
		return codexThread{}, errors.New("the target Codex catalog did not advertise the selected model and effort")
	}

	mode := s.currentPolicy.Switching.CrossProviderHistory
	authorized := s.historyGrant == (historyGrant{mode, dest, source.ID})
	fork := mode == "fork" && source.lastTurnID != ""
	if fork {
		if source.Ephemeral == nil || *source.Ephemeral {
			return codexThread{}, errors.New("forking requires a saved thread. Restart the session with fork history enabled")
		}
		if !authorized {
			return codexThread{}, fmt.Errorf("a fork shares the latest thread's conversation and tool history. Use /history fork %s to authorize the next prompt, or pin an eligible slot on %s", dest, source.Provider)
		}
		if _, err := s.server.readIdleSettings(source); err != nil {
			return codexThread{}, err
		}
	} else if source.lastTurnID != "" && continuationText.MatchString(strings.ToLower(strings.TrimSpace(prompt))) && !authorized {
		return codexThread{}, fmt.Errorf("the destination lacks the latest conversation. Use /history fresh %s to continue with separate history, pin an eligible slot on %s, or enable fork history and authorize sharing", dest, source.Provider)
	}

	if !fork {
		previous := s.independentThreads[dest]
		if c := s.checkpoint; previous.ID == "" && c != nil {
			if branch, ok := c.record.Independent[dest]; ok {
				opened, err := s.reopenBranch(c.record, branch)
				if err != nil {
					return codexThread{}, err
				}
				previous = opened.Thread
				if s.independentThreads == nil {
					s.independentThreads = make(map[string]codexThread)
				}
				s.independentThreads[dest] = previous
			}
		}
		if previous.ID != "" {
			decision.providerHistoryMode = "reused independent thread"
			decision.providerChange = fmt.Sprintf("Provider %s → %s · reused thread %s with separate conversation history. Checkout, approvals and sandbox preserved.", source.Provider, dest, previous.ID)
			return previous, nil
		}
	}
	// Use the original host and checkout configuration for sandbox and tool
	// limits. Passing a legacy sandbox mode could replace a named profile.
	ephemeral := mode != "fork" && !s.saveSession
	config := map[string]any{"memories": separateThreadMemory()}
	if s.saveSession {
		config = savedThreadConfig()
	}
	config["model_reasoning_effort"] = decision.effort
	params := map[string]any{
		"cwd": s.cwd, "ephemeral": ephemeral, "modelProvider": dest, "model": decision.model,
		"config":         config,
		"approvalPolicy": s.originalAccess.ApprovalPolicy, "approvalsReviewer": s.originalAccess.ApprovalsReviewer,
	}
	method, parent := "thread/start", ""
	if fork {
		method, parent = "thread/fork", source.ID
		params["threadId"], params["lastTurnId"], params["excludeTurns"] = source.ID, source.lastTurnID, true
		params["deferGoalContinuation"] = true
	}
	opened, err := s.server.openThread(method, params)
	if err != nil {
		return codexThread{}, err
	}
	target := opened.Thread
	if target.ID == source.ID || s.seenThreads[target.ID] || target.Provider != dest || opened.Provider != dest ||
		target.Parent != parent || target.Ephemeral == nil || *target.Ephemeral != ephemeral {
		return codexThread{}, errors.New("Codex did not confirm the requested provider and new branch")
	}
	if s.seenThreads == nil {
		s.seenThreads = make(map[string]bool)
	}
	s.seenThreads[target.ID] = true
	if !s.originalAccess.matches(opened.threadAccess) || target.CWD == "" ||
		filepath.Clean(target.CWD) != filepath.Clean(s.cwd) || !sameJSON(source.Environments, target.Environments) {
		return codexThread{}, errors.New("Codex did not preserve the original checkout, environment, approvals and sandbox")
	}
	if opened.Model != decision.model || opened.Effort != decision.effort {
		return codexThread{}, errors.New("Codex did not open the target with the requested model and effort")
	}
	if fork {
		decision.providerHistoryMode = "authorized fork"
		decision.providerChange = fmt.Sprintf("Provider %s → %s · authorized fork from %s to %s. Checkout, approvals and sandbox preserved.", source.Provider, dest, parent, target.ID)
	} else {
		decision.providerHistoryMode = "fresh thread"
		decision.providerChange = fmt.Sprintf("Provider %s → %s · fresh thread %s with an empty conversation. Checkout, approvals and sandbox preserved.", source.Provider, dest, target.ID)
	}
	return target, nil
}

func (s *promptSession) activateBranch(target codexThread) {
	if s.seenThreads == nil {
		s.seenThreads = make(map[string]bool)
	}
	s.seenThreads[s.thread.ID] = true
	if s.thread.Parent == "" {
		if s.independentThreads == nil {
			s.independentThreads = make(map[string]codexThread)
		}
		s.independentThreads[s.thread.Provider] = s.thread
	}
	s.thread = target
}
