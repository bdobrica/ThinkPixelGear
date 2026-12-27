package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const (
	maxHistoryTurns  = 1000
	maxHistoryRecord = 32 << 10
)

var (
	errHistoryStorage  = errors.New("decision history storage is unavailable or lacks owner-only permissions")
	errHistoryFull     = errors.New("local state storage is full")
	errHistoryFormat   = errors.New("decision history has an invalid or unsupported record")
	errHistoryPlatform = errors.New("owner-only decision history is unavailable on this platform")
	historyLookupID    = regexp.MustCompile(`^t[1-9][0-9]*(?:-[A-Z2-7]{26})?$`)
)

func userStateDir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("could not locate user state")
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "thinkgear"), nil
}

func decisionHistoryPath(d disclosureCheck) (string, error) {
	dir, key, err := checkoutState(d, "history")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, key+".jsonl"), nil
}

func checkoutState(d disclosureCheck, kind string) (dir, key string, err error) {
	base, err := userStateDir()
	if err != nil {
		return "", "", err
	}
	dir = filepath.Join(base, kind)
	checkout, err := filepath.EvalSymlinks(d.roots[len(d.roots)-1])
	if err != nil {
		return "", "", errors.New("could not verify the checkout for local state")
	}
	for _, root := range append([]string{checkout}, d.roots...) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || filepath.IsLocal(rel) || !stateOutsideCheckout(dir, root) {
			return "", "", errors.New("local state must be outside the checkout")
		}
	}
	return dir, fmt.Sprintf("%x", sha256.Sum256([]byte(checkout))), nil
}

func currentDecisionHistory() (string, error) {
	d, err := currentCheckoutDisclosure()
	if err != nil {
		return "", err
	}
	return decisionHistoryPath(d)
}

func currentCheckoutDisclosure() (disclosureCheck, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return disclosureCheck{}, errors.New("could not verify the working directory")
	}
	return newDisclosureCheck(cwd, nil)
}

func readDecisionHistory(path string) ([][]byte, error) {
	if err := checkHistoryDirectory(filepath.Dir(path), false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	f, err := openHistoryFile(path, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), maxHistoryRecord)
	var lines [][]byte
	for scanner.Scan() {
		if len(lines) == maxHistoryTurns || !json.Valid(scanner.Bytes()) {
			return nil, errHistoryFormat
		}
		lines = append(lines, []byte(scanner.Text()))
	}
	if scanner.Err() != nil {
		return nil, errHistoryFormat
	}
	return lines, nil
}

func saveDecisionHistory(path string, record decisionRecord, limit int) error {
	return saveCheckoutRecord(path, path, record, limit)
}

func saveCheckoutRecord(journal, path string, record decisionRecord, limit int) error {
	if err := checkHistoryDirectory(filepath.Dir(path), true); err != nil {
		return err
	}
	lock, err := lockHistory(journal)
	if err != nil {
		return err
	}
	defer lock.Close()
	lines, err := readDecisionHistory(path)
	if err != nil {
		return err
	}
	return appendDecisionHistory(path, lines, record, limit)
}

func appendDecisionHistory(path string, lines [][]byte, record decisionRecord, limit int) error {
	line, err := encodeDecisionRecord(record)
	if err != nil {
		return err
	}
	return writeDecisionHistory(path, append(lines[max(0, len(lines)-limit+1):], line))
}

func writeDecisionHistory(path string, lines [][]byte) error {
	return publishStateFile(path, func(f *os.File) error {
		for _, line := range lines {
			if _, err := f.Write(append(line, '\n')); err != nil {
				return stateStorageError(err)
			}
		}
		return nil
	})
}

var errNoDecisionRecord = errors.New("no matching saved decision for this checkout")

func tagDecisionHistory(path, id string, outcome taskOutcome) error {
	if err := checkHistoryDirectory(filepath.Dir(path), false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errNoDecisionRecord
		}
		return err
	}
	lock, err := lockHistory(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	lines, err := readDecisionHistory(path)
	if err != nil {
		return err
	}
	for i := len(lines) - 1; i >= 0; i-- {
		record, err := decodeDecisionRecord(lines[i])
		if err != nil {
			return err
		}
		if record.id() != id {
			continue
		}
		if record.Dispatch != "finished" {
			return errNoDecisionRecord
		}
		if record.Outcome == outcome {
			return nil
		}
		record.Outcome = outcome
		lines[i], err = encodeDecisionRecord(record)
		if err != nil {
			return err
		}
		return writeDecisionHistory(path, lines)
	}
	return errNoDecisionRecord
}

