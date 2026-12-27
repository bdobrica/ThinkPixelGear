package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOrdinarySlotSetupWithTwoModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "thinkgear.toml")
	data := bytes.Replace(defaultPolicy, []byte("weight = 1.0"), []byte("weight = 1.75 # keep this"), 1)
	data = append(data, []byte("\n[models.sensitive]\nid = 'unregistered-sensitive'\n[models.private]\nid = 'unregistered-private'\n")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := initializePolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	models := []catalogModel{
		testCatalogModel(p.Models.Low.ID, "medium", "low", "medium", "high"),
		testCatalogModel(p.Models.Medium.ID, "low", "low", "native-max"),
	}
	// The middle slot needs a new ladder and default. The high slot needs
	// only a model ID and can reuse the low slot's model.
	input := strings.NewReader("invented\nlow native-max\nlow\n" + p.Models.Low.ID + "\n")
	var output, prompts bytes.Buffer
	if _, err := configureOrdinarySlots(path, &p, models, bufio.NewScanner(input), &output, &prompts); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"medium slot:", "high slot:", "Effort ladder", "Default effort", "Choose from the advertised options."} {
		if !strings.Contains(prompts.String(), text) {
			t.Errorf("prompt %q missing from %q", text, &prompts)
		}
	}
	for _, text := range []string{"low slot:", "sensitive", "private"} {
		if strings.Contains(prompts.String(), text) {
			t.Errorf("unexpected prompt for %q in %q", text, &prompts)
		}
	}
	if strings.Count(prompts.String(), "Model ID (Enter to cancel)") != 1 || !strings.Contains(output.String(), "Saved ordinary slot remaps") {
		t.Fatalf("expected one model remap and a save, got %q and %q", &prompts, &output)
	}
	loaded, err := initializePolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Models.High.ID != loaded.Models.Low.ID || loaded.Models.Medium.DefaultReasoning != "low" ||
		!slices.Equal(loaded.Models.Medium.ReasoningLevels, []string{"low", "native-max"}) {
		t.Fatalf("wrong persisted bindings: %+v", loaded.Models)
	}
	want := bytes.Replace(data, []byte(`id = "gpt-6.2-astra"`), []byte(`id = 'gpt-6-luna'`), 1)
	want = bytes.Replace(want, []byte(`id = "gpt-6.2-sol"
reasoning_levels = ["low", "medium", "high"]
default_reasoning = "medium"`), []byte(`id = "gpt-6.2-sol"
reasoning_levels = ['low', 'native-max']
default_reasoning = 'low'`), 1)
	if !bytes.Equal(loaded.source, want) {
		t.Fatalf("setup changed content outside the explicitly remapped fields:\n%s", loaded.source)
	}

	prompts.Reset()
	if _, err := configureOrdinarySlots(path, &loaded, models, bufio.NewScanner(strings.NewReader("")), io.Discard, &prompts); err != nil || prompts.Len() != 0 {
		t.Fatalf("relaunch prompted after successful remap: %q, %v", &prompts, err)
	}
}

func TestCanceledSetupDiscardsEarlierSelections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "thinkgear.toml")
	p, err := initializePolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	models := []catalogModel{testCatalogModel(p.Models.Low.ID, "low", "low", "medium", "high")}
	input := strings.NewReader(p.Models.Low.ID + "\n\n")
	if _, err := configureOrdinarySlots(path, &p, models, bufio.NewScanner(input), io.Discard, io.Discard); err == nil || err.Error() != "slot setup canceled" {
		t.Fatalf("unexpected cancellation result: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, p.source) {
		t.Fatalf("setup changed the policy before every selection was accepted: %v", err)
	}
}

func TestRemapPreservesDottedAndInlineTOML(t *testing.T) {
	data := []byte(`schema_version = 1
models.low = {provider = "openai", id = 'old=id', reasoning_levels = []} # keep
models.medium.provider = "openai"
models."medium".id = "old=medium"
models.medium.reasoning_levels = []
[models.high]
provider = "openai"
id = "old-high"
reasoning_levels = [
  "low", # old ladder
  "high",
] # keep
default_reasoning = "high"
`)
	path := filepath.Join(t.TempDir(), "thinkgear.toml")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := initializePolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	next := p.Models.ordinaryBindings
	next.Low.ID, next.Low.DefaultReasoning = "same-new", "low"
	next.Medium.ID, next.Medium.DefaultReasoning = "same-new", "medium"
	next.High.ReasoningLevels = []string{"high"}
	saved, err := saveBindingChanges(path, p, next)
	if err != nil || !saved {
		t.Fatalf("remap save = %t, %v", saved, err)
	}
	loaded, err := initializePolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Models.Low.ID != next.Low.ID || loaded.Models.Low.DefaultReasoning != "low" ||
		loaded.Models.Medium.ID != next.Medium.ID || loaded.Models.Medium.DefaultReasoning != "medium" ||
		!slices.Equal(loaded.Models.High.ReasoningLevels, []string{"high"}) || bytes.Count(loaded.source, []byte("# keep")) != 2 {
		t.Fatalf("unexpected remapped source:\n%s", loaded.source)
	}
	if _, err := saveBindingChanges(path, p, next); err == nil || !strings.Contains(err.Error(), "policy changed during setup") {
		t.Fatalf("stale remap should fail, got %v", err)
	}
}

func testCatalogModel(id, defaultEffort string, efforts ...string) catalogModel {
	model := catalogModel{ID: id, DefaultEffort: defaultEffort}
	for _, effort := range efforts {
		model.SupportedEfforts = append(model.SupportedEfforts, struct {
			Effort string `json:"reasoningEffort"`
		}{Effort: effort})
	}
	return model
}
