package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSingleRequestPreparesOriginalInputOnOneIdleThread(t *testing.T) {
	var sent bytes.Buffer
	server := newAppServer(strings.NewReader(`{"id":1,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"}}}}`), &sent)
	session := promptSession{server: server, cwd: "/sample/repo", singleRequest: true}

	for _, trial := range []struct{ prompt, model, effort string }{
		{"  Change \"10\" to \"30\".  ", "sample-a", "low"},
		{"Why does that flag get ignored?", "sample-b", "high"},
	} {
		decision := routeDecision{routeChoice: routeChoice{provider: "openai", model: trial.model, effort: trial.effort}}
		params, err := session.prepareTurn(trial.prompt, &decision)
		if err != nil {
			t.Fatal(err)
		}
		want := turnStartParams{
			ThreadID: "fixture-thread", Model: trial.model, Effort: trial.effort,
			Input: [1]textInput{{Type: "text", Text: trial.prompt}},
		}
		if params != want {
			t.Fatalf("unexpected turn/start params: %+v", params)
		}
	}
	foreign := routeDecision{routeChoice: routeChoice{provider: "other", model: "sample-a", effort: "low"}}
	if _, err := session.prepareTurn("Prompt", &foreign); err == nil {
		t.Fatal("prepared a request for a different provider")
	}
	if got, want := strings.TrimSpace(sent.String()), `{"id":1,"method":"thread/start","params":{"cwd":"/sample/repo","ephemeral":true}}`; got != want {
		t.Fatalf("requests = %s, want %s", got, want)
	}
	decision := routeDecision{routeChoice: routeChoice{provider: "openai", model: "sample-b", effort: "high"}}
	params, err := session.prepareTurn("Original prompt", &decision)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(params)
	if err != nil || string(payload) != `{"threadId":"fixture-thread","model":"sample-b","effort":"high","input":[{"type":"text","text":"Original prompt"}]}` {
		t.Fatalf("wire payload = %s (%v)", payload, err)
	}
}

func TestStrictRouteWritesOnlyChangedSettingsAndReadsBack(t *testing.T) {
	var sent bytes.Buffer
	replies := fixtureThread(1, "sample-a", "medium", "idle") +
		fixtureThread(2, "sample-a", "medium", "idle") +
		"{\"id\":3,\"result\":{}}\n" +
		fixtureThread(4, "sample-b", "low", "idle") +
		fixtureThread(5, "sample-b", "low", "idle") +
		"{\"id\":6,\"result\":{}}\n" +
		fixtureThread(7, "sample-b", "high", "idle") +
		fixtureThread(8, "sample-b", "high", "idle")
	session := promptSession{server: newAppServer(strings.NewReader(replies), &sent), cwd: "/sample/repo"}

	for _, trial := range []struct {
		effort  string
		changed bool
	}{{"low", true}, {"high", true}, {"high", false}} {
		decision := routeDecision{routeChoice: routeChoice{provider: "openai", model: "sample-b", effort: trial.effort}}
		params, err := session.prepareTurn(" Original text ", &decision)
		if err != nil {
			t.Fatal(err)
		}
		if want := (modelSettings{"sample-b", trial.effort}); decision.configured != want || decision.settingsChanged != trial.changed {
			t.Fatalf("unexpected settings evidence: %+v", decision)
		}
		if params.Model != "sample-b" || params.Effort != trial.effort || params.ThreadID != "fixture-thread" || params.Input[0].Text != " Original text " {
			t.Fatalf("unexpected turn/start params: %+v", params)
		}
	}
	want := []string{
		`{"id":1,"method":"thread/start","params":{"cwd":"/sample/repo","ephemeral":true}}`,
		`{"id":2,"method":"thread/read","params":{"includeTurns":false,"threadId":"fixture-thread"}}`,
		`{"id":3,"method":"thread/settings/update","params":{"effort":"low","model":"sample-b","threadId":"fixture-thread"}}`,
		`{"id":4,"method":"thread/read","params":{"includeTurns":false,"threadId":"fixture-thread"}}`,
		`{"id":5,"method":"thread/read","params":{"includeTurns":false,"threadId":"fixture-thread"}}`,
		`{"id":6,"method":"thread/settings/update","params":{"effort":"high","threadId":"fixture-thread"}}`,
		`{"id":7,"method":"thread/read","params":{"includeTurns":false,"threadId":"fixture-thread"}}`,
		`{"id":8,"method":"thread/read","params":{"includeTurns":false,"threadId":"fixture-thread"}}`,
	}
	if got := strings.Split(strings.TrimSpace(sent.String()), "\n"); !slices.Equal(got, want) {
		t.Fatalf("unexpected request sequence:\n%s", sent.String())
	}
}

func TestStrictRouteHoldsWithoutVerifiedSettings(t *testing.T) {
	for _, trial := range []struct {
		name, replies, reason string
		updates               int
	}{
		{"effort mismatch", fixtureThread(2, "sample-a", "low", "idle") +
			"{\"id\":3,\"result\":{}}\n" + fixtureThread(4, "sample-a", "low", "idle"),
			"readback did not match", 1},
		{"active thread", fixtureThread(2, "sample-a", "low", "active"),
			"did not confirm an idle thread", 0},
		{"missing effort field", `{"id":2,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"},"model":"sample-a"}}}`,
			"did not expose model and effort settings", 0},
		{"missing update method", fixtureThread(2, "sample-a", "low", "idle") +
			"{\"id\":3,\"error\":{\"code\":-32600,\"message\":\"Invalid request: unknown variant `thread/settings/update`, synthetic-secret\"}}\n" +
			fixtureThread(4, "sample-a", "low", "idle"),
			"does not support thread/settings/update", 1},
	} {
		t.Run(trial.name, func(t *testing.T) {
			var sent bytes.Buffer
			replies := fixtureThread(1, "sample-a", "low", "idle") + trial.replies
			session := promptSession{server: newAppServer(strings.NewReader(replies), &sent)}
			decision := routeDecision{routeChoice: routeChoice{provider: "openai", model: "sample-a", effort: "high"}}
			params, err := session.prepareTurn("Original prompt", &decision)
			if err == nil || !strings.Contains(err.Error(), trial.reason) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("unexpected preflight result: %v", err)
			}
			if params != (turnStartParams{}) || decision.configured != (modelSettings{}) {
				t.Fatal("strict mode prepared a turn without confirming its settings")
			}
			if trial.name == "missing update method" {
				_, err = session.prepareTurn("Second original prompt", &decision)
				if err == nil || !strings.Contains(err.Error(), trial.reason) {
					t.Fatalf("expected the same capability gap, got %v", err)
				}
			}
			if strings.Contains(sent.String(), "Original prompt") || strings.Contains(sent.String(), "turn/start") ||
				strings.Count(sent.String(), "thread/settings/update") != trial.updates {
				t.Fatalf("unexpected requests:\n%s", sent.String())
			}
		})
	}
}

func fixtureThread(id int, model, effort, status string) string {
	return fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":%q},"model":%q,"reasoningEffort":%q}}}`+"\n", id, status, model, effort)
}
