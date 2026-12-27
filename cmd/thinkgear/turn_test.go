package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCodexSessionSubmitsOncePerTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("README.md", []byte("Example: --timeout 10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cli.go", []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	catalog, err := json.Marshal([]catalogModel{
		testCatalogModel("gpt-6-luna", "medium", "low", "medium", "high"),
		testCatalogModel("gpt-6.2-sol", "medium", "low", "medium", "high"),
		testCatalogModel("gpt-6.2-astra", "medium", "low", "medium", "high"),
	})
	if err != nil {
		t.Fatal(err)
	}

	script := `#!/bin/sh
turn=0
model=gpt-6.2-sol
effort=medium
while IFS= read -r line; do
    printf '%s\n' "$line" >> rpc.log
    id=${line#*\"id\":}
    id=${id%%,*}
    case "$line" in
      *'"method":"initialize"'*) printf '{"id":%s,"result":{}}\n' "$id";;
      *'"method":"model/list"'*) printf '{"id":%s,"result":{"data":%s}}\n' "$id" '` + string(catalog) + `';;
      *'"method":"thread/start"'*) printf '{"id":%s,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"}}}}\n' "$id";;
      *'"method":"thread/read"'*)
        printf '{"id":%s,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"},"model":"%s","reasoningEffort":"%s"}}}\n' "$id" "$model" "$effort";;
      *'"method":"thread/settings/update"'*)
        model=${line#*\"model\":\"}
        model=${model%%\"*}
        effort=${line#*\"effort\":\"}
        effort=${effort%%\"*}
        printf '{"id":%s,"result":{}}\n' "$id";;
      *'"method":"turn/start"'*)
        turn=$((turn+1))
        case "$turn" in
          1)
            printf '%s\n' '{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":28,"windowDurationMins":300},"credits":{"balance":"PRIVATE_QUOTA_DETAIL"}}}}'
            printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"fixture-thread","turnId":"turn-1","itemId":"message-1","delta":"Streamed "}}'
            printf '%s\n' '{"method":"model/rerouted","params":{"threadId":"fixture-thread","turnId":"turn-1","fromModel":"gpt-6-luna","toModel":"gpt-6.2-sol","reason":"highRiskCyberActivity"}}'
            printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
            printf '%s\n' '{"method":"turn/completed","params":{"threadId":"foreign-thread","turn":{"id":"turn-1","status":"completed"}}}'
            printf '%s\n' '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"stale-turn","status":"completed"}}}'
            printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"fixture-thread","turnId":"stale-turn","itemId":"old","delta":"FOREIGN OUTPUT"}}'
            printf '%s\n' '{"method":"error","params":{"threadId":"fixture-thread","turnId":"turn-1","willRetry":true,"error":{"message":"RETRY_MESSAGE_MARKER"}}}'
            printf '%s\n' '{"method":"error","params":{"threadId":"fixture-thread","turnId":"stale-turn","willRetry":true}}'
            printf '%s\n' '{"method":"error","params":{"threadId":"fixture-thread","turnId":"turn-1","willRetry":false}}'
            printf '%s\n' '{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","secondary":{"usedPercent":0,"windowDurationMins":10080}}}}'
            printf '%s\n' '{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"OTHER_QUOTA_MARKER","primary":{"usedPercent":90}}}}'
            printf '%s\n' '{"id":"cmd","method":"item/commandExecution/requestApproval","params":{"threadId":"fixture-thread","turnId":"turn-1","itemId":"cmd","cwd":"/sample/repo","command":"printf one","availableDecisions":["accept","decline","cancel"]}}'
            ;;
          2)
            printf '{"id":%s,"result":{"turn":{"id":"turn-2","status":"inProgress"}}}\n' "$id"
            printf '%s\n' '{"method":"model/rerouted","params":{"threadId":"fixture-thread","turnId":"turn-1","fromModel":"gpt-6-luna","toModel":"stale-model"}}'
            printf '%s\n' '{"method":"model/rerouted","params":{"threadId":"foreign-thread","turnId":"turn-2","fromModel":"gpt-6.2-astra","toModel":"foreign-model"}}'
            usage='{"method":"thread/tokenUsage/updated","params":{"threadId":"fixture-thread","turnId":"turn-2","tokenUsage":{"last":{"inputTokens":23,"cachedInputTokens":0,"outputTokens":7},"total":{"totalTokens":158}}}}'
            printf '%s\n' "$usage"
            printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"turn-2","item":{"id":"compact","type":"contextCompaction"}}}'
            printf '%s\n' "$usage"
            printf '%s\n' '{"id":44,"method":"item/commandExecution/requestApproval","params":{"threadId":"fixture-thread","turnId":"turn-2","itemId":"cancel-cmd","cwd":"/sample/repo","command":"printf cancel"}}'
            ;;
          *) exit 8;;
        esac
        ;;
      *'"id":"cmd"'*)
        printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"fixture-thread","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":10,"cachedInputTokens":0,"outputTokens":2}}}}'
        printf '%s\n' '{"method":"serverRequest/resolved","params":{"threadId":"fixture-thread","requestId":"cmd"}}'
        printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"turn-1","item":{"id":"cmd","type":"commandExecution"}}}'
        printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"turn-1","item":{"id":"cmd","type":"commandExecution"}}}'
        printf '%s\n' '{"method":"item/started","params":{"threadId":"fixture-thread","turnId":"turn-1","item":{"id":"patch","type":"fileChange","changes":[{"path":"README.md","kind":{"type":"update"},"diff":"-10\n+30"}]}}}'
        printf '%s\n' '{"id":43,"method":"item/fileChange/requestApproval","params":{"threadId":"fixture-thread","turnId":"turn-1","itemId":"patch"}}'
        ;;
      *'"id":43,'*)
        printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"fixture-thread","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":101,"cachedInputTokens":80,"outputTokens":15},"total":{"totalTokens":128}}}}'
        printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"fixture-thread","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":222,"outputTokens":22}}}}'
        printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"foreign-thread","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":333,"cachedInputTokens":300,"outputTokens":33}}}}'
        printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"turn-1","item":{"id":"patch","type":"fileChange"}}}'
        printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"fixture-thread","turnId":"turn-1","itemId":"message-1","delta":"answer."}}'
        printf '%s\n' '{"method":"item/completed","params":{"threadId":"fixture-thread","turnId":"turn-1","item":{"id":"message-1","type":"agentMessage","text":"Streamed answer."}}}'
        printf '%s\n' '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"turn-1","status":"completed"}}}'
        ;;
      *'"method":"turn/interrupt"'*)
        printf '%s\n' '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"turn-2","status":"interrupted"}}}'
        printf '{"id":%s,"result":{}}\n' "$id"
        ;;
      *'"method":"initialized"'*) ;;
      *) exit 9;;
    esac
done
`
	if err := os.WriteFile("codex", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, trial := range []struct {
		name, command string
		editPolicy    bool
		history       string
	}{
		{"strict", "codex", false, "save"},
		{"single request", "codex --single-request", false, "save"},
		{"edit policy between turns", "codex", true, "save"},
		{"history disabled", "codex", false, "disabled"},
		{"history storage unavailable", "codex", false, "unavailable"},
		{"live update unavailable", "codex", false, "live unavailable"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("XDG_STATE_HOME", state)
			historyDir := filepath.Join(state, "thinkgear", "history")
			if trial.history == "unavailable" {
				if err := os.MkdirAll(filepath.Dir(historyDir), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(historyDir, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if trial.history == "live unavailable" {
				journal, err := currentDecisionHistory()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(watchStartPath(journal), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile("rpc.log", nil, 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "thinkgear.toml")
			config := defaultPolicy
			if trial.history == "disabled" {
				config = bytes.Replace(config, []byte("history_turns = 100"), []byte("history_turns = 0"), 1)
			}
			if err := os.WriteFile(path, config, 0600); err != nil {
				t.Fatal(err)
			}
			const first = "  Change the documented flag from 10 to 30.  "
			const second = "Investigate why that flag is ignored. The cause is still unknown."
			firstTurn := strings.NewReader(first + "\n/approve 1\n/approve 1\n/decline 2\n/corrected\n/abandon\n/stuck\n/ok\n/ok\n/why\n")
			secondTurn := second + "\n/cancel\n/status\n/why\n/stuck\n/why\n/exit\n"
			input := io.MultiReader(firstTurn, strings.NewReader(secondTurn))
			model, effort := "gpt-6.2-astra", "high"
			followupExplanation := "followup · investigation · weight 2"
			if trial.editPolicy {
				const cuts = "complexity_cuts = [0.33, 0.66]"
				invalid := strings.Replace(string(defaultPolicy), cuts, "complexity_cuts = [0.7, 0.3]", 1)
				edits := strings.NewReplacer(
					cuts, "complexity_cuts = [0.33, 0.70]",
					"open_investigation = [0.95, 0.90]", "open_investigation = [0.80, 0.80]",
					"\ninvestigation = [0.95, 0.90]", "\ninvestigation = [0.35, 0.40]",
					"weight = 2.0", "weight = 1.0",
				)
				input = io.MultiReader(firstTurn,
					inputAfterPolicyEdit(path, invalid, "Keep going.\n/why\n"),
					inputAfterPolicyEdit(path, edits.Replace(string(defaultPolicy)), secondTurn),
				)
				model, effort = "gpt-6.2-sol", "medium"
				followupExplanation = "followup · investigation · weight 1 · C=0.35 R=0.4"
			}
			var out, diagnostics bytes.Buffer
			if err := runCommand(trial.command, path, input, &out, &diagnostics); err != nil {
				t.Fatal(err)
			}
			if trial.editPolicy && (!strings.Contains(out.String(), "router.complexity_cuts must contain two increasing scores") ||
				strings.Count(out.String(), "Decision t1 · low slot") != 2 || !strings.Contains(out.String(), "high >= 0.7") ||
				!strings.Contains(out.String(), "C=1.15 / 2 = 0.575 · R=1.2 / 2 = 0.6")) {
				t.Fatalf("expected invalid edit hold, original decision and revised cuts: %s", &out)
			}
			for _, text := range []string{
				"Streamed ", "answer.", "Run \"printf one\"", "update \"README.md\"",
				"Codex turn turn-1 · completed.", "thinkgear> Decision t1",
				"Codex turn turn-2 · interrupted.", "thinkgear> Ordinary session. Codex thread fixture-thread is idle.",
				"Decision t2", "Cancellation requested",
				followupExplanation,
				"Observed · gpt-6.2-sol (Codex reported a reroute from gpt-6-luna; effort unknown)\n  Latest token usage · 101 input (80 cached) · 15 output",
				"Observed · unknown\n  Latest token usage · unknown",
			} {
				if !strings.Contains(out.String(), text) {
					t.Errorf("missing %q in %s", text, &out)
				}
			}
			if strings.Contains(out.String(), "Streamed answer.") || strings.Contains(out.String(), "FOREIGN OUTPUT") ||
				strings.Contains(out.String(), "stale-model") || strings.Contains(out.String(), "foreign-model") ||
				strings.Contains(out.String(), "highRiskCyberActivity") ||
				strings.Count(out.String(), "Recommendation ·") != 2 || diagnostics.Len() != 0 {
				t.Fatalf("unexpected output: %s (%s)", &out, &diagnostics)
			}

			raw, err := os.ReadFile("rpc.log")
			if err != nil {
				t.Fatal(err)
			}
			var submitted []turnStartParams
			var methods, approvals []string
			decoder := json.NewDecoder(bytes.NewReader(raw))
			for {
				var msg rpcMessage
				if err := decoder.Decode(&msg); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				methods = append(methods, msg.Method)
				switch msg.Method {
				case "turn/start":
					var params turnStartParams
					if err := json.Unmarshal(msg.Params, &params); err != nil {
						t.Fatal(err)
					}
					submitted = append(submitted, params)
				case "":
					approvals = append(approvals, string(msg.ID)+"="+string(msg.Result))
				case "turn/interrupt":
					if string(msg.Params) != `{"threadId":"fixture-thread","turnId":"turn-2"}` {
						t.Fatalf("invalid interrupt parameters: %s", msg.Params)
					}
				}
			}
			want := []turnStartParams{
				{ThreadID: "fixture-thread", Model: "gpt-6-luna", Effort: "low", Input: [1]textInput{{Type: "text", Text: first}}},
				{ThreadID: "fixture-thread", Model: model, Effort: effort, Input: [1]textInput{{Type: "text", Text: second}}},
			}
			if !slices.Equal(submitted, want) || !slices.Equal(approvals, []string{`"cmd"={"decision":"accept"}`, `43={"decision":"decline"}`}) {
				t.Fatalf("submitted %+v with approvals %v", submitted, approvals)
			}
			prefix := []string{"initialize", "initialized", "model/list", "thread/start"}
			checks := []string{"thread/read", "thread/settings/update", "thread/read"}
			if trial.command == "codex" {
				prefix = append(prefix, checks...)
			}
			prefix = append(prefix, "turn/start", "", "")
			if trial.command == "codex" {
				prefix = append(prefix, checks...)
			}
			if !slices.Equal(methods, append(prefix, "turn/start", "turn/interrupt")) {
				t.Fatalf("unexpected RPC sequence: %v", methods)
			}
			switch trial.history {
			case "disabled":
				if _, err := os.Stat(historyDir); !os.IsNotExist(err) || strings.Contains(out.String(), "Saved as") {
					t.Fatal("disabled history was accessed")
				}
				if strings.Count(out.String(), "No recorded ordinary result to tag") != 6 {
					t.Fatal("tag controls accepted an unsaved decision")
				}
			case "unavailable":
				if !strings.Contains(out.String(), "Decision history could not be saved.") {
					t.Fatal("missing history warning")
				}
			case "save", "live unavailable":
				if err := checkHistoryDirectory(historyDir, false); errors.Is(err, errHistoryPlatform) {
					return
				}
				if trial.history == "live unavailable" && strings.Count(out.String(), "The live decision update could not be saved.") != 2 {
					t.Fatal("missing live update warning")
				}
				journal, err := currentDecisionHistory()
				if err != nil {
					t.Fatal(err)
				}
				lines, err := readDecisionHistory(journal)
				if err != nil || len(lines) != 2 {
					t.Fatalf("expected one record per turn, got %d: %v", len(lines), err)
				}
				for _, marker := range []string{first, second, "Streamed", "printf one", "README.md", "highRiskCyberActivity",
					"PRIVATE_QUOTA_DETAIL", "OTHER_QUOTA_MARKER", "RETRY_MESSAGE_MARKER"} {
					if bytes.Contains(bytes.Join(lines, nil), []byte(marker)) {
						t.Errorf("journal contains %q", marker)
					}
				}
				var saved bytes.Buffer
				if code := run([]string{"--config", path, "explain", "--last"}, &saved, &diagnostics); code != 0 ||
					!strings.Contains(saved.String(), followupExplanation) ||
					!strings.Contains(saved.String(), "interrupted.") ||
					!strings.Contains(saved.String(), "Observed · unknown\n  Latest token usage · unknown") ||
					!strings.Contains(saved.String(), "User outcome · stuck") {
					t.Fatalf("latest explanation failed (%d): %s %s", code, &saved, &diagnostics)
				}
				firstRecord, err := readDecisionRecord(journal, "t1")
				if err != nil || firstRecord.Requested.Model != "gpt-6-luna" || firstRecord.Reroute == nil ||
					firstRecord.Reroute.To != "gpt-6.2-sol" || firstRecord.Outcome != outcomeAccepted ||
					!strings.Contains(out.String(), "Saved as "+firstRecord.id()) ||
					!strings.Contains(out.String(), "User outcome · accepted") {
					t.Fatalf("missing first decision evidence: %v", err)
				}
				if trial.command == "codex" && (firstRecord.Configured == nil || *firstRecord.Configured != firstRecord.Requested) ||
					trial.command == "codex --single-request" && firstRecord.Configured != nil {
					t.Fatalf("incorrect settings evidence: %+v", firstRecord.Configured)
				}
				m := firstRecord.Evaluation
				if m == nil || m.DecisionTime <= 0 || m.DecisionTime > firstRecord.Elapsed || m.DecisionProvider != "local" ||
					m.Activity == nil || *m.Activity != (turnActivity{Retries: 1, Tools: 2}) ||
					formatQuota(m.Quota.Primary) != "28% / 300 min" || formatQuota(m.Quota.Secondary) != "0% / 10080 min" {
					t.Fatalf("missing ordinary measurement: %+v", m)
				}
				if !strings.Contains(out.String(), "as corrected.") || !strings.Contains(out.String(), "as abandoned.") {
					t.Fatal("new outcome tags were not applied")
				}
				secondRecord, err := readDecisionRecord(journal, "t2")
				if err != nil || secondRecord.Evaluation == nil || secondRecord.Evaluation.Quota != (quotaReading{}) ||
					secondRecord.Evaluation.Activity == nil || *secondRecord.Evaluation.Activity != (turnActivity{}) {
					t.Fatal("measurements crossed turn boundaries")
				}
				saved.Reset()
				if code := run([]string{"--config", path, "explain", firstRecord.id()}, &saved, &diagnostics); code != 0 ||
					!strings.Contains(saved.String(), "Observed · gpt-6.2-sol") || !strings.Contains(saved.String(), "completed.") {
					t.Fatalf("saved explanation failed (%d): %s %s", code, &saved, &diagnostics)
				}
				if trial.editPolicy {
					for _, want := range []string{"differs from current policy", "Original rule weights · scope 1 · followup 2", "high >= 0.66", "C=0.1 / 1 = 0.1"} {
						if !strings.Contains(saved.String(), want) {
							t.Errorf("original policy explanation is missing %q in %s", want, &saved)
						}
					}
				}
			}
		})
	}
}

type testInputFunc func([]byte) (int, error)

func (input testInputFunc) Read(dst []byte) (int, error) {
	return input(dst)
}

func inputAfterPolicyEdit(path, contents, line string) io.Reader {
	input := strings.NewReader(line)
	return testInputFunc(func(dst []byte) (int, error) {
		if contents != "" {
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				return 0, err
			}
			contents = ""
		}
		return input.Read(dst)
	})
}

func TestTurnDisconnectDoesNotReplay(t *testing.T) {
	var sent bytes.Buffer
	frames := strings.NewReader(`{"id":1,"result":{"turn":{"id":"fixture-turn","status":"inProgress"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"fixture-thread","turnId":"fixture-turn","itemId":"message-1","delta":"Partial"}}
`)
	server := newAppServer(frames, &sent)
	lines := promptInput{scanner: bufio.NewScanner(strings.NewReader("queued next prompt\n"))}
	var out bytes.Buffer
	params := turnStartParams{ThreadID: "fixture-thread", Input: [1]textInput{{Type: "text", Text: "original prompt"}}}
	number := 0
	_, err := server.runTurn(params, &lines, &out, nil, &number, turnOptions{})
	close(server.stopReading)
	if err == nil || !strings.Contains(err.Error(), "Codex turn outcome unknown") || out.String() != "Partial\n" {
		t.Fatalf("unexpected disconnect: %q, %v", &out, err)
	}
	if strings.Count(sent.String(), `"method":"turn/start"`) != 1 || lines.read().text != "queued next prompt" {
		t.Fatalf("unexpected admission after disconnect: %s", &sent)
	}
}

func TestMissingTurnStartReplyEndsSessionWithoutReplay(t *testing.T) {
	const prompt = "  Fix a typo in README.md.  "
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var sent, out bytes.Buffer
	replies := make(chan rpcRead, 2)
	server := newAppServer(nil, testOutputFunc(func(data []byte) (int, error) {
		var request rpcMessage
		if err := json.Unmarshal(data, &request); err != nil {
			t.Fatal(err)
		}
		switch request.Method {
		case "thread/start":
			postRPC(t, replies, fixtureThread(1, "gpt-6-luna", "low", "idle"))
		case "turn/start":
			// The host accepted the input and finished, but the reply
			// binding the request ID to this turn was lost.
			postRPC(t, replies, `{"method":"turn/started","params":{"threadId":"fixture-thread","turn":{"id":"fixture-turn"}}}`)
			postRPC(t, replies, `{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"fixture-turn","status":"completed"}}}`)
		}
		return sent.Write(data)
	}))
	server.messages = replies
	server.replyTimeout = 20 * time.Millisecond
	s := dispatchTestSession(t, server)
	s.singleRequest = true
	s.recordHistory = true
	err := s.run(bufio.NewScanner(strings.NewReader(prompt+"\n/auto\nKeep going.\n")), &out)
	if err == nil || !strings.Contains(err.Error(), "Codex delivery unknown: timed out waiting for turn/start") ||
		s.lastDecision.id != 1 || s.lastDecision.turn.ID != "" || s.task.hasPriorTurn {
		t.Fatalf("unexpected delivery result: %v\n%s", err, s.lastDecision.explain())
	}
	calls := providerTestCalls(t, &sent, "thread/start", "turn/start")
	if input := calls[1]["input"].([]any); len(input) != 1 || input[0].(map[string]any)["text"] != prompt {
		t.Fatalf("original input changed: %s", &sent)
	}
	path, err := decisionHistoryPath(s.disclosure)
	if err != nil {
		t.Fatal(err)
	}
	record, err := readDecisionRecord(path, "--last")
	if errors.Is(err, errHistoryPlatform) {
		return
	}
	if err != nil || record.Number != 1 || record.Dispatch != "delivery_unknown" || record.TurnStatus != "" || record.TurnID != "" {
		t.Fatalf("journal treated unacknowledged events as a confirmed turn: %+v, %v", record, err)
	}
	if _, err := os.Stat(watchStartPath(path)); !os.IsNotExist(err) {
		t.Fatalf("unacknowledged turn published a live start: %v", err)
	}
	var watch bytes.Buffer
	if _, err := showNewDecisions(path, nil, &watch, inspectionText); err != nil ||
		!strings.Contains(watch.String(), "Selection · "+record.id()) ||
		!strings.Contains(watch.String(), "Outcome · "+record.id()+" · Codex delivery unknown.") ||
		strings.Contains(watch.String(), "Host confirmation") || strings.Contains(watch.String(), "Completion") {
		t.Fatalf("watch treated the unacknowledged turn as confirmed: %s (%v)", &watch, err)
	}
	watch.Reset()
	if _, err := showNewDecisions(path, nil, &watch, inspectionJSON); err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, line := range bytes.Split(bytes.TrimSpace(watch.Bytes()), []byte("\n")) {
		var update struct {
			Event      string           `json:"event"`
			DecisionID string           `json:"decision_id"`
			Decision   exportedDecision `json:"decision"`
		}
		if err := json.Unmarshal(line, &update); err != nil || update.DecisionID != record.id() {
			t.Fatalf("invalid JSON watch update: %s (%v)", line, err)
		}
		if update.Event == watchOutcome && update.Decision.Dispatch != "delivery_unknown" {
			t.Fatalf("wrong delivery outcome: %s", line)
		}
		events = append(events, update.Event)
	}
	if !slices.Equal(events, []string{watchSelection, watchOutcome}) {
		t.Fatalf("JSON watch treated the unacknowledged turn as confirmed: %s", &watch)
	}
}
