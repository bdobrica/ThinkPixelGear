package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type jevTransportFunc func(*http.Request) (*http.Response, error)

func (f jevTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jevFixtureResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

const jevScopeAnswer = `{"type":"choice","choice":"one_known_edit","probabilities":{"one_known_edit":0.75,"specified_implementation":0.25,"open_investigation":0,"unclear":0},"confidence":0.75}`
const jevFollowupAnswer = `{"type":"choice","choice":"investigation","probabilities":{"known_fix":0,"investigation":1,"unclear":0},"confidence":1}`

func TestJevOrdinaryFollowup(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cli.go"), []byte("package main // synthetic-file-marker"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "thinkgear.toml")
	if err := os.WriteFile(path, defaultPolicy, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(jevCredential, "synthetic-jev-credential")
	jevPolicy := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "jev"`, 1) +
		"\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\", \"specification_summary\"]\n"
	const first = "Fix a typo in cli.go. synthetic-history-marker"
	const followup = "  Investigate why that issue persists in cli.go. synthetic-current-marker  "
	var out, sent bytes.Buffer
	calls := 0
	client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodPost || req.URL.String() != jevEndpoint ||
			req.Header.Get("Authorization") != "Bearer synthetic-jev-credential" {
			t.Error("unexpected Jev destination, method or credential")
		}
		var payload jevRequest
		body, err := io.ReadAll(req.Body)
		if err != nil || json.Unmarshal(body, &payload) != nil {
			t.Fatal("invalid fixture request")
		}
		if payload.Model != "jev-latest" ||
			!slices.Equal(slices.Sorted(maps.Keys(payload.Questions)), []string{"followup", "scope"}) ||
			!slices.Equal(slices.Sorted(maps.Keys(payload.State)), []string{"prompt_summary", "repo_profile", "task_state"}) {
			t.Error("Jev received incorrect questions or fields")
		}
		if !bytes.Contains(body, []byte(`"prior_resolution":"known fix"`)) ||
			!bytes.Contains(body, []byte(`"requests_investigation":true`)) ||
			!strings.Contains(out.String(), "Jev disclosure preview · "+jevEndpoint+" · rules followup, scope") {
			t.Error("missing coarse facts or prior preview")
		}
		for _, marker := range []string{"synthetic-", "cli.go", repo} {
			if bytes.Contains(body, []byte(marker)) {
				t.Fatal("private text leaked into the Jev request")
			}
		}
		return jevFixtureResponse(`{"answers":{"followup":` + jevFollowupAnswer + `,"scope":` + jevScopeAnswer + `}}`), nil
	})}
	var replies strings.Builder
	replies.WriteString(fixtureThread(1, "gpt-6-luna", "low", "idle"))
	for i := 2; i <= 4; i++ {
		fmt.Fprintf(&replies, "{\"id\":%d,\"result\":{\"turn\":{\"id\":\"turn-%d\",\"status\":\"inProgress\"}}}\n", i, i)
		fmt.Fprintf(&replies, "{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"fixture-thread\",\"turn\":{\"id\":\"turn-%d\",\"status\":\"completed\"}}}\n", i)
	}
	server := newAppServer(strings.NewReader(replies.String()), &sent)
	server.close = func() {
		if server.stopReading != nil {
			close(server.stopReading)
		}
	}
	session := promptSession{
		cwd: repo, policyPath: path, currentPolicy: loaded, bindings: loaded.Models.ordinaryBindings,
		singleRequest: true, server: server,
		setupOrdinary: func(policy) error { return nil }, classifierClient: client,
	}
	defer session.closeOrdinary()
	input := io.MultiReader(
		strings.NewReader(first+"\n"),
		inputAfterPolicyEdit(path, jevPolicy, "Read .env.marker first.\n"+followup+"\n/why\n/why\n"),
		inputAfterPolicyEdit(path, string(defaultPolicy), "Fix another typo in cli.go.\n/why\n"),
		inputAfterPolicyEdit(path, jevPolicy, "/privacy on\nKeep going. synthetic-private-marker\n/why\n/exit\n"),
	)
	if err := session.run(bufio.NewScanner(input), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("Jev calls = %d, want 1", calls)
	}
	for _, want := range []string{
		"scope · one_known_edit · weight 1 · C=0.2 R=0.3",
		"followup · investigation · weight 2 · C=0.95 R=0.9",
		"C=2.1 / 3 = 0.7 · R=2.1 / 3 = 0.7",
		"evaluator Jev · confidence 0.75 · P(one_known_edit)=0.75",
		"Jev requests · 1 · latency", "No routing decision yet.",
		"Held locally. The prompt names a protected path.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in the session output:\n%s", want, &out)
		}
	}
	if strings.Contains(out.String(), "synthetic-") || strings.Contains(out.String(), "S=") {
		t.Fatal("unexpected literal or optional metric in session output")
	}
	decoder := json.NewDecoder(&sent)
	var turns []turnStartParams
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
			turns = append(turns, request.Params)
		}
	}
	if len(turns) != 3 || turns[0].Input[0].Text != first || turns[1].Input[0].Text != followup ||
		turns[1].Model != "gpt-6.2-astra" || turns[1].Effort != "high" ||
		turns[2].Model != "gpt-6-luna" {
		t.Fatalf("unexpected coding turns: %+v", turns)
	}
}

func TestJevDependentRulesUseWinningChoiceAndTheirOwnFields(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	// Scope votes for implementation even though the local prompt reads as a typo.
	scope := `{"type":"choice","choice":"specified_implementation","probabilities":{"one_known_edit":0,"specified_implementation":1,"open_investigation":0,"unclear":0},"confidence":1}`
	bootstrap := `{"type":"choice","choice":"actionable","probabilities":{"actionable":1,"design_missing":0},"confidence":1}`
	calls := 0
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	jev := &classifierEvaluation{
		ctx: ctx, preview: io.Discard, endpoint: jevEndpoint,
		fields: []string{"prompt_summary", "repo_profile", "task_state", "specification_summary"},
		client: &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			var payload jevRequest
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if calls == 1 && len(payload.Questions) == 1 && payload.Questions["scope"].Type == "choice" && len(payload.State) == 3 {
				return jevFixtureResponse(`{"answers":{"scope":` + scope + `}}`), nil
			}
			if calls == 2 && len(payload.Questions) == 1 && payload.Questions["bootstrap"].Type == "choice" &&
				slices.Equal(slices.Sorted(maps.Keys(payload.State)), []string{"prompt_summary", "specification_summary"}) {
				return jevFixtureResponse(`{"answers":{"bootstrap":` + bootstrap + `}}`), nil
			}
			t.Fatal("unexpected Jev batch")
			return nil, nil
		})},
	}
	repo := repoFacts{isNew: true, specification: func() specificationEvidence {
		return specificationEvidence{readable: true, design: true, test: true}
	}}
	d, _ := p.rubrics.evaluateWithClassifier("Fix a typo.", repo, taskState{}, p.Models.ordinaryBindings, jev)
	if calls != 2 || d.path[1].skipped != "no prior turn" || d.path[2].judgment == nil || d.slot != "medium" {
		t.Fatal(d.explain())
	}
	jev.fields = []string{"prompt_summary"}
	d, _ = p.rubrics.evaluateWithClassifier("Fix a typo.", repo, taskState{}, p.Models.ordinaryBindings, jev)
	if calls != 2 || d.path[0].classifierFallback != "Jev field not approved · repo_profile" || d.slot != "low" {
		t.Fatal(d.explain())
	}
}

func TestJevRequiresOptInOutsideCheckout(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	check, err := newDisclosureCheck(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "jev"`, 1)
	enabled := body + "\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n"
	for _, trial := range []struct {
		name, path, body, credential, fallback string
	}{
		{"checkout config", filepath.Join(repo, "config.toml"), enabled, "dummy", "outside the checkout"},
		{"missing fields", filepath.Join(dir, "config.toml"), body, "dummy", "no fields approved"},
		{"missing key", filepath.Join(dir, "config.toml"), enabled, "", "credential unavailable"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			t.Setenv(jevCredential, trial.credential)
			if err := os.WriteFile(trial.path, []byte(trial.body), 0600); err != nil {
				t.Fatal(err)
			}
			p, err := readPolicy(trial.path)
			if err != nil {
				t.Fatal(err)
			}
			var preview bytes.Buffer
			jev := newJevEvaluation(t.Context(), p, trial.path, check, &preview, nil, filepath.Join(dir, "missing-secret-tool"))
			d, _ := p.rubrics.evaluateWithClassifier("Fix a typo in cli.go.", repoFacts{}, taskState{}, p.Models.ordinaryBindings, jev)
			if d.slot != "low" || !strings.Contains(d.path[0].classifierFallback, trial.fallback) || preview.Len() != 0 {
				t.Fatal(d.explain())
			}
		})
	}
}

