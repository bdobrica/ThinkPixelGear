package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOptionalMetricsMatrix(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	t.Setenv(jevCredential, "matrix-dummy-credential")
	const (
		public        = "  Fix a typo in the synthetic quotation in the public moderation fixture.  "
		investigation = "Investigate why that issue persists in the synthetic quotation."
		placeholder   = "Fix a typo in the API-key placeholder in README.md."
		private       = "Inspect the matrix-private-prompt in .env.private-fixture."
		afterReset    = "Keep going and fix a typo in cli.go."
	)
	for _, trial := range []struct {
		name               string
		sensitive, privacy bool
	}{
		{"neither", false, false},
		{"sensitive only", true, false},
		{"privacy only", false, true},
		{"both", true, true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "repo")
			if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			for name, contents := range map[string]string{
				"cli.go":               "package main",
				".env.private-fixture": "MATRIX_LOG=matrix-private-file",
			} {
				if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Keep the optional settings on disk in all four cases. Only the metric
			// list changes which rules and bindings may be used.
			metrics := []string{`"complexity"`, `"reasoning"`}
			if trial.sensitive {
				metrics = append(metrics, `"sensitive"`)
			}
			if trial.privacy {
				metrics = append(metrics, `"privacy"`)
			}
			policyText := strings.NewReplacer(
				`metrics = ["complexity", "reasoning", "sensitive"]`, "metrics = ["+strings.Join(metrics, ", ")+"]",
				`decision_provider = "local"`, `decision_provider = "jev"`,
				`cross_provider_history = "fresh"`, `cross_provider_history = "fork"`,
				`quoted_fixture_investigation = [0.95, 0.90, 0.69]`, `quoted_fixture_investigation = [0.95, 0.90, 0.70]`,
			).Replace(topicTestPolicy()) + `
[models.private]
provider = "ollama"
id = "matrix-unverified-local-model"
reasoning_levels = []

[privacy]
on_exit = "reset"

[sharing.jev]
remote_fields = ["prompt_summary", "repo_profile", "task_state"]
`
			path := filepath.Join(dir, "thinkgear.toml")
			if err := os.WriteFile(path, []byte(policyText), 0600); err != nil {
				t.Fatal(err)
			}
			p, err := readPolicy(path)
			if err != nil {
				t.Fatal(err)
			}

			low, high := "gpt-6-luna", "gpt-6.2-astra"
			edit, examine := modelSettings{low, "low"}, modelSettings{high, "high"}
			if trial.sensitive {
				edit, examine = modelSettings{"fixture-fourth", "low"}, modelSettings{"fixture-fourth", "max"}
			}
			before := &matrixHost{thread: "before-reset", turns: []matrixTurn{
				{public, edit}, {investigation, examine}, {placeholder, modelSettings{low, "low"}},
			}}
			after := &matrixHost{thread: "after-reset", turns: []matrixTurn{
				{afterReset, modelSettings{low, "low"}},
			}}
			waitingHosts := []*matrixHost{before, after}
			var bodies [][]byte
			client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				bodies = append(bodies, body)
				var payload jevRequest
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Fatal(err)
				}
				if req.URL.String() != jevEndpoint ||
					!slices.Equal(slices.Sorted(maps.Keys(payload.State)), []string{"prompt_summary", "repo_profile", "task_state"}) {
					t.Fatal("unexpected Jev destination or state fields")
				}
				if len(bodies) == 2 {
					if !slices.Equal(slices.Sorted(maps.Keys(payload.Questions)), []string{"followup", "scope"}) {
						t.Fatal("expected a single batch for the investigation follow-up")
					}
					scope := `{"type":"choice","choice":"open_investigation","probabilities":{"one_known_edit":0,"specified_implementation":0,"open_investigation":1,"unclear":0},"confidence":1}`
					return jevFixtureResponse(`{"answers":{"scope":` + scope + `,"followup":` + jevFollowupAnswer + `}}`), nil
				}
				if !slices.Equal(slices.Sorted(maps.Keys(payload.Questions)), []string{"scope"}) {
					t.Fatal("expected only the scope rule outside the follow-up")
				}
				scope := `{"type":"choice","choice":"one_known_edit","probabilities":{"one_known_edit":1,"specified_implementation":0,"open_investigation":0,"unclear":0},"confidence":1}`
				return jevFixtureResponse(`{"answers":{"scope":` + scope + `}}`), nil
			})}
			s := promptSession{cwd: repo, policyPath: path, currentPolicy: p, classifierClient: client}
			s.setupOrdinary = func(current policy) error {
				if s.server == nil {
					if len(waitingHosts) == 0 {
						t.Fatal("unexpected host start")
					}
					s.server = waitingHosts[0].start(repo, trial.sensitive)
					waitingHosts = waitingHosts[1:]
					s.catalog = []catalogModel{testCatalogModel("fixture-fourth", "max", "low", "high", "max")}
					s.bindings = current.Models.ordinaryBindings
				}
				return nil
			}
			defer s.closeOrdinary()
			var out bytes.Buffer
			run := func(lines ...string) {
				t.Helper()
				if err := s.run(bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n"))), &out); err != nil {
					t.Fatal(err)
				}
			}
			run(public, "/why", investigation, "/why", placeholder, "/why",
				"/history fork ZAI", "/privacy on", public, private, "/why",
				"/privacy off --summary", public, "/why", "/exit")
			if len(bodies) != 3 || len(waitingHosts) != 1 || !before.closed || s.server != nil ||
				!s.privateRequested || s.nextDecisionID != 3 || s.lastDecision.id != 0 ||
				s.historyGrant != (historyGrant{}) || s.task != (taskState{}) {
				t.Fatalf("private hold did not cut off routing, classifier calls, or host state:\n%s", &out)
			}
			if strings.Count(out.String(), "No routing decision yet.") != 2 ||
				strings.Count(out.String(), "Held locally. "+privateHold) != 4 ||
				!strings.Contains(out.String(), "Next prompt may share the active thread's history with ZAI") ||
				!strings.Contains(out.String(), "A reviewed summary requires a verified private session") {
				t.Fatalf("unexpected private hold or summary handling:\n%s", &out)
			}
			run("/privacy off", "/why", afterReset, "/why", "/exit")
			if len(bodies) != 4 || len(waitingHosts) != 0 || !bytes.Contains(bodies[3], []byte(`"has_prior_turn":false`)) ||
				s.thread.ID != after.thread || s.nextDecisionID != 4 || s.lastDecision.id != 4 ||
				strings.Count(out.String(), "Recommendation · ") != 4 ||
				strings.Contains(out.String(), "S=") != trial.sensitive {
				t.Fatalf("unexpected routing after reset:\n%s", &out)
			}
			before.check(t)
			after.check(t)
			if strings.Contains(after.sent.String(), before.thread) {
				t.Fatal("the new host was sent the old thread reference")
			}
			for _, marker := range []string{"matrix-private-", "matrix-dummy-credential", ".env.private-fixture"} {
				if strings.Contains(out.String()+before.sent.String()+after.sent.String(), marker) ||
					bytes.Contains(bytes.Join(bodies, nil), []byte(marker)) {
					t.Fatalf("unexpected disclosure of %q", marker)
				}
			}
			for _, body := range bodies {
				for _, raw := range []string{"synthetic quotation", "API-key placeholder", repo} {
					if bytes.Contains(body, []byte(raw)) {
						t.Fatalf("Jev received raw input %q", raw)
					}
				}
			}
		})
	}
}