// The caller holds the state file's writer lock.
func publishStateFile(path string, write func(*os.File) error) error {
	temp := path + ".tmp"
	if err := removeHistoryFile(temp); err != nil {
		return err
	}
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return stateStorageError(err)
	}
	defer os.Remove(temp)
	defer f.Close()
	if err := write(f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return stateStorageError(err)
	}
	if err := f.Close(); err != nil {
		return stateStorageError(err)
	}
	if err := os.Rename(temp, path); err != nil {
		return stateStorageError(err)
	}
	return nil
}

func stateStorageError(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return errHistoryFull
	}
	return errHistoryStorage
}

func removeHistoryFile(path string) error {
	err := os.Remove(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errHistoryStorage
	}
	return nil
}

func clearDecisionHistory(out io.Writer) error {
	path, err := currentDecisionHistory()
	if err != nil {
		return err
	}
	err = checkHistoryDirectory(filepath.Dir(path), false)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		lock, err := lockHistory(path)
		if err != nil {
			return err
		}
		defer lock.Close()
		for _, file := range []string{path + ".tmp", path, watchStartPath(path) + ".tmp", watchStartPath(path)} {
			if err := removeHistoryFile(file); err != nil {
				return err
			}
		}
		if err := clearOrdinaryBlocks(path); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, "Cleared saved decision history for this checkout.")
	return err
}

func readDecisionRecord(path, lookup string) (decisionRecord, error) {
	lines, err := readDecisionHistory(path)
	if err != nil {
		return decisionRecord{}, err
	}
	var found decisionRecord
	for i := len(lines) - 1; i >= 0; i-- {
		record, err := decodeDecisionRecord(lines[i])
		if err != nil {
			return decisionRecord{}, err
		}
		if record.Slot == "private" {
			continue
		}
		if lookup == "--last" || lookup == record.id() {
			return record, nil
		}
		if lookup == fmt.Sprintf("t%d", record.Number) {
			if found.Number != 0 {
				return decisionRecord{}, errors.New("decision ID is ambiguous across sessions. Use the full ID shown in the session")
			}
			found = record
		}
	}
	if found.Number != 0 {
		return found, nil
	}
	return decisionRecord{}, errNoDecisionRecord
}

func printRecordedDecision(out io.Writer, explicitPath, lookup string, format inspectionFormat) error {
	path, err := currentDecisionHistory()
	if err != nil {
		return err
	}
	record, err := readDecisionRecord(path, lookup)
	if err != nil {
		return err
	}
	// The current config is optional. Read its bytes only to flag edits.
	policyStatus := "current policy unavailable"
	if path, err := configPath(explicitPath); err == nil {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) && explicitPath == "" {
			data, err = defaultPolicy, nil
		}
		if err == nil {
			policyStatus = "matches current policy"
			if policyDigest(data) != record.Policy.Hash {
				policyStatus = "differs from current policy"
			}
		}
	}
	switch format {
	case inspectionJSON:
		return writeInspectionJSON(out, struct {
			exportedDecision
			PolicyStatus string `json:"policy_status"`
		}{decisionForExport(record), policyStatus})
	case inspectionMermaid:
		return printRecordedMermaid(out, record, policyStatus)
	}
	var result strings.Builder
	label, provider, timing := "Recorded decision", "Requested provider", "Decision and dispatch elapsed time"
	if record.isShadow() {
		label, provider, timing = "Shadow recommendation", "Recommended provider", "Recommendation elapsed time"
	}
	fmt.Fprintf(&result, "%s · %s · session %s\nPolicy %s · %s\n",
		label, record.id(), record.Session, record.Policy.Hash, policyStatus)
	fmt.Fprintf(&result, "%s · %s\n", provider, valueOrUnknown(record.Requested.Provider))
	fmt.Fprintln(&result, record.decision().explain())
	fmt.Fprintln(&result, "Original rule weights · "+record.Policy.weights())
	fmt.Fprintf(&result, "%s · %s\n", timing, record.Elapsed)
	_, err = io.WriteString(out, terminalText(result.String()))
	return err
}
