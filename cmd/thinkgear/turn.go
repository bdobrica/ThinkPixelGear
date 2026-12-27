package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
)

var errTurnCanceledBeforeSend = errors.New("Canceled before submission.")

type hostTurn struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	reroute    modelReroute
	usage      *turnUsage
	usageTotal *int64
	usageAt    time.Time
	compacted  bool
	rerouted   bool
	activity   *turnActivity
	quota      quotaReading
}

type modelReroute struct {
	From string `json:"fromModel"`
	To   string `json:"toModel"`
}

type turnUsage struct {
	Input  int64 `json:"inputTokens"`
	Cached int64 `json:"cachedInputTokens"`
	Output int64 `json:"outputTokens"`
}

func (t hostTurn) String() string {
	return fmt.Sprintf("Codex turn %s · %s.", t.ID, t.Status)
}

type turnEvent struct {
	ThreadID  string          `json:"threadId"`
	TurnID    string          `json:"turnId"`
	RequestID json.RawMessage `json:"requestId"`
	ItemID    string          `json:"itemId"`
	Delta     string          `json:"delta"`
	Turn      hostTurn        `json:"turn"`
	Item      struct {
		ID      string          `json:"id"`
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Changes json.RawMessage `json:"changes"`
	} `json:"item"`
}

type liveTurn struct {
	server          *appServer
	threadID, id    string
	reroute         modelReroute
	usage           *turnUsage
	usageTotal      *int64
	usageAt         time.Time
	compacted       bool
	rerouted        bool
	out             io.Writer
	approvalNumber  *int
	approvals       []turnApproval
	fileChanges     map[string]json.RawMessage
	streamed        map[string]bool
	answerOpen      bool
	cancelRequested bool
	interruptID     string
	private         bool
	onMessage       func(string)
	measure         bool
	toolItems       map[string]struct{}
	toolOverflow    bool
	retries         int
	quota           quotaReading
}

type turnOptions struct {
	private       bool
	onMessage     func(string)
	onStarted     func(string)
	approvedNote  string
	usageBaseline *int64
	measure       bool
}

func (s *appServer) runTurn(params turnStartParams, in *promptInput, out io.Writer, interrupt <-chan os.Signal, approvalNumber *int, opts turnOptions) (hostTurn, error) {
	s.startReading()
	var wire any = params
	if opts.approvedNote != "" {
		wire = struct {
			turnStartParams
			Input []textInput `json:"input"`
		}{params, []textInput{params.Input[0], {Type: "text", Text: "Reviewed private-session summary:\n" + opts.approvedNote}}}
	}
	select {
	case <-interrupt:
		return hostTurn{}, errTurnCanceledBeforeSend
	default:
	}
	requestID, err := s.send("turn/start", wire)
	if err != nil {
		return hostTurn{}, fmt.Errorf("Codex delivery unknown: %w", err)
	}
	turn := liveTurn{
		server: s, threadID: params.ThreadID, out: out, approvalNumber: approvalNumber,
		streamed: make(map[string]bool), fileChanges: make(map[string]json.RawMessage),
		private: opts.private, onMessage: opts.onMessage, usageTotal: opts.usageBaseline,
		measure: opts.measure && !opts.private && opts.approvedNote == "",
	}
	queued, err := turn.waitForStart(requestID, interrupt)
	if err != nil {
		return hostTurn{}, fmt.Errorf("Codex delivery unknown: %w", err)
	}
	if turn.measure && opts.onStarted != nil {
		opts.onStarted(turn.id)
	}
	status, err := turn.waitForCompletion(queued, in, interrupt)
	result := hostTurn{
		ID: turn.id, Status: status, reroute: turn.reroute, usage: turn.usage,
		usageTotal: turn.usageTotal, usageAt: turn.usageAt, compacted: turn.compacted, rerouted: turn.rerouted, quota: turn.quota,
	}
	if err != nil {
		_ = turn.breakLine()
		return result, fmt.Errorf("Codex turn outcome unknown: %w", err)
	}
	if turn.measure && !turn.toolOverflow {
		result.activity = &turnActivity{Retries: turn.retries, Tools: len(turn.toolItems)}
	}
	return result, nil
}

