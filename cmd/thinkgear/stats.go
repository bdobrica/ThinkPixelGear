package main

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"text/tabwriter"
)

type turnStats struct {
	turns, corrections, usageReports int
	seconds                          float64
	tokens                           uint64
}

func (s *turnStats) add(turn turnStats) {
	s.turns += turn.turns
	s.corrections += turn.corrections
	s.seconds += turn.seconds
	s.usageReports += turn.usageReports
	s.tokens += turn.tokens
}

type selectionStats struct {
	total    turnStats
	outcomes map[taskOutcome]turnStats
}

func printDecisionStats(out io.Writer) error {
	path, err := currentDecisionHistory()
	if err != nil {
		return err
	}
	lines, err := readDecisionHistory(path)
	if err != nil {
		return err
	}
	sources := []string{"automatic", "pin", "topic", "one-shot", "unknown"}
	groups := make(map[string]*selectionStats)
	for _, line := range lines {
		record, err := decodeDecisionRecord(line)
		if err != nil {
			return err
		}
		// Shadow drafts never establish delivery or its costs. The launcher
		// records ordinary attempts only, including uncertain submissions.
		switch record.Dispatch {
		case "finished", "delivery_unknown", "turn_outcome_unknown":
		default:
			continue
		}
		if record.Slot == "private" {
			continue
		}
		if record.Elapsed < 0 {
			return errHistoryFormat
		}
		turn := turnStats{turns: 1, seconds: record.Elapsed.Seconds()}
		if record.Task != nil && record.Task.Correction {
			turn.corrections = 1
		}
		if u := record.Usage; u != nil && u.Cached >= 0 && u.Cached <= u.Input && u.Output >= 0 {
			turn.usageReports = 1
			turn.tokens = uint64(u.Input) + uint64(u.Output)
		}

		source := record.Source
		if !slices.Contains(sources, source) {
			source = "unknown"
		}
		group := groups[source]
		if group == nil {
			group = &selectionStats{outcomes: make(map[taskOutcome]turnStats)}
			groups[source] = group
		}
		if turn.tokens > math.MaxUint64-group.total.tokens {
			return errHistoryFormat
		}
		group.total.add(turn)
		outcome := group.outcomes[record.Outcome]
		outcome.add(turn)
		group.outcomes[record.Outcome] = outcome
	}
	if len(groups) == 0 {
		_, err := fmt.Fprintln(out, "No saved ordinary turns for this checkout.")
		return err
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "Saved ordinary turns for this checkout")
	fmt.Fprintln(table, "SELECTION SOURCE\tOUTCOME\tTURNS\tCORRECTIONS\tELAPSED (s)\tREPORTED TOKENS\tTOKEN REPORTS")
	for _, source := range sources {
		group := groups[source]
		if group == nil {
			continue
		}
		for _, label := range []taskOutcome{outcomeAccepted, outcomeStuck, ""} {
			stats := group.outcomes[label]
			tokens := "unknown"
			if stats.usageReports > 0 {
				tokens = strconv.FormatUint(stats.tokens, 10)
			}
			fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%.3f\t%s\t%d/%d\n", source, valueOrUnknown(string(label)),
				stats.turns, stats.corrections, stats.seconds, tokens, stats.usageReports, stats.turns)
		}
	}
	fmt.Fprintln(table, "\nPer accepted task (/ok), using all saved turns for each source")
	fmt.Fprintln(table, "SELECTION SOURCE\tACCEPTED TASKS\tELAPSED (s) / ACCEPTED\tTOKENS / ACCEPTED")
	for _, source := range sources {
		group := groups[source]
		if group == nil {
			continue
		}
		accepted := group.outcomes[outcomeAccepted].turns
		elapsed, tokens := "unknown", "unknown"
		if accepted > 0 {
			elapsed = fmt.Sprintf("%.3f", group.total.seconds/float64(accepted))
			if group.total.usageReports == group.total.turns {
				tokens = fmt.Sprintf("%.1f", float64(group.total.tokens)/float64(accepted))
			}
		}
		fmt.Fprintf(table, "%s\t%d\t%s\t%s\n", source, accepted, elapsed, tokens)
	}
	return table.Flush()
}
