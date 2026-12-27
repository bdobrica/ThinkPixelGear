package main

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedPrivateSummary(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	t.Setenv(jevCredential, "fixture-summary-classifier-credential")
	const draft = "The parser rejects rows with empty dates."
	const edit = "Add a synthetic regression test for empty dates."
	const prompt = "  Fix a typo in README.md.  "
	for _, trial := range []struct {
		name, controls string
		changePolicy   bool
		wantNote       bool
	}{
		{"approve edited note", "/summary edit " + edit + "\n/summary approve\n", false, true},
		{"discard", "/summary discard\n", false, false},
		{"policy changes during review", "/summary approve\n", true, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
			repo := filepath.Join(dir, "repo")
			if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "thinkgear.toml")
			text := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "jev"`, 1) +
				"\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n"
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			p, err := readPolicy(path)
			if err != nil {
				t.Fatal(err)
			}
			d, err := newDisclosureCheck(repo, p.Sharing.ProtectedPaths)
			if err != nil {
				t.Fatal(err)
			}
			ack := "{\"id\":2,\"result\":{\"turn\":{\"id\":\"draft\"}}}\n"
			draftEvent := `{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"draft","item":{"id":"m","type":"agentMessage","text":"` + draft + `"}}}` + "\n"
			done := `{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"draft","status":"completed"}}}` + "\n"
			privateRead := strings.Replace(fixtureThread(1, "local-model", "low", "idle"), "openai", privateProvider, 1)
			var privateSent, ordinarySent, out bytes.Buffer
			privateServer := newAppServer(strings.NewReader(privateRead+ack+draftEvent+done), &privateSent)
			privateClosed := false
			ordinaryStarted := false
			s := promptSession{
				cwd: repo, disclosure: d, policyPath: path, currentPolicy: p, privateRequested: true, recordHistory: true,
				privateConversation: &privateConversation{
					server: privateServer, thread: codexThread{ID: "fixture-thread", Provider: privateProvider},
					settings: modelSettings{"local-model", "low"},
					finish: func() (string, error) {
						close(privateServer.stopReading)
						privateClosed = true
						return "", nil
					},
				},
				classifierClient: &http.Client{Transport: jevTransportFunc(func(*http.Request) (*http.Response, error) {
					t.Fatal("reviewed handoff must be resolved locally")
					return nil, nil
				})},
			}
			s.setupOrdinary = func(current policy) error {
				if !privateClosed || ordinaryStarted {
					t.Fatal("invalid transition to ordinary setup")
				}
				ordinaryStarted = true
				base := fixtureThread(1, "gpt-6-luna", "low", "idle") + fixtureThread(2, "gpt-6-luna", "low", "idle")
				id := "3"
				if trial.wantNote {
					base += fixtureThread(3, "gpt-6-luna", "low", "idle")
					id = "4"
				}
				if !trial.changePolicy {
					base += "{\"id\":" + id + ",\"result\":{\"turn\":{\"id\":\"ordinary\"}}}\n" +
						`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"ordinary","status":"completed"}}}` + "\n"
				}
				s.server = newAppServer(strings.NewReader(base), &ordinarySent)
				s.server.close = func() {
					if s.server.stopReading != nil {
						close(s.server.stopReading)
					}
				}
				s.bindings = current.Models.ordinaryBindings
				return nil
			}
			defer s.closeOrdinary()
			var review io.Reader = strings.NewReader(trial.controls)
			if trial.changePolicy {
				review = inputAfterPolicyEdit(path, text+"\n# policy changed\n", trial.controls)
			}
			input := io.MultiReader(strings.NewReader("/privacy off --summary\n"+prompt+"\n"), review, strings.NewReader("/exit\n"))
			if err := s.run(bufio.NewScanner(input), &out); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(os.Getenv("XDG_STATE_HOME")); !os.IsNotExist(err) || s.historySession != "" {
				t.Fatal("private handoff accessed decision history")
			}
			if s.task.pressure != (taskPressure{}) || s.ordinaryActive != 0 || s.lastDecision.taskAdjustment != nil {
				t.Fatal("private handoff updated escalation state")
			}
			providerTestCalls(t, &privateSent, "thread/read", "turn/start")
			if !privateClosed || s.privateRequested || s.pendingSummary != "" ||
				!strings.Contains(out.String(), "Review private summary for openai/gpt-6-luna\n"+draft) {
				t.Fatalf("unexpected handoff output:\n%s", &out)
			}
			methods := []string{"thread/start", "thread/read"}
			if trial.changePolicy {
				providerTestCalls(t, &ordinarySent, methods...)
				if !strings.Contains(out.String(), "Policy changed during review. Summary discarded and prompt held.") {
					t.Fatal(out.String())
				}
				return
			}
			if trial.wantNote {
				methods = append(methods, "thread/read")
			}
			methods = append(methods, "turn/start")
			calls := providerTestCalls(t, &ordinarySent, methods...)
			items := calls[len(calls)-1]["input"].([]any)
			if items[0].(map[string]any)["text"] != prompt {
				t.Fatal("review changed the original prompt")
			}
			if trial.wantNote {
				if len(items) != 2 || items[1].(map[string]any)["text"] != "Reviewed private-session summary:\n"+edit {
					t.Fatalf("unexpected approved content: %v", items)
				}
			} else if len(items) != 1 {
				t.Fatalf("discarded text was submitted: %v", items)
			}
			if strings.Contains(ordinarySent.String(), draft) {
				t.Fatal("unedited draft appeared on the ordinary wire")
			}
		})
	}
}