func TestJevHostedEndpointUsesSeparateCredential(t *testing.T) {
	const directKey, hostedKey = "synthetic-direct-key", "synthetic-hosted-key"
	dir := t.TempDir()
	path := filepath.Join(dir, "thinkgear.toml")
	config := append(slices.Clone(defaultPolicy), []byte("\n[sharing.jev]\nremote_fields = [\"prompt_summary\"]\n")...)
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	check := disclosureCheck{roots: []string{filepath.Join(dir, "repo")}}
	t.Setenv(jevCredential, directKey)
	t.Setenv(hostedJevKey, hostedKey)
	for _, trial := range []struct {
		base, endpoint, key, blocked string
	}{
		{base: "", endpoint: jevEndpoint, key: directKey},
		{base: hostedJevOrigin, endpoint: hostedJevURL, key: hostedKey},
		{base: hostedJevURL, endpoint: hostedJevURL, key: hostedKey},
		{base: hostedJevURL + "?secret=marker", blocked: "unsupported JEV_BASE_URL"},
		{base: "https://example.test/api/v1/decide", blocked: "unsupported JEV_BASE_URL"},
		{base: "http://jevtypesafeai.com", blocked: "unsupported JEV_BASE_URL"},
	} {
		t.Setenv(jevBaseURLEnv, trial.base)
		jev := newJevEvaluation(t.Context(), p, path, check, io.Discard, nil, filepath.Join(dir, "missing-secret-tool"))
		if jev.endpoint != trial.endpoint || jev.key != trial.key || jev.blocked != trial.blocked {
			t.Fatalf("unexpected Jev endpoint or credential selection for %q", trial.base)
		}
	}
	t.Setenv(jevBaseURLEnv, hostedJevURL)
	t.Setenv(hostedJevKey, "")
	jev := newJevEvaluation(t.Context(), p, path, check, io.Discard, nil, filepath.Join(dir, "missing-secret-tool"))
	if jev.key != "" || jev.blocked != "Jev credential unavailable" {
		t.Fatal("hosted endpoint accepted a direct credential")
	}
}

