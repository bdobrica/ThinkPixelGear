package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestPrivateCancelIgnoresLateEvents(t *testing.T) {
	fromHost, replies := io.Pipe()
	requests, toHost := io.Pipe()
	defer fromHost.Close()
	defer toHost.Close()
	server := newAppServer(fromHost, toHost)
	interrupt := make(chan os.Signal, 1)
	callback := make(chan error, 1)
	go func() {
		defer replies.Close()
		defer requests.Close()
		callback <- func() error {
			requests := json.NewDecoder(requests)
			read := func(method string) (rpcMessage, error) {
				var msg rpcMessage
				if err := requests.Decode(&msg); err != nil {
					return msg, err
				}
				if msg.Method != method {
					return msg, fmt.Errorf("method = %s, want %s", msg.Method, method)
				}
				return msg, nil
			}
			write := func(line string) error {
				_, err := io.WriteString(replies, line+"\n")
				return err
			}
			replyTurn := func(msg rpcMessage, id string) error {
				return write(fmt.Sprintf(`{"id":%s,"result":{"turn":{"id":%q}}}`, msg.ID, id))
			}
			terminal := func(id, status string) error {
				return write(fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":"local","turn":{"id":%q,"status":%q}}}`, id, status))
			}
			start, err := read("turn/start")
			if err != nil {
				return err
			}
			if err := replyTurn(start, "canceled"); err != nil {
				return err
			}
			if err := write(`{"method":"item/started","params":{"threadId":"local","turnId":"canceled","item":{"id":"local-tool","type":"commandExecution"}}}`); err != nil {
				return err
			}
			interrupt <- os.Interrupt
			cancel, err := read("turn/interrupt")
			if err != nil {
				return err
			}
			if err := write(fmt.Sprintf(`{"id":%s,"result":{}}`, cancel.ID)); err != nil {
				return err
			}
			if err := terminal("canceled", "interrupted"); err != nil {
				return err
			}
			start, err = read("turn/start")
			if err != nil {
				return err
			}
			if err := write(`{"method":"item/completed","params":{"threadId":"local","turnId":"canceled","item":{"id":"late","type":"agentMessage","text":"late private marker"}}}`); err != nil {
				return err
			}
			if err := terminal("canceled", "completed"); err != nil {
				return err
			}
			if err := replyTurn(start, "fresh"); err != nil {
				return err
			}
			return terminal("fresh", "completed")
		}()
	}()
	var output bytes.Buffer
	var approvals int
	for _, status := range []string{"interrupted", "completed"} {
		params := turnStartParams{ThreadID: "local", Model: "local-model", Input: [1]textInput{{Type: "text", Text: status}}}
		turn, err := server.runTurnWith(params, &promptInput{}, &output, interrupt, &approvals, turnOptions{private: true})
		if err != nil || turn.Status != status {
			t.Fatalf("private turn = %v, %v", turn, err)
		}
	}
	if err := <-callback; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "late private marker") || !strings.Contains(output.String(), "Cancellation requested") {
		t.Fatal(output.String())
	}
}
