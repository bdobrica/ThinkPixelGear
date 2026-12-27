package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapUsesBoundedSpecification(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const schema = "The CSV schema names the id and email columns. synthetic-plan-marker\n"
	const acceptance = "- [ ] Verify a row with no id exits with status 2.\n"
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".git", "")
	check, err := newDisclosureCheck(dir, p.Sharing.ProtectedPaths)
	if err != nil {
		t.Fatal(err)
	}
	var cache specificationCache
	const prompt = "Build a CSV importer"
	expect := func(check disclosureCheck, prompt, slot, detail string, weight float64) {
		t.Helper()
		decision, _ := p.rubrics.evaluate(prompt, check.repoFacts(&cache), taskState{}, p.Models.ordinaryBindings)
		explanation := decision.explain()
		if decision.slot != slot || decision.effort != slot || decision.weight != weight ||
			!strings.Contains(explanation, detail) || strings.Contains(explanation, "synthetic-plan-marker") ||
			!strings.Contains(explanation, "followup · skipped (no prior turn) · weight 0") {
			t.Fatalf("want %s with weight %g and %q, got %s", slot, weight, detail, explanation)
		}
	}
	expect(check, prompt, "high", "no readable local specification", 3)
	write("README.md", "# CSV importer\n")
	write("PLAN.md", "# Schema describes id and email columns\n")
	write("TODO.md", "# Verify missing id exits with status 2\n")
	expect(check, prompt, "high", "local specification lacks design or acceptance evidence", 3)
	write("PLAN.md", schema)
	write("TODO.md", strings.Repeat("\n", specificationLimit)+acceptance)
	expect(check, prompt, "high", "bootstrap · design_missing", 3)
	write("TODO.md", acceptance)
	expect(check, prompt, "medium", "bootstrap · actionable", 3)
	expect(check, "Fix the typo in README.md", "low", "bootstrap · skipped (scope is one known edit) · weight 0", 1)

	info, err := os.Stat(filepath.Join(dir, "TODO.md"))
	if err != nil {
		t.Fatal(err)
	}
	write("TODO.md", strings.Repeat(" ", len(acceptance)))
	if err := os.Chtimes(filepath.Join(dir, "TODO.md"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	expect(check, prompt, "high", "bootstrap · design_missing", 3)
	write("TODO.md", acceptance)
	protected, err := newDisclosureCheck(dir, []string{"PLAN.md"})
	if err != nil {
		t.Fatal(err)
	}
	expect(protected, prompt, "high", "bootstrap · design_missing", 3)

	if err := os.Remove(filepath.Join(dir, "TODO.md")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "TODO.md")
	if err := os.WriteFile(linked, []byte(acceptance), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, filepath.Join(dir, "TODO.md")); err == nil {
		expect(check, prompt, "high", "bootstrap · design_missing", 3)
	}

	if err := os.Mkdir(filepath.Join(dir, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	write("src/cli.go", "package importer\n")
	expect(check, "Investigate the importer", "high", "bootstrap · skipped (repository is established) · weight 0", 1)
}

func TestBootstrapSkipsUnavailableProfileWithoutReadingSpecification(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range profileEntryLimit + 1 {
		name := filepath.Join(dir, fmt.Sprintf("note-%d.md", i))
		if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check, err := newDisclosureCheck(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cache specificationCache
	repo := check.repoFacts(&cache)
	repo.specification = func() specificationEvidence {
		t.Fatal("ineligible bootstrap tried to read specification")
		return specificationEvidence{}
	}
	decision, _ := p.rubrics.evaluate("Build a CSV importer", repo, taskState{}, p.Models.ordinaryBindings)
	if decision.slot != "medium" || decision.weight != 1 ||
		!strings.Contains(decision.explain(), "bootstrap · skipped (condition input unavailable) · weight 0") {
		t.Fatalf("unexpected result with unavailable profile: %s", decision.explain())
	}
}
