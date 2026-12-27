package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"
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
	privateProblem            string
	privateLock               string
	privateGuard              *os.File
	privateConversation       *privateConversation
	pendingSummary            string
	sensitiveOnce             bool
	pin                       modelPin
	setupOrdinary             func(policy) error
	policyPath                string
	currentPolicy             policy
	classifierClient          *http.Client
	specifications            specificationCache
	bindings                  ordinaryBindings
	catalog                   []catalogModel
	task                      taskState
	pressureBeforeOutcome     taskPressure // Replacing a tag reuses the same pre-tag counters.
	ordinarySince             time.Time
	ordinaryActive            time.Duration
	lastDecision              routeDecision
	cacheObservation          cacheObservation
	recordHistory             bool
	historySession            string
	nextDecisionID            int
	nextApprovalNumber        int
	cwd                       string
	singleRequest             bool
	server                    *appServer
	thread                    codexThread
	threadStartErr            error
	originalProvider          string
	originalAccess            threadAccess
	providerCatalogs          map[string][]catalogModel
	independentThreads        map[string]codexThread
	seenThreads               map[string]bool
	historyGrant              historyGrant
	settingsUpdateUnavailable bool
	saveSession               bool
	checkpoint                *sessionCheckpoint
	resumeBlocked             bool
	terminal                  *promptTerminal
	inputReader               *bufio.Reader
}

func (s *promptSession) holdReason() string {
	switch {
	case s.privateConversation != nil:
		return "Private mode is active. Use /privacy off to return to the ordinary session."
	case s.privateRequested:
		if s.privateProblem != "" {
			return privateHold + " " + s.privateProblem + "."
		}
		return privateHold
	case s.checkoutHold != "":
		return s.checkoutHold
	default:
		return ""
	}
}

