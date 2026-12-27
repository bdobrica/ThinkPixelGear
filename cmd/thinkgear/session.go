package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
)

const (
	privateHold   = "Private execution is unavailable. Use /privacy off to return to the ordinary preview."
	sensitiveHold = "The sensitive route is unavailable."
)

type promptSession struct {
	disclosure                disclosureCheck
	checkoutHold              string
	privateRequested          bool
	sensitiveOnce             bool
	sensitivePinned           bool
	setupOrdinary             func() error
	rubrics                   localRubrics
	bindings                  ordinaryBindings
	task                      taskState
	lastDecision              routeDecision
	nextDecisionID            int
	cwd                       string
	singleRequest             bool
	server                    *appServer
	thread                    codexThread
	threadStartErr            error
	settingsUpdateUnavailable bool
}

func (s *promptSession) holdReason() string {
	switch {
	case s.privateRequested:
		return privateHold
	case s.checkoutHold != "":
		return s.checkoutHold
	case s.sensitiveOnce || s.sensitivePinned:
		return sensitiveHold
	default:
		return ""
	}
}

func (s *promptSession) run(input *bufio.Scanner, out io.Writer) error {
	if _, err := fmt.Fprintln(out, "Local prompt preview. Enter /help for controls."); err != nil {
		return err
	}
	if reason := s.holdReason(); reason != "" {
		if _, err := fmt.Fprintln(out, "Held locally. "+reason); err != nil {
			return err
		}
	}
	for {
		if _, err := fmt.Fprint(out, "thinkgear> "); err != nil {
			return err
		}
		if !input.Scan() {
			if input.Err() != nil {
				return errors.New("could not read prompt input")
			}
			return nil
		}
		prompt := input.Text()
		line := strings.TrimSpace(prompt)
		if line == "" {
			continue
		}
		message, exit := s.handleControl(line)
		if exit {
			return nil
		}
		if message == "" {
			var err error
			message, err = s.previewPrompt(prompt)
			if err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(out, message); err != nil {
			return err
		}
	}
}

func (s *promptSession) handleControl(line string) (message string, exit bool) {
	command, args := line, ""
	if boundary := strings.IndexFunc(line, unicode.IsSpace); boundary >= 0 {
		command, args = line[:boundary], strings.TrimSpace(line[boundary:])
	}
	switch strings.ToLower(command) {
	case "/exit":
		return "", true
	case "/help":
		return "/status, /why, /help, /exit\n/sensitive, /privacy on|off, /auto", false
	case "/status":
		if reason := s.holdReason(); reason != "" {
			return "Held locally. " + reason, false
		}
		if s.thread.ID != "" {
			return "Ordinary preview. Codex thread " + s.thread.ID + " is idle.", false
		}
		return "Ordinary preview. No Codex thread or turn is active.", false
	case "/why":
		if s.lastDecision.id != 0 {
			return s.lastDecision.explain(), false
		}
		return "No routing decision yet.", false
	case "/resume":
		return "Resume is unavailable in the preview.", false
	case "/privacy":
		switch strings.ToLower(args) {
		case "on":
			return s.requestPrivacy(), false
		case "off":
			s.privateRequested = false
			return "Private request cleared.", false
		default:
			return "Use /privacy on or /privacy off.", false
		}
	case "/private":
		return s.requestPrivacy(), false
	case "/sensitive":
		if s.privateRequested {
			return "Held locally. " + privateHold, false
		}
		s.sensitiveOnce = args == ""
		if s.sensitiveOnce {
			return "The next prompt will be held. " + sensitiveHold, false
		}
		return "Held locally. " + sensitiveHold, false
	case "/model":
		fields := strings.Fields(strings.ToLower(args))
		if len(fields) > 0 {
			switch fields[0] {
			case "private":
				return s.requestPrivacy(), false
			case "sensitive":
				if s.privateRequested {
					return "Held locally. " + privateHold, false
				}
				s.sensitivePinned = true
				return "Held locally. " + sensitiveHold, false
			}
		}
		return "Ordinary model pins are unavailable in the preview.", false
	case "/auto":
		s.sensitiveOnce, s.sensitivePinned = false, false
		if reason := s.holdReason(); reason != "" {
			return "Held locally. " + reason, false
		}
		return "Ordinary selection restored.", false
	}
	if strings.HasPrefix(command, "/") && !strings.ContainsAny(command[1:], "/\\.") {
		return "Unknown local command. Enter /help for controls.", false
	}
	return "", false
}

func (s *promptSession) previewPrompt(input string) (string, error) {
	reason := s.holdReason()
	s.sensitiveOnce = false
	if reason == "" {
		reason = s.disclosure.checkCheckout()
	}
	if reason == "" {
		reason = s.disclosure.checkPrompt(input)
	}
	if reason != "" {
		return "Held locally. " + reason, nil
	}
	if err := s.setupOrdinary(); err != nil {
		return "", err
	}
	s.lastDecision, s.task = s.rubrics.evaluate(input, s.disclosure.repoFacts(), s.task, s.bindings)
	s.nextDecisionID++
	s.lastDecision.id = s.nextDecisionID
	s.lastDecision.dispatch = s.previewDispatch(input, &s.lastDecision)
	return fmt.Sprintf("Prompt passed local checks. Recommendation · %s · t%d", s.lastDecision.String(), s.lastDecision.id) +
		"\n" + s.lastDecision.dispatch + "\nCodex submission is unavailable in the preview.", nil
}

func (s *promptSession) requestPrivacy() string {
	s.closeOrdinary()
	s.privateRequested = true
	s.sensitiveOnce, s.sensitivePinned = false, false
	s.task, s.lastDecision = taskState{}, routeDecision{}
	return "Held locally. " + privateHold
}

func (s *promptSession) closeOrdinary() {
	if s.server != nil {
		s.server.close()
		s.server = nil
	}
	s.thread, s.threadStartErr = codexThread{}, nil
	s.settingsUpdateUnavailable = false
}