func (t *liveTurn) waitForStart(requestID string, interrupt <-chan os.Signal) ([]rpcMessage, error) {
	timer := time.NewTimer(t.server.replyTimeout)
	defer timer.Stop()
	var queued []rpcMessage
	var queuedBytes int
	for {
		select {
		case <-timer.C:
			return nil, errors.New("timed out waiting for turn/start")
		case <-interrupt:
			t.cancelRequested = true
		case read, ok := <-t.server.messages:
			if read.err != nil || !ok {
				return nil, errors.New("lost the App Server connection before turn/start reply")
			}
			msg := read.message
			if t.observeQuota(msg) {
				continue
			}
			if msg.Method != "" {
				var event struct {
					ThreadID string `json:"threadId"`
				}
				if json.Unmarshal(msg.Params, &event) == nil && event.ThreadID == t.threadID {
					queuedBytes += len(msg.Params)
					if len(queued) == 64 || queuedBytes > 4<<20 {
						return nil, errors.New("too many events before turn/start reply")
					}
					queued = append(queued, msg)
				} else if len(msg.ID) != 0 {
					if err := t.server.unsupportedRequest(msg.ID); err != nil {
						return nil, err
					}
				}
				continue
			}
			if t.server.discardLateReply(msg.ID) {
				continue
			}
			if string(msg.ID) != requestID {
				return nil, errors.New("unexpected App Server response before turn/start reply")
			}
			var result struct{ Turn hostTurn }
			if err := msg.decodeResult("turn/start", &result); err != nil {
				return nil, err
			}
			if !validBindingValue(result.Turn.ID) {
				return nil, errors.New("turn/start: Codex did not return a turn ID")
			}
			t.id = result.Turn.ID
			return queued, nil
		}
	}
}

func (t *liveTurn) waitForCompletion(queued []rpcMessage, in *promptInput, interrupt <-chan os.Signal) (string, error) {
	for _, msg := range queued {
		if status, err := t.handleEvent(msg); status != "" || err != nil {
			return status, err
		}
	}
	var cancelTimer *time.Timer
	var cancelDeadline <-chan time.Time
	defer func() {
		if cancelTimer != nil {
			cancelTimer.Stop()
		}
	}()
	for {
		// Prefer a pending interrupt over opening another approval prompt.
		select {
		case <-interrupt:
			t.cancelRequested = true
		default:
		}
		if t.cancelRequested && cancelTimer == nil {
			if err := t.requestInterrupt(); err != nil {
				return "", err
			}
			cancelTimer = time.NewTimer(t.server.replyTimeout)
			cancelDeadline = cancelTimer.C
		}
		var approvalInput <-chan promptLine
		if len(t.approvals) != 0 && !t.cancelRequested {
			approvalInput = in.request()
		}
		select {
		case <-interrupt:
			t.cancelRequested = true
		case <-cancelDeadline:
			return "", errors.New("timed out waiting for turn/completed after cancellation")
		case line := <-approvalInput:
			in.pending = nil
			if err := t.answerApproval(line); err != nil {
				return "", err
			}
		case read, ok := <-t.server.messages:
			if read.err != nil || !ok {
				return "", errors.New("lost the App Server connection before turn/completed")
			}
			if status, err := t.handleEvent(read.message); status != "" || err != nil {
				return status, err
			}
		}
	}
}

func (t *liveTurn) requestInterrupt() error {
	id, err := t.server.send("turn/interrupt", map[string]string{"threadId": t.threadID, "turnId": t.id})
	if err != nil {
		return err
	}
	t.interruptID = id
	return t.note("Cancellation requested. Waiting for Codex to finish the turn.")
}