func (s *promptSession) run(scanner lineScanner, out io.Writer) error {
	input := promptInput{scanner: scanner, reader: s.inputReader, terminal: s.terminal, out: out}
	if !s.privateRequested {
		s.ordinarySince = time.Now()
	}
	if _, err := fmt.Fprintln(out, "Codex session. Enter /help for controls."); err != nil {
		return err
	}
	if s.privateConversation != nil {
		if _, err := fmt.Fprintln(out, s.privateStatus()); err != nil {
			return err
		}
	} else if reason := s.holdReason(); reason != "" {
		if _, err := fmt.Fprintln(out, "Held locally. "+reason); err != nil {
			return err
		}
	}
	for {
		read, err := input.readPrompt("thinkgear> ", out)
		if err != nil {
			return err
		}
		if !read.ok {
			return nil
		}
		prompt := read.text
		line := strings.TrimSpace(prompt)
		if line == "" {
			continue
		}
		if !read.multiline && !strings.Contains(prompt, "\n") {
			if slices.Equal(strings.Fields(strings.ToLower(line)), []string{"/privacy", "off", "--summary"}) {
				if err := s.draftPrivateSummary(&input, out); err != nil {
					return err
				}
				continue
			}
			message, exit := s.handleControl(line)
			if exit {
				if s.privateConversation != nil {
					archive, err := s.closePrivate()
					if err != nil {
						return errors.New("private workspace shutdown was interrupted; the checkout stays locked")
					}
					if archive != "" {
						_, err = fmt.Fprintln(out, "Encrypted private workspace saved at "+terminalText(archive)+".")
					}
					return err
				}
				return nil
			}
			if message != "" {
				if _, err := fmt.Fprintln(out, message); err != nil {
					return err
				}
				continue
			}
		}
		if err := s.submitPrompt(prompt, &input, out); err != nil {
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
		return "/status, /why, /help, /exit, /multiline (/send or /end to submit, /cancel to discard)\n/resume <saved-session-id>, /task reset, /ok, /stuck, /corrected, /abandon\n/model <low|medium|high|sensitive> [effort], /sensitive, /auto\n/history <fresh|fork> <provider>, /privacy on|off, /privacy off --summary\n/summary discard clears a pending draft. During a turn, press Ctrl+C to cancel.", false
	case "/approve", "/decline", "/cancel":
		return "No approval or turn is active.", false
	case "/status":
		if s.privateConversation != nil {
			return s.privateStatus(), false
		}
		if reason := s.holdReason(); reason != "" {
			return "Held locally. " + reason, false
		}
		status := "Ordinary session. No Codex thread or turn is active."
		if s.thread.ID != "" {
			status = "Ordinary session. Codex thread " + s.thread.ID + " is idle. Provider · " + s.thread.Provider + "."
		}
		if c := s.checkpoint; c != nil && c.published {
			status += " Saved session " + c.record.ID + "."
		}
		if s.pin.slot != "" {
			status += " Pinned " + s.pin.slot + " slot."
		}
		if s.sensitiveOnce {
			status += " Sensitive slot requested for the next prompt."
		}
		if s.historyGrant.source != "" {
			status += " Next prompt history · " + s.historyGrant.mode + " to " + s.historyGrant.provider + "."
		}
		if !s.ordinarySince.IsZero() {
			status += fmt.Sprintf(" Ordinary session age %s · active turns %s · current task %s.",
				time.Since(s.ordinarySince).Round(time.Second), s.ordinaryActive.Round(time.Second),
				s.task.pressure.Active.Round(time.Second))
		}
		return status, false
	case "/why":
		if s.lastDecision.id != 0 {
			return s.lastDecision.explain(), false
		}
		return "No routing decision yet.", false
	case "/ok", "/stuck", "/corrected", "/abandon":
		if args != "" {
			return "Use /ok, /stuck, /corrected or /abandon without arguments.", false
		}
		outcome := outcomeAccepted
		switch strings.ToLower(command) {
		case "/stuck":
			outcome = outcomeStuck
		case "/corrected":
			outcome = outcomeCorrected
		case "/abandon":
			outcome = outcomeAbandoned
		}
		return s.tagOutcome(outcome), false
	case "/resume":
		if err := s.resumeOrdinary(args); err != nil {
			return "Resume held locally. " + err.Error() + ".", false
		}
		return s.resumeStatus(), false
	case "/task":
		if strings.EqualFold(args, "reset") {
			return s.resetTask(), false
		}
		return "Use /task reset.", false
	case "/summary":
		if strings.EqualFold(args, "discard") && s.pendingSummary != "" {
			s.pendingSummary = ""
			return "Private summary discarded.", false
		}
		return "No summary review is active.", false
	case "/history":
		return s.allowHistory(args), false
	case "/privacy":
		switch strings.ToLower(args) {
		case "on":
			return s.requestPrivacy(), false
		case "off":
			return s.resetPrivacy(), false
		default:
			return "Use /privacy on or /privacy off.", false
		}
	case "/private":
		return s.requestPrivacy(), false
	case "/sensitive":
		if s.privateRequested {
			return "Held locally. " + s.holdReason(), false
		}
		if args != "" {
			return "Use /sensitive without arguments.", false
		}
		s.sensitiveOnce = true
		return "Sensitive slot requested for the next prompt.", false
	case "/model":
		fields := strings.Fields(args)
		if len(fields) == 1 && strings.EqualFold(fields[0], "private") {
			return s.requestPrivacy(), false
		}
		if s.privateRequested {
			return "Held locally. " + s.holdReason(), false
		}
		if len(fields) == 0 || len(fields) > 2 {
			return "Use /model <low|medium|high|sensitive> [effort].", false
		}
		slot := strings.ToLower(fields[0])
		if slot != "sensitive" && !slices.Contains(ordinarySlots[:], slot) {
			return "Use /model <low|medium|high|sensitive> [effort].", false
		}
		s.pin = modelPin{slot: slot}
		if len(fields) == 2 {
			s.pin.effort = fields[1]
		}
		return "Pinned " + slot + " slot.", false
	case "/auto":
		s.sensitiveOnce, s.pin = false, modelPin{}
		s.historyGrant = historyGrant{}
		if reason := s.holdReason(); reason != "" {
			return "Held locally. " + reason, false
		}
		return "Automatic selection restored.", false
	}
	if strings.HasPrefix(command, "/") && !strings.ContainsAny(command[1:], "/\\.") {
		return "Unknown local command. Enter /help for controls.", false
	}
	return "", false
}

func (s *promptSession) tagOutcome(outcome taskOutcome) string {
	s.checkPrivacyLock()
	if reason := s.holdReason(); reason != "" {
		return "Held locally. " + reason
	}
	d := &s.lastDecision
	if d.recordID == "" || d.historyGap || d.recordedDispatch != "finished" || s.pendingSummary != "" {
		return "No recorded ordinary result to tag in this session."
	}
	path, err := decisionHistoryPath(s.disclosure)
	if err == nil {
		err = tagDecisionHistory(path, d.recordID, outcome)
	}
	if err != nil {
		return "Could not tag the decision. " + err.Error() + "."
	}
	d.outcome = outcome
	if s.task.hasPriorTurn {
		s.task.pressure = taskPressure{}
		if outcome == outcomeStuck || outcome == outcomeCorrected {
			pressure := s.pressureBeforeOutcome
			if pressure.Failures < pressure.Attempts {
				pressure.Failures++
			}
			s.task.pressure = pressure
		}
		if err := s.saveCheckpointTask(); err != nil {
			return fmt.Sprintf("Tagged %s as %s. Could not save the updated task state to the session checkpoint.", d.recordID, outcome)
		}
	}
	return fmt.Sprintf("Tagged %s as %s.", d.recordID, outcome)
}

func (s *promptSession) submitPrompt(input string, lines *promptInput, out io.Writer) error {
	if s.privateConversation != nil {
		return s.submitPrivatePrompt(input, lines, out)
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	return s.submitOrdinaryPrompt(input, lines, out, interrupt)
}

func (s *promptSession) submitOrdinaryPrompt(input string, lines *promptInput, out io.Writer, interrupt <-chan os.Signal) error {
	defer func() { s.historyGrant = historyGrant{} }()
	s.checkPrivacyLock()
	reason := s.holdReason()
	pin, source := s.pin, "pin"
	if s.sensitiveOnce {
		pin, source = modelPin{slot: "sensitive"}, "one-shot"
	}
	s.sensitiveOnce = false
	var current policy
	block := blockPreflight
	if !s.privateRequested {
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
		if reason != "" {
			block = blockDisclosure
		}
	}
	if reason == "" && pin.slot == "sensitive" && current.rubrics.topic == nil {
		reason = sensitiveHold + " Enable the sensitive metric in the policy."
	}
	if c := s.checkpoint; reason == "" && c != nil && c.record.Disclosure != sessionDisclosure(current) {
		reason = "The checkout's protected paths or history policy changed. Start a fresh session."
	}
	if reason != "" {
		return s.printOrdinaryHold(out, current, "Held locally. "+reason, block, false)
	}
	if err := s.setupOrdinary(current); err != nil {
		return err
	}
	note := s.pendingSummary
	s.pendingSummary = ""
	trackTask := note == ""
	classifierAllowed := trackTask && !isFullyPinned(pin, current, s.bindings)
	evalProvider := current.Router.DecisionProvider
	if !classifierAllowed {
		evalProvider = "local"
	}
	start := time.Now()
	if trackTask && s.ordinarySince.IsZero() {
		s.ordinarySince = start
	}
	recommendation, nextTask, err := s.evaluatePrompt(current, input, out, trackTask, classifierAllowed)
	if err != nil {
		return err
	}
	if !trackTask {
		recommendation.taskAdjustment = nil
		nextTask.pressure = taskPressure{}
	}
	reason = s.selectRoute(&recommendation, current.Models.Sensitive, pin, source)
	if trackTask {
		s.applyCacheRetention(&recommendation, current.Switching, time.Now())
	}
	s.lastDecision = recommendation
	decisionTime := time.Since(start)
	s.nextDecisionID++
	decision := &s.lastDecision
	decision.id = s.nextDecisionID
	previous := s.thread
	submitted := false
	watchGap := false
	measure := s.recordHistory && current.Inspection.HistoryTurns > 0 && trackTask
	if measure {
		if s.historySession == "" {
			s.historySession = rand.Text()
		}
		decision.recordID = fmt.Sprintf("t%d-%s", decision.id, s.historySession)
		defer func() {
			if !submitted {
				decision.recordID = ""
				return
			}
			path, err := decisionHistoryPath(s.disclosure)
			if err == nil {
				catalog := s.catalog
				if decision.provider != s.originalProvider {
					catalog = s.providerCatalogs[decision.provider]
				}
				record := makeDecisionRecord(current, *decision, s.historySession, previous.Provider, catalog, time.Since(start))
				record.Evaluation = &turnEvaluation{evalProvider, decisionTime, decision.turn.activity, decision.turn.quota}
				err = saveDecisionHistory(path, record, current.Inspection.HistoryTurns)
			}
			if err != nil {
				decision.historyGap = true
				fmt.Fprintf(out, "Decision history could not be saved. %s. /why is still available in this session.\n", err)
			} else if watchGap {
				fmt.Fprintln(out, "The live decision update could not be saved. The final decision is available in /why and explain.")
			}
		}()
	}
	if err := decision.printClassifierFallbacks(out); err != nil {
		return err
	}
	if reason != "" {
		decision.dispatch = "Held locally. " + reason
		return s.printOrdinaryHold(out, current, decision.dispatch, blockPreflight, !trackTask)
	}
	if decision.fallback != "" {
		if _, err := fmt.Fprintln(out, decision.fallback+" Using the ordinary candidate."); err != nil {
			return err
		}
	}
	id := decision.recordID
	if id == "" {
		id = fmt.Sprintf("t%d", decision.id)
	}
	if _, err := fmt.Fprintf(out, "Prompt passed local checks. Recommendation · %s · %s\n", decision.String(), id); err != nil {
		return err
	}
	defer func() {
		if !submitted {
			decision.providerChange = ""
			decision.providerHistoryMode = ""
			if previous.ID != "" && s.thread.ID != previous.ID {
				s.thread = previous
			}
		}
	}()
	params, err := s.prepareTurn(input, decision)
	select {
	case <-interrupt:
		decision.dispatch = errTurnCanceledBeforeSend.Error()
		_, err := fmt.Fprintln(out, decision.dispatch)
		return err
	default:
	}
	if err != nil {
		decision.dispatch = "Held locally. " + err.Error() + "."
		return s.printOrdinaryHold(out, current, decision.dispatch, blockPreflight, !trackTask)
	}
	if decision.providerChange != "" {
		if _, err := fmt.Fprintln(out, decision.providerChange); err != nil {
			return err
		}
	}
	decision.dispatch = s.dispatchSettings(*decision)
	if _, err := fmt.Fprintln(out, decision.dispatch); err != nil {
		return err
	}
	if note != "" {
		var proceed bool
		note, proceed, err = s.reviewPrivateSummary(note, decision, lines, out, interrupt)
		if err != nil || !proceed {
			decision.dispatch = errTurnCanceledBeforeSend.Error()
			return err
		}
	}
	turnStart := time.Now()
	options := turnOptions{approvedNote: note, measure: measure}
	if measure {
		options.onStarted = func(turnID string) {
			started := *decision
			started.turn.ID, started.recordedDispatch = turnID, watchStarted
			path, err := decisionHistoryPath(s.disclosure)
			if err == nil {
				err = saveCheckoutRecord(path, watchStartPath(path), decisionReceipt(started, s.historySession), current.Inspection.HistoryTurns)
			}
			watchGap = err != nil
		}
	}
	if trackTask {
		options.usageBaseline = s.thread.usageTotal
	}
	decision.turn, err = s.server.runTurn(params, lines, out, interrupt, &s.nextApprovalNumber, options)
	turnElapsed := time.Since(turnStart)
	if errors.Is(err, errTurnCanceledBeforeSend) {
		decision.dispatch = errTurnCanceledBeforeSend.Error()
		_, err := fmt.Fprintln(out, decision.dispatch)
		return err
	}
	submitted = true
	if err != nil {
		decision.recordedDispatch = "delivery_unknown"
		if decision.turn.ID != "" {
			decision.recordedDispatch = "turn_outcome_unknown"
		}
		decision.dispatch = err.Error()
		return err
	}
	decision.recordedDispatch = "finished"
	s.thread.lastTurnID = decision.turn.ID
	s.cacheObservation = cacheObservation{}
	s.thread.usageTotal = nil
	if trackTask {
		s.thread.usageTotal = decision.turn.usageTotal
		s.cacheObservation = cacheObservation{s.thread.ID, decision.routeChoice, decision.turn}
	}
	// User feedback determines failed attempts. A terminal event establishes
	// only that this turn ran, and an unfinished known step needs fresh evidence.
	if decision.turn.Status != "completed" && nextTask.resolution == knownFix {
		nextTask.resolution = resolutionUnknown
	}
	if trackTask {
		nextTask.pressure.finishAttempt(turnElapsed)
		s.ordinaryActive += turnElapsed
	}
	s.task = nextTask
	s.pressureBeforeOutcome = nextTask.pressure
	s.saveCheckpoint(out)
	_, err = fmt.Fprintln(out, decision.turn)
	return err
}

func isFullyPinned(pin modelPin, current policy, bindings ordinaryBindings) bool {
	if pin.slot == "" {
		return false
	}
	if pin.effort != "" {
		return true
	}
	if slot := slices.Index(ordinarySlots[:], pin.slot); slot >= 0 {
		return len(bindings.inOrder()[slot].ReasoningLevels) == 0
	}
	if pin.slot == "sensitive" {
		return validateBinding(current.Models.Sensitive) == nil && len(current.Models.Sensitive.ReasoningLevels) == 0
	}
	return false
}

func (s *promptSession) evaluatePrompt(current policy, input string, out io.Writer, trackTask, classifierAllowed bool) (routeDecision, taskState, error) {
	repo := s.disclosure.repoFacts(&s.specifications)
	prior := s.task
	if !trackTask {
		prior = taskState{}
	}
	if !trackTask || !classifierAllowed || current.Router.DecisionProvider == "local" {
		decision, next := current.rubrics.evaluate(input, repo, prior, s.bindings)
		return decision, next, nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(current.Router.DecisionTimeoutMS)*time.Millisecond)
	defer cancel()
	var evaluator *classifierEvaluation
	if current.Router.DecisionProvider == "openai" {
		evaluator = newOpenAIEvaluation(ctx, current, s.policyPath, s.disclosure, out, s.classifierClient)
	} else {
		evaluator = newJevEvaluation(ctx, current, s.policyPath, s.disclosure, out, s.classifierClient, decisionStore)
	}
	decision, next := current.rubrics.evaluateWithClassifier(input, repo, prior, s.bindings, evaluator)
	return decision, next, evaluator.err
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
	if s.privateConversation != nil {
		return s.privateStatus()
	}
	s.enterPrivacyHold()
	s.privateProblem = ""
	if s.privateLock != "" {
		if err := s.verifyPrivacyEntry(); err != nil {
			s.privateProblem = err.Error()
		}
	}
	if s.privateConversation != nil {
		return s.privateStatus()
	}
	return "Held locally. " + s.holdReason()
}

func (s *promptSession) enterPrivacyHold() {
	s.closeOrdinary()
	s.privateRequested = true
	s.saveSession, s.resumeBlocked = false, true
	s.sensitiveOnce, s.pin = false, modelPin{}
	s.pendingSummary = ""
	s.task, s.lastDecision = taskState{}, routeDecision{}
	s.pressureBeforeOutcome = taskPressure{}
	s.ordinarySince, s.ordinaryActive = time.Time{}, 0
	s.historySession = ""
	s.specifications = specificationCache{}
}

func (s *promptSession) checkPrivacyLock() {
	if s.privateRequested || s.privateLock == "" {
		return
	}
	if locked, err := privateLockPresent(s.privateLock); locked {
		s.enterPrivacyHold()
		s.privateProblem = "Reset or start a fresh private session"
		if err != nil {
			s.privateProblem = err.Error()
		}
	}
}

func (s *promptSession) verifyPrivacyEntry() error {
	p, err := s.reloadPolicy()
	if err != nil {
		return err
	}
	d, err := newDisclosureCheck(s.cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	profile, err := p.privateProfile(s.policyPath, d)
	if err != nil {
		return err
	}
	s.disclosure = d
	if err := verifyPrivateStateLocation(s.privateLock, profile.checkout); err != nil {
		return err
	}
	if s.privateGuard == nil {
		s.privateGuard, err = acquirePrivacyGuard(s.privateLock)
		if err != nil {
			return err
		}
	}
	if err := setPrivacyLock(s.privateLock); err != nil {
		return err
	}
	s.privateConversation, err = startPrivateRuntime(context.Background(), profile, d, filepath.Dir(s.privateLock))
	return err
}

func (s *promptSession) resetPrivacy() string {
	s.pendingSummary = ""
	archive, err := s.closePrivate()
	if err != nil {
		s.privateProblem = err.Error()
		return "Held locally. " + s.holdReason()
	}
	if s.privateLock != "" {
		locked, err := privateLockPresent(s.privateLock)
		if err != nil {
			return "Held locally. " + err.Error() + "."
		}
		if locked && s.privateGuard == nil {
			s.privateGuard, err = acquirePrivacyGuard(s.privateLock)
			if err != nil {
				return "Held locally. " + err.Error() + "."
			}
		}
		if locked {
			if err := clearPrivacyLock(s.privateLock); err != nil {
				return "Held locally. " + err.Error() + "."
			}
		}
	}
	s.releasePrivacyGuard()
	s.privateRequested = false
	s.privateProblem = ""
	if archive != "" {
		return "Private request cleared. Encrypted workspace saved at " + terminalText(archive) + "."
	}
	return "Private request cleared."
}

func (s *promptSession) closePrivate() (string, error) {
	if s.privateConversation == nil {
		return "", nil
	}
	conversation := s.privateConversation
	s.privateConversation = nil
	return conversation.finish()
}

func (s *promptSession) privateStatus() string {
	return "PRIVATE · Ollama · " + s.privateConversation.settings.model + " · " + privateWorkdir
}

func (s *promptSession) submitPrivatePrompt(input string, lines *promptInput, out io.Writer) error {
	turn, err := s.runPrivateTurn(input, lines, out, nil)
	if err != nil {
		return s.holdAfterPrivateFailure(out)
	}
	_, err = fmt.Fprintln(out, "Private turn "+turn.Status+".")
	return err
}

func (s *promptSession) runPrivateTurn(input string, lines *promptInput, out io.Writer, onMessage func(string)) (hostTurn, error) {
	conversation := s.privateConversation
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	settings, err := conversation.server.readIdleSettings(conversation.thread)
	if err != nil || settings != conversation.settings {
		return hostTurn{}, errors.New("could not verify the private model and effort")
	}
	params := turnStartParams{
		ThreadID: conversation.thread.ID, Model: settings.model, Effort: settings.effort,
		Input: [1]textInput{{Type: "text", Text: input}},
	}
	var approvals int
	turn, err := conversation.server.runTurn(params, lines, out, interrupt, &approvals, turnOptions{private: true, onMessage: onMessage})
	if errors.Is(err, errTurnCanceledBeforeSend) {
		return hostTurn{Status: "interrupted"}, nil
	}
	return turn, err
}

func (s *promptSession) holdAfterPrivateFailure(out io.Writer) error {
	archive, err := s.closePrivate()
	s.privateProblem = "The private turn could not be verified"
	message := "Held locally. " + s.holdReason()
	if archive != "" {
		message += " Encrypted workspace saved at " + terminalText(archive) + "."
	} else if err != nil {
		message += " The encrypted workspace could not be finalized."
	}
	_, err = fmt.Fprintln(out, message)
	return err
}

func (s *promptSession) releasePrivacyGuard() {
	if s.privateGuard != nil {
		_ = s.privateGuard.Close()
		s.privateGuard = nil
	}
}

func (s *promptSession) closeOrdinary() {
	if s.server != nil {
		s.server.close()
		s.server = nil
	}
	if s.checkpoint != nil {
		s.checkpoint.lock.Close()
		s.checkpoint = nil
	}
	s.thread, s.threadStartErr = codexThread{}, nil
	s.cacheObservation = cacheObservation{}
	s.originalProvider, s.originalAccess = "", threadAccess{}
	s.providerCatalogs, s.independentThreads, s.seenThreads = nil, nil, nil
	s.historyGrant = historyGrant{}
	s.catalog = nil
	s.settingsUpdateUnavailable = false
}
