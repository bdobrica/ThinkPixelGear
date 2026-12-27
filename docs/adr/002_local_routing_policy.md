# 002. Score complexity and reasoning independently

Status: Accepted

## Context

A known edit and an open investigation can occur in the same conversation. They need different capability and effort. A developer should be able to tune either choice and see which evidence mattered.

## Decision

Use Go rubrics for scope, same-task follow-up and bootstrap. The [embedded TOML](../../cmd/thinkgear/defaults/thinkgear.toml) defines named score vectors, weights and cutoffs. The graph validates dependencies and types, and supports a restricted CEL subset over local facts and dependency choices. Skipped rules contribute zero weight. Intent detection ignores fenced code blocks, inline code literals, quoted literals and CLI flags such as `--debug` so code tokens do not trigger investigation cues. Narrow-edit cues do not override multiple objectives, design, cross-component, compatibility, diagnostic or uncertainty signals. Ambiguous follow-ups preserve prior task resolution unless a new objective is started. Repository evidence is bounded. Bootstrap looks for design and acceptance evidence in root README, plan and checklist files while skipping protected paths and symlinks. Repository text supplies evidence only.

Take a weighted mean of the contributing complexity and reasoning coordinates. A classifier distribution first becomes an expected vector. Complexity below 0.33 chooses the low slot by default, below 0.66 chooses medium, and the rest chooses high. Reasoning `R` maps to index `min(n - 1, floor(R * n))` on the selected model's ordered ladder of `n` levels. When all rules skip, use the configured default slot and effort.

Task-local failure tags, repeated corrections and active turn time can raise score floors. Explicit progress reduces those signals. The defaults raise both floors after two failed results on the same task. On a near-boundary adjacent downgrade, a successful same-task turn with fresh cached usage can keep its model while effort is recalculated. Defaults require at least 16,000 cached input tokens reported less than five minutes ago and a margin of 0.15. Stale, repeated, compacted or rerouted usage cannot justify retention.

## Consequences

A model can fill several slots. Model IDs and efforts must exist in the host catalog. A longer effort ladder changes where a given score lands, so reconsider the vectors when widening it. Manual pins and optional topic preference apply independently of the ordinary score. [Codex controls and history](003_codex_turns_and_sessions.md)

For a scope vector of `(0.20, 0.30)` at weight 1 and an investigative follow-up of `(0.95, 0.90)` at weight 2, the blended result is `(0.70, 0.70)`, high slot and high effort with the bundled ladder. Reducing the follow-up weight to 1 gives `(0.575, 0.60)`, medium slot and medium effort. Replay can show this change while the original explanation retains its arithmetic. [Decision evidence](007_decision_evidence.md)
