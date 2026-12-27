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
	// Child stderr can include local configuration details. Report RPC status
	// and transport errors without forwarding the child's diagnostic stream.
	env := cmd.Environ()
	cmd.Env = make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(decisionCredentialNames, strings.ToUpper(name)) {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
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
	server.close = func() {
		// Give the server time to exit on EOF, then stop it.
		defer cancel()
		defer stop()
		stdin.Close()
		timer := time.AfterFunc(2*time.Second, cancel)
		defer timer.Stop()
		_ = cmd.Wait()
	}
	if err := server.initialize(experimental); err != nil {
		server.close()
		return nil, err
	}
	return server, nil
}

type appServer struct {
	input  *json.Encoder
	output *bufio.Scanner
	nextID int
	cancel context.CancelFunc
	close  func()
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
	server := &appServer{input: json.NewEncoder(to), output: bufio.NewScanner(from)}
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
	var initialized struct{}
	if err := s.call("initialize", params, &initialized); err != nil {
		return err
	}
	if err := s.input.Encode(map[string]string{"method": "initialized"}); err != nil {
		return fmt.Errorf("send initialized: %w", err)
	}
	return nil
}

func (s *appServer) catalog() ([]catalogModel, error) {
	var models []catalogModel
	seenCursors := make(map[string]bool)
	params := struct {
		Limit  int     `json:"limit"`
		Cursor *string `json:"cursor,omitempty"`
	}{Limit: 10}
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
		timer := time.AfterFunc(30*time.Second, s.cancel)
		defer timer.Stop()
	}
	s.nextID++
	if err := s.input.Encode(map[string]any{
		"method": method, "id": s.nextID, "params": params,
	}); err != nil {
		return fmt.Errorf("send %s: %w", method, err)
	}

	for s.output.Scan() {
		var reply struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(s.output.Bytes(), &reply); err != nil {
			return fmt.Errorf("%s: invalid App Server message", method)
		}
		if reply.Method != "" {
			if len(reply.ID) != 0 {
				return fmt.Errorf("%s: unexpected App Server request", method)
			}
			continue
		}
		if string(reply.ID) != strconv.Itoa(s.nextID) {
			return fmt.Errorf("%s: unexpected App Server response ID", method)
		}
		if reply.Error != nil {
			code := reply.Error.Code
			// Codex also reports unknown methods as an invalid request.
			unavailable := code == -32601 || code == -32600 &&
				strings.HasPrefix(reply.Error.Message, "Invalid request: unknown variant `"+method+"`,")
			return &rpcError{method: method, code: code, unavailable: unavailable}
		}
		if len(reply.Result) == 0 || string(reply.Result) == "null" || json.Unmarshal(reply.Result, result) != nil {
			return fmt.Errorf("%s: invalid App Server result", method)
		}
		return nil
	}
	if err := s.output.Err(); err != nil {
		return fmt.Errorf("read %s: %w", method, err)
	}
	return fmt.Errorf("read %s: App Server closed the connection", method)
}
