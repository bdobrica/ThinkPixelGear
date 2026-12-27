package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCacheRetention(t *testing.T) {
	p, err := decodePolicy(defaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	for _, trial := range []struct {
		name       string
		complexity float64
		change     func(*promptSession, *routeDecision, *switchingPolicy)
		slot       string
		reason     string
	}{
		{"fresh", 0.60, nil, "high", "retained the previous slot"},
		{"inclusive margin", p.rubrics.cuts[1] - p.Switching.DowngradeMargin, nil, "high", "retained the previous slot"},
		{"outside margin", 0.45, nil, "medium", "outside the downgrade margin"},
		{"missing usage", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.turn.usage = nil
		}, "medium", "latest cached-input usage unknown"},
		{"stale at limit", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.turn.usageAt = now.Add(-cacheMaxAge)
		}, "medium", "cached-input usage is stale"},
		{"below minimum", 0.60, func(s *promptSession, _ *routeDecision, p *switchingPolicy) {
			s.cacheObservation.turn.usage.Cached = int64(p.MinimumCachedTokens) - 1
		}, "medium", "cached input below threshold"},
		{"at minimum", 0.60, func(s *promptSession, _ *routeDecision, p *switchingPolicy) {
			s.cacheObservation.turn.usage.Cached = int64(p.MinimumCachedTokens)
		}, "high", "retained the previous slot"},
		{"interrupted", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.turn.Status = "interrupted"
		}, "medium", "previous turn did not complete successfully"},
		{"compacted", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.turn.compacted = true
		}, "medium", "previous turn compacted the context"},
		{"rerouted", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.turn.rerouted = true
		}, "medium", "Codex rerouted the previous turn"},
		{"other branch", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.thread.ID = "different-thread"
		}, "medium", "no previous ordinary request on the active branch"},
		{"binding changed", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.bindings.High.ID = "different-model"
		}, "medium", "previous binding is no longer comparable"},
		{"upgrade", 0.85, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.choice.slot, s.cacheObservation.choice.model = "medium", s.bindings.Medium.ID
		}, "high", "no adjacent downgrade"},
		{"two-slot downgrade", 0.30, func(_ *promptSession, _ *routeDecision, p *switchingPolicy) {
			p.DowngradeMargin = 0.5
		}, "low", "no adjacent downgrade"},
		{"escalation", 0.60, func(_ *promptSession, d *routeDecision, _ *switchingPolicy) {
			d.taskAdjustment = &taskAdjustment{Floors: [2]float64{0, 0.75}}
		}, "medium", "task escalation active"},
		{"known task change", 0.60, func(_ *promptSession, d *routeDecision, _ *switchingPolicy) {
			d.sameTask = false
		}, "medium", "no same-task evidence"},
		{"pinned", 0.60, func(s *promptSession, d *routeDecision, _ *switchingPolicy) {
			d.selectionSource = "pin"
			d.bind("low", s.bindings.Low, "medium")
		}, "low", "explicit or topic selection"},
		{"topic match", 0.60, func(s *promptSession, d *routeDecision, _ *switchingPolicy) {
			d.selectionSource = "topic"
			d.bind("sensitive", s.bindings.High, "")
		}, "sensitive", "explicit or topic selection"},
		{"topic ended", 0.60, func(s *promptSession, _ *routeDecision, _ *switchingPolicy) {
			s.cacheObservation.choice.slot = "sensitive"
		}, "medium", "no previous ordinary request on the active branch"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			s := promptSession{bindings: p.Models.ordinaryBindings}
			s.thread = codexThread{ID: "thread", Provider: s.bindings.High.Provider, lastTurnID: "last"}
			s.cacheObservation = cacheObservation{
				threadID: s.thread.ID, choice: routeChoice{slot: "high", provider: s.thread.Provider, model: s.bindings.High.ID},
				turn: hostTurn{ID: "last", Status: "completed", usage: &turnUsage{Input: 35000, Cached: 32000}, usageAt: now.Add(-time.Minute)},
			}
			d := routeDecision{
				id: 1, sameTask: true, cuts: p.rubrics.cuts,
				path:             []ruleResult{{id: "scope", weight: 1, scores: [2]float64{trial.complexity, 0.20}}},
				recordedDispatch: "finished", dispatch: savedDispatchText("finished", ""),
			}
			d.selectModel(s.bindings, p.rubrics.defaultSlot)
			switching := p.Switching
			if trial.change != nil {
				trial.change(&s, &d, &switching)
			}
			ordinary, scores := d.ordinarySlot, d.scores
			s.applyCacheRetention(&d, switching, now)
			if d.slot != trial.slot || d.cacheAdjustment.Reason != trial.reason || d.scores != scores || d.ordinarySlot != ordinary {
				t.Fatal(d.explain())
			}
			if trial.reason == "retained the previous slot" {
				if d.rule != "cache_retention" || d.model != s.bindings.High.ID || d.effort != "low" || d.cacheAdjustment.Reading == nil {
					t.Fatal(d.explain())
				}
			}
			record := makeDecisionRecord(p, d, "test", "", nil, 0)
			line, err := encodeDecisionRecord(record)
			if err != nil {
				t.Fatal(err)
			}
			var saved decisionRecord
			if err := json.Unmarshal(line, &saved); err != nil || saved.decision().explain() != d.explain() {
				t.Fatalf("explanation changed after round trip (%v)\nlive %s\nsaved %s", err, d.explain(), saved.decision().explain())
			}
		})
	}
}

