package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const openAISyntheticKey = "synthetic-openai-decision-credential"

const openAIScoreFixture = `{"type":"score","name":"followup","score":1.7,"confidence":0.7,"probabilities":[
	{"value":2,"label":"investigation","probability":0.8},
	{"value":0,"label":"known_fix","probability":0.1},
	{"value":1,"label":"unclear","probability":0.1}
]}`

const openAIChoiceFixture = `{"type":"choice","name":"scope","choice":"specified_implementation","confidence":0.75,"probabilities":[
	{"value":"one_known_edit","probability":0.1},
	{"value":"specified_implementation","probability":0.85},
	{"value":"unclear","probability":0.05},
	{"value":"open_investigation","probability":0}
]}`

func TestOpenAIDecisionsNamedRefusalAndScore(t *testing.T) {
	t.Setenv(openAICredential, openAISyntheticKey)
	t.Setenv(openAIKeyEnv, "")
	t.Setenv(jevCredential, "synthetic-jev-credential")
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "cli.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "user.toml")
	config := append(slices.Clone(defaultPolicy), []byte("\n[sharing.openai]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n")...)
	config = bytes.Replace(config, []byte(`decision_provider = "local"`), []byte(`decision_provider = "openai"`), 1)
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	var out, sent bytes.Buffer
	calls := 0
	client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != openAIDecisionsEndpoint || req.Method != "POST" ||
			req.Header.Get("Authorization") != "Bearer "+openAISyntheticKey || req.GetBody != nil {
			t.Fatal("unexpected OpenAI Decisions destination, method, credential or replay")
		}
		var payload openAIRequest
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		var state map[string]json.RawMessage
		if json.Unmarshal([]byte(payload.Input), &state) != nil || len(state) != 3 ||
			state["prompt_summary"] == nil || state["repo_profile"] == nil || state["task_state"] == nil ||
			strings.Contains(payload.Input, "synthetic-") || strings.Contains(payload.Input, "cli.go") {
			t.Fatal("unexpected disclosure state")
		}
		if payload.Model != openAIDecisionsModel || len(payload.Questions) != 2 || payload.Questions[0].Name != "followup" ||
			payload.Questions[0].Type != "score" || len(payload.Questions[0].Levels) != 3 ||
			payload.Questions[0].Levels[1].Label != "unclear" || payload.Questions[1].Name != "scope" ||
			payload.Questions[1].Type != "choice" || len(payload.Questions[1].Choices) != 4 ||
			!strings.Contains(out.String(), "State "+payload.Input) {
			t.Fatal("unexpected question, model, or preview")
		}
		// Reverse answer order. The refused scope must use its local vector;
		// the follow-up score maps to the original levels and still contributes.
		return jevFixtureResponse(`{"answers":[{"type":"refusal","name":"scope","reason":"synthetic-refusal-text"},` +
			openAIScoreFixture + `]}`), nil
	})}
	replies := fixtureThread(1, "gpt-6-luna", "low", "idle") +
		"{\"id\":2,\"result\":{\"turn\":{\"id\":\"turn-2\",\"status\":\"inProgress\"}}}\n" +
		"{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"fixture-thread\",\"turn\":{\"id\":\"turn-2\",\"status\":\"completed\"}}}\n"
	server := newAppServer(strings.NewReader(replies), &sent)
	defer func() {
		if server.stopReading != nil {
			close(server.stopReading)
		}
	}()
	session := promptSession{
		cwd: project, policyPath: path, currentPolicy: p, bindings: p.Models.ordinaryBindings,
		singleRequest: true, server: server, classifierClient: client,
		setupOrdinary: func(policy) error { return nil },
		task:          taskState{hasPriorTurn: true, resolution: knownFix},
	}
	const prompt = "  Fix a typo in cli.go for that issue. synthetic-prompt-marker  "
	input := "Read .env.marker first.\n" + prompt + "\n/why\n/exit\n"
	if err := session.run(bufio.NewScanner(strings.NewReader(input)), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || strings.Count(out.String(), "Classifier fallback · OpenAI Decisions declined the judgment") != 1 {
		t.Fatalf("unexpected classifier call or fallback count: calls %d", calls)
	}
	decoder := json.NewDecoder(&sent)
	turns := 0
	for {
		var request struct {
			Method string
			Params turnStartParams
		}
		if err := decoder.Decode(&request); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if request.Method == "turn/start" {
			turns++
			if len(request.Params.Input) != 1 || request.Params.Input[0].Text != prompt ||
				request.Params.Model != "gpt-6.2-sol" || request.Params.Effort != "medium" {
				t.Fatal("unexpected coding input or route")
			}
		}
	}
	if turns != 1 {
		t.Fatalf("submitted %d turns", turns)
	}
	d := session.lastDecision
	record := makeDecisionRecord(p, d, "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "", nil, 0)
	line, err := encodeDecisionRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := decodeDecisionRecord(line)
	if err != nil {
		t.Fatal(err)
	}
	if saved.JevCalls != 0 || saved.OpenAICalls != 1 || saved.Steps[1].Evaluator != "openai" {
		t.Fatal("unexpected saved classifier identity")
	}
	for _, display := range []string{out.String(), saved.decision().explain()} {
		for _, want := range []string{
			"scope · one_known_edit · weight 1 · C=0.1 R=0.2 · evaluator local (OpenAI Decisions declined the judgment)",
			"followup · investigation · weight 2",
			"evaluator OpenAI Decisions · confidence 0.7 · P(known_fix)=0.1 · P(investigation)=0.8",
			"C=1.74 / 3 = 0.58 · R=1.78 / 3 = 0.593333",
			"OpenAI Decisions requests · 1 · latency",
		} {
			if !strings.Contains(display, want) {
				t.Errorf("missing %q in %s", want, display)
			}
		}
		if strings.Contains(display, "synthetic-") || bytes.Contains(line, []byte("synthetic-")) {
			t.Fatal("unexpected raw text in a diagnostic or journal")
		}
	}
}

func TestOpenAIDecisionsJudgmentValidation(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(openAIScoreFixture, `"score":1.7`, `"score":0.85`, 1),
		strings.Replace(openAIScoreFixture, `"score":1.7`, `"score":null`, 1),
		strings.Replace(openAIScoreFixture, `"value":0`, `"value":null`, 1),
		strings.Replace(openAIScoreFixture, `"value":0`, `"value":2`, 1),
		strings.Replace(openAIScoreFixture, `"unclear"`, `"unknown"`, 1),
		strings.Replace(openAIScoreFixture, `"confidence":0.7`, `"confidence":0.1`, 1),
		strings.Replace(openAIScoreFixture, `"probability":0.8`, `"probability":0.7`, 1),
	} {
		if choice, reason := readOpenAIJudgment(json.RawMessage(raw), "followup"); choice != nil || reason == "" {
			t.Errorf("accepted malformed or uncertain score: %s", raw)
		}
	}
	judgment, reason := readOpenAIJudgment(json.RawMessage(openAIChoiceFixture), "scope")
	if judgment == nil || judgment.choice != "specified_implementation" || reason != "" {
		t.Fatal("could not normalize ordinary choice")
	}
	if choice, reason := readOpenAIJudgment(json.RawMessage(strings.Replace(openAIChoiceFixture, `"value":"unclear"`, `"value":"one_known_edit"`, 1)), "scope"); choice != nil || reason == "" {
		t.Fatal("accepted duplicate choice value")
	}
	judgment, reason = readOpenAIJudgment([]byte(`{"type":"predicate","name":"bootstrap","probability":0.8}`), "bootstrap")
	if judgment == nil || judgment.choice != "actionable" || math.Abs(judgment.probabilities["design_missing"]-0.2) > 1e-12 ||
		judgment.confidence != nil || reason != "" {
		t.Fatal("could not normalize predicate")
	}
	answers, reason := openAIAnswers([]byte(`{"answers":[`+openAIChoiceFixture+`,`+openAIChoiceFixture+`,`+openAIScoreFixture+`]}`), []string{"scope"})
	if reason != "" || len(answers) != 1 {
		t.Fatal("failed to isolate duplicate and unsolicited answers")
	}
	if judgment, reason := readOpenAIJudgment(answers["scope"], "scope"); judgment != nil || reason == "" {
		t.Fatal("accepted duplicate named answer")
	}
}

