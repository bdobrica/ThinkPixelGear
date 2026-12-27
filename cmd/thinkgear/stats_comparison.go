package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
)

const (
	routedGroup    = "Routed (semantic policy)"
	localGroup     = "Local-only routing"
	fourthGroup    = "Fourth slot"
	unmatchedGroup = "Other ordinary"
)

// A mixed launcher can supply a pin measurement, but cannot supply an
// always-pinned baseline for the full set of its retained turns.
func fixedPinSessions(records []decisionRecord) map[string]string {
	fixed := make(map[string]string)
	for _, record := range records {
		slot := ""
		if record.Session != "" && record.Source == "pin" && slices.Contains(ordinarySlots[:], record.Slot) {
			slot = record.Slot
		}
		if prior, seen := fixed[record.Session]; seen && prior != slot {
			slot = ""
		}
		fixed[record.Session] = slot
	}
	return fixed
}

func comparisonGroup(record decisionRecord, fixed string) string {
	switch {
	case record.Slot == "sensitive":
		return fourthGroup
	case fixed != "":
		return "Always-" + fixed
	case record.Source == "automatic" && record.Evaluation != nil:
		switch record.Evaluation.DecisionProvider {
		case "local":
			return localGroup
		case "jev", "openai":
			return routedGroup
		}
	}
	return unmatchedGroup
}

type comparisonStats struct {
	selectionStats
	cacheReads, decisionReports, activityReports int
	cachedTokens                                 uint64
	retries, tools, classifierCalls              uint64
	switches, switchPairs, rework                int
	decisionSeconds, reworkSeconds               float64
	quota                                        quotaReading
}

func (s *comparisonStats) add(record, prior decisionRecord, turn turnStats) error {
	if err := s.selectionStats.add(record, turn); err != nil {
		return err
	}
	if turn.corrections > 0 || record.Outcome == outcomeCorrected {
		s.rework++
		s.reworkSeconds += turn.seconds
	}
	if turn.usageReports > 0 && record.Usage.Cached > 0 {
		s.cacheReads++
		s.cachedTokens += uint64(record.Usage.Cached)
	}
	if !addCount(&s.classifierCalls, record.JevCalls) || !addCount(&s.classifierCalls, record.OpenAICalls) {
		return errHistoryFormat
	}
	if record.Session != "" && prior.Number == record.Number-1 && prior.Dispatch == "finished" &&
		knownRequest(prior.Requested) && knownRequest(record.Requested) {
		s.switchPairs++
		if prior.Requested.Provider != record.Requested.Provider || prior.Requested.Model != record.Requested.Model {
			s.switches++
		}
	}
	if e := record.Evaluation; e != nil {
		if e.DecisionTime < 0 || e.DecisionTime > record.Elapsed {
			return errHistoryFormat
		}
		s.decisionReports++
		s.decisionSeconds += e.DecisionTime.Seconds()
		if a := e.Activity; a != nil && record.Dispatch == "finished" {
			if !addCount(&s.retries, a.Retries) || !addCount(&s.tools, a.Tools) {
				return errHistoryFormat
			}
			s.activityReports++
		}
		// Each row shows the latest turn with a quota update. Keep both
		// windows from that turn so their coverage reflects the same sample.
		if e.Quota.Primary.valid() || e.Quota.Secondary.valid() {
			s.quota = e.Quota
		}
	}
	return nil
}

func addCount(total *uint64, count int) bool {
	if count < 0 || uint64(count) > ^uint64(0)-*total {
		return false
	}
	*total += uint64(count)
	return true
}

func knownRequest(s decisionSettings) bool {
	return s.Provider != "" && s.Provider != "unknown" && s.Model != "" && s.Model != "unknown"
}

func printStatsComparison(out io.Writer, groups map[string]*comparisonStats) {
	order := []string{routedGroup, "Always-low", "Always-medium", "Always-high", localGroup, fourthGroup, unmatchedGroup}
	fmt.Fprintln(out, "\nMeasured groups by retained turns")
	fmt.Fprintln(out, "GROUP\tTURNS\tACCEPTED\tCORRECTED\tSTUCK\tABANDONED\tUNKNOWN\tSECONDS / ACCEPTED\tREPORTED TOKENS / ACCEPTED")
	for _, name := range order {
		group := groups[name]
		if group == nil {
			if name != unmatchedGroup {
				fmt.Fprintf(out, "%s\t0\t0\t0\t0\t0\t0\tunknown\tunknown\n", name)
			}
			continue
		}
		accepted, elapsed, tokens := group.perAccepted()
		fmt.Fprintf(out, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n", name, group.total.turns, accepted,
			group.outcomes[outcomeCorrected].turns, group.outcomes[outcomeStuck].turns, group.outcomes[outcomeAbandoned].turns,
			group.outcomes[""].turns, elapsed, tokens)
	}
	fmt.Fprintln(out, "\nDecision and execution evidence")
	fmt.Fprintln(out, "GROUP\tMEAN DECISION (ms)\tMODEL SWITCHES / PAIRS\tCACHE READS / TOKEN REPORTS\tCACHED TOKENS\tCLASSIFIER CALLS\tRETRY NOTICES\tTOOL ITEMS\tACTIVITY REPORTS\tREWORK TURNS (s)")
	for _, name := range order {
		s := groups[name]
		if s == nil {
			continue
		}
		decision := "unknown"
		if s.decisionReports > 0 {
			decision = fmt.Sprintf("%.1f (%d/%d)", s.decisionSeconds*1000/float64(s.decisionReports), s.decisionReports, s.total.turns)
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%d/%d\t%d (%.3f)\n", name, decision,
			countRatio(s.switches, s.switchPairs), countRatio(s.cacheReads, s.total.usageReports),
			reportedCount(s.cachedTokens, s.total.usageReports), s.classifierCalls,
			reportedCount(s.retries, s.activityReports), reportedCount(s.tools, s.activityReports), s.activityReports, s.total.turns,
			s.rework, s.reworkSeconds)
	}
	fmt.Fprintln(out, "\nLatest observed account quota during a turn")
	fmt.Fprintln(out, "GROUP\tPRIMARY USED\tSECONDARY USED")
	for _, name := range order {
		if s := groups[name]; s != nil {
			fmt.Fprintf(out, "%s\t%s\t%s\n", name, formatQuota(s.quota.Primary), formatQuota(s.quota.Secondary))
		}
	}
	fmt.Fprintln(out, "Billing cost unknown. Account quota is a snapshot shared across work.")
}

func countRatio(count, reports int) string {
	if reports == 0 {
		return "unknown"
	}
	return fmt.Sprintf("%d/%d", count, reports)
}

func reportedCount(count uint64, reports int) string {
	if reports == 0 {
		return "unknown"
	}
	return strconv.FormatUint(count, 10)
}

func formatQuota(w *quotaWindow) string {
	if !w.valid() {
		return "unknown"
	}
	percent := fmt.Sprintf("%d%%", *w.UsedPercent)
	if w.Minutes > 0 {
		return fmt.Sprintf("%s / %d min", percent, w.Minutes)
	}
	return percent
}
