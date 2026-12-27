package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFreshProviderUsesSeparateConversation(t *testing.T) {
	session, sent := providerTestSession(t, "fresh")
	start := providerTestResult(t, 1, providerTestOpened(session, "glm-thread", "ZAI", "", "glm-5.4", "high", true))
	readGLM := providerTestRead(t, 2, session, "glm-thread", "ZAI", "", "glm-5.4", "high", true)
	readHome := providerTestRead(t, 3, session, "ordinary-thread", "openai", "", "sample", "low", true)
	session.server = newAppServer(strings.NewReader(start+readGLM+readHome), sent)

	prompt := "  Continue with the synthetic example.  "
	decision := providerTestDecision("ZAI", "glm-5.4", "high")
	if _, err := session.prepareTurn(prompt, &decision); err == nil || !strings.Contains(err.Error(), "/history fresh ZAI") || sent.Len() != 0 {
		t.Fatalf("fresh follow-up was not held before creating a thread: %v\n%s", err, sent)
	}
	session.allowHistory("fresh ZAI")
	params, err := session.prepareTurn(prompt, &decision)
	if err != nil || params.ThreadID != "glm-thread" || params.Input[0].Text != prompt ||
		decision.configured.effort != "high" || !strings.Contains(decision.providerChange, "empty conversation") {
		t.Fatalf("fresh switch = %+v, %v, %s", params, err, decision.providerChange)
	}
	session.thread.lastTurnID = "glm-turn"
	decision = providerTestDecision("openai", "sample", "low")
	params, err = session.prepareTurn("Fix a typo in README.md.", &decision)
	if err != nil || params.ThreadID != "ordinary-thread" || !strings.Contains(decision.providerChange, "reused thread") {
		t.Fatalf("fresh return = %+v, %v, %s", params, err, decision.providerChange)
	}
	calls := providerTestCalls(t, sent, "thread/start", "thread/read", "thread/read")
	request := calls[0]
	if request["modelProvider"] != "ZAI" || request["model"] != "glm-5.4" || request["cwd"] != session.cwd ||
		request["ephemeral"] != true || request["approvalPolicy"] != "on-request" || request["approvalsReviewer"] != "user" ||
		request["threadId"] != nil || request["input"] != nil || request["lastTurnId"] != nil {
		t.Fatalf("unexpected fresh request: %+v", request)
	}
}

func TestAuthorizedProviderForkFollowsLatestBranch(t *testing.T) {
	session, sent := providerTestSession(t, "fork")
	readHome := providerTestRead(t, 1, session, "ordinary-thread", "openai", "", "sample", "low", false)
	forkGLM := providerTestResult(t, 2, providerTestOpened(session, "glm-thread", "ZAI", "ordinary-thread", "glm-5.4", "high", false))
	readGLM := providerTestRead(t, 3, session, "glm-thread", "ZAI", "ordinary-thread", "glm-5.4", "high", false)
	readSource := providerTestRead(t, 4, session, "glm-thread", "ZAI", "ordinary-thread", "glm-5.4", "high", false)
	forkHome := providerTestResult(t, 5, providerTestOpened(session, "return-thread", "openai", "glm-thread", "sample", "low", false))
	readReturn := providerTestRead(t, 6, session, "return-thread", "openai", "glm-thread", "sample", "low", false)
	session.server = newAppServer(strings.NewReader(readHome+forkGLM+readGLM+readSource+forkHome+readReturn), sent)
	session.server.close = func() {}

	decision := providerTestDecision("ZAI", "glm-5.4", "high")
	session.allowHistory("fork another-provider")
	if _, err := session.prepareTurn("Harmless second marker.", &decision); err == nil || !strings.Contains(err.Error(), "/history fork ZAI") || sent.Len() != 0 {
		t.Fatalf("wrong destination grant allowed a fork: %v\n%s", err, sent)
	}
	session.allowHistory("fork ZAI")
	if _, err := session.prepareTurn("Harmless second marker.", &decision); err != nil || session.thread.ID != "glm-thread" {
		t.Fatalf("fork to ZAI = %v, %s", err, session.thread.ID)
	}
	session.thread.lastTurnID = "latest-glm-turn"
	decision = providerTestDecision("openai", "sample", "low")
	if _, err := session.prepareTurn("Harmless third marker.", &decision); err == nil || !strings.Contains(err.Error(), "/history fork openai") {
		t.Fatalf("return fork proceeded without a new grant: %v", err)
	}
	session.allowHistory("fork openai")
	if _, err := session.prepareTurn("Harmless third marker.", &decision); err != nil || session.thread.Parent != "glm-thread" {
		t.Fatalf("fork to original provider = %v, %s", err, session.thread.Parent)
	}
	calls := providerTestCalls(t, sent, "thread/read", "thread/fork", "thread/read", "thread/read", "thread/fork", "thread/read")
	for _, trial := range []struct {
		request                   map[string]any
		thread, turn, destination string
	}{
		{calls[1], "ordinary-thread", "ordinary-turn", "ZAI"},
		{calls[4], "glm-thread", "latest-glm-turn", "openai"},
	} {
		if trial.request["threadId"] != trial.thread || trial.request["lastTurnId"] != trial.turn ||
			trial.request["modelProvider"] != trial.destination || trial.request["excludeTurns"] != true ||
			trial.request["deferGoalContinuation"] != true || trial.request["ephemeral"] != false || trial.request["input"] != nil {
			t.Fatalf("unexpected fork: %+v", trial.request)
		}
	}
	session.thread.lastTurnID = "return-turn"
	session.allowHistory("fork ZAI")
	session.handleControl("/privacy on")
	if session.historyGrant != (historyGrant{}) || session.thread.ID != "" || session.independentThreads != nil || session.seenThreads != nil {
		t.Fatal("privacy entry retained ordinary branch state")
	}
	if _, err := session.switchProvider("Private marker.", &decision); err == nil {
		t.Fatal("private state allowed a provider switch")
	}
	if message, _ := session.handleControl("/history fork ZAI"); !strings.Contains(message, privateHold) {
		t.Fatal(message)
	}
	session.handleControl("/privacy off")
	if message, _ := session.handleControl("/history fork ZAI"); !strings.Contains(message, "requires an active thread") {
		t.Fatal(message)
	}
	providerTestCalls(t, sent, "thread/read", "thread/fork", "thread/read", "thread/read", "thread/fork", "thread/read")
}