func TestCacheUsageEvents(t *testing.T) {
	turn := liveTurn{threadID: "thread", id: "turn", usageTotal: new(int64)}
	notify := func(method, ids, fields string) {
		t.Helper()
		if _, err := turn.handleEvent(rpcMessage{Method: method, Params: json.RawMessage("{" + ids + "," + fields + "}")}); err != nil {
			t.Fatal(err)
		}
	}
	const (
		matching = `"threadId":"thread","turnId":"turn"`
		earlier  = `"threadId":"thread","turnId":"earlier"`
		foreign  = `"threadId":"foreign","turnId":"turn"`
		last     = `"tokenUsage":{"last":{"inputTokens":35000,"cachedInputTokens":32000,"outputTokens":12},"total":{"totalTokens":35012}}`
		method   = "thread/tokenUsage/updated"
	)
	notify(method, matching, last)
	if turn.usageAt.IsZero() || turn.usage == nil || turn.usage.Cached != 32000 {
		t.Fatalf("usage not captured: %+v", turn)
	}
	first := turn.usageAt
	notify(method, matching, last)
	if !turn.usageAt.Equal(first) {
		t.Fatal("duplicate report changed its age")
	}
	notify(method, earlier, `"tokenUsage":{"last":null}`)
	notify("thread/compacted", foreign, `"_":null`)
	if turn.usageAt.IsZero() || turn.compacted {
		t.Fatal("foreign events changed cache evidence")
	}
	notify(method, matching, `"tokenUsage":{"last":{"inputTokens":35000,"cachedInputTokens":null,"outputTokens":12},"total":{"cachedInputTokens":64000}}`)
	if !turn.usageAt.IsZero() {
		t.Fatal("missing last usage left older data eligible")
	}
	change := int64(35012)
	turn = liveTurn{threadID: "thread", id: "turn", usageTotal: &change}
	notify(method, matching, last)
	if !turn.usageAt.IsZero() || turn.usage != nil {
		t.Fatal("previous turn's usage was attributed to the current turn")
	}
	notify(method, matching, strings.Replace(last, "35012", "70024", 1))
	if turn.usageAt.IsZero() || turn.usage.Cached != 32000 {
		t.Fatal("new usage with identical last counts did not become eligible")
	}
	for _, trial := range []struct{ method, fields string }{
		{"thread/compacted", `"_":null`},
		{"item/started", `"item":{"type":"contextCompaction"}`},
		{"item/completed", `"item":{"type":"contextCompaction"}`},
	} {
		turn = liveTurn{threadID: "thread", id: "turn", usageTotal: new(int64)}
		notify(method, matching, last)
		notify(trial.method, matching, trial.fields)
		notify(method, matching, strings.Replace(last, "35012", "35011", 1))
		notify(method, matching, last)
		if !turn.compacted || turn.usage != nil || !turn.usageAt.IsZero() {
			t.Fatalf("%s left stale usage after compaction", trial.method)
		}
		notify(method, matching, strings.Replace(last, "35012", "70024", 1))
		if turn.usage == nil || turn.usageAt.IsZero() {
			t.Fatalf("%s suppressed fresh usage after compaction", trial.method)
		}
	}
}

func TestCachePolicyDefaultsAndValidation(t *testing.T) {
	old := strings.NewReplacer("minimum_cached_tokens = 16000\n", "", "downgrade_margin = 0.15\n", "").Replace(string(defaultPolicy))
	p, err := decodePolicy([]byte(old))
	if err != nil || p.Switching.MinimumCachedTokens != 16000 || p.Switching.DowngradeMargin != 0.15 {
		t.Fatalf("legacy policy switching = %+v (%v)", p.Switching, err)
	}
	invalid := strings.Replace(string(defaultPolicy), "minimum_cached_tokens = 16000", "minimum_cached_tokens = -1", 1)
	if _, err := decodePolicy([]byte(invalid)); err == nil || !strings.Contains(err.Error(), "switching.minimum_cached_tokens") {
		t.Fatalf("negative minimum: %v", err)
	}
}
