package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	codexHookLabel       = "ThinkPixelGear shadow recommendation"
	codexHookDescription = "User hooks created by ThinkPixelGear"
)

var errCodexHooksFormat = errors.New("could not edit the existing Codex hooks.json structure")

func configureCodexHook(out io.Writer, install bool) error {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(user, ".codex")
	}
	if !filepath.IsAbs(home) {
		return errors.New("Codex home must be an absolute path")
	}
	var command string
	if install {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe, err = filepath.EvalSymlinks(exe)
		if err != nil || !filepath.IsAbs(exe) {
			return errors.New("could not locate the ThinkPixelGear executable")
		}
		command = shellQuote(exe) + " " + codexShadowCommand
		if err := os.MkdirAll(home, 0700); err != nil {
			return err
		}
	}
	dir, err := filepath.EvalSymlinks(home)
	if errors.Is(err, os.ErrNotExist) && !install {
		_, err := fmt.Fprintln(out, "ThinkPixelGear's Codex hook is already absent.")
		return err
	}
	if err != nil {
		return err
	}
	if err := checkOwnedDirectory(dir, false); err != nil {
		if errors.Is(err, errHistoryPlatform) {
			return errors.New("Codex hook installation is unavailable on this platform")
		}
		return errors.New("Codex home must be owned by the current user and writable only by that user")
	}
	path := filepath.Join(dir, "hooks.json")
	lock, err := lockHistory(filepath.Join(dir, ".thinkgear-hooks"))
	if err != nil {
		return errors.New("could not lock the ThinkPixelGear hook registration")
	}
	defer lock.Close()
	before, info, err := readCodexHooks(path)
	if err != nil {
		return err
	}
	after, changed, err := editCodexHooks(before, command)
	if err != nil {
		return err
	}
	if changed {
		if err := publishCodexHooks(path, before, info, after); err != nil {
			return err
		}
	}
	if install {
		_, err = fmt.Fprintln(out, "ThinkPixelGear shadow hook registered in", path, "\nReview and trust the hook in Codex with /hooks.")
	} else {
		_, err = fmt.Fprintln(out, "ThinkPixelGear's Codex hook is absent from", path)
	}
	return err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func readCodexHooks(path string) ([]byte, os.FileInfo, error) {
	f, err := openOwnedFile(path, os.O_RDONLY, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errors.New("hooks.json must be a regular file owned by the current user and writable only by that user")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	const maxHooksFile = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxHooksFile+1))
	if err != nil || len(data) > maxHooksFile {
		return nil, nil, errors.New("could not read hooks.json within the size limit")
	}
	return data, info, nil
}

type hookJSON = map[string]json.RawMessage

// Keep other events, groups and handlers as JSON so their contents survive
// even when they use fields introduced by a newer version of Codex.
func editCodexHooks(before []byte, command string) (after []byte, changed bool, err error) {
	doc := hookJSON{}
	if before == nil {
		if command == "" {
			return nil, false, nil
		}
		doc["description"] = toHookJSON(codexHookDescription)
	} else if json.Unmarshal(before, &doc) != nil || doc == nil {
		return nil, false, errCodexHooksFormat
	}
	events := hookJSON{}
	if raw, ok := doc["hooks"]; ok && (json.Unmarshal(raw, &events) != nil || events == nil) {
		return nil, false, errCodexHooksFormat
	}
	var groups []json.RawMessage
	if raw, ok := events[codexPromptEvent]; ok && json.Unmarshal(raw, &groups) != nil {
		return nil, false, errCodexHooksFormat
	}
	updated := make([]json.RawMessage, 0, len(groups)+1)
	var installed bool
	newHandler := toHookJSON(map[string]any{
		"type": "command", "command": command, "statusMessage": codexHookLabel, "timeout": 2,
	})
	for i, raw := range groups {
		var group hookJSON
		var handlers []json.RawMessage
		if json.Unmarshal(raw, &group) != nil || json.Unmarshal(group["hooks"], &handlers) != nil {
			return nil, false, errCodexHooksFormat
		}
		kept := make([]json.RawMessage, 0, len(handlers))
		groupChanged := false
		for _, handler := range handlers {
			existing, managed := managedCodexHook(handler)
			if !managed {
				kept = append(kept, handler)
				continue
			}
			if command == "" || installed {
				groupChanged = true
				continue
			}
			installed = true
			if existing != command {
				handler = newHandler
				groupChanged = true
			}
			kept = append(kept, handler)
		}
		changed = changed || groupChanged
		switch {
		case !groupChanged:
			updated = append(updated, raw)
		case len(kept) > 0 || i < len(groups)-1:
			// Codex keys trust by group index. Keep later groups in place
			// when the user appended them after the managed registration.
			group["hooks"] = toHookJSON(kept)
			updated = append(updated, toHookJSON(group))
		}
	}
	if command != "" && !installed {
		updated = append(updated, toHookJSON(hookJSON{"hooks": toHookJSON([]json.RawMessage{newHandler})}))
		changed = true
	}
	if !changed {
		return nil, false, nil
	}
	if len(updated) == 0 {
		delete(events, codexPromptEvent)
	} else {
		events[codexPromptEvent] = toHookJSON(updated)
	}
	if len(events) == 0 {
		delete(doc, "hooks")
		var description string
		if len(doc) == 1 && json.Unmarshal(doc["description"], &description) == nil && description == codexHookDescription {
			return nil, true, nil
		}
	} else {
		doc["hooks"] = toHookJSON(events)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	return append(data, '\n'), true, err
}

func toHookJSON(v any) json.RawMessage {
	// Callers construct JSON from strings, simple values and previously parsed JSON.
	data, _ := json.Marshal(v)
	return data
}

func managedCodexHook(raw json.RawMessage) (string, bool) {
	var hook struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Status  string `json:"statusMessage"`
	}
	if json.Unmarshal(raw, &hook) != nil || hook.Type != "command" || hook.Status != codexHookLabel {
		return "", false
	}
	path, own := strings.CutSuffix(hook.Command, " "+codexShadowCommand)
	return hook.Command, own && strings.HasPrefix(path, "'/") && strings.HasSuffix(path, "'")
}

func publishCodexHooks(path string, before []byte, original os.FileInfo, after []byte) error {
	if after == nil {
		if err := verifyCodexHooksUnchanged(path, before, original); err != nil {
			return err
		}
		return os.Remove(path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".thinkgear-hooks-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if original != nil {
		if err := f.Chmod(original.Mode().Perm()); err != nil {
			return err
		}
	}
	if _, err := f.Write(after); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if original == nil {
		return os.Link(f.Name(), path)
	}
	if err := verifyCodexHooksUnchanged(path, before, original); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func verifyCodexHooksUnchanged(path string, before []byte, original os.FileInfo) error {
	data, info, err := readCodexHooks(path)
	if err != nil || info == nil || !os.SameFile(info, original) || info.Mode() != original.Mode() || !bytes.Equal(data, before) {
		return errors.New("hooks.json changed during the operation. Retry with the updated file")
	}
	return nil
}
