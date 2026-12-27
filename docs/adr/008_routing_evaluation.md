# 008. Evaluate routing against fixed-slot work

Status: Accepted

## Context

A returned answer and a configured model pair do not establish that the work succeeded. A useful comparison needs accepted outcomes, a fixed baseline and visible gaps in telemetry.

## Decision

Use local tags (`/ok`, `/stuck`, `/corrected`, `/abandon`) for user outcomes. Untagged work is unknown. `stats` compares retained ordinary turns across distinct cohorts: automatic external classification (`Automatic (external)`), automatic runs where external classification fell back locally (`Automatic (local fallback)`), local-only automatic routing (`Automatic (local)`), fixed-slot sessions with automatic effort (`Always-<slot> (auto effort)`), fixed-slot sessions with fixed effort (`Always-<slot> (fixed effort)`), topic turns (`Fourth slot`), and mid-session overrides (`Manual overrides`). Fully pinned turns (`/model <slot> <effort>`) skip external classification so fixed baselines incur no remote scoring overhead. Shadow and private work stay outside the measured sample. Report time and available usage per accepted task, decision overhead, classifier fallback frequency, rework proxies and host evidence with coverage. One `/ok` counts as one accepted task for the calculation. Latest reported usage can omit earlier requests within a turn. Account quota is a shared snapshot. Billing cost remains unknown; treat reported tokens as secondary when token report coverage is incomplete.

Use `replay` to compare a candidate policy against saved choices or distributions, task facts and cache evidence offline. Retain the old explanation. A newly active branch that requires missing evidence is unevaluable. Projections carry no claim about how the host or model would have behaved.

## Evidence and open trial

The [controlled worktree runner](../../tests/routing_comparison.py) compared three synthetic tasks across five policies with Codex 0.180.0 and hosted Jev. All 15 turns passed their acceptance checks. Both automatic policies selected low, medium and high for the atomic, specified and investigative tasks respectively. Jev contributed two judgments and fell back locally once.

| Policy | Seconds per accepted task | Reported tokens per accepted task | Mean decision time (ms) |
| --- | ---: | ---: | ---: |
| Always low | 14.61 | 10,058 | 0.15 |
| Always medium | 18.70 | 12,670 | 0.23 |
| Always high | 16.02 | 12,259 | 0.16 |
| Local automatic | 16.05 | 11,700 | 0.22 |
| Hosted Jev automatic | 15.43 | 12,532 | 1176.21 |

Each policy has one observation per task. The sample leaves routing benefit on real work, long-thread outcomes and the effect of switching unresolved.

**GEAR-053 remains open.** Use a dedicated checkout for seven working days of ordinary work with `history_turns = 1000` and a frozen policy. Alternate whole automatic sessions (with your chosen evaluator) against fixed control sessions pinned by `/model medium medium` (fixed model and fixed effort, zero external classification overhead). Keep the same acceptance criteria, tag results, and use `thinkgear stats` to track time per accepted task, corrections, abandoned tasks, classifier latency, fallback frequency, model switches and manual overrides, treating reported tokens as a secondary metric where coverage is partial. Review same-task follow-ups that selected low after at least five prior user turns and attribute any rework to the decision it corrected. Use those results to decide whether to tune a weight, adjust `decision_timeout_ms`, widen the ladders or invest further in optional routing.
