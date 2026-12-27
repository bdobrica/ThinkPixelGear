package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	profileEntryLimit  = 256
	profileDepthLimit  = 3
	specificationLimit = 8 * 1024
)

var specificationFiles = [...]string{"README.md", "PLAN.md", "TODO.md"}

type repoFacts struct {
	readme, plan, todo    bool
	isNew, profileMissing bool
	specification         func() specificationEvidence
}

type specificationEvidence struct {
	readable, design, test bool
}

type specificationCache [len(specificationFiles)]struct {
	digest   [sha256.Size]byte
	evidence specificationEvidence
}

func (d disclosureCheck) repoFacts(cache *specificationCache) repoFacts {
	rootName := d.roots[len(d.roots)-1]
	root, err := os.OpenRoot(rootName)
	if err != nil {
		return repoFacts{profileMissing: true}
	}
	defer root.Close()
	present := func(name string) bool {
		if !d.allowsEvidencePath(name) {
			return false
		}
		info, err := root.Lstat(name)
		return err == nil && info.Mode().IsRegular()
	}
	remaining := profileEntryLimit
	established, complete := d.scanProject(root, ".", profileDepthLimit, &remaining)
	return repoFacts{
		readme: present("README.md"), plan: present("PLAN.md"), todo: present("TODO.md"),
		isNew: !established && complete, profileMissing: !established && !complete,
		specification: func() specificationEvidence {
			return d.readSpecification(rootName, cache)
		},
	}
}

func (d disclosureCheck) allowsEvidencePath(relative string) bool {
	for _, root := range d.roots {
		if d.protects(filepath.Join(root, relative)) {
			return false
		}
	}
	return true
}

// Inspect names only, with one entry budget shared across directories.
func (d disclosureCheck) scanProject(root *os.Root, name string, depth int, remaining *int) (established, complete bool) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return false, false
	}
	dir, err := root.OpenFile(name, evidenceReadFlags, 0)
	if err != nil {
		return false, false
	}
	defer dir.Close()
	actual, err := dir.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return false, false
	}
	entries, err := dir.ReadDir(*remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, false
	}
	complete = len(entries) <= *remaining
	entries = entries[:min(len(entries), *remaining)]
	*remaining -= len(entries)
	var children []string
	for _, entry := range entries {
		base := entry.Name()
		path := filepath.Join(name, base)
		if strings.HasPrefix(base, ".") || !d.allowsEvidencePath(path) {
			continue
		}
		if entry.IsDir() {
			children = append(children, path)
		} else if entry.Type().IsRegular() && sourceFile(base) {
			return true, true
		}
	}
	for _, child := range children {
		if depth == 0 || *remaining == 0 {
			return false, false
		}
		found, scanned := d.scanProject(root, child, depth-1, remaining)
		if found {
			return true, true
		}
		complete = complete && scanned
	}
	return false, complete
}

func sourceFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".c", ".cc", ".cpp", ".cs", ".css", ".dart", ".ex", ".go", ".h", ".html", ".java", ".js", ".jsx", ".kt",
		".lua", ".mjs", ".php", ".py", ".rb", ".rs", ".sh", ".sql", ".swift", ".ts", ".tsx",
		".vue", ".svelte", ".zig":
		return true
	}
	return false
}

func (r repoFacts) bootstrapChoice() (string, string) {
	var evidence specificationEvidence
	if r.specification != nil {
		evidence = r.specification()
	}
	switch {
	case evidence.design && evidence.test:
		return "actionable", "local specification has design and acceptance evidence"
	case evidence.readable:
		return "design_missing", "local specification lacks design or acceptance evidence"
	default:
		return "design_missing", "no readable local specification"
	}
}

func (d disclosureCheck) readSpecification(rootName string, cache *specificationCache) specificationEvidence {
	var summary specificationEvidence
	root, err := os.OpenRoot(rootName)
	if err != nil {
		return summary
	}
	defer root.Close()
	for i, name := range specificationFiles {
		if !d.allowsEvidencePath(name) {
			continue
		}
		body := readSpecificationPrefix(root, name)
		if len(body) == 0 {
			continue
		}
		digest := sha256.Sum256(body)
		if !cache[i].evidence.readable || cache[i].digest != digest {
			cache[i].digest, cache[i].evidence = digest, inspectSpecification(body)
		}
		evidence := cache[i].evidence
		summary.readable = true
		summary.design = summary.design || evidence.design
		summary.test = summary.test || evidence.test
	}
	return summary
}

func readSpecificationPrefix(root *os.Root, name string) []byte {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.OpenFile(name, evidenceReadFlags, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(file, specificationLimit+1))
	if err != nil {
		return nil
	}
	if len(body) > specificationLimit {
		body = body[:bytes.LastIndexByte(body[:specificationLimit], '\n')+1]
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return nil
	}
	return body
}

var (
	specDesignText = regexp.MustCompile(`\b(?:schema|columns?|fields?|formats?|interfaces?|contracts?|inputs?|outputs?|headers?|arguments?|flags?)\b.{2,}\b|\b(?:accepts?|parses?|writes?|reads?)\s+.{4,}`)
	specTestText   = regexp.MustCompile(`\b(?:tests?|verify|asserts?|expects?|check|acceptance)\b`)
	specOutcome    = regexp.MustCompile(`\b(?:returns?|rejects?|prints?|reports?|writes?|contains?|exits?|fails?|passes?|produces?|equals?|matches?|remains?)\s+.{2,}`)
)

func inspectSpecification(body []byte) specificationEvidence {
	evidence := specificationEvidence{readable: true}
	fence := ""
	for line := range strings.SplitSeq(strings.ToLower(string(body)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			if fence == "" {
				fence = line[:3]
			} else if strings.HasPrefix(line, fence) {
				fence = ""
			}
			continue
		}
		if fence != "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ">") || len(strings.Fields(line)) < 5 {
			continue
		}
		evidence.design = evidence.design || specDesignText.MatchString(line)
		evidence.test = evidence.test || specTestText.MatchString(line) && specOutcome.MatchString(line)
	}
	return evidence
}