func (t *liveTurn) handleEvent(msg rpcMessage) (string, error) {
	if t.observeQuota(msg) {
		return "", nil
	}
	if msg.Method == "" {
		if t.server.discardLateReply(msg.ID) {
			return "", nil
		}
		if t.interruptID == "" || string(msg.ID) != t.interruptID {
			return "", errors.New("unexpected App Server response during turn")
		}
		t.interruptID = ""
		var result struct{}
		if err := msg.decodeResult("turn/interrupt", &result); err != nil {
			return "", t.note("Codex did not acknowledge cancellation. Waiting for the terminal event.")
		}
		return "", nil
	}
	var event turnEvent
	if json.Unmarshal(msg.Params, &event) != nil || event.ThreadID != t.threadID {
		if len(msg.ID) != 0 {
			return "", t.server.unsupportedRequest(msg.ID)
		}
		return "", nil
	}
	if len(msg.ID) != 0 {
		if t.private || event.TurnID != t.id {
			return "", t.server.unsupportedRequest(msg.ID)
		}
		return "", t.enqueueApproval(msg, event.ItemID)
	}
	switch msg.Method {
	case "serverRequest/resolved":
		return "", t.resolveApproval(string(event.RequestID))
	case "turn/completed":
		if event.Turn.ID == t.id {
			switch event.Turn.Status {
			case "completed", "failed", "interrupted":
				if t.interruptID != "" {
					t.server.expectLateReply(t.interruptID)
				}
				return event.Turn.Status, t.breakLine()
			}
		}
	}
	if event.TurnID != t.id {
		return "", nil
	}
	switch msg.Method {
	case "error":
		if t.measure {
			var retry struct {
				WillRetry bool `json:"willRetry"`
			}
			if json.Unmarshal(msg.Params, &retry) == nil && retry.WillRetry {
				t.retries++
			}
		}
	case "thread/compacted":
		t.markCompaction()
	case "model/rerouted":
		t.rerouted = true
		var reroute modelReroute
		if json.Unmarshal(msg.Params, &reroute) == nil && validReportedModel(reroute.From) && validReportedModel(reroute.To) {
			t.reroute = reroute
		}
	case "thread/tokenUsage/updated":
		t.observeUsage(msg.Params)
	case "item/started":
		if event.Item.Type == "contextCompaction" {
			t.markCompaction()
		}
		if event.Item.Type == "fileChange" {
			t.fileChanges[event.Item.ID] = event.Item.Changes
		}
	case "item/agentMessage/delta":
		if event.Delta != "" {
			t.streamed[event.ItemID] = true
			t.answerOpen = true
			_, err := io.WriteString(t.out, terminalText(event.Delta))
			return "", err
		}
	case "item/completed":
		t.observeTool(event.Item.ID, event.Item.Type)
		delete(t.fileChanges, event.Item.ID)
		if event.Item.Type == "contextCompaction" {
			t.markCompaction()
		}
		if event.Item.Type == "agentMessage" {
			if t.onMessage != nil {
				t.onMessage(event.Item.Text)
			}
			if t.streamed[event.Item.ID] {
				delete(t.streamed, event.Item.ID)
				return "", t.breakLine()
			}
			return "", t.note(terminalText(event.Item.Text))
		}
	}
	return "", nil
}

func (t *liveTurn) markCompaction() {
	t.compacted = true
	t.usage, t.usageAt = nil, time.Time{}
}

func (t *liveTurn) observeUsage(params json.RawMessage) {
	var report struct {
		TokenUsage struct {
			Last struct {
				Input  *int64 `json:"inputTokens"`
				Cached *int64 `json:"cachedInputTokens"`
				Output *int64 `json:"outputTokens"`
			} `json:"last"`
			Total struct {
				Tokens *int64 `json:"totalTokens"`
			} `json:"total"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(params, &report) != nil {
		t.usageAt = time.Time{}
		return
	}
	total, last := report.TokenUsage.Total.Tokens, report.TokenUsage.Last
	validLast := last.Input != nil && last.Cached != nil && last.Output != nil &&
		*last.Cached >= 0 && *last.Cached <= *last.Input && *last.Output >= 0
	if !validLast {
		t.usageAt = time.Time{}
	}
	advanced := false
	if total != nil && *total >= 0 {
		// Codex can repeat counts from earlier requests. Keep the highest
		// reported total even while the latest request's usage is unknown.
		if prior := t.usageTotal; prior != nil {
			if *total <= *prior {
				return
			}
			advanced = true
		}
		t.usageTotal = total
	}
	if !validLast || t.compacted && !advanced {
		return
	}
	t.usage = &turnUsage{Input: *last.Input, Cached: *last.Cached, Output: *last.Output}
	t.usageAt = time.Time{}
	if advanced {
		t.usageAt = time.Now()
	}
}

func validReportedModel(id string) bool {
	return len(id) <= 128 && validBindingValue(id) && !credentialText.MatchString(id)
}

func (t *liveTurn) breakLine() error {
	if t.answerOpen {
		t.answerOpen = false
		_, err := fmt.Fprintln(t.out)
		return err
	}
	return nil
}

func (t *liveTurn) note(message string) error {
	if err := t.breakLine(); err != nil {
		return err
	}
	_, err := fmt.Fprintln(t.out, message)
	return err
}

func terminalText(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return -1
		}
		return r
	}, text)
}
