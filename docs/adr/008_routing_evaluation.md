# 008. Evaluate routing against fixed-slot work

Status: Accepted

## Context

A returned answer and a configured model pair do not establish that the work succeeded. A useful comparison needs accepted outcomes, a fixed baseline and visible gaps in telemetry.

## Decision

Use local tags (`/ok`, `/stuck`, `/corrected`, `/abandon`) for user outcomes. Untagged work is unknown. `stats` compares retained ordinary turns, fixed-slot sessions and local or semantic routing. Shadow and private work stay outside the measured sample. Report time and available usage per accepted task, decision overhead, rework proxies and host evidence with coverage. One `/ok` counts as one accepted task for the calculation. Latest reported usage can omit earlier requests within a turn. Account quota is a shared snapshot. Billing cost remains unknown.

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

**GEAR-053 remains open.** Use a dedicated checkout for one week of ordinary work. Keep the local policy and ladders fixed, retain enough history, and alternate whole automatic sessions with sessions pinned by `/model medium`. Keep the same acceptance criteria, tag results and compare outcome counts, corrections, elapsed time and reported tokens per accepted task with `thinkgear stats`. Record usage coverage and differences in task mix. Review same-task follow-ups that selected low after at least five prior user turns and attribute any rework to the decision it corrected. Use those results to decide whether to tune a weight, widen the ladders or invest further in optional routing.
