package main

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestPrivateConversationDoesNotCreateOrdinaryDecisions(t *testing.T) {
	profile := privateProfile{model: "fixture-local", effort: "low"}
	var sent, out bytes.Buffer
	s := promptSession{privateRequested: true}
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