func TestProviderMismatchHoldsBeforeSubmit(t *testing.T) {
	for _, trial := range []struct {
		name string
		edit func(map[string]any)
		want string
	}{
		{"provider", func(r map[string]any) { r["modelProvider"] = "openai" }, "provider and new branch"},
		{"reused id", func(r map[string]any) { r["thread"].(map[string]any)["id"] = "ordinary-thread" }, "provider and new branch"},
		{"unexpected parent", func(r map[string]any) { r["thread"].(map[string]any)["forkedFromId"] = "unknown" }, "provider and new branch"},
		{"network access", func(r map[string]any) { r["sandbox"] = map[string]any{"type": "workspaceWrite", "networkAccess": true} }, "approvals and sandbox"},
		{"approval", func(r map[string]any) { r["approvalPolicy"] = "never" }, "approvals and sandbox"},
		{"workdir", func(r map[string]any) { r["thread"].(map[string]any)["cwd"] = "elsewhere" }, "approvals and sandbox"},
		{"effort", func(r map[string]any) { r["reasoningEffort"] = "low" }, "requested model and effort"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			session, sent := providerTestSession(t, "fresh")
			result := providerTestOpened(session, "glm-thread", "ZAI", "", "glm-5.4", "high", true)
			trial.edit(result)
			session.server = newAppServer(strings.NewReader(providerTestResult(t, 1, result)), sent)
			decision := providerTestDecision("ZAI", "glm-5.4", "high")
			params, err := session.prepareTurn("  Local synthetic input.  ", &decision)
			if err == nil || !strings.Contains(err.Error(), trial.want) || params != (turnStartParams{}) ||
				session.thread.ID != "ordinary-thread" || decision.configured != (modelSettings{}) {
				t.Fatalf("prepared an unverified route: %+v, %v, %s", params, err, session.thread.ID)
			}
			providerTestCalls(t, sent, "thread/start")
			if strings.Contains(sent.String(), "Local synthetic input.") {
				t.Fatal("preflight received prompt text")
			}
		})
	}
}

func providerTestDecision(provider, model, effort string) routeDecision {
	return routeDecision{routeChoice: routeChoice{provider: provider, model: model, effort: effort}}
}

func providerTestSession(t *testing.T, mode string) (*promptSession, *bytes.Buffer) {
	cwd := filepath.Join(t.TempDir(), "sample")
	ephemeral := mode == "fresh"
	approval := json.RawMessage(`"on-request"`)
	access := threadAccess{CWD: cwd, ApprovalPolicy: approval, ApprovalsReviewer: "user", Sandbox: json.RawMessage(`{"networkAccess":false,"type":"workspaceWrite"}`)}
	session := &promptSession{
		cwd: cwd, originalProvider: "openai", originalAccess: access,
		thread:  codexThread{ID: "ordinary-thread", Provider: "openai", CWD: cwd, Ephemeral: &ephemeral, lastTurnID: "ordinary-turn"},
		catalog: []catalogModel{testCatalogModel("sample", "low", "low")},
		providerCatalogs: map[string][]catalogModel{
			"ZAI": {testCatalogModel("glm-5.4", "high", "low", "high")},
		},
	}
	session.currentPolicy.Switching.CrossProviderHistory = mode
	return session, &bytes.Buffer{}
}

func providerTestOpened(session *promptSession, id, provider, parent, model, effort string, ephemeral bool) map[string]any {
	return map[string]any{
		"thread": map[string]any{
			"id": id, "modelProvider": provider, "cwd": session.cwd, "ephemeral": ephemeral, "forkedFromId": parent,
			"model": model, "reasoningEffort": effort, "status": map[string]string{"type": "idle"},
		},
		"cwd": session.cwd, "modelProvider": provider, "model": model, "reasoningEffort": effort,
		"approvalPolicy": "on-request", "approvalsReviewer": "user", "sandbox": map[string]any{"type": "workspaceWrite", "networkAccess": false},
	}
}

func providerTestRead(t *testing.T, id int, session *promptSession, thread, provider, parent, model, effort string, ephemeral bool) string {
	result := providerTestOpened(session, thread, provider, parent, model, effort, ephemeral)
	return providerTestResult(t, id, map[string]any{"thread": result["thread"]})
}

func providerTestResult(t *testing.T, id int, data any) string {
	t.Helper()
	result, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"id":%d,"result":%s}`+"\n", id, result)
}

func providerTestCalls(t *testing.T, sent *bytes.Buffer, want ...string) []map[string]any {
	t.Helper()
	var methods []string
	var params []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(sent.String()), "\n") {
		var request struct {
			Method string
			Params map[string]any
		}
		if err := json.Unmarshal([]byte(line), &request); err != nil {
			t.Fatal(err)
		}
		methods = append(methods, request.Method)
		params = append(params, request.Params)
	}
	if !slices.Equal(methods, want) {
		t.Fatalf("methods = %q, want %q", methods, want)
	}
	return params
}
