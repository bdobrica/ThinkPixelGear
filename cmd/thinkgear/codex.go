package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

type catalogModel struct {
	ID               string `json:"id"`
	DefaultEffort    string `json:"defaultReasoningEffort"`
	SupportedEfforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

func codexCatalog(ctx context.Context) ([]catalogModel, error) {
	server, err := openAppServer(ctx, false)
	if err != nil {
		return nil, err
	}
	defer server.close()
	return server.catalog()
}

func openAppServer(ctx context.Context, experimental bool) (*appServer, error) {
	ctx, cancel := context.WithCancel(ctx)

	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	isolateInterrupts(cmd)
	// Child stderr can include local configuration details. Report RPC status
	// and transport errors without forwarding the child's diagnostic stream.
	env := cmd.Environ()
	cmd.Env = make([]string, 0, len(env))
	openAIKeyName := openAICredentialEnv()
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		if slices.Contains(decisionCredentialNames, name) || name == jevBaseURLEnv || name == codexLauncherEnv ||
			name == openAIKeyEnv || name == openAIKeyName {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, codexLauncherEnv+"=1")
	return launchAppServer(ctx, cancel, cmd, experimental, 2*time.Second)
}

func launchAppServer(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, experimental bool, grace time.Duration) (*appServer, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("open App Server input: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		stdin.Close()
		return nil, fmt.Errorf("open App Server output: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		stdin.Close()
		stdout.Close()
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("Codex CLI not found on PATH")
		}
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	stop := context.AfterFunc(ctx, func() {
		stdin.Close()
		stdout.Close()
	})
	server := newAppServer(stdout, stdin)
	server.cancel = cancel
	server.closeChecked = func() error {
		if server.stopReading != nil {
			close(server.stopReading)
		}
		// Give the server time to exit on EOF, then stop it.
		defer cancel()
		defer stop()
		stdin.Close()
		timer := time.AfterFunc(grace, cancel)
		defer timer.Stop()
		return cmd.Wait()
	}
	server.close = func() { _ = server.closeChecked() }
	if err := server.initialize(experimental); err != nil {
		server.close()
		return nil, err
	}
	return server, nil
}

type appServer struct {
	input        *json.Encoder
	output       *bufio.Scanner
	nextID       int
	cancel       context.CancelFunc
	close        func()
	closeChecked func() error
	messages     <-chan rpcRead
	stopReading  chan struct{}
	lateReplies  map[string]bool
	replyTimeout time.Duration
	codexHome    string
}

var errRPCReplyTimeout = errors.New("timed out waiting for an App Server reply")

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type rpcRead struct {
	message rpcMessage
	err     error
}

type rpcError struct {
	method      string
	code        int
	unavailable bool
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("%s: App Server RPC error %d", e.method, e.code)
}

func methodUnavailable(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) && rpc.unavailable
}

func newAppServer(from io.Reader, to io.Writer) *appServer {
	server := &appServer{input: json.NewEncoder(to), output: bufio.NewScanner(from), replyTimeout: 30 * time.Second}
	server.output.Buffer(make([]byte, 4096), 4<<20)
	return server
}

func (s *appServer) initialize(experimental bool) error {
	params := map[string]any{
		"clientInfo": map[string]string{
			"name": "thinkgear", "title": "ThinkPixelGear", "version": "0.1.0",
		},
	}
	if experimental {
		params["capabilities"] = map[string]bool{"experimentalApi": true}
	}
	var initialized struct {
		CodexHome string
	}
	if err := s.call("initialize", params, &initialized); err != nil {
		return err
	}
	s.codexHome = initialized.CodexHome
	if err := s.write(map[string]string{"method": "initialized"}); err != nil {
		return fmt.Errorf("send initialized: %w", err)
	}
	return nil
}

func (s *appServer) catalog() ([]catalogModel, error) {
	return s.providerCatalog("")
}

func (s *appServer) providerCatalog(provider string) ([]catalogModel, error) {
	var models []catalogModel
	seenCursors := make(map[string]bool)
	params := struct {
		Limit    int     `json:"limit"`
		Cursor   *string `json:"cursor,omitempty"`
		Provider string  `json:"modelProvider,omitempty"`
	}{Limit: 10, Provider: provider}
	for {
		var page struct {
			Data       []catalogModel `json:"data"`
			NextCursor *string        `json:"nextCursor"`
		}
		if err := s.call("model/list", params, &page); err != nil {
			return nil, err
		}
		if page.Data == nil {
			return nil, errors.New("model/list: missing model data")
		}
		models = append(models, page.Data...)
		if page.NextCursor == nil {
			return models, nil
		}
		cursor := *page.NextCursor
		if seenCursors[cursor] {
			return nil, errors.New("model/list: repeated pagination cursor")
		}
		seenCursors[cursor] = true
		params.Cursor = page.NextCursor
	}
}

func (s *appServer) call(method string, params, result any) error {
	if s.cancel != nil {
		timer := time.AfterFunc(s.replyTimeout, s.cancel)
		defer timer.Stop()
	}
	id, err := s.send(method, params)
	if err != nil {
		return err
	}
	return s.awaitReply(method, id, result, nil)
}

func (s *appServer) awaitReply(method, id string, result any, deadline <-chan time.Time) error {
	for {
		var read rpcRead
		if s.messages == nil {
			read = s.scanMessage()
		} else {
			select {
			case <-deadline:
				s.expectLateReply(id)
				return fmt.Errorf("%s: %w", method, errRPCReplyTimeout)
			case frame, ok := <-s.messages:
				if !ok {
					return fmt.Errorf("read %s: App Server closed the connection", method)
				}
				read = frame
			}
		}
		if read.err != nil {
			return fmt.Errorf("read %s: %w", method, read.err)
		}
		reply := read.message
		if reply.Method != "" {
			if len(reply.ID) != 0 {
				if err := s.unsupportedRequest(reply.ID); err != nil {
					return err
				}
			}
			continue
		}
		if s.discardLateReply(reply.ID) {
			continue
		}
		if string(reply.ID) != id {
			return fmt.Errorf("%s: unexpected App Server response ID", method)
		}
		return reply.decodeResult(method, result)
	}
}

func (s *appServer) send(method string, params any) (string, error) {
	s.nextID++
	err := s.write(map[string]any{"method": method, "id": s.nextID, "params": params})
	if err != nil {
		return "", fmt.Errorf("send %s: %w", method, err)
	}
	return strconv.Itoa(s.nextID), nil
}

func (s *appServer) write(message any) error {
	if s.cancel != nil {
		timer := time.AfterFunc(s.replyTimeout, s.cancel)
		defer timer.Stop()
	}
	return s.input.Encode(message)
}

func (s *appServer) unsupportedRequest(id json.RawMessage) error {
	return s.write(map[string]any{"id": id, "error": map[string]any{
		"code": -32601, "message": "Client does not support this request",
	}})
}

func (m rpcMessage) decodeResult(method string, result any) error {
	if m.Error != nil {
		code := m.Error.Code
		// Codex also reports unknown methods as an invalid request.
		unavailable := code == -32601 || code == -32600 &&
			strings.HasPrefix(m.Error.Message, "Invalid request: unknown variant `"+method+"`,")
		return &rpcError{method: method, code: code, unavailable: unavailable}
	}
	if len(m.Result) == 0 || string(m.Result) == "null" || json.Unmarshal(m.Result, result) != nil {
		return fmt.Errorf("%s: invalid App Server result", method)
	}
	return nil
}

func (s *appServer) expectLateReply(id string) {
	if s.lateReplies == nil {
		s.lateReplies = make(map[string]bool)
	}
	s.lateReplies[id] = true
}

func (s *appServer) discardLateReply(id json.RawMessage) bool {
	if !s.lateReplies[string(id)] {
		return false
	}
	delete(s.lateReplies, string(id))
	return true
}

func (s *appServer) scanMessage() rpcRead {
	if !s.output.Scan() {
		return rpcRead{err: errors.New("App Server closed the connection or sent an unreadable frame")}
	}
	var message rpcMessage
	if json.Unmarshal(s.output.Bytes(), &message) != nil {
		return rpcRead{err: errors.New("invalid App Server message")}
	}
	return rpcRead{message: message}
}

func (s *appServer) startReading() {
	if s.messages != nil {
		return
	}
	messages := make(chan rpcRead)
	s.messages = messages
	s.stopReading = make(chan struct{})
	go func() {
		defer close(messages)
		for {
			read := s.scanMessage()
			select {
			case messages <- read:
			case <-s.stopReading:
				return
			}
			if read.err != nil {
				return
			}
		}
	}()
}
