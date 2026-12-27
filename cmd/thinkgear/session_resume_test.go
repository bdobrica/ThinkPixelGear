package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkpointThread = "11111111-2222-4333-8444-555555555555"
const checkpointTurn = "11111111-2222-4333-8444-666666666666"

func TestSessionCheckpointScopeAndReset(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := checkHistoryDirectory(filepath.Join(dir, "probe"), true); errors.Is(err, errHistoryPlatform) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	checkout := func(name string) disclosureCheck {
		cwd := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		d, err := newDisclosureCheck(cwd, nil)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := checkout("work")
	id := "s-" + rand.Text()
	c, err := lockSessionCheckpoint(d, id, true)
	if err != nil {
		t.Fatal(err)
	}
	s := promptSession{checkpoint: c, task: taskState{hasPriorTurn: true, resolution: openInvestigation}}
	defer s.closeOrdinary()
	digest := strings.Repeat("a", 64)
	c.record = sessionRecord{
		Version: 1, ID: id, Host: digest, Access: digest, Disclosure: digest, OriginalProvider: "openai",
		Active:  savedBranch{ID: checkpointThread, Provider: "openai", LastTurn: checkpointTurn},
		HasTask: true, Resolution: openInvestigation,
	}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	pressure := taskPressure{Attempts: 2, Failures: 2, Active: 17 * time.Minute}
	s.task.pressure = pressure
	if err := s.saveCheckpointTask(); err != nil {
		t.Fatal(err)
	}
	if err := c.read(id); err != nil || c.record.Pressure != pressure {
		t.Fatalf("saved task pressure = %+v, %v", c.record.Pressure, err)
	}
	if other, err := lockSessionCheckpoint(d, id, false); err == nil {
		other.lock.Close()
		t.Fatal("two launchers acquired the same saved session")
	}
	if _, err := lockSessionCheckpoint(checkout("other"), id, false); !errors.Is(err, errNoSavedSession) {
		t.Fatalf("checkout scope: %v", err)
	}
	if result := s.resetTask(); !strings.HasPrefix(result, "Task state reset.") || s.task.hasPriorTurn {
		t.Fatal(result)
	}
	interrupted := errors.New("interrupted checkpoint write")
	const partial = `{"version":1,"id":`
	err = publishStateFile(c.path, func(f *os.File) error {
		if _, err := f.WriteString(partial); err != nil {
			return err
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatalf("checkpoint write failure: %v", err)
	}
	// A process exit before rename can leave the temporary file behind.
	if err := os.WriteFile(c.path+".tmp", []byte(partial), 0600); err != nil {
		t.Fatal(err)
	}
	s.closeOrdinary()
	reopened, err := lockSessionCheckpoint(d, id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.lock.Close()
	if reopened.record.HasTask || reopened.record.Pressure != (taskPressure{}) ||
		reopened.record.Resolution != resolutionUnknown || reopened.record.Active.ID != checkpointThread {
		t.Fatalf("reset record = %+v", reopened.record)
	}
}

func TestReopenBranchRequiresSavedPermissionsAndTurn(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ephemeral  bool
		staleTurn  bool
		changeMode bool
		planMode   bool
		want       string
	}{
		{name: "matches saved branch"},
		{name: "ephemeral", ephemeral: true, want: "inactive ordinary branch"},
		{name: "stale turn", staleTurn: true, want: "changed since its last checkpoint"},
		{name: "sandbox changed", changeMode: true, want: "did not preserve"},
		{name: "collaboration preset", planMode: true, want: "conflicting collaboration preset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, sent := providerTestSession(t, "fresh")
			r := sessionRecord{
				OriginalProvider: "openai",
				Active:           savedBranch{ID: checkpointThread, Provider: "openai", LastTurn: checkpointTurn},
				Access:           sessionAccess(s.originalAccess, nil),
			}
			read := providerTestOpened(s, checkpointThread, "openai", "", "sample", "low", tc.ephemeral)
			read["thread"].(map[string]any)["status"] = map[string]string{"type": "notLoaded"}
			response := providerTestOpened(s, checkpointThread, "openai", "", "sample", "low", false)
			mode := "default"
			turn := checkpointTurn
			if tc.staleTurn {
				turn = checkpointThread
			}
			if tc.changeMode {
				response["sandbox"] = json.RawMessage(`{"type":"dangerFullAccess"}`)
			}
			if tc.planMode {
				mode = "plan"
			}
			response["collaborationMode"] = map[string]any{"mode": mode, "settings": map[string]string{"model": "sample", "reasoning_effort": "low"}}
			response["initialTurnsPage"] = map[string]any{"data": []map[string]string{{"id": turn, "status": "completed"}}}
			replies := providerTestResult(t, 1, map[string]any{"thread": read["thread"]}) + providerTestResult(t, 2, response)
			s.server = newAppServer(strings.NewReader(replies), sent)
			opened, err := s.reopenBranch(r, r.Active)
			if tc.want == "" {
				if err != nil || opened.Thread.lastTurnID != checkpointTurn {
					t.Fatalf("resume: %+v, %v", opened.Thread, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("resume error = %v, want %q", err, tc.want)
			}
			if tc.ephemeral {
				providerTestCalls(t, sent, "thread/read")
			} else {
				providerTestCalls(t, sent, "thread/read", "thread/resume")
			}
		})
	}
}

func TestResumeRejectsNativeIDsAndActivePrivacy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		id      string
		private bool
	}{
		{name: "native thread", id: checkpointThread},
		{name: "privacy hold", id: "s-" + rand.Text(), private: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent bytes.Buffer
			s := promptSession{server: newAppServer(strings.NewReader(""), &sent), privateRequested: tc.private}
			if err := s.resumeOrdinary(tc.id); err == nil || sent.Len() != 0 {
				t.Fatalf("resume request escaped local checks: %s, %v", &sent, err)
			}
		})
	}
}

func TestResumedTaskUsesCurrentClassifierPermissions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv(openAICredential, openAISyntheticKey)
	t.Setenv(openAIKeyEnv, "")
	if err := checkHistoryDirectory(filepath.Join(dir, "probe"), true); errors.Is(err, errHistoryPlatform) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cli.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "policy.toml")
	config := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "openai"`, 1) +
		"\n[sharing.openai]\n"
	writePolicy := func(fields string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(config+"remote_fields = ["+fields+"]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePolicy(`"prompt_summary", "repo_profile", "task_state"`)
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := newDisclosureCheck(repo, p.Sharing.ProtectedPaths)
	if err != nil {
		t.Fatal(err)
	}
	hostConfig := providerTestResult(t, 2, map[string]any{"config": map[string]string{"model_provider": "openai"}})
	host := func(userID, replies string, sent io.Writer) *appServer {
		account := providerTestResult(t, 1, map[string]any{"requiresOpenaiAuth": true, "userId": userID,
			"account": map[string]string{"type": "chatgpt", "email": "fixture@example.invalid", "planType": "plus"}})
		server := newAppServer(strings.NewReader(account+hostConfig+replies), sent)
		server.codexHome = dir
		server.close = func() {
			if server.stopReading != nil {
				close(server.stopReading)
			}
		}
		return server
	}
	first := promptSession{cwd: repo, disclosure: d, currentPolicy: p, saveSession: true}
	defer first.closeOrdinary()
	opened := providerTestOpened(&first, checkpointThread, "openai", "", "gpt-6-luna", "low", false)
	first.server = host("synthetic-original-user", providerTestResult(t, 3, opened), io.Discard)
	if err := first.ensureIdleThread(); err != nil {
		t.Fatal(err)
	}
	first.thread.lastTurnID = checkpointTurn
	first.task = taskState{hasPriorTurn: true, resolution: knownFix, pressure: taskPressure{Attempts: 2, Failures: 2}}
	first.saveCheckpoint(io.Discard)
	id := first.checkpoint.record.ID
	first.closeOrdinary()

	var rejectedRPC bytes.Buffer
	rejected := promptSession{cwd: repo, policyPath: path}
	defer rejected.closeOrdinary()
	rejected.setupOrdinary = func(policy) error {
		rejected.server = host("synthetic-other-user", "", &rejectedRPC)
		return nil
	}
	if err := rejected.resumeOrdinary(id); err == nil || !strings.Contains(err.Error(), "account scope") ||
		strings.Contains(err.Error(), "synthetic-") {
		t.Fatalf("changed account should hold the saved thread without disclosing identity: %v", err)
	}
	providerTestCalls(t, &rejectedRPC, "account/read", "config/read")

	// Revoking one field leaves the saved conversation eligible for resume,
	// but neither rule can send its state under the new permission.
	writePolicy(`"prompt_summary", "repo_profile"`)
	var sent, out bytes.Buffer
	resumed := promptSession{
		cwd: repo, policyPath: path, recordHistory: true,
		classifierClient: &http.Client{Transport: jevTransportFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("resumed prompt used outdated classifier permission")
			return nil, nil
		})},
	}
	defer resumed.closeOrdinary()
	resumed.setupOrdinary = func(current policy) error {
		if resumed.server != nil {
			return nil
		}
		resumed.bindings = current.Models.ordinaryBindings
		read := providerTestOpened(&resumed, checkpointThread, "openai", "", "gpt-6-luna", "low", false)
		read["thread"].(map[string]any)["status"] = map[string]string{"type": "notLoaded"}
		opened["initialTurnsPage"] = map[string]any{"data": []map[string]string{{"id": checkpointTurn, "status": "completed"}}}
		replies := providerTestResult(t, 3, map[string]any{"thread": read["thread"]}) +
			providerTestResult(t, 4, opened) +
			providerTestRead(t, 5, &resumed, checkpointThread, "openai", "", "gpt-6.2-astra", "high", false) +
			`{"id":6,"result":{"turn":{"id":"11111111-2222-4333-8444-777777777777","status":"inProgress"}}}` + "\n" +
			`{"method":"turn/completed","params":{"threadId":"` + checkpointThread + `","turn":{"id":"11111111-2222-4333-8444-777777777777","status":"completed"}}}` + "\n"
		resumed.server = host("synthetic-original-user", replies, &sent)
		return nil
	}
	if err := resumed.resumeOrdinary(id); err != nil {
		t.Fatal(err)
	}
	const prompt = "  Continue and fix a typo in cli.go. synthetic-resumed-input  "
	if err := resumed.run(bufio.NewScanner(strings.NewReader("Read .env.synthetic-held\n"+prompt+"\n/why\n/exit\n")), &out); err != nil {
		t.Fatal(err)
	}
	rpc := providerTestCalls(t, &sent, "account/read", "config/read", "thread/read", "thread/resume", "thread/read", "turn/start")
	sentPrompt := rpc[5]["input"].([]any)[0].(map[string]any)["text"]
	if sentPrompt != prompt || rpc[5]["threadId"] != checkpointThread || rpc[5]["model"] != "gpt-6.2-astra" || rpc[5]["effort"] != "high" {
		t.Fatal("resumed turn changed thread or prompt, or lost its saved escalation")
	}
	journal, err := decisionHistoryPath(resumed.disclosure)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := readDecisionHistory(journal)
	if err != nil || len(lines) != 1 {
		t.Fatalf("expected one recorded decision, got %d: %v", len(lines), err)
	}
	record, err := decodeDecisionRecord(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, explanation := range []string{out.String(), record.decision().explain()} {
		if !strings.Contains(explanation, "OpenAI Decisions field not approved · task_state") ||
			!strings.Contains(explanation, "Floors C=0.75 R=0.8") || strings.Contains(explanation, "synthetic-") {
			t.Fatal("explanation lost the fallback or escalation, or included raw input")
		}
	}
	if record.OpenAICalls != 0 || bytes.Contains(lines[0], []byte("synthetic-")) {
		t.Fatal("recorded a classifier call or raw input")
	}
}