func TestJevDistributionValidation(t *testing.T) {
	for _, invalid := range []string{
		strings.Replace(jevScopeAnswer, "0.75", "0.71", 1),
		strings.Replace(jevScopeAnswer, "0.75", "null", 1),
		strings.Replace(jevScopeAnswer, "\"unclear\":0", "\"extra\":0", 1),
		strings.Replace(jevScopeAnswer, `"choice":"one_known_edit"`, `"choice":"specified_implementation"`, 1),
		strings.Replace(jevScopeAnswer, `"confidence":0.75`, `"confidence":9`, 1),
		`{"type":"refusal","reason":"synthetic-private-marker"}`,
	} {
		if got, reason := readJevChoice(json.RawMessage(invalid), "scope"); got != nil || reason == "" {
			t.Fatal("accepted invalid Jev distribution")
		}
	}
	valid := strings.Replace(jevScopeAnswer, "0.75", "0.7499999", 1)
	got, reason := readJevChoice(json.RawMessage(valid), "scope")
	if reason != "" || got == nil || math.Abs(got.probabilities["one_known_edit"]+got.probabilities["specified_implementation"]-1) > 1e-14 {
		t.Fatal("Jev probabilities were not normalized")
	}
	boundary := strings.Replace(jevScopeAnswer, `"confidence":0.75`, `"confidence":0.5`, 1)
	if got, reason := readJevChoice(json.RawMessage(boundary), "scope"); got == nil || reason != "" {
		t.Fatal("rejected confidence at the cutoff")
	}
}

