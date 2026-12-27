package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

const watchStarted = "started"

func watchStartPath(journal string) string { return journal + ".started" }

func watchDecisionHistory(ctx context.Context, out io.Writer, format inspectionFormat) error {
	path, err := currentDecisionHistory()
	if err != nil {
		return err
	}
	stamp, err := watchStamps(path)
	if err != nil {
		return err
	}
	seen, err := showNewDecisions(path, nil, nil, format)
	if err != nil {
		return err
	}
	if format == inspectionText {
		if _, err := fmt.Fprintln(out, "Watching new decisions for this checkout. Press Ctrl+C to stop."); err != nil {
			return err
		}
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			next, err := watchStamps(path)
			if err != nil {
				return err
			}
			if sameWatchStamp(stamp[0], next[0]) && sameWatchStamp(stamp[1], next[1]) {
				continue
			}
			stamp = next
			seen, err = showNewDecisions(path, seen, out, format)
			if err != nil {
				return err
			}
		}
	}
}

func watchStamps(path string) (stamps [2]os.FileInfo, err error) {
	stamps[0], err = decisionJournalStamp(watchStartPath(path))
	if err == nil {
		stamps[1], err = decisionJournalStamp(path)
	}
	return stamps, err
}

func sameWatchStamp(a, b os.FileInfo) bool {
	return a == nil && b == nil || a != nil && b != nil &&
		os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

func decisionJournalStamp(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

type watchStage uint8

const (
	watchUnseen watchStage = iota
	watchOpened
	watchClosed
)

func showNewDecisions(path string, seen map[string]watchStage, out io.Writer, format inspectionFormat) (map[string]watchStage, error) {
	current := make(map[string]watchStage)
	// Read starts first. A final record includes the same selection and
	// confirmation evidence if the viewer missed the separate start update.
	for _, file := range []string{watchStartPath(path), path} {
		lines, err := readDecisionHistory(file)
		if err != nil {
			return nil, err
		}
		stage := watchClosed
		if file != path {
			stage = watchOpened
		}
		for _, line := range lines {
			record, err := decodeDecisionRecord(line)
			if err != nil {
				return nil, err
			}
			if record.Slot == "private" {
				continue
			}
			if stage == watchOpened && record.Dispatch != watchStarted {
				return nil, errHistoryFormat
			}
			id := record.id()
			prior := max(seen[id], current[id])
			if out != nil && stage > prior {
				if err := writeWatchUpdate(out, record, prior, format); err != nil {
					return nil, err
				}
			}
			current[id] = max(stage, prior)
		}
	}
	return current, nil
}

const (
	watchSelection    = "selection"
	watchConfirmation = "host_confirmation"
	watchCompletion   = "completion"
	watchOutcome      = "outcome"
	watchShadow       = "shadow_recommendation"
)

func writeWatchUpdate(out io.Writer, record decisionRecord, prior watchStage, format inspectionFormat) error {
	emit := func(event string) error {
		if format == inspectionJSON {
			return writeWatchJSON(out, event, record)
		}
		return writeWatchText(out, event, record)
	}
	if record.isShadow() {
		return emit(watchShadow)
	}
	if prior == watchUnseen {
		if err := emit(watchSelection); err != nil {
			return err
		}
		switch record.Dispatch {
		case watchStarted, "finished", "turn_outcome_unknown":
			if err := emit(watchConfirmation); err != nil {
				return err
			}
		}
	}
	switch record.Dispatch {
	case watchStarted:
		return nil
	case "finished":
		return emit(watchCompletion)
	default:
		return emit(watchOutcome)
	}
}

func writeWatchText(out io.Writer, event string, record decisionRecord) error {
	id := record.id()
	d := record.decision()
	row := func(label, detail string) error {
		_, err := fmt.Fprintln(out, terminalText(fmt.Sprintf("%s · %s · %s", label, id, detail)))
		return err
	}
	switch event {
	case watchShadow:
		return row("Shadow recommendation", d.String())
	case watchSelection:
		return row("Selection", fmt.Sprintf("%s · %s", d.provider, d.String()))
	case watchConfirmation:
		settings := "settings readback unavailable"
		if verified := record.Configured; verified != nil {
			settings = fmt.Sprintf("settings %s · %s · %s effort (%s)", valueOrUnknown(verified.Provider),
				valueOrUnknown(verified.Model), valueOrUnknown(verified.Effort), record.SettingsCheck)
		}
		return row("Host confirmation", fmt.Sprintf("Codex acknowledged turn %s · %s", d.turn.ID, settings))
	case watchCompletion:
		return row("Completion", fmt.Sprintf("Codex %s · observed model %s", valueOrUnknown(record.TurnStatus), decisionForExport(record).ObservedModel))
	default:
		return row("Outcome", d.dispatch)
	}
}