func TestOpenAIDecisionsRequestFailureStopsDependentBatch(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	e := &classifierEvaluation{
		provider: "openai", ctx: t.Context(), preview: io.Discard,
		endpoint: openAIDecisionsEndpoint, fields: decisionFields, key: openAISyntheticKey,
		client: &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.String() != openAIDecisionsEndpoint {
				t.Fatal("switched decision services on failure")
			}
			response := jevFixtureResponse("synthetic-gateway-error")
			response.StatusCode = http.StatusServiceUnavailable
			return response, nil
		})},
	}
	repo := repoFacts{isNew: true, specification: func() specificationEvidence {
		return specificationEvidence{readable: true, design: true, test: true}
	}}
	d, _ := p.rubrics.evaluateWithClassifier("Build a CSV importer.", repo, taskState{}, p.Models.ordinaryBindings, e)
	if calls != 1 || d.path[0].classifierFallback != "OpenAI Decisions declined the request" ||
		d.path[2].classifierFallback != d.path[0].classifierFallback || d.path[2].choice != "actionable" ||
		strings.Contains(d.explain(), "synthetic-gateway-error") {
		t.Fatal("failed OpenAI request did not keep both rules local")
	}
}

func TestClassifierDoesNotFollowRedirect(t *testing.T) {
	client := *classifierHTTPClient
	calls := 0
	client.Transport = jevTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != openAIDecisionsEndpoint || req.Method != http.MethodPost {
			t.Fatal("classifier followed a redirect")
		}
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"/different-destination"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	e := &classifierEvaluation{
		provider: "openai", ctx: t.Context(), preview: io.Discard,
		endpoint: openAIDecisionsEndpoint, client: &client, key: openAISyntheticKey,
	}
	answers, reason := e.ask(classifierBatch{Rules: []string{"scope"}, State: map[string]any{"repo_profile": map[string]bool{"is_new": false}}})
	if calls != 1 || answers != nil || reason != "OpenAI Decisions declined the request" {
		t.Fatal("redirect did not fall back after one request")
	}
}

