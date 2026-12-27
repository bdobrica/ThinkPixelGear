package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"unicode"
)

const (
	privateHold   = "Private execution is unavailable. Use /privacy off to return to the ordinary session."
	sensitiveHold = "The sensitive route is unavailable."
)

type promptSession struct {
	disclosure                disclosureCheck
	checkoutHold              string
	privateRequested          bool
	sensitiveOnce             bool
	sensitivePinned           bool
	setupOrdinary             func(policy) error
	policyPath                string
	currentPolicy             policy
	specifications            specificationCache
	bindings                  ordinaryBindings
	task                      taskState
	lastDecision              routeDecision
	nextDecisionID            int
	nextApprovalNumber        int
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

func (s *promptSession) run(scanner *bufio.Scanner, out io.Writer) error {
	input := promptInput{scanner: scanner}
	if _, err := fmt.Fprintln(out, "Codex session. Enter /help for controls."); err != nil {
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
		read := input.read()
		if !read.ok {
			if scanner.Err() != nil {
				return errors.New("could not read prompt input")
			}
			return nil
		}
		prompt := read.text
		line := strings.TrimSpace(prompt)
		if line == "" {
			continue
		}
		message, exit := s.handleControl(line)
		if exit {
			return nil
		}
		if message == "" {
			if err := s.submitPrompt(prompt, &input, out); err != nil {
				return err
			}
			continue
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
		return "/status, /why, /help, /exit\n/sensitive, /privacy on|off, /auto\nDuring a turn, press Ctrl+C to cancel. Approval prompts also accept /cancel.", false
	case "/approve", "/decline", "/cancel":
		return "No approval or turn is active.", false
	case "/status":
		if reason := s.holdReason(); reason != "" {
			return "Held locally. " + reason, false
		}
		if s.thread.ID != "" {
			return "Ordinary session. Codex thread " + s.thread.ID + " is idle.", false
		}
		return "Ordinary session. No Codex thread or turn is active.", false
	case "/why":
		if s.lastDecision.id != 0 {
			return s.lastDecision.explain(), false
		}
		return "No routing decision yet.", false
	case "/resume":
		return "Resume is unavailable.", false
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
		return "Ordinary model pins are unavailable.", false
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

func (s *promptSession) submitPrompt(input string, lines *promptInput, out io.Writer) error {
	reason := s.holdReason()
	refresh := !s.privateRequested && !s.sensitiveOnce && !s.sensitivePinned
	s.sensitiveOnce = false
	var current policy
	if refresh {
		var err error
		current, err = s.reloadPolicy()
		if err != nil {
			_, err := fmt.Fprintln(out, "Held locally. "+err.Error())
			return err
		}
		s.disclosure, err = newDisclosureCheck(s.cwd, current.Sharing.ProtectedPaths)
		if err != nil {
			return err
		}
		s.checkoutHold = s.disclosure.checkCheckout()
		reason = s.checkoutHold
	}
	if reason == "" {
		reason = s.disclosure.checkPrompt(input)
	}
	if reason != "" {
		_, err := fmt.Fprintln(out, "Held locally. "+reason)
		return err
	}
	if err := s.setupOrdinary(current); err != nil {
		return err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)

	recommendation, nextTask := current.rubrics.evaluate(input, s.disclosure.repoFacts(&s.specifications), s.task, s.bindings)
	s.lastDecision = recommendation
	s.nextDecisionID++
	decision := &s.lastDecision
	decision.id = s.nextDecisionID
	if _, err := fmt.Fprintf(out, "Prompt passed local checks. Recommendation · %s · t%d\n", decision.String(), decision.id); err != nil {
		return err
	}
	params, err := s.prepareTurn(input, decision)
	if err != nil {
		decision.dispatch = "Held locally. " + err.Error() + "."
		_, err := fmt.Fprintln(out, decision.dispatch)
		return err
	}
	decision.dispatch = s.dispatchSettings(*decision)
	if _, err := fmt.Fprintln(out, decision.dispatch); err != nil {
		return err
	}
	select {
	case <-interrupt:
		decision.dispatch = "Canceled before submission."
		_, err := fmt.Fprintln(out, decision.dispatch)
		return err
	default:
	}
	decision.turn, err = s.server.runTurn(params, lines, out, interrupt, &s.nextApprovalNumber)
	if err != nil {
		return err
	}
	// A terminal event records the host outcome. Task resolution still comes
	// from the user's wording, and an unfinished known step needs fresh evidence.
	if decision.turn.Status != "completed" && nextTask.resolution == knownFix {
		nextTask.resolution = resolutionUnknown
	}
	s.task = nextTask
	_, err = fmt.Fprintln(out, decision.turn)
	return err
}

func (s *promptSession) reloadPolicy() (policy, error) {
	data, err := os.ReadFile(s.policyPath)
	if err == nil && s.currentPolicy.source != nil && bytes.Equal(data, s.currentPolicy.source) {
		return s.currentPolicy, nil
	}
	loaded, err := decodePolicyFile(s.policyPath, data, err)
	if err == nil {
		s.currentPolicy = loaded
	}
	return loaded, err
}

func (s *promptSession) requestPrivacy() string {
	s.closeOrdinary()
	s.privateRequested = true
	s.sensitiveOnce, s.sensitivePinned = false, false
	s.task, s.lastDecision = taskState{}, routeDecision{}
	s.specifications = specificationCache{}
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
