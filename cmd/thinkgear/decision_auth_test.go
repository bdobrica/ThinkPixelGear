package main

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestJevCredentialWithoutStore(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "secret-tool")
	for _, trial := range []struct{ base, env string }{
		{"", jevCredential},
		{hostedJevURL, hostedJevKey},
	} {
		t.Setenv(jevBaseURLEnv, trial.base)
		t.Setenv(trial.env, "")
		_, credential := jevDestination()
		if key, source := credential.load(t.Context(), missing); key != "" || source != "unavailable" {
			t.Fatal("missing store did not leave Jev unavailable")
		}
		var out bytes.Buffer
		err := manageDecisionCredential("auth set jev", nil, &out, missing)
		if err == nil || !strings.Contains(err.Error(), trial.env) || out.Len() != 0 {
			t.Fatal("missing store did not guide the user to the selected environment override")
		}
	}
}

func TestJevCredentialStoreRouting(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a Linux Secret Service fixture")
	}
	const directKey, hostedKey, envKey = "synthetic-direct-store-key", "synthetic-hosted-store-key", "synthetic-env-key"
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(jevCredential, "")
	t.Setenv(hostedJevKey, "")
	t.Setenv(openAICredential, "synthetic-openai-key")
	t.Setenv(openAIKeyEnv, "")
	store := filepath.Join(dir, "secret-tool")
	script := `#!/bin/sh
[ -z "${TYPESAFE_API_KEY+x}${JEV_API_KEY+x}${JEV_BASE_URL+x}${THINKGEAR_OPENAI_API_KEY+x}" ] || exit 1
case "$*" in
    'lookup application thinkgear service jev'|'lookup application thinkgear service jev-hosted')
        exec /bin/cat "$HOME/$5";;
    'clear application thinkgear service jev-hosted')
        /bin/cat "$HOME/$5" >&2
        exec /bin/rm "$HOME/$5";;
    *) exit 1;;
esac
`
	for name, content := range map[string]string{"secret-tool": script, "jev": directKey, "jev-hosted": hostedKey} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "thinkgear.toml")
	config := append(bytes.Clone(defaultPolicy), []byte("\n[sharing.jev]\nremote_fields = [\"prompt_summary\", \"repo_profile\", \"task_state\"]\n")...)
	config = bytes.Replace(config, []byte(`decision_provider = "local"`), []byte(`decision_provider = "jev"`), 1)
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	check := disclosureCheck{roots: []string{filepath.Join(dir, "repo")}}
	var out bytes.Buffer
	for _, trial := range []struct{ base, endpoint, key string }{
		{"", jevEndpoint, directKey},
		{hostedJevURL, hostedJevURL, hostedKey},
	} {
		t.Setenv(jevBaseURLEnv, trial.base)
		calls := 0
		client := &http.Client{Transport: jevTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.String() != trial.endpoint || req.Header.Get("Authorization") != "Bearer "+trial.key {
				t.Fatal("classifier used the wrong stored credential or endpoint")
			}
			return nil, errors.New(trial.key) // Transport diagnostics may contain credential values.
		})}
		jev := newJevEvaluation(t.Context(), p, path, check, &out, client, store)
		d, _ := p.rubrics.evaluateWithClassifier("Fix a typo in cli.go.", repoFacts{}, taskState{}, p.Models.ordinaryBindings, jev)
		out.WriteString(d.explain())
		if calls != 1 || d.path[0].classifierFallback != "Jev request failed" {
			t.Fatal("stored credential did not reach the eligible classifier request")
		}
		if err := printDecisionAuthStatus(path, &out, store); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "Jev credential · OS credential store · "+trial.endpoint) {
			t.Fatal("status omitted the stored source")
		}
	}
	t.Setenv(hostedJevKey, envKey)
	jev := newJevEvaluation(t.Context(), p, path, check, &out, nil, store)
	if jev.key != envKey {
		t.Fatal("hosted environment value did not override the stored key")
	}
	if err := manageDecisionCredential("auth remove jev", nil, &out, store); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "environment override is still set") {
		t.Fatal("removal omitted the remaining override")
	}
	t.Setenv(hostedJevKey, "")
	jev = newJevEvaluation(t.Context(), p, path, check, &out, nil, store)
	if jev.key != "" || jev.blocked != "Jev credential unavailable" {
		t.Fatal("hosted key still available after removal or borrowed another service's key")
	}
	t.Setenv(jevBaseURLEnv, "https://example.test?key="+envKey)
	if err := manageDecisionCredential("auth remove jev", nil, &out, store); err == nil || err.Error() != "unsupported JEV_BASE_URL" {
		t.Fatal("removal accepted or exposed an unsupported endpoint")
	}
	t.Setenv(jevBaseURLEnv, "")
	jev = newJevEvaluation(t.Context(), p, path, check, &out, nil, store)
	if jev.key != directKey {
		t.Fatal("hosted removal changed the direct credential")
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, config) || strings.Contains(out.String(), "synthetic-") {
		t.Fatal("credential handling changed policy or exposed a key")
	}
}
