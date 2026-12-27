package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var decisionCredentialNames = []string{jevCredential, hostedJevKey, openAICredential}

var credentialText = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9_-]*[_-])?(?:api[_-]?key|access[_-]?token|password|client[_-]?secret)["']?\s*[:=]\s*["']?[^\s"']` +
	`|\bauthorization["']?\s*:\s*bearer\s+\S|-----begin [a-z ]*private key-----|\bsk-[a-z0-9_-]{16,}`)
var pathWords = regexp.MustCompile("[^\\s\"'\x60()\\[\\]{}<>,;|=]+")
var quotedPaths = regexp.MustCompile("@?(?:\"[^\"\\r\\n]+\"|'[^'\\r\\n]+'|\x60[^\x60\\r\\n]+\x60)")

type disclosureCheck struct {
	cwd      string
	roots    []string
	patterns [][]string
}

func newDisclosureCheck(cwd string, patterns []string) (disclosureCheck, error) {
	check := disclosureCheck{cwd: cwd, roots: []string{checkoutRoot(cwd)}}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil && resolved != cwd {
		check.roots = append(check.roots, checkoutRoot(resolved))
	}
	compiled, err := protectedPathPatterns(patterns)
	check.patterns = compiled
	return check, err
}

func protectedPathPatterns(patterns []string) ([][]string, error) {
	compiled := make([][]string, 0, len(patterns))
	for i, pattern := range patterns {
		if pattern == "" {
			return nil, fmt.Errorf("sharing.protected_paths entry %d is empty", i+1)
		}
		parts := pathParts(pattern)
		for _, part := range parts {
			if _, err := path.Match(part, ""); err != nil {
				return nil, fmt.Errorf("sharing.protected_paths entry %d is an invalid glob", i+1)
			}
		}
		compiled = append(compiled, parts)
	}
	return compiled, nil
}

func checkoutRoot(dir string) string {
	for root := dir; ; root = filepath.Dir(root) {
		if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
			return root
		}
		if root == filepath.Dir(root) {
			return dir
		}
	}
}

func (d disclosureCheck) checkCheckout() string {
	resolved, err := filepath.EvalSymlinks(d.cwd)
	if err != nil {
		return "The checkout path could not be verified."
	}
	for _, directory := range append([]string{d.cwd, resolved}, d.roots...) {
		if d.protects(directory) {
			return "The checkout matches a protected path."
		}
	}
	return ""
}

func (d disclosureCheck) checkPrompt(text string) string {
	if credentialText.MatchString(text) {
		return "The prompt appears to contain a credential."
	}
	for _, name := range append(decisionCredentialNames, openAICredentialEnv()) {
		if value := os.Getenv(name); value != "" && strings.Contains(text, value) {
			return "The prompt appears to contain a credential."
		}
	}
	for _, tokens := range []*regexp.Regexp{quotedPaths, pathWords} {
		for _, token := range tokens.FindAllString(text, -1) {
			if reason := d.checkPath(token); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func (d disclosureCheck) checkPath(token string) string {
	const protected = "The prompt names a protected path."
	const unverified = "A path named in the prompt could not be verified."

	name, attachment := strings.CutPrefix(token, "@")
	name = strings.Trim(strings.TrimRight(name, ".:!?"), "\"'\x60")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	pathLike := attachment || strings.ContainsAny(name, "./\\")
	if scheme, _, hasScheme := strings.Cut(name, "://"); hasScheme {
		if !strings.EqualFold(scheme, "file") {
			return ""
		}
		address, err := url.Parse(name)
		if err != nil || (address.Host != "" && address.Host != "localhost") {
			return unverified
		}
		name = filepath.FromSlash(address.Path)
		attachment = true
	}
	if rest, homeRelative := strings.CutPrefix(name, "~/"); homeRelative {
		home, err := os.UserHomeDir()
		if err != nil {
			return unverified
		}
		name = home + string(filepath.Separator) + rest
	}
	if !filepath.IsAbs(name) {
		// Resolve links before cleaning parent components in the original path.
		name = d.cwd + string(filepath.Separator) + name
	}
	if !pathLike {
		// A bare word can refer to an existing file or directory.
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return ""
		}
	}
	if d.protects(filepath.Clean(name)) {
		return protected
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil {
		if attachment || !errors.Is(err, os.ErrNotExist) {
			return unverified
		}
		// A new file can still be inside a protected directory reached by a link.
		for parent := filepath.Dir(name); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			resolvedParent, err := filepath.EvalSymlinks(parent)
			if err == nil {
				remainder, err := filepath.Rel(parent, filepath.Clean(name))
				if err != nil {
					return unverified
				}
				if d.protects(filepath.Join(resolvedParent, remainder)) {
					return protected
				}
				return ""
			}
			if !errors.Is(err, os.ErrNotExist) {
				return unverified
			}
		}
		return ""
	}
	if d.protects(resolved) {
		return protected
	}
	return ""
}

func (d disclosureCheck) protects(name string) bool {
	absolute := pathParts(name)
	for _, pattern := range d.patterns {
		if matchPath(pattern, absolute) {
			return true
		}
		for _, root := range d.roots {
			relative, err := filepath.Rel(root, name)
			if err == nil && filepath.IsLocal(relative) && matchPath(pattern, pathParts(relative)) {
				return true
			}
		}
	}
	return false
}

func pathParts(name string) []string {
	return strings.Split(filepath.ToSlash(name), "/")
}

func matchPath(pattern, parts []string) bool {
	// Each entry indicates whether that prefix of the path matched so far.
	matched := make([]bool, len(parts)+1)
	matched[0] = true
	for _, glob := range pattern {
		if glob == "**" {
			for i := 1; i < len(matched); i++ {
				matched[i] = matched[i] || matched[i-1]
			}
			continue
		}
		for i := len(parts); i > 0; i-- {
			same, _ := path.Match(glob, parts[i-1])
			matched[i] = matched[i-1] && same
		}
		matched[0] = false
	}
	return matched[len(parts)]
}
