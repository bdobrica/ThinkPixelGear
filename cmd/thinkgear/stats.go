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

func (s *selectionStats) add(record decisionRecord, turn turnStats) error {
	if turn.tokens > math.MaxUint64-s.total.tokens {
		return errHistoryFormat
	}
	if s.outcomes == nil {
		s.outcomes = make(map[taskOutcome]turnStats)
	}
	s.total.add(turn)
	outcome := s.outcomes[record.Outcome]
	outcome.add(turn)
	s.outcomes[record.Outcome] = outcome
	return nil
}

func (s *selectionStats) perAccepted() (accepted int, elapsed, tokens string) {
	accepted = s.outcomes[outcomeAccepted].turns
	elapsed, tokens = "unknown", "unknown"
	if accepted > 0 {
		elapsed = fmt.Sprintf("%.3f", s.total.seconds/float64(accepted))
		if s.total.usageReports == s.total.turns {
			tokens = fmt.Sprintf("%.1f", float64(s.total.tokens)/float64(accepted))
		}
	}
	return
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
	disclosure, preflight, err := readOrdinaryBlocks(path)
	if err != nil {
		return err
	}
	sources := []string{"automatic", "pin", "topic", "one-shot", "unknown"}
	groups := make(map[string]*selectionStats)
	var records []decisionRecord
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
		records = append(records, record)
	}
	comparison := make(map[string]*comparisonStats)
	fixed := fixedPinSessions(records)
	prior := make(map[string]decisionRecord)
	for _, record := range records {
		if record.Elapsed < 0 {
			return errHistoryFormat
		}
		turn := turnStats{turns: 1, seconds: record.Elapsed.Seconds()}
		if record.Task != nil && record.Task.Correction {
			turn.corrections = 1
		}
		if u := record.Usage; validTurnUsage(u) {
			turn.usageReports = 1
			turn.tokens = uint64(u.Input) + uint64(u.Output)
		}

		source := record.Source
		if !slices.Contains(sources, source) {
			source = "unknown"
		}
		group := groups[source]
		if group == nil {
			group = &selectionStats{}
			groups[source] = group
		}
		if err := group.add(record, turn); err != nil {
			return err
		}
		cohort := comparisonGroup(record, fixed[record.Session])
		if comparison[cohort] == nil {
			comparison[cohort] = &comparisonStats{}
		}
		if err := comparison[cohort].add(record, prior[record.Session], turn); err != nil {
			return err
		}
		prior[record.Session] = record
	}
	if len(groups) == 0 {
		if _, err := fmt.Fprintln(out, "No saved ordinary turns for this checkout."); err != nil || disclosure+preflight == 0 {
			return err
		}
		return printOrdinaryBlocks(out, disclosure, preflight)
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "Saved ordinary turns for this checkout")
	fmt.Fprintln(table, "SELECTION SOURCE\tOUTCOME\tTURNS\tCORRECTIONS\tELAPSED (s)\tREPORTED TOKENS\tTOKEN REPORTS")
	for _, source := range sources {
		group := groups[source]
		if group == nil {
			continue
		}
		for _, label := range []taskOutcome{outcomeAccepted, outcomeCorrected, outcomeStuck, outcomeAbandoned, ""} {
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
		accepted, elapsed, tokens := group.perAccepted()
		fmt.Fprintf(table, "%s\t%d\t%s\t%s\n", source, accepted, elapsed, tokens)
	}
	printStatsComparison(table, comparison)
	_ = printOrdinaryBlocks(table, disclosure, preflight)
	return table.Flush()
}

func validTurnUsage(u *turnUsage) bool {
	return u != nil && u.Cached >= 0 && u.Cached <= u.Input && u.Output >= 0
}

func printOrdinaryBlocks(out io.Writer, disclosure, preflight int) error {
	_, err := fmt.Fprintf(out, "\nRetained blocked ordinary requests · %d (disclosure %d, preflight %d)\n", disclosure+preflight, disclosure, preflight)
	return err
}
