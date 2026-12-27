package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
)

const (
	externalAutoGroup     = "Automatic (external)"
	externalFallbackGroup = "Automatic (local fallback)"
	localAutoGroup        = "Automatic (local)"
	fourthGroup           = "Fourth slot"
	manualOverrideGroup   = "Manual overrides"
	unmatchedGroup        = "Other ordinary"
)

type pinSessionBaseline struct {
	slot         string
	effortPinned bool
	effort       string
	mixed        bool
}

func (b pinSessionBaseline) groupName() string {
	if b.mixed || b.slot == "" {
		return ""
	}
	if b.effortPinned {
		return "Always-" + b.slot + " (fixed effort)"
	}
	return "Always-" + b.slot + " (auto effort)"
}

// A session qualifies as a fixed baseline only when every retained turn in the
// session pins the same ordinary slot and stays consistent on effort pinning
// (either always automatic effort, or always the same pinned effort).
func fixedPinSessions(records []decisionRecord) map[string]string {
	baselines := make(map[string]pinSessionBaseline)
	for _, record := range records {
		if record.Session == "" {
			continue
		}
		state := baselines[record.Session]
		if state.mixed {
			continue
		}
		if record.Source != "pin" || !slices.Contains(ordinarySlots[:], record.Slot) {
			baselines[record.Session] = pinSessionBaseline{mixed: true}
			continue
		}
		effort := ""
		if record.EffortPinned {
			effort = record.Requested.Effort
		}
		if state.slot == "" {
			baselines[record.Session] = pinSessionBaseline{
				slot: record.Slot, effortPinned: record.EffortPinned, effort: effort,
			}
			continue
		}
		if state.slot != record.Slot || state.effortPinned != record.EffortPinned || state.effort != effort {
			baselines[record.Session] = pinSessionBaseline{mixed: true}
		}
	}
	fixed := make(map[string]string, len(baselines))
	for session, state := range baselines {
		if name := state.groupName(); name != "" {
			fixed[session] = name
		}
	}
	return fixed
}

func recordExternalClassification(record decisionRecord) (configured, usedExternal, hadFallback bool) {
	if record.Evaluation != nil && (record.Evaluation.DecisionProvider == "jev" || record.Evaluation.DecisionProvider == "openai") {
		configured = true
	}
	if record.JevCalls > 0 || record.OpenAICalls > 0 {
		configured = true
	}
	for _, step := range record.Steps {
		if step.Skipped != "" {
			continue
		}
		if step.Evaluator == "jev" || step.Evaluator == "openai" {
			configured = true
			usedExternal = true
		}
		if step.Fallback != "" {
			configured = true
			hadFallback = true
		}
	}
	if configured && len(record.Steps) == 0 {
		if record.JevCalls > 0 || record.OpenAICalls > 0 {
			usedExternal = true
		} else {
			hadFallback = true
		}
	}
	if configured && !usedExternal {
		hadFallback = true
	}
	return configured, usedExternal, hadFallback
}

func comparisonGroup(record decisionRecord, fixed string) string {
	switch {
	case record.Slot == "sensitive" && record.Source == "topic":
		return fourthGroup
	case fixed != "":
		return fixed
	case record.Source == "pin" || record.Source == "one-shot":
		return manualOverrideGroup
	case record.Slot == "sensitive":
		return fourthGroup
	case record.Source == "automatic":
		configured, usedExternal, _ := recordExternalClassification(record)
		switch {
		case configured && usedExternal:
			return externalAutoGroup
		case configured:
			return externalFallbackGroup
		case record.Evaluation != nil && record.Evaluation.DecisionProvider == "local":
			return localAutoGroup
		}
	}
	return unmatchedGroup
}

type comparisonStats struct {
	selectionStats
	cacheReads, decisionReports, activityReports int
	externalTurns, fallbackTurns                 int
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
	configured, _, hadFallback := recordExternalClassification(record)
	if configured {
		s.externalTurns++
		if hadFallback {
			s.fallbackTurns++
		}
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
	order := []string{
		externalAutoGroup,
		externalFallbackGroup,
		localAutoGroup,
		"Always-low (auto effort)",
		"Always-low (fixed effort)",
		"Always-medium (auto effort)",
		"Always-medium (fixed effort)",
		"Always-high (auto effort)",
		"Always-high (fixed effort)",
		fourthGroup,
		manualOverrideGroup,
		unmatchedGroup,
	}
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
	fmt.Fprintln(out, "GROUP\tMEAN DECISION (ms)\tMODEL SWITCHES / PAIRS\tCACHE READS / TOKEN REPORTS\tCACHED TOKENS\tCLASSIFIER CALLS\tFALLBACK TURNS\tRETRY NOTICES\tTOOL ITEMS\tACTIVITY REPORTS\tREWORK TURNS (s)")
	for _, name := range order {
		s := groups[name]
		if s == nil {
			continue
		}
		decision := "unknown"
		if s.decisionReports > 0 {
			decision = fmt.Sprintf("%.1f (%d/%d)", s.decisionSeconds*1000/float64(s.decisionReports), s.decisionReports, s.total.turns)
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\t%d/%d\t%d (%.3f)\n", name, decision,
			countRatio(s.switches, s.switchPairs), countRatio(s.cacheReads, s.total.usageReports),
			reportedCount(s.cachedTokens, s.total.usageReports), s.classifierCalls,
			fallbackRatio(s.fallbackTurns, s.externalTurns),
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
	fmt.Fprintln(out, "Billing cost unknown. Account quota is a snapshot shared across work. Treat reported tokens as secondary when coverage is incomplete.")
}

func countRatio(count, reports int) string {
	if reports == 0 {
		return "unknown"
	}
	return fmt.Sprintf("%d/%d", count, reports)
}

func fallbackRatio(fallbacks, external int) string {
	if external == 0 {
		return "none"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", fallbacks, external, 100*float64(fallbacks)/float64(external))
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