func TestOpenAIDecisionsDoesNotReuseJevFields(t *testing.T) {
	t.Setenv(openAICredential, openAISyntheticKey)
	project := t.TempDir()
	path := filepath.Join(t.TempDir(), "user.toml")
	config := append(slices.Clone(defaultPolicy), []byte("\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n")...)
	config = bytes.Replace(config, []byte(`decision_provider = "local"`), []byte(`decision_provider = "openai"`), 1)
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	d := disclosureCheck{cwd: project, roots: []string{project}}
	var out bytes.Buffer
	s := promptSession{policyPath: path, disclosure: d, bindings: p.Models.ordinaryBindings}
	decision, _, err := s.evaluatePrompt(p, "Fix a typo in README.md.", &out, true, true)
	if err != nil || decision.classifierCalls != 0 || out.Len() != 0 ||
		decision.path[0].classifierFallback != "no fields approved for OpenAI Decisions" {
		t.Fatal("enabled classifier reused prior Jev field approval")
	}
	p.Sharing.OpenAI.RemoteFields = decisionFields[:3]
	decision, _, err = s.evaluatePrompt(p, "Fix a typo in README.md.", &out, false, false)
	if err != nil || decision.classifierCalls != 0 || out.Len() != 0 || decision.path[0].classifierFallback != "" {
		t.Fatal("disclosure hold entered the classifier path")
	}
}
