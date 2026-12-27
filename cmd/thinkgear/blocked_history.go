package main

import (
	"fmt"
	"io"
	"path/filepath"
)

type ordinaryBlock string

const (
	blockDisclosure ordinaryBlock = `"disclosure"`
	blockPreflight  ordinaryBlock = `"preflight"`
)

func (s *promptSession) printOrdinaryHold(out io.Writer, p policy, message string, reason ordinaryBlock, handoff bool) error {
	if !s.privateRequested && s.checkoutHold == "" && !handoff && s.pendingSummary == "" &&
		s.recordHistory && p.Inspection.HistoryTurns > 0 {
		locked := false
		if s.privateLock != "" {
			locked, _ = privateLockPresent(s.privateLock)
		}
		if !locked {
			path, err := decisionHistoryPath(s.disclosure)
			if err == nil {
				err = saveOrdinaryBlock(path, reason, p.Inspection.HistoryTurns)
			}
			if err != nil {
				fmt.Fprintln(out, "Could not save the ordinary hold count.")
			}
		}
	}
	_, err := fmt.Fprintln(out, message)
	return err
}

func saveOrdinaryBlock(journal string, reason ordinaryBlock, limit int) error {
	if err := checkHistoryDirectory(filepath.Dir(journal), true); err != nil {
		return err
	}
	lock, err := lockHistory(journal)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := journal + ".blocked"
	lines, err := readDecisionHistory(path)
	if err != nil {
		return err
	}
	return writeDecisionHistory(path, append(lines[max(0, len(lines)-limit+1):], []byte(reason)))
}

func readOrdinaryBlocks(journal string) (disclosure, preflight int, err error) {
	lines, err := readDecisionHistory(journal + ".blocked")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range lines {
		switch ordinaryBlock(line) {
		case blockDisclosure:
			disclosure++
		case blockPreflight:
			preflight++
		default:
			return 0, 0, errHistoryFormat
		}
	}
	return disclosure, preflight, nil
}

// The caller holds the decision history lock.
func clearOrdinaryBlocks(journal string) error {
	for _, suffix := range []string{".blocked.tmp", ".blocked"} {
		if err := removeHistoryFile(journal + suffix); err != nil {
			return err
		}
	}
	return nil
}
