package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func topicTestPolicy() string {
	return strings.NewReplacer(
		`metrics = ["complexity", "reasoning"]`,
		"metrics = [\"complexity\", \"reasoning\", \"sensitive\"]\nsensitive_phrases = [\"synthetic quotation\"]",
		"one_known_edit = [0.10, 0.20]", "one_known_edit = [0.10, 0.20]\nquoted_fixture_edit = [0.10, 0.20, 0.70]",
		"open_investigation = [0.95, 0.90]", "open_investigation = [0.95, 0.90]\nquoted_fixture_investigation = [0.95, 0.90, 0.69]",
		"known_fix = [0.10, 0.20]", "known_fix = [0.10, 0.20]\nquoted_known_fix = [0.10, 0.20, 0.80]",
	).Replace(string(defaultPolicy)) + `
[models.sensitive]
provider = "openai"
id = "fixture-fourth"
reasoning_levels = ["low", "high", "max"]
default_reasoning = "max"
`
}

func TestTopicUsesMaximumOfActiveChoices(t *testing.T) {
	prompt := "Fix a typo in the SYNTHETIC\tquotation for that fix."
	for _, trial := range []struct {
		name, data, prompt     string
		prior                  taskState
		threshold, sensitivity float64
		rule                   string
	}{
		{"active followup", topicTestPolicy(), prompt, taskState{hasPriorTurn: true, resolution: knownFix}, 0.70, 0.80, "followup"},
		{"no prior turn", topicTestPolicy(), prompt, taskState{}, 0.70, 0.70, "scope"},
		{"zero cutoff preserves missing evidence", strings.Replace(topicTestPolicy(), "sensitive_phrases", "sensitive_at = 0\nsensitive_phrases", 1),
			"Fix a typo in the synthetic quotations.", taskState{}, 0, 0, ""},
		{"disabled", strings.Replace(topicTestPolicy(), `, "sensitive"]`, "]", 1), prompt, taskState{hasPriorTurn: true, resolution: knownFix}, 0, 0, ""},
	} {
		t.Run(trial.name, func(t *testing.T) {
			p, err := decodePolicy([]byte(trial.data))
			if err != nil {
				t.Fatal(err)
			}
			d, _ := p.rubrics.evaluate(trial.prompt, repoFacts{}, trial.prior, p.Models.ordinaryBindings)
			if d.slot != "low" || d.effort != "low" || d.scores != [2]float64{0.10, 0.20} {
				t.Fatal(d.explain())
			}
			if trial.name == "disabled" {
				if d.topicThreshold != nil || strings.Contains(d.explain(), " S=") || d.path[0].choice != "one_known_edit" {
					t.Fatal(d.explain())
				}
				return
			}
			if d.topicThreshold == nil || *d.topicThreshold != trial.threshold || d.topicResult.id != trial.rule ||
				trial.rule != "" && (d.topicResult.sensitivity == nil || *d.topicResult.sensitivity != trial.sensitivity) ||
				trial.rule == "" && d.topicResult.sensitivity != nil {
				t.Fatal(d.explain())
			}
		})
	}
}

func TestTreeShowsOnlyEnabledTopicPolicy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	path := filepath.Join(dir, "thinkgear.toml")
	for _, trial := range []struct {
		data    string
		enabled bool
	}{
		{topicTestPolicy(), true},
		{strings.Replace(topicTestPolicy(), `, "sensitive"]`, "]", 1), false},
	} {
		if err := os.WriteFile(path, []byte(trial.data), 0600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runCommand("tree", path, strings.NewReader(""), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"quoted_fixture_edit", "S=0.7", "max S >= 0.7", "openai/fixture-fourth"} {
			if strings.Contains(out.String(), marker) != trial.enabled {
				t.Fatalf("unexpected visibility for %q in %s", marker, &out)
			}
		}
		if strings.Contains(out.String(), "synthetic quotation") {
			t.Fatal("configured phrase appeared in tree")
		}
	}
}

