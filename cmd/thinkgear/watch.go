package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// For now watch follows published journal records. The launcher can supply
// earlier lifecycle events separately without putting viewers on its write path.
func watchDecisionHistory(ctx context.Context, out io.Writer) error {
	path, err := currentDecisionHistory()
	if err != nil {
		return err
	}
	stamp, err := decisionJournalStamp(path)
	if err != nil {
		return err
	}
	seen, err := showNewDecisions(path, nil, nil)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "Watching new saved decisions for this checkout. Press Ctrl+C to stop."); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			next, err := decisionJournalStamp(path)
			if err != nil {
				return err
			}
			if stamp == nil && next == nil || stamp != nil && next != nil &&
				os.SameFile(stamp, next) && stamp.ModTime().Equal(next.ModTime()) && stamp.Size() == next.Size() {
				continue
			}
			stamp = next
			seen, err = showNewDecisions(path, seen, out)
			if err != nil {
				return err
			}
		}
	}
}

func decisionJournalStamp(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

func showNewDecisions(path string, seen map[string]bool, out io.Writer) (map[string]bool, error) {
	lines, err := readDecisionHistory(path)
	if err != nil {
		return nil, err
	}
	current := make(map[string]bool, len(lines))
	for _, line := range lines {
		record, err := decodeDecisionRecord(line)
		if err != nil {
			return nil, err
		}
		id := record.id()
		if out != nil && !seen[id] && !current[id] {
			label := "Recorded decision"
			if record.Dispatch == shadowDispatch {
				label = "Shadow recommendation"
			}
			d := record.decision()
			row := fmt.Sprintf("%s · %s · %s", label, id, d.String())
			if record.Dispatch != shadowDispatch {
				row += " · " + d.dispatch
			}
			if _, err := fmt.Fprintln(out, terminalText(row)); err != nil {
				return nil, err
			}
		}
		current[id] = true
	}
	return current, nil
}
