package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	defer func() {
		if session.server.stopReading != nil {
			close(session.server.stopReading)
		}
	}()

	for _, trial := range []struct {
		effort string
		status string
	}{{"low", "updated and verified"}, {"high", "updated and verified"}, {"high", "already matched"}} {
		decision := routeDecision{routeChoice: routeChoice{provider: "openai", model: "sample-b", effort: trial.effort}}
		params, err := session.prepareTurn(" Original text ", &decision)
		if err != nil {
			t.Fatal(err)
		}
		if want := (modelSettings{"sample-b", trial.effort}); decision.configured != want || decision.settingsStatus != trial.status {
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
		{"reported collaboration preset", threadWithPreset(fixtureThread(2, "sample-a", "high", "idle")),
			"conflicting collaboration preset", 0},
		{"preset after settings update", fixtureThread(2, "sample-a", "low", "idle") +
			"{\"id\":3,\"result\":{}}\n" + threadWithPreset(fixtureThread(4, "sample-a", "high", "idle")),
			"conflicting collaboration preset", 1},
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
			defer func() {
				if session.server.stopReading != nil {
					close(session.server.stopReading)
				}
			}()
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

func TestSingleRequestHoldsReportedPreset(t *testing.T) {
	var sent bytes.Buffer
	server := newAppServer(strings.NewReader(threadWithPreset(fixtureThread(1, "sample-a", "low", "idle"))), &sent)
	session := promptSession{server: server, singleRequest: true}
	decision := providerTestDecision("openai", "sample-a", "low")
	params, err := session.prepareTurn("Original prompt", &decision)
	if err == nil || !strings.Contains(err.Error(), "conflicting collaboration preset") || params != (turnStartParams{}) {
		t.Fatalf("prepared a single request with a preset: %+v, %v", params, err)
	}
	providerTestCalls(t, &sent, "thread/start")
}

func threadWithPreset(frame string) string {
	return strings.Replace(frame, `"status":`, `"collaborationMode":{"mode":"plan","settings":{"model":"preset-model","reasoning_effort":"low"}},"status":`, 1)
}

func TestCancelAfterSettingsUpdateBeforeSend(t *testing.T) {
	const canceled = "  Investigate why that flag is ignored.  "
	const next = "  Fix a typo in README.md.  "
	var sent bytes.Buffer
	replies := fixtureThread(1, "gpt-6-luna", "low", "idle") +
		fixtureThread(2, "gpt-6-luna", "low", "idle") +
		"{\"id\":3,\"result\":{}}\n" +
		fixtureThread(4, "gpt-6.2-astra", "high", "idle") +
		fixtureThread(5, "gpt-6.2-astra", "high", "idle") +
		"{\"id\":6,\"result\":{}}\n" +
		fixtureThread(7, "gpt-6-luna", "low", "idle") +
		"{\"id\":8,\"result\":{\"turn\":{\"id\":\"new-turn\"}}}\n" +
		`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"new-turn","status":"completed"}}}` + "\n"
	server := newAppServer(strings.NewReader(replies), &sent)
	s := dispatchTestSession(t, server)
	defer func() {
		if server.stopReading != nil {
			close(server.stopReading)
		}
	}()
	s.handleControl("/model high high")
	var output bytes.Buffer
	interrupt := make(chan os.Signal, 1)
	out := testOutputFunc(func(data []byte) (int, error) {
		if strings.Contains(string(data), "Codex settings updated and verified") {
			interrupt <- os.Interrupt
		}
		return output.Write(data)
	})
	if err := s.submitOrdinaryPrompt(canceled, &promptInput{}, out, interrupt); err != nil {
		t.Fatal(err)
	}
	explanation, _ := s.handleControl("/why")
	if !strings.Contains(output.String(), "Canceled before submission.") ||
		!strings.Contains(explanation, "Canceled before submission.") || s.lastDecision.id != 1 ||
		s.lastDecision.configured != (modelSettings{"gpt-6.2-astra", "high"}) ||
		s.thread.lastTurnID != "" || s.task != (taskState{}) {
		t.Fatalf("canceled decision did not retain the settings evidence without advancing the task:\n%s\n%s", &output, explanation)
	}
	providerTestCalls(t, &sent, "thread/start", "thread/read", "thread/settings/update", "thread/read")
	s.handleControl("/auto")
	if err := s.submitOrdinaryPrompt(next, &promptInput{}, &output, interrupt); err != nil {
		t.Fatal(err)
	}
	calls := providerTestCalls(t, &sent, "thread/start", "thread/read", "thread/settings/update", "thread/read",
		"thread/read", "thread/settings/update", "thread/read", "turn/start")
	params := calls[len(calls)-1]
	if params["model"] != "gpt-6-luna" || params["effort"] != "low" ||
		params["input"].([]any)[0].(map[string]any)["text"] != next || s.lastDecision.id != 2 ||
		s.lastDecision.turn.Status != "completed" || s.lastDecision.selectionSource != "automatic" ||
		strings.Contains(sent.String(), canceled) {
		t.Fatalf("unexpected submission after cancellation:\n%s\n%s", &sent, s.lastDecision.explain())
	}
}

func TestLostSettingsReplyUsesReadback(t *testing.T) {
	const prompt = "  Fix a typo in README.md.  "
	for _, trial := range []struct {
		name, effort, status string
	}{
		{"verified", "low", "idle"},
		{"different effort", "medium", "idle"},
		{"active thread", "low", "active"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			var sent, output bytes.Buffer
			replies := make(chan rpcRead, 3)
			server := newAppServer(nil, nil)
			server.input = json.NewEncoder(testOutputFunc(func(data []byte) (int, error) {
				var request rpcMessage
				if err := json.Unmarshal(data, &request); err != nil {
					t.Fatal(err)
				}
				// Skip response 3. Deliver it during the turn if readback succeeds.
				switch string(request.ID) {
				case "1":
					postRPC(t, replies, fixtureThread(1, "gpt-6-luna", "medium", "idle"))
				case "2":
					postRPC(t, replies, fixtureThread(2, "gpt-6-luna", "medium", "idle"))
				case "4":
					server.replyTimeout = time.Second
					postRPC(t, replies, fixtureThread(4, "gpt-6-luna", trial.effort, trial.status))
				case "5":
					postRPC(t, replies, `{"id":3,"result":{}}`)
					postRPC(t, replies, `{"id":5,"result":{"turn":{"id":"fixture-turn"}}}`)
					postRPC(t, replies, `{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"fixture-turn","status":"completed"}}}`)
				}
				return sent.Write(data)
			}))
			server.messages = replies
			server.replyTimeout = 0
			s := dispatchTestSession(t, server)
			s.handleControl("/model low low")
			if err := s.submitOrdinaryPrompt(prompt, &promptInput{}, &output, nil); err != nil {
				t.Fatal(err)
			}
			methods := []string{"thread/start", "thread/read", "thread/settings/update", "thread/read"}
			why, _ := s.handleControl("/why")
			if trial.name == "verified" {
				calls := providerTestCalls(t, &sent, append(methods, "turn/start")...)
				input := calls[4]["input"].([]any)
				if len(input) != 1 || input[0].(map[string]any)["text"] != prompt ||
					!strings.Contains(why, "verified by readback after the update reply timed out") ||
					s.lastDecision.turn.Status != "completed" || s.lastDecision.id != 1 {
					t.Fatalf("readback did not recover delivery:\n%s\n%s", &sent, why)
				}
			} else {
				providerTestCalls(t, &sent, methods...)
				if !strings.Contains(why, "settings update reply timed out and readback failed") ||
					!strings.Contains(why, "Configured · unknown") || s.lastDecision.turn.ID != "" ||
					strings.Contains(sent.String(), prompt) {
					t.Fatalf("unexpected result without verified settings:\n%s\n%s", &sent, why)
				}
			}
		})
	}
}

func postRPC(t *testing.T, replies chan<- rpcRead, frame string) {
	t.Helper()
	var message rpcMessage
	if err := json.Unmarshal([]byte(frame), &message); err != nil {
		t.Fatal(err)
	}
	replies <- rpcRead{message: message}
}

func dispatchTestSession(t *testing.T, server *appServer) *promptSession {
	t.Helper()
	policyPath := filepath.Join(t.TempDir(), "thinkgear.toml")
	if err := os.WriteFile(policyPath, defaultPolicy, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	s := &promptSession{
		server: server, policyPath: policyPath, currentPolicy: p, cwd: cwd,
		bindings: p.Models.ordinaryBindings, setupOrdinary: func(policy) error { return nil },
	}
	for _, binding := range s.bindings.inOrder() {
		s.catalog = append(s.catalog, testCatalogModel(binding.ID, binding.DefaultReasoning, binding.ReasoningLevels...))
	}
	return s
}

type testOutputFunc func([]byte) (int, error)

func (f testOutputFunc) Write(data []byte) (int, error) { return f(data) }

func fixtureThread(id int, model, effort, status string) string {
	return fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":%q},"model":%q,"reasoningEffort":%q}}}`+"\n", id, status, model, effort)
}
