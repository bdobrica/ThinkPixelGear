package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSingleRequestPreparesOriginalInputOnOneIdleThread(t *testing.T) {
	var sent bytes.Buffer
	server := newAppServer(strings.NewReader(`{"id":1,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"}}}}`), &sent)
	session := promptSession{server: server, cwd: "/sample/repo", singleRequest: true}

	for _, trial := range []struct{ prompt, model, effort string }{
		{"  Change \"10\" to \"30\".  ", "sample-a", "low"},
		{"Why does that flag get ignored?", "sample-b", "high"},
	} {
		params, err := session.prepareTurn(trial.prompt, routeChoice{provider: "openai", model: trial.model, effort: trial.effort})
		if err != nil {
			t.Fatal(err)
		}
		want := turnStartParams{
			ThreadID: "fixture-thread", Model: trial.model, Effort: trial.effort,
			Input: [1]textInput{{Type: "text", Text: trial.prompt}},
		}
		if params != want {
			t.Fatalf("unexpected turn/start params: %+v", params)
		}
	}
	if _, err := session.prepareTurn("Prompt", routeChoice{provider: "other", model: "sample-a", effort: "low"}); err == nil {
		t.Fatal("prepared a request for a different provider")
	}
	if got, want := strings.TrimSpace(sent.String()), `{"id":1,"method":"thread/start","params":{"cwd":"/sample/repo","ephemeral":true}}`; got != want {
		t.Fatalf("requests = %s, want %s", got, want)
	}
	params, err := session.prepareTurn("Original prompt", routeChoice{provider: "openai", model: "sample-b", effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(params)
	if err != nil || string(payload) != `{"threadId":"fixture-thread","model":"sample-b","effort":"high","input":[{"type":"text","text":"Original prompt"}]}` {
		t.Fatalf("wire payload = %s (%v)", payload, err)
	}
}
