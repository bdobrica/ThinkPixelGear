# 007. Derive inspection from recorded decision evidence

Status: Accepted

## Context

A configured binding, a requested model and a host report answer different questions. A rules edit or a second classifier call can change the answer and obscure what originally happened.

## Decision

Use the same compiled evaluator to show the configured tree, the most recent in-session explanation and each saved decision. Keep stable rule and decision IDs, taken and skipped branches, weights, contributions, cutoffs, fallback reasons and available host evidence. Keep requested and configured pairs separate from observed reroutes. Served identity is unknown without host evidence.

Write bounded, owner-only checkout journals for ordinary decisions. At acknowledgment, a companion journal lets `watch` report selection and host confirmation against the same ID as the final record. A lost acknowledgment can show delivery unknown without confirmation. Shadow entries represent recommendations. JSON and Mermaid exports use the same recorded evidence and omit prompts, files, credentials, private turns and pending handoffs.

## Consequences

`explain` reads the original evidence offline and flags a changed policy. `watch` can miss updates that age out of retention while it is paused. Inspection failure cannot alter admission or delivery. On a full history volume, the launcher reports the save failure, retains the latest decision in `/why`, and preserves earlier records. Setting `inspection.history_turns = 0` stops new saves and live updates. `history clear` removes the checkout's existing records, live updates and ordinary hold counts.

The [watch workflow](../../tests/watch_workflow.py) tests delivery while a viewer is paused or killed, two concurrent sessions, and a full history volume. Run it with the ThinkPixelGear and Codex binaries in a loopback-only Linux namespace. For the storage fault pass `--history-volume PATH` pointing to an empty disposable mount of at most 1 MiB.