func TestJevFallbackSession(t *testing.T) {
	t.Setenv(jevBaseURLEnv, "")
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cli.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "thinkgear.toml")
	config := strings.Replace(string(defaultPolicy), `decision_provider = "local"`, `decision_provider = "jev"`, 1)
	config = strings.Replace(config, "decision_timeout_ms = 1000", "decision_timeout_ms = 250", 1)
	config += "\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n"
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, trial := range []struct {
		name, reason, scopeAnswer string
		status                    int
		timeout, partial          bool
	}{
		{name: "missing key", reason: "Jev credential unavailable"},
		{name: "authentication error", reason: "Jev rejected the credential", status: http.StatusUnauthorized},
		{name: "timeout", reason: "Jev deadline exceeded", timeout: true},
		{name: "request declined", reason: "Jev declined the request", status: http.StatusUnprocessableEntity},
		{name: "malformed response", reason: "invalid Jev response", status: http.StatusOK},
		{name: "missing judgment", reason: "Jev judgment missing", partial: true},
		{name: "invalid judgment", reason: "invalid Jev judgment", partial: true, scopeAnswer: `{"type":"choice"}`},
		{name: "refused judgment", reason: "Jev declined the judgment", partial: true, scopeAnswer: `{"type":"refusal","reason":"synthetic-private-marker"}`},
		{name: "low confidence", reason: "Jev confidence 0.1 below 0.5", partial: true,
			scopeAnswer: strings.Replace(jevScopeAnswer, `"confidence":0.75`, `"confidence":0.1`, 1)},
	} {
		t.Run(trial.name, func(t *testing.T) {
			key, wantCalls := "synthetic-jev-key", 1
			if trial.name == "missing key" {
				key, wantCalls = "", 0
			}
			t.Setenv(jevCredential, key)
			calls := 0
			client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				switch {
				case trial.timeout:
					<-req.Context().Done()
					return nil, req.Context().Err()
				case trial.partial:
					answers := `"followup":` + jevFollowupAnswer
					if trial.scopeAnswer != "" {
						answers += `,"scope":` + trial.scopeAnswer
					}
					return jevFixtureResponse(`{"answers":{` + answers + `}}`), nil
				default:
					response := jevFixtureResponse("synthetic-private-marker")
					response.StatusCode = trial.status
					return response, nil
				}
			})}
			// A terminal failure from the coding provider must not be replayed,
			// even when the scoring service also failed on this attempt.
			replies := fixtureThread(1, "gpt-6-luna", "low", "idle") +
				"{\"id\":2,\"result\":{\"turn\":{\"id\":\"turn-2\",\"status\":\"inProgress\"}}}\n" +
				"{\"method\":\"turn/completed\",\"params\":{\"threadId\":\"fixture-thread\",\"turn\":{\"id\":\"turn-2\",\"status\":\"failed\",\"error\":{\"message\":\"synthetic-coding-rejection\"}}}}\n"
			var out, sent bytes.Buffer
			server := newAppServer(strings.NewReader(replies), &sent)
			defer func() {
				if server.stopReading != nil {
					close(server.stopReading)
				}
			}()
			session := promptSession{
				cwd: repo, policyPath: path, currentPolicy: p, bindings: p.Models.ordinaryBindings,
				singleRequest: true, server: server, classifierClient: client,
				setupOrdinary: func(policy) error { return nil },
				task:          taskState{hasPriorTurn: true, resolution: knownFix},
			}
			const prompt = "  Fix a typo in cli.go for that issue. synthetic-prompt-marker  "
			if err := session.run(bufio.NewScanner(strings.NewReader(prompt+"\n/why\n/exit\n")), &out); err != nil {
				t.Fatal(err)
			}
			result := out.String()
			wantModel, effort, explainCount := "gpt-6-luna", "low", 2
			if trial.partial {
				wantModel, effort, explainCount = "gpt-6.2-astra", "high", 1
				if session.lastDecision.path[1].judgment == nil ||
					!strings.Contains(result, "followup · investigation · weight 2 · C=0.95 R=0.9") {
					t.Fatal("valid sibling judgment was lost", result)
				}
			}
			if calls != wantCalls || strings.Count(result, "Classifier fallback · "+trial.reason) != 1 ||
				strings.Count(result, "evaluator local ("+trial.reason+")") != explainCount ||
				!strings.Contains(result, "scope · one_known_edit · weight 1 · C=0.1 R=0.2 · evaluator local") ||
				!strings.Contains(result, "Codex turn turn-2 · failed.") || strings.Contains(result, "synthetic-") {
				t.Fatalf("unexpected fallback or failure report with %d Jev calls:\n%s", calls, result)
			}
			decoder := json.NewDecoder(&sent)
			var methods []string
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
				methods = append(methods, request.Method)
				if request.Method == "turn/start" {
					got := request.Params
					if got.ThreadID != "fixture-thread" || got.Model != wantModel || got.Effort != effort ||
						len(got.Input) != 1 || got.Input[0].Text != prompt {
						t.Fatalf("unexpected coding input or route: %+v", got)
					}
				}
			}
			if !slices.Equal(methods, []string{"thread/start", "turn/start"}) {
				t.Fatalf("unexpected Codex requests: %v", methods)
			}
		})
	}
}

func TestJevBatchesShareDeadline(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	deadline, _ := ctx.Deadline()
	calls := 0
	jev := &classifierEvaluation{
		ctx: ctx, preview: io.Discard, endpoint: jevEndpoint,
		fields: []string{"prompt_summary", "repo_profile", "task_state", "specification_summary"},
		client: &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if got, ok := req.Context().Deadline(); !ok || !got.Equal(deadline) {
				t.Fatal("batch did not inherit the decision deadline")
			}
			if calls == 1 {
				scope := `{"type":"choice","choice":"specified_implementation","probabilities":{"one_known_edit":0,"specified_implementation":1,"open_investigation":0,"unclear":0},"confidence":1}`
				return jevFixtureResponse(`{"answers":{"scope":` + scope + `}}`), nil
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})},
	}
	repo := repoFacts{isNew: true, specification: func() specificationEvidence {
		return specificationEvidence{readable: true, design: true, test: true}
	}}
	d, _ := p.rubrics.evaluateWithClassifier("Build a CSV importer.", repo, taskState{}, p.Models.ordinaryBindings, jev)
	if calls != 2 || d.classifierCalls != 2 || d.path[0].judgment == nil ||
		d.path[2].judgment != nil || d.path[2].classifierFallback != "Jev deadline exceeded" ||
		d.path[2].choice != "actionable" || d.slot != "medium" {
		t.Fatal(d.explain())
	}
}
