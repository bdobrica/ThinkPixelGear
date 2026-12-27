package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

func decisionCommandPolicy(path string) (policy, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return decodePolicy(defaultPolicy)
	}
	return decodePolicyFile(path, data, err)
}

func useDecisions(path, provider string, in io.Reader, out io.Writer, store string) error {
	// Resolve the target without creating a config on a declined activation.
	target, err := decisionPolicyPath(path)
	if err != nil {
		return errors.New("could not resolve the user policy path")
	}
	p, err := decisionCommandPolicy(target)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	disclosure, err := newDisclosureCheck(cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	var name, destination string
	var credential decisionCredential
	switch provider {
	case "jev":
		name = "Jev"
		destination, credential = jevDestination()
		if destination == "" {
			return errors.New("unsupported JEV_BASE_URL")
		}
	case "openai":
		name = "OpenAI Decisions"
		destination = openAIDecisionsEndpoint + " · " + openAIDecisionsModel
		credential = openAIDecisionCredential()
	case "local":
	default:
		return errors.New("decision provider must be local, jev or openai")
	}
	if provider != "local" && !disclosure.outsideCheckout(path, target) {
		return fmt.Errorf("%s requires a trusted configuration outside the checkout", name)
	}
	if provider == "local" && p.Router.DecisionProvider == "local" {
		_, err := fmt.Fprintln(out, "Using local scoring.")
		return err
	}

	updated, err := patchDecisionSetting(p.source, []string{"router", "decision_provider"}, provider)
	if err != nil {
		return err
	}
	if provider != "local" {
		// Respect a deliberately smaller allowlist when reactivating.
		fields := p.Sharing.remoteFields(provider)
		if fields == nil {
			fields = decisionFields[:3]
			updated, err = patchDecisionSetting(updated, []string{"sharing", provider, "remote_fields"}, fields)
			if err != nil {
				return err
			}
		} else if len(fields) == 0 {
			return fmt.Errorf("sharing.%s.remote_fields is empty. Configure the fields to propose and run activation again", provider)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		key, _ := credential.load(ctx, store)
		cancel()
		if key == "" {
			return fmt.Errorf("%s credential unavailable. Run thinkgear auth set %s or set %s", name, provider, credential.env)
		}
		if _, err := fmt.Fprintf(out, "%s · %s\nProposed fields · %s\nApprove sending these fields to %s? [y/N] ",
			name, destination, strings.Join(fields, ", "), name); err != nil {
			return err
		}
		response := bufio.NewScanner(in)
		if !response.Scan() || !slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(response.Text()))) {
			if err := response.Err(); err != nil {
				return errors.New("could not read field approval")
			}
			_, err := fmt.Fprintln(out, "Activation canceled.")
			return err
		}
	}
	if _, err := decodePolicy(updated); err != nil {
		return fmt.Errorf("validate decision policy update: %w", err)
	}
	// Use the original resolved destination and compare the original bytes,
	// including when another process writes during the approval prompt.
	current, err := decisionPolicyPath(path)
	if err != nil || current != target {
		return errors.New("user policy location changed during activation")
	}
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		if !bytes.Equal(p.source, defaultPolicy) {
			return errors.New("user policy was removed during activation")
		}
		if err := writeNewPolicy(target, updated); err != nil {
			return fmt.Errorf("save new decision policy: %w", err)
		}
	} else if err != nil {
		return err
	} else if err := replacePolicy(target, p.source, updated); err != nil {
		return fmt.Errorf("save decision policy: %w", err)
	}
	if provider != "local" {
		_, err = fmt.Fprintf(out, "Using %s for scoring.\n", name)
	} else {
		_, err = fmt.Fprintln(out, "Using local scoring.")
	}
	return err
}

// Allow first-run config creation through existing parent directories. A
// dangling link is an unverifiable destination, even if its target is absent.
func decisionPolicyPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("could not resolve existing policy location")
	}
	directory := filepath.Dir(path)
	if directory == path {
		return "", err
	}
	parent, err := decisionPolicyPath(directory)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// Replace the selected assignment or add it to the deepest containing table.
// Source ranges keep unrelated values, table styles, and comments intact.
func patchDecisionSetting(data []byte, path []string, value any) ([]byte, error) {
	encoded, err := toml.Marshal(map[string]any{path[len(path)-1]: value})
	if err != nil {
		return nil, errors.New("could not encode decision policy setting")
	}
	_, encodedValue, _ := strings.Cut(strings.TrimSpace(string(encoded)), " = ")
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	var parser unstable.Parser
	parser.Reset(data)
	var scope []string
	edit, depth := policyEdit{0, 0, strings.Join(path, ".") + " = " + encodedValue + newline}, 0
	var visit func(*unstable.Node, []string)
	visit = func(node *unstable.Node, parent []string) {
		keys, keyEnd := tomlKeys(node)
		full := append(slices.Clone(parent), keys...)
		if len(full) > len(path) || !slices.Equal(full, path[:len(full)]) {
			return
		}
		raw := node.Value().Raw
		start := int(raw.Offset)
		if len(full) == len(path) {
			end := int(node.Raw.Offset + node.Raw.Length)
			_, rawValue, _ := bytes.Cut(data[keyEnd:end], []byte{'='})
			start = end - len(bytes.TrimLeft(rawValue, " \t"))
			edit, depth = policyEdit{start, end, encodedValue}, len(full)
			return
		}
		if node.Value().Kind == unstable.InlineTable {
			children := node.Value().Children()
			separator := ""
			if children.Next() {
				separator = ", "
			}
			insertion := start + 1
			edit, depth = policyEdit{insertion, insertion, strings.Join(path[len(full):], ".") + " = " + encodedValue + separator}, len(full)
			for children = node.Value().Children(); children.Next(); {
				visit(children.Node(), full)
			}
		}
	}
	for parser.NextExpression() {
		node := parser.Expression()
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			var keyEnd int
			scope, keyEnd = tomlKeys(node)
			if len(scope) <= depth || len(scope) >= len(path) || !slices.Equal(scope, path[:len(scope)]) {
				continue
			}
			text := strings.Join(path[len(scope):], ".") + " = " + encodedValue
			offset := bytes.IndexByte(data[keyEnd:], '\n')
			if offset < 0 {
				edit = policyEdit{len(data), len(data), newline + text + newline}
			} else {
				start := keyEnd + offset + 1
				edit = policyEdit{start, start, text + newline}
			}
			depth = len(scope)
		case unstable.KeyValue:
			visit(node, scope)
		}
	}
	if parser.Error() != nil {
		return nil, errors.New("could not locate decision policy setting")
	}
	var result bytes.Buffer
	result.Write(data[:edit.start])
	result.WriteString(edit.value)
	result.Write(data[edit.end:])
	return result.Bytes(), nil
}
