package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildHundredLineStackTracePrompt() string {
	var b strings.Builder
	b.WriteString("Traceback (most recent call last):\n")
	for i := 1; i <= 98; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, "    at Module.parse (@babel/core/lib/frame_%03d.js:%d:13)\n", i, i*3)
		case 1:
			fmt.Fprintf(&b, "  File \"pkg/worker_%03d.py\", line %d, in handle\n", i, i*5)
		case 2:
			fmt.Fprintf(&b, "    @pytest.mark.parametrize(\"case\", [%d])\n", i)
		default:
			fmt.Fprintf(&b, "    return load_config(timeout=%d)  # @dataclass @types/node\n", i)
		}
	}
	b.WriteString("RuntimeError: timeout ignored after config merge\n")
	b.WriteString("\n")
	b.WriteString("```go\n")
	b.WriteString("func parse() {\n")
	b.WriteString("\t// keep indentation\n")
	b.WriteString("}\n")
	b.WriteString("```\n")
	b.WriteString("\n")
	b.WriteString("Investigate why that timeout gets ignored and keep blank lines intact.")
	return b.String()
}

func TestInteractivePromptBracketedPasteAndShiftEnter(t *testing.T) {
	stack := buildHundredLineStackTracePrompt()
	// Simulate terminal bracketed paste sending CRLF newlines, followed by Shift+Enter and instructions.
	pastedCRLF := strings.ReplaceAll(stack, "\n", "\r\n")
	stream := "\x1b[200~" + pastedCRLF + "\x1b[201~" + "\x1b[13;2uExtra line via CSI-u" + "\x1b[27;2;13~And xterm modifyOtherKeys" + "\r"

	var echoed bytes.Buffer
	line, canceled, err := readInteractivePrompt(bufio.NewReader(strings.NewReader(stream)), &echoed, maxPromptBytes)
	if err != nil || canceled || !line.ok || !line.multiline {
		t.Fatalf("readInteractivePrompt returned (%+v, canceled=%v, err=%v)", line, canceled, err)
	}
	want := stack + "\nExtra line via CSI-u\nAnd xterm modifyOtherKeys"
	if line.text != want {
		t.Fatalf("multiline prompt mismatch:\ngot len=%d, want len=%d", len(line.text), len(want))
	}
	if !strings.Contains(line.text, "\n\n```go\nfunc parse() {\n\t// keep indentation\n}\n```\n\n") {
		t.Fatal("code block, indentation, or blank lines were not preserved")
	}
}

func TestInteractivePromptEditingControlsAndLimits(t *testing.T) {
	t.Run("backspace UTF-8 and ignore arrows", func(t *testing.T) {
		var out bytes.Buffer
		// Type "héllo", arrow left (ignored), backspace twice, type "p", submit.
		line, canceled, err := readInteractivePrompt(bufio.NewReader(strings.NewReader("h\xc3\xa9llo\x1b[D\x7f\x7fp\r")), &out, maxPromptBytes)
		if err != nil || canceled || !line.ok || line.text != "h\xc3\xa9lp" {
			t.Fatalf("got (%+v, %v, %v), want hélp", line, canceled, err)
		}
	})

	t.Run("ctrl-c cancels draft", func(t *testing.T) {
		var out bytes.Buffer
		_, canceled, err := readInteractivePrompt(bufio.NewReader(strings.NewReader("partial draft\x03")), &out, maxPromptBytes)
		if err != nil || !canceled {
			t.Fatalf("got (canceled=%v, err=%v), want canceled", canceled, err)
		}
	})

	t.Run("ctrl-d on empty exits", func(t *testing.T) {
		var out bytes.Buffer
		line, canceled, err := readInteractivePrompt(bufio.NewReader(strings.NewReader("\x04")), &out, maxPromptBytes)
		if err != nil || canceled || line.ok {
			t.Fatalf("got (%+v, %v, %v), want EOF", line, canceled, err)
		}
	})

	t.Run("oversized paste drains cleanly", func(t *testing.T) {
		var out bytes.Buffer
		r := bufio.NewReader(strings.NewReader("\x1b[200~" + strings.Repeat("a", 128) + "\x1b[201~\rnext\r"))
		_, _, err := readInteractivePrompt(r, &out, 64)
		if !errors.Is(err, errPromptTooLarge) {
			t.Fatalf("got err=%v, want errPromptTooLarge", err)
		}
		line, canceled, err := readInteractivePrompt(r, &out, 64)
		if err != nil || canceled || !line.ok || line.text != "next" {
			t.Fatalf("follow-up after oversized paste got (%+v, %v, %v)", line, canceled, err)
		}
	})
}

