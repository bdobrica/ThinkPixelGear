package main

import (
	"bufio"
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPrivateConversationDoesNotCreateOrdinaryDecisions(t *testing.T) {
	profile := privateProfile{model: "fixture-local", effort: "low"}
	var sent, out bytes.Buffer
	s := promptSession{privateRequested: true}
	s.currentPolicy.Router.DecisionProvider = "jev"
	s.classifierClient = &http.Client{Transport: jevTransportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("an active private conversation contacted Jev")
		return nil, nil
	})}
	ephemeral := true
	opened := providerTestOpened(&promptSession{cwd: privateWorkdir}, "private-thread", privateProvider, "", profile.model, profile.effort, ephemeral)
	opened["approvalPolicy"] = "never"
	opened["sandbox"] = map[string]string{"type": "dangerFullAccess"}
	var responses strings.Builder
	responses.WriteString(providerTestResult(t, 1, opened))
	responses.WriteString(providerTestRead(t, 2, &promptSession{cwd: privateWorkdir}, "private-thread", privateProvider, "", profile.model, profile.effort, ephemeral))
	for _, trial := range []struct{ read, send int }{{3, 4}, {5, 6}} {
		responses.WriteString(providerTestRead(t, trial.read, &promptSession{cwd: privateWorkdir}, "private-thread", privateProvider, "", profile.model, profile.effort, ephemeral))
		fmt.Fprintf(&responses, "{\"id\":%d,\"result\":{\"turn\":{\"id\":\"private-turn-%d\"}}}\n", trial.send, trial.send)
		fmt.Fprintf(&responses, "{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"private-thread\",\"turn\":{\"id\":\"private-turn-%d\",\"status\":\"completed\"}}}\n", trial.send)
	}
	server := newAppServer(strings.NewReader(responses.String()), &sent)
	conversation, err := openPrivateConversation(server, profile)
	if err != nil {
		t.Fatal(err)
	}
	s.privateConversation = conversation
	s.setupOrdinary = func(policy) error {
		t.Fatal("private turns must bypass ordinary setup")
		return nil
	}
	const first = "  Inspect the private log.  "
	const next = "Continue with the private fixture."
	if err := s.run(bufio.NewScanner(strings.NewReader(first+"\n/why\n"+next+"\n/why\n")), &out); err != nil {
		t.Fatal(err)
	}
	calls := providerTestCalls(t, &sent, "thread/start", "thread/read", "thread/read", "turn/start", "thread/read", "turn/start")
	for i, want := range map[int]string{3: first, 5: next} {
		got := calls[i]["input"].([]any)
		if len(got) != 1 || got[0].(map[string]any)["text"] != want ||
			calls[i]["model"] != profile.model || calls[i]["effort"] != profile.effort {
			t.Fatalf("private turn payload = %v", calls[i])
		}
	}
	if s.nextDecisionID != 0 || s.lastDecision.id != 0 || s.task.hasPriorTurn ||
		strings.Count(out.String(), "No routing decision yet.") != 2 || strings.Contains(out.String(), "private-thread") ||
		strings.Contains(out.String(), "private-turn-") {
		t.Fatalf("private work entered routing inspection:\n%s", &out)
	}
}

func TestPrivacyResetStartsFreshWithoutSummary(t *testing.T) {
	s, oldCalls := providerTestSession(t, "fork")
	s.lastDecision.id = 1
	s.task = taskState{hasPriorTurn: true, resolution: knownFix}
	s.pin = modelPin{slot: "high", effort: "max"}
	s.allowHistory("fork ZAI")
	closed := false
	s.server = newAppServer(strings.NewReader(""), oldCalls)
	s.server.close = func() { closed = true }
	s.enterPrivacyHold()
	archived := false
	s.privateConversation = &privateConversation{finish: func() (string, error) {
		archived = true
		return "/vault/workspace.tar.age", nil
	}}
	message, _ := s.handleControl("/privacy off")
	if !strings.Contains(message, "Encrypted workspace saved") || !closed || !archived ||
		s.privateRequested || s.privateConversation != nil || s.lastDecision.id != 0 ||
		s.task.hasPriorTurn || s.pin.slot != "" || s.historyGrant.source != "" || oldCalls.Len() != 0 {
		t.Fatal("reset retained old state or did not close both conversations")
	}
	var freshCalls bytes.Buffer
	start := strings.Replace(fixtureThread(1, "sample", "low", "idle"), "fixture-thread", "fresh-ordinary", 1)
	read := strings.Replace(fixtureThread(2, "sample", "low", "idle"), "fixture-thread", "fresh-ordinary", 1)
	s.server = newAppServer(strings.NewReader(start+read), &freshCalls)
	decision := providerTestDecision("openai", "sample", "low")
	params, err := s.prepareTurn("  New ordinary text.  ", &decision)
	if err != nil || params.ThreadID != "fresh-ordinary" || params.Input[0].Text != "  New ordinary text.  " {
		t.Fatalf("ordinary turn after reset = %+v, %v", params, err)
	}
	calls := providerTestCalls(t, &freshCalls, "thread/start", "thread/read")
	if calls[0]["cwd"] != s.cwd || calls[0]["input"] != nil || calls[0]["threadId"] != nil {
		t.Fatalf("reset tried to seed an old thread: %v", calls[0])
	}
}