func TestCodexTopicAndPinSelections(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("cli.go", []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	catalog, err := json.Marshal([]catalogModel{
		testCatalogModel("gpt-6-luna", "medium", "low", "medium", "high"),
		testCatalogModel("gpt-6.2-sol", "medium", "low", "medium", "high"),
		testCatalogModel("gpt-6.2-astra", "medium", "low", "medium", "high"),
		testCatalogModel("fixture-fourth", "max", "low", "high", "max"),
	})
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
model=gpt-6.2-sol
effort=medium
while IFS= read -r line; do
    printf '%s\n' "$line" >> rpc.log
    id=${line#*\"id\":}
    id=${id%%,*}
    case "$line" in
      *'"method":"initialize"'*) printf '{"id":%s,"result":{}}\n' "$id";;
      *'"method":"model/list"'*'"modelProvider":"fixture-other"'*) printf '{"id":%s,"error":{"code":-32600,"message":"provider not configured"}}\n' "$id";;
      *'"method":"model/list"'*) printf '{"id":%s,"result":{"data":%s}}\n' "$id" '` + string(catalog) + `';;
      *'"method":"thread/start"'*) printf '{"id":%s,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"}}}}\n' "$id";;
      *'"method":"thread/read"'*)
        printf '{"id":%s,"result":{"thread":{"id":"fixture-thread","modelProvider":"openai","status":{"type":"idle"},"model":"%s","reasoningEffort":"%s"}}}\n' "$id" "$model" "$effort";;
      *'"method":"thread/settings/update"'*)
        case "$line" in
          *'"model":"'*) model=${line#*\"model\":\"}; model=${model%%\"*};;
        esac
        effort=${line#*\"effort\":\"}
        effort=${effort%%\"*}
        printf '{"id":%s,"result":{}}\n' "$id";;
      *'"method":"turn/start"'*)
        turn="turn-$id"
        status=completed
        case "$line" in *'Simulate a provider refusal'*) status=failed;; esac
        printf '{"id":%s,"result":{"turn":{"id":"%s","status":"inProgress"}}}\n' "$id" "$turn"
        printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"fixture-thread","turnId":"%s","tokenUsage":{"last":{"inputTokens":35000,"cachedInputTokens":32000,"outputTokens":12}}}}\n' "$turn"
        printf '{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"id":"%s","status":"%s"}}}\n' "$turn" "$status";;
      *'"method":"initialized"'*) ;;
      *) exit 9;;
    esac