func TestInteractiveMultilineLongLineAndControls(t *testing.T) {
	t.Run("5023-char line and bracketed /end literal", func(t *testing.T) {
		longLine := "start-" + strings.Repeat("a", 5013) + "-end"
		stream := longLine + "\r\n\x1b[200~/end\r\nliteral\x1b[201~\r/end\r"
		var out bytes.Buffer
		got, ok, err := readInteractiveMultiline(bufio.NewReader(strings.NewReader(stream)), &out, maxPromptBytes)
		if err != nil || !ok {
			t.Fatalf("readInteractiveMultiline returned (ok=%v, err=%v)", ok, err)
		}
		want := longLine + "\n/end\nliteral"
		if got != want {
			t.Fatalf("got len=%d, want len=%d", len(got), len(want))
		}
	})

	t.Run("oversized multiline recovers on /end", func(t *testing.T) {
		stream := strings.Repeat("z", 128) + "\r/end\r"
		var out bytes.Buffer
		got, ok, err := readInteractiveMultiline(bufio.NewReader(strings.NewReader(stream)), &out, 64)
		if err != nil || !ok || got != "" || !strings.Contains(out.String(), "exceeds the 512 KiB input limit") {
			t.Fatalf("unexpected oversized result: got=%q ok=%v err=%v out=%q", got, ok, err, &out)
		}
	})

	t.Run("ctrl-c discards multiline", func(t *testing.T) {
		var out bytes.Buffer
		got, ok, err := readInteractiveMultiline(bufio.NewReader(strings.NewReader("draft line\rpartial\x03")), &out, maxPromptBytes)
		if err != nil || !ok || got != "" || !strings.Contains(out.String(), "Multiline prompt discarded.") {
			t.Fatalf("unexpected ctrl-c result: got=%q ok=%v err=%v out=%q", got, ok, err, &out)
		}
	})
}

func TestMultilineAcceptanceSubmitsOneTurnAndOneHistoryRecord(t *testing.T) {
	stack := buildHundredLineStackTracePrompt()
	if got := strings.Count(stack, "\n") + 1; got < 100 {
		t.Fatalf("expected at least 100 lines, got %d", got)
	}

	for _, mode := range []string{"explicit /multiline", "bracketed paste"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			repo := filepath.Join(root, "repo")
			if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "cli.go"), []byte("package main\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Chdir(repo)
			state := filepath.Join(root, "state")
			t.Setenv("XDG_STATE_HOME", state)

			policyPath := filepath.Join(root, "thinkgear.toml")
			if err := os.WriteFile(policyPath, defaultPolicy, 0600); err != nil {
				t.Fatal(err)
			}
			p, err := readPolicy(policyPath)
			if err != nil {
				t.Fatal(err)
			}
			disclosure, err := newDisclosureCheck(repo, p.Sharing.ProtectedPaths)
			if err != nil {
				t.Fatal(err)
			}

			var sent, out bytes.Buffer
			replies := fixtureThread(1, "gpt-6.2-astra", "high", "idle") +
				"{\"id\":2,\"result\":{\"turn\":{\"id\":\"00000000-0000-4000-8000-000000000001\",\"status\":\"inProgress\"}}}\n" +
				`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"00000000-0000-4000-8000-000000000001","status":"completed"}}}` + "\n"
			server := newAppServer(strings.NewReader(replies), &sent)
			defer func() {
				if server.stopReading != nil {
					close(server.stopReading)
				}
			}()

			s := promptSession{
				disclosure: disclosure, policyPath: policyPath, currentPolicy: p,
				bindings: p.Models.ordinaryBindings, cwd: repo,
				singleRequest: true, server: server, recordHistory: true,
				setupOrdinary: func(policy) error { return nil },
			}
			for _, binding := range s.bindings.inOrder() {
				s.catalog = append(s.catalog, testCatalogModel(binding.ID, binding.DefaultReasoning, binding.ReasoningLevels...))
			}

			if mode == "explicit /multiline" {
				// Also verify /cancel discards and slash-prefixed lines inside multiline stay prompt text.
				script := "/multiline\nshould be discarded\n/cancel\n/multiline\n" + stack + "\n/end\n/exit\n"
				scanner := bufio.NewScanner(strings.NewReader(script))
				scanner.Buffer(make([]byte, 4096), maxPromptBytes)
				if err := s.run(scanner, &out); err != nil {
					t.Fatal(err)
				}
			} else {
				// Feed bracketed paste through readInteractivePrompt and submit via the session loop.
				stream := "\x1b[200~" + strings.ReplaceAll(stack, "\n", "\r\n") + "\x1b[201~\r"
				var echo bytes.Buffer
				parsed, canceled, err := readInteractivePrompt(bufio.NewReader(strings.NewReader(stream)), &echo, maxPromptBytes)
				if err != nil || canceled || !parsed.ok || !parsed.multiline {
					t.Fatalf("bracketed paste parse failed: %+v %v %v", parsed, canceled, err)
				}
				if err := s.submitPrompt(parsed.text, &promptInput{}, &out); err != nil {
					t.Fatal(err)
				}
			}

			var turns []turnStartParams
			decoder := json.NewDecoder(&sent)
			for {
				var req struct {
					Method string
					Params turnStartParams
				}
				if err := decoder.Decode(&req); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				if req.Method == "turn/start" {
					turns = append(turns, req.Params)
				}
			}
			if len(turns) != 1 {
				t.Fatalf("submitted %d turns, want 1\noutput:\n%s", len(turns), &out)
			}
			if turns[0].Input[0].Text != stack {
				t.Fatalf("submitted prompt differed from 100-line input (got %d bytes, want %d)", len(turns[0].Input[0].Text), len(stack))
			}
			if s.lastDecision.id != 1 {
				t.Fatalf("expected 1 routing decision, got %d", s.lastDecision.id)
			}
			journal, err := decisionHistoryPath(disclosure)
			if err != nil {
				t.Fatal(err)
			}
			lines, err := readDecisionHistory(journal)
			if errors.Is(err, errHistoryPlatform) {
				t.Skip(err)
			}
			if err != nil || len(lines) != 1 {
				t.Fatalf("expected 1 history record, got %d (err=%v)", len(lines), err)
			}
		})
	}
}