type matrixTurn struct {
	prompt string
	modelSettings
}

type matrixHost struct {
	thread string
	turns  []matrixTurn
	calls  []matrixCall
	sent   bytes.Buffer
	closed bool
}

type matrixCall struct {
	method string
	params any
}

func (h *matrixHost) start(cwd string, sensitive bool) *appServer {
	var replies strings.Builder
	settings := modelSettings{"gpt-6-luna", "low"}
	replyThread := func(method string, params map[string]any) {
		h.calls = append(h.calls, matrixCall{method, params})
		reply := fixtureThread(len(h.calls), settings.model, settings.effort, "idle")
		replies.WriteString(strings.Replace(reply, "fixture-thread", h.thread, 1))
	}
	start := map[string]any{"cwd": cwd, "ephemeral": !sensitive}
	if sensitive {
		start["config"] = map[string]any{"memories": map[string]bool{"use_memories": false, "generate_memories": false}}
	}
	replyThread("thread/start", start)
	read := map[string]any{"threadId": h.thread, "includeTurns": false}
	for _, turn := range h.turns {
		replyThread("thread/read", read)
		if settings != turn.modelSettings {
			update := map[string]string{"threadId": h.thread, "effort": turn.effort}
			if settings.model != turn.model {
				update["model"] = turn.model
			}
			h.calls = append(h.calls, matrixCall{"thread/settings/update", update})
			fmt.Fprintf(&replies, "{\"id\":%d,\"result\":{}}\n", len(h.calls))
			settings = turn.modelSettings
			replyThread("thread/read", read)
		}
		h.calls = append(h.calls, matrixCall{"turn/start", turnStartParams{
			ThreadID: h.thread, Model: turn.model, Effort: turn.effort,
			Input: [1]textInput{{Type: "text", Text: turn.prompt}},
		}})
		id := len(h.calls)
		fmt.Fprintf(&replies, "{\"id\":%d,\"result\":{\"turn\":{\"id\":\"turn-%d\",\"status\":\"inProgress\"}}}\n", id, id)
		fmt.Fprintf(&replies, "{\"method\":\"turn/completed\",\"params\":{\"threadId\":%q,\"turn\":{\"id\":\"turn-%d\",\"status\":\"completed\"}}}\n", h.thread, id)
	}
	server := newAppServer(strings.NewReader(replies.String()), &h.sent)
	server.close = func() {
		h.closed = true
		if server.stopReading != nil {
			close(server.stopReading)
		}
	}
	return server
}

func (h *matrixHost) check(t *testing.T) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(h.sent.Bytes()))
	for _, call := range h.calls {
		var got rpcMessage
		if err := decoder.Decode(&got); err != nil {
			t.Fatalf("expected %s: %v", call.method, err)
		}
		want, err := json.Marshal(call.params)
		if err != nil {
			t.Fatal(err)
		}
		if got.Method != call.method || !sameJSON(got.Params, want) {
			t.Fatalf("request = %s %s, want %s %s", got.Method, got.Params, call.method, want)
		}
	}
	if err := decoder.Decode(new(rpcMessage)); err != io.EOF {
		t.Fatal("unexpected extra host request")
	}
}