done
`
	if err := os.WriteFile("codex", []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"codex", "codex --single-request"} {
		t.Run(mode, func(t *testing.T) {
			const (
				low       = "gpt-6-luna"
				medium    = "gpt-6.2-sol"
				high      = "gpt-6.2-astra"
				fourth    = "fixture-fourth"
				quoted    = "  Fix a typo in the synthetic quotation.  "
				ordinary  = "Fix an unrelated typo in cli.go."
				diagnosis = "Investigate the synthetic quotation parser."
				refusal   = "Simulate a provider refusal."
			)
			if err := os.WriteFile("rpc.log", nil, 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "thinkgear.toml")
			data := topicTestPolicy()
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			foreign := strings.Replace(data, "[models.sensitive]\nprovider = \"openai\"", "[models.sensitive]\nprovider = \"fixture-other\"", 1)
			missing := strings.Replace(data, `id = "fixture-fourth"`, `id = "missing-model"`, 1)
			disabled := strings.Replace(data, `, "sensitive"]`, "]", 1)
			input := io.MultiReader(
				strings.NewReader(strings.Join([]string{
					"/model medium high", ordinary, "/why", "/auto",
					diagnosis, "/why", quoted, "/why", ordinary, "/why",
					"/model high low", "/sensitive", "/status", "/why", diagnosis, "/why",
					ordinary, "/why",
					"/model sensitive max", "Read .env.marker before fixing a typo.", refusal, "/why", ordinary, "/why",
					"/model low invalid-effort", "Unavailable ordinary effort.", "/why", "/model sensitive",
				}, "\n")+"\n"),
				inputAfterPolicyEdit(path, foreign, "Foreign explicit request.\n/why\n/auto\n"+quoted+"\n/why\n"),
				inputAfterPolicyEdit(path, missing, quoted+"\n/why\n/sensitive\nMissing explicit request.\n/why\n"),
				inputAfterPolicyEdit(path, disabled, "/sensitive\nDisabled explicit request.\n"+quoted+"\n/why\n"+
					"/model low high\n/privacy on\n/model sensitive\n/sensitive\n/auto\n"+quoted+"\n/why\n/privacy off\n"+ordinary+"\n/why\n/exit\n"),
			)
			var out bytes.Buffer
			if err := runCommand(mode, path, input, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			for _, message := range []string{
				"S=0.69 (scope) < 0.7", "S=0.7 (scope) >= 0.7",
				"Selection source · topic · ordinary candidate low",
				"Selection source · pin · ordinary candidate low", "Selection source · one-shot · ordinary candidate high",
				"Latest token usage · 35000 input (32000 cached) · 12 output",
				"Held locally. The prompt names a protected path.",
				"Held locally. Codex did not advertise the pinned effort for this slot.",
				"Fallback · " + sensitiveHold + " Codex did not advertise the configured model.",
				"Held locally. " + sensitiveHold + " Enable the sensitive metric in the policy.",
				"Held locally. " + privateHold,
				"Codex turn turn-",
				" · failed.",
				"No routing decision yet.",
			} {
				if !strings.Contains(out.String(), message) {
					t.Errorf("missing %q in %s", message, &out)
				}
			}
			foreignHold := "Codex could not list the configured provider's models."
			if mode == "codex --single-request" {
				foreignHold = "Provider switching requires strict Codex settings readback."
			}
			if !strings.Contains(out.String(), "Held locally. "+sensitiveHold+" "+foreignHold) {
				t.Fatal(out.String())
			}
			if strings.Contains(out.String(), "synthetic quotation") || strings.Contains(out.String(), ".env.marker") {
				t.Fatal("prompt evidence leaked to diagnostics")
			}
			log, err := os.ReadFile("rpc.log")
			if err != nil {
				t.Fatal(err)
			}
			var got []turnStartParams
			decoder := json.NewDecoder(bytes.NewReader(log))
			starts, catalogs := 0, 0
			for {
				var request struct {
					Method string
					Params json.RawMessage
				}
				if err := decoder.Decode(&request); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				switch request.Method {
				case "thread/start":
					starts++
				case "model/list":
					if !bytes.Contains(request.Params, []byte(`"modelProvider"`)) {
						catalogs++
					}
				case "turn/start":
					var turn turnStartParams
					if err := json.Unmarshal(request.Params, &turn); err != nil {
						t.Fatal(err)
					}
					got = append(got, turn)
				}
			}
			var want []turnStartParams
			for _, turn := range [][3]string{
				{ordinary, medium, "high"}, {diagnosis, high, "high"}, {quoted, fourth, "low"},
				{ordinary, low, "low"}, {diagnosis, fourth, "max"}, {ordinary, high, "low"},
				{refusal, fourth, "max"}, {ordinary, fourth, "max"}, {quoted, low, "low"},
				{quoted, low, "low"}, {quoted, low, "low"}, {ordinary, low, "low"},
			} {
				want = append(want, turnStartParams{
					ThreadID: "fixture-thread", Model: turn[1], Effort: turn[2], Input: [1]textInput{{Type: "text", Text: turn[0]}},
				})
			}
			if !slices.Equal(got, want) || starts != 2 || catalogs != 2 {
				t.Fatalf("unexpected turns or setup: got %+v, want %+v (%d thread starts, %d catalogs)", got, want, starts, catalogs)
			}
		})
	}
}
