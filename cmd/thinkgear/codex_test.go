package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestCatalogHandshakeAndPagination(t *testing.T) {
	from := strings.NewReader(`{"id":1,"result":{}}
{"method":"configWarning","params":{"summary":"example"}}
{"id":2,"result":{"data":[{"id":"sample-a","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"native-max"}],"defaultReasoningEffort":"native-max"}],"nextCursor":"page/2+="}}
{"id":3,"result":{"data":[{"id":"sample-b","supportedReasoningEfforts":[{"reasoningEffort":"none"}],"defaultReasoningEffort":"none"}],"nextCursor":null}}
`)
	var sent bytes.Buffer
	server := newAppServer(from, &sent)
	if err := server.initialize(false); err != nil {
		t.Fatal(err)
	}
	models, err := server.catalog()
	if err != nil {
		t.Fatal(err)
	}

	var displayed bytes.Buffer
	if err := printCatalog(&displayed, models); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"MODEL ID SUPPORTED EFFORTS DEFAULT EFFORT",
		"sample-a low, native-max native-max",
		"sample-b none none",
	} {
		got, _, _ := strings.Cut(displayed.String(), "\n")
		if strings.Join(strings.Fields(got), " ") != line {
			t.Fatalf("catalog line = %q, want %q", got, line)
		}
		displayed.Next(len(got) + 1)
	}

	requests := json.NewDecoder(&sent)
	for _, want := range []struct {
		method string
		id     string
		cursor string
	}{
		{method: "initialize", id: "1"},
		{method: "initialized"},
		{method: "model/list", id: "2"},
		{method: "model/list", id: "3", cursor: "page/2+="},
	} {
		var got struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		if err := requests.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.Method != want.method || string(got.ID) != want.id || got.Params.Cursor != want.cursor {
			t.Fatalf("request = %+v, want %+v", got, want)
		}
	}
	var extra json.RawMessage
	if err := requests.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("unexpected request after catalog: %s (%v)", extra, err)
	}
}

func TestCatalogErrorOmitsServerDetails(t *testing.T) {
	from := strings.NewReader(`{"id":1,"result":{}}
{"id":2,"error":{"code":-32600,"message":"synthetic-secret","data":{"key":"synthetic-secret"}}}
`)
	server := newAppServer(from, io.Discard)
	if err := server.initialize(false); err != nil {
		t.Fatal(err)
	}
	_, err := server.catalog()
	if err == nil || err.Error() != "model/list: App Server RPC error -32600" {
		t.Fatalf("unexpected error: %v", err)
	}
}