func TestMultilineSlashLineIsNotControlCommand(t *testing.T) {
	var sent, out bytes.Buffer
	replies := fixtureThread(1, "gpt-6.2-sol", "medium", "idle") +
		"{\"id\":2,\"result\":{\"turn\":{\"id\":\"00000000-0000-4000-8000-000000000002\",\"status\":\"inProgress\"}}}\n" +
		`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"00000000-0000-4000-8000-000000000002","status":"completed"}}}` + "\n"
	s := dispatchTestSession(t, newAppServer(strings.NewReader(replies), &sent))
	defer func() {
		if s.server.stopReading != nil {
			close(s.server.stopReading)
		}
	}()
	s.singleRequest = true
	s.disclosure, _ = newDisclosureCheck(s.cwd, s.currentPolicy.Sharing.ProtectedPaths)

	input := "/multiline\n/help\nExplain why this command appears in the log.\n/send\n/exit\n"
	if err := s.run(bufio.NewScanner(strings.NewReader(input)), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent.String(), `"/help\nExplain why this command appears in the log."`) {
		t.Fatalf("multiline prompt starting with /help was not submitted verbatim:\n%s\noutput:\n%s", &sent, &out)
	}
}

func TestDisclosureAllowsStackTraceDecoratorsAndPackages(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "cli.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "secret.pem"), []byte("key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(filepath.Join(project, "nonexistent-target"), filepath.Join(project, "dangling"))
	_ = os.Symlink(filepath.Join(project, "secret.pem"), filepath.Join(project, "alias"))

	check, err := newDisclosureCheck(project, []string{"**/.env*", "**/*.pem", "**/secrets/**"})
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []string{
		"Fix the @dataclass decorator and @Override annotation.",
		"Upgrade @types/node and @opencode/plugin in package.json.",
		`Run @pytest.mark.parametrize("timeout", [10, 30]) and @app.route("/health").`,
		"at Module.parse (@babel/core/lib/index.js:42:13)",
		"Inspect cli.go/parseFlags in the stack trace.",
		buildHundredLineStackTracePrompt(),
	} {
		if got := check.checkPrompt(allowed); got != "" {
			t.Errorf("checkPrompt(%q) = %q, want allowed", allowed, got)
		}
	}
	for _, held := range []struct{ prompt, want string }{
		{"Read @missing.txt", "could not be verified"},
		{"Read @./missing", "could not be verified"},
		{"Read @alias", "protected path"},
		{"Read @dangling", "could not be verified"},
		{buildHundredLineStackTracePrompt() + "\nLoaded .env.local", "protected path"},
		{buildHundredLineStackTracePrompt() + "\nOPENAI_API_KEY=sk-synthetic1234567890", "credential"},
	} {
		if got := check.checkPrompt(held.prompt); !strings.Contains(got, held.want) {
			t.Errorf("checkPrompt(%q) = %q, want %q", held.prompt, got, held.want)
		}
	}
}
