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
	disclosure       disclosureCheck
	checkoutHold     string
	privateRequested bool
	sensitiveOnce    bool
	sensitivePinned  bool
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
		message, exit := s.handleInput(input.Text())
		if exit {
			return nil
		}
		if message != "" {
			if _, err := fmt.Fprintln(out, message); err != nil {
				return err
			}
		}
	}
}

func (s *promptSession) handleInput(input string) (message string, exit bool) {
	line := strings.TrimSpace(input)
	if line == "" {
		return "", false
	}
	// Controls use a trimmed view. Disclosure sees the original input.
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
		return "Ordinary preview. No Codex thread or turn is active.", false
	case "/why":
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

	reason := s.holdReason()
	s.sensitiveOnce = false
	if reason == "" {
		reason = s.disclosure.checkCheckout()
	}
	if reason == "" {
		reason = s.disclosure.checkPrompt(input)
	}
	if reason != "" {
		return "Held locally. " + reason, false
	}
	return "Prompt passed local checks. Codex submission is unavailable in the preview.", false
}

func (s *promptSession) requestPrivacy() string {
	s.privateRequested = true
	s.sensitiveOnce, s.sensitivePinned = false, false
	return "Held locally. " + privateHold
}
