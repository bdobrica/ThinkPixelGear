package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const privateSummaryInstruction = "Draft a short handoff from this private conversation for a separate coding session. " +
	"Use only the objective, a non-identifying result, and the next step. " +
	"Omit raw logs, source code, credentials, personal details, identifiers, paths, URLs, and tool arguments. " +
	"Do not call tools. Reply with the draft as plain text in at most three short sentences."

var summaryLocation = regexp.MustCompile(`(?i)(?:^|[\s"'(])(?:[a-z]:[\\/]|~?/|https?://)\S`)

func (s *promptSession) validPrivateSummary(note string) bool {
	if note == "" || len(note) > 1200 || !utf8.ValidString(note) || summaryLocation.MatchString(note) ||
		strings.Contains(note, "`") || s.disclosure.checkPrompt(note) != "" {
		return false
	}
	for _, r := range note {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func (s *promptSession) draftPrivateSummary(lines *promptInput, out io.Writer) error {
	if s.privateConversation == nil || s.singleRequest {
		_, err := fmt.Fprintln(out, "A reviewed summary requires a verified private session and strict Codex mode. Use /privacy off for a plain reset.")
		return err
	}
	var note string
	turn, err := s.runPrivateTurn(privateSummaryInstruction, lines, io.Discard, func(message string) {
		note = strings.TrimSpace(message)
	})
	if err != nil {
		return s.holdAfterPrivateFailure(out)
	}
	if turn.Status != "completed" || !s.validPrivateSummary(note) {
		_, err := fmt.Fprintln(out, "The local draft is unavailable or failed disclosure checks. Use /privacy off for a plain reset.")
		return err
	}
	if _, err := fmt.Fprintln(out, s.resetPrivacy()); err != nil {
		return err
	}
	if !s.privateRequested {
		s.pendingSummary = note
		_, err = fmt.Fprintln(out, "A local draft is ready. The next eligible prompt will show the draft and its destination for review.")
	}
	return err
}

func (s *promptSession) reviewPrivateSummary(note string, d *routeDecision, lines *promptInput, out io.Writer, interrupt <-chan os.Signal) (string, bool, error) {
	if !s.validPrivateSummary(note) {
		if _, err := fmt.Fprintln(out, "Private summary discarded after disclosure checks."); err != nil {
			return "", false, err
		}
		return "", true, nil
	}
	for {
		if _, err := fmt.Fprintf(out, "Review private summary for %s/%s\n%s\n/summary approve, /summary edit <text>, /summary discard, or /cancel\n",
			d.provider, d.model, note); err != nil {
			return "", false, err
		}
		select {
		case <-interrupt:
			lines.discardPending = lines.pending != nil
			_, err := fmt.Fprintln(out, "Summary review canceled. Press Enter to return to the prompt.")
			return "", false, err
		case answer := <-lines.request():
			lines.pending = nil
			if !answer.ok {
				return "", false, nil
			}
			line := strings.TrimSpace(answer.text)
			switch {
			case line == "/summary approve":
				data, err := os.ReadFile(s.policyPath)
				if err != nil || !bytes.Equal(data, s.currentPolicy.source) {
					_, err := fmt.Fprintln(out, "Policy changed during review. Summary discarded and prompt held.")
					return "", false, err
				}
				configured, err := s.server.readIdleSettings(s.thread)
				if err != nil || s.thread.Provider != d.provider || configured != d.configured {
					_, err := fmt.Fprintln(out, "Destination changed during review. Summary discarded and prompt held.")
					return "", false, err
				}
				return note, true, nil
			case line == "/summary discard":
				_, err := fmt.Fprintln(out, "Private summary discarded.")
				return "", true, err
			case line == "/cancel":
				_, err := fmt.Fprintln(out, "Summary review canceled. Prompt held.")
				return "", false, err
			case strings.HasPrefix(line, "/summary edit "):
				replacement := strings.TrimSpace(strings.TrimPrefix(line, "/summary edit "))
				if s.validPrivateSummary(replacement) {
					note = replacement
					continue
				}
				if _, err := fmt.Fprintln(out, "The edit failed local disclosure checks."); err != nil {
					return "", false, err
				}
			default:
				if _, err := fmt.Fprintln(out, "Choose an explicit summary review action."); err != nil {
					return "", false, err
				}
			}
		}
	}
}
