package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

func saveBindingChanges(path string, p policy, resolved ordinaryBindings) (bool, error) {
	changes := make(map[[3]string]any)
	previous := p.Models.inOrder()
	for i, binding := range resolved.inOrder() {
		slot := ordinarySlots[i]
		old := previous[i]
		if binding.ID != old.ID {
			changes[[3]string{"models", slot, "id"}] = binding.ID
		}
		if !slices.Equal(binding.ReasoningLevels, old.ReasoningLevels) {
			changes[[3]string{"models", slot, "reasoning_levels"}] = binding.ReasoningLevels
		}
		if binding.DefaultReasoning != old.DefaultReasoning {
			changes[[3]string{"models", slot, "default_reasoning"}] = binding.DefaultReasoning
		}
	}
	if len(changes) == 0 {
		return false, nil
	}
	updated, err := patchPolicyBindings(p.source, changes)
	if err != nil {
		return false, err
	}
	if err := replacePolicy(path, p.source, updated); err != nil {
		return false, fmt.Errorf("save slot remaps: %w", err)
	}
	return true, nil
}

type bindingAssignment struct {
	keyStart, valueStart, valueEnd int
	prefix                         string
	inline                         bool
}

type policyEdit struct {
	start, end int
	value      string
}

func patchPolicyBindings(data []byte, changes map[[3]string]any) ([]byte, error) {
	// Use the parser's source ranges to preserve comments and unrelated settings.
	assignments := make(map[[3]string]bindingAssignment)
	var parser unstable.Parser
	parser.Reset(data)
	var table []string
	for parser.NextExpression() {
		expression := parser.Expression()
		switch expression.Kind {
		case unstable.Table, unstable.ArrayTable:
			table, _ = tomlKeys(expression)
		case unstable.KeyValue:
			collectBindingAssignments(data, expression, table, false, assignments)
		}
	}
	if parser.Error() != nil {
		return nil, errors.New("could not locate bindings in user policy")
	}

	edits := make([]policyEdit, 0, len(changes))
	for key, value := range changes {
		encoded, err := toml.Marshal(map[string]any{key[2]: value})
		if err != nil {
			return nil, errors.New("could not encode a remapped binding")
		}
		_, encodedValue, ok := strings.Cut(string(encoded), " = ")
		if !ok {
			return nil, errors.New("could not encode a remapped binding value")
		}
		encodedValue = strings.TrimSuffix(encodedValue, "\n")
		if assignment, ok := assignments[key]; ok {
			edits = append(edits, policyEdit{assignment.valueStart, assignment.valueEnd, encodedValue})
			continue
		}
		// An omitted default can be added before the model ID in the same scope.
		anchor, ok := assignments[[3]string{"models", key[1], "id"}]
		if !ok || key[2] != "default_reasoning" {
			return nil, fmt.Errorf("could not locate models.%s.%s in user policy", key[1], key[2])
		}
		separator := ", "
		if !anchor.inline {
			lineStart := bytes.LastIndexByte(data[:anchor.keyStart], '\n') + 1
			separator = "\n" + string(data[lineStart:anchor.keyStart])
			if bytes.Contains(data, []byte("\r\n")) {
				separator = "\r" + separator
			}
		}
		text := anchor.prefix + key[2] + " = " + encodedValue + separator
		edits = append(edits, policyEdit{anchor.keyStart, anchor.keyStart, text})
	}
	slices.SortFunc(edits, func(a, b policyEdit) int { return a.start - b.start })
	var result bytes.Buffer
	start := 0
	for _, edit := range edits {
		result.Write(data[start:edit.start])
		result.WriteString(edit.value)
		start = edit.end
	}
	result.Write(data[start:])
	if _, err := decodePolicy(result.Bytes()); err != nil {
		return nil, fmt.Errorf("validate remapped policy: %w", err)
	}
	return result.Bytes(), nil
}

func collectBindingAssignments(data []byte, node *unstable.Node, scope []string, inline bool, result map[[3]string]bindingAssignment) {
	keys, keyEnd := tomlKeys(node)
	path := append(slices.Clone(scope), keys...)
	if len(path) == 0 || path[0] != "models" || len(path) > 3 {
		return
	}
	if len(path) < 3 && node.Value().Kind == unstable.InlineTable {
		for children := node.Value().Children(); children.Next(); {
			collectBindingAssignments(data, children.Node(), path, true, result)
		}
		return
	}
	if len(path) != 3 || !slices.Contains(ordinarySlots[:], path[1]) {
		return
	}
	keyStart := int(node.Raw.Offset)
	valueEnd := int(node.Raw.Offset + node.Raw.Length)
	// The raw key-value range ends immediately after the value, including
	// multiline arrays, but excludes trailing whitespace and comments.
	if keyEnd >= valueEnd || valueEnd > len(data) {
		return
	}
	_, rawValue, ok := bytes.Cut(data[keyEnd:valueEnd], []byte{'='})
	if !ok {
		return
	}
	valueStart := valueEnd - len(bytes.TrimLeft(rawValue, " \t"))
	prefix := ""
	if len(keys) > 1 {
		prefix = strings.Join(keys[:len(keys)-1], ".") + "."
	}
	result[[3]string(path)] = bindingAssignment{keyStart, valueStart, valueEnd, prefix, inline}
}

func tomlKeys(node *unstable.Node) ([]string, int) {
	var names []string
	var end int
	for keys := node.Key(); keys.Next(); {
		key := keys.Node()
		names = append(names, string(key.Data))
		end = int(key.Raw.Offset + key.Raw.Length)
	}
	return names, end
}

func replacePolicy(path string, expected, updated []byte) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	// The adjacent lock is also the replacement file. Concurrent setup
	// processes cannot overwrite a remap made against a newer policy.
	lock, err := os.OpenFile(path+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("policy update lock already exists at %s.lock", path)
	}
	if err != nil {
		return err
	}
	replaced := false
	defer func() {
		if !replaced {
			os.Remove(lock.Name())
		}
	}()
	_, writeErr := lock.Write(updated)
	if err := errors.Join(writeErr, lock.Sync(), lock.Close()); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, expected) {
		return errors.New("user policy changed during setup. Run thinkgear codex again")
	}
	if err := os.Rename(lock.Name(), path); err != nil {
		return err
	}
	replaced = true
	return nil
}
