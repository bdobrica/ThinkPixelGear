package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	// Child stderr can include local configuration details. Report RPC status
	// and transport errors without forwarding the child's diagnostic stream.
	env := cmd.Environ()
	cmd.Env = make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "TYPESAFE_API_KEY", "THINKGEAR_OPENAI_API_KEY":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open App Server input: %w", err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open App Server output: %w", err)
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("Codex CLI not found on PATH")
		}
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	// Give the server time to exit on EOF, then let CommandContext stop it.
	defer func() {
		stdin.Close()
		stop := time.AfterFunc(2*time.Second, cancel)
		defer stop.Stop()
		_ = cmd.Wait()
	}()
	stop := context.AfterFunc(ctx, func() {
		stdin.Close()
		stdout.Close()
	})
	defer stop()

	models, err := readCatalog(stdout, stdin)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("read Codex catalog: %w", ctx.Err())
	}
	return models, err
}

type appServer struct {
	input  *json.Encoder
	output *bufio.Scanner
	nextID int
}

func readCatalog(from io.Reader, to io.Writer) ([]catalogModel, error) {
	server := appServer{input: json.NewEncoder(to), output: bufio.NewScanner(from)}
	server.output.Buffer(make([]byte, 4096), 4<<20)

	var initialized struct{}
	err := server.call("initialize", map[string]any{
		"clientInfo": map[string]string{
			"name": "thinkgear", "title": "ThinkPixelGear", "version": "0.1.0",
		},
	}, &initialized)
	if err != nil {
		return nil, err
	}
	if err := server.input.Encode(map[string]string{"method": "initialized"}); err != nil {
		return nil, fmt.Errorf("send initialized: %w", err)
	}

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
		if err := server.call("model/list", params, &page); err != nil {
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
				Code int `json:"code"`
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
			return fmt.Errorf("%s: App Server RPC error %d", method, reply.Error.Code)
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
