# 003. Own Codex turn admission over stdio

Status: Accepted

## Context

The stock terminal can attach collaboration presets and send auxiliary turns. Tests with Codex CLI 0.180.0 showed a preset could take precedence over a rewritten model and effort. A direct, line-oriented client gave the launcher a reliable way to identify user submissions.

## Decision

Run the installed Codex App Server over stdio and verify the configured slots against its catalog. Use the existing Codex provider, approval and sandbox settings. Route once for each admitted prompt and send its original input once, preserving multiline prompts composed via bracketed paste, `Shift+Enter` or `/multiline` (`/send` or `/end`). Match acknowledgments, streaming, approvals and completion to the native thread and turn. Tool continuations keep the selection.

Strict mode reads the idle thread's settings, updates the pair if needed, and verifies readback before submitting. Read back once after a lost settings update reply. Hold on a mismatch, unverified settings or a reported collaboration preset. `--single-request` explicitly sends the pair with the input in one request, without separate settings readback. A lost turn acknowledgment ends the session with delivery unknown. A refusal, timeout or disconnect after possible submission never triggers replay.

Use ephemeral ordinary threads by default. `--save` stores a minimal checkpoint alongside Codex's own persisted transcript. Resume uses the logical `s-…` ID from the same directory and verifies the checkout, provider, branch, access settings, reported account scope and last finished turn before restoring task counters. Pins and history grants expire with the launcher. Each new prompt is scored again.

## Consequences

Model and effort changes within a provider can reuse its thread. A switch between providers requires strict mode. Under the default `switching.cross_provider_history = "fresh"`, each provider gets a separate thread. A continuity-dependent prompt is held until the user chooses the existing provider or confirms `/history fresh <provider>`. Under `"fork"`, each transfer requires `/history fork <provider>` before the next prompt. That grant covers copying messages, tool output and summaries from the active ordinary branch and is required again for the return transfer. Private sessions never participate.

`/model <slot> [effort]` pins a choice, `/sensitive` selects the optional topic slot for one prompt and `/auto` clears both. Automatic topic preference is reevaluated each turn and may fall back to the ordinary choice when unavailable. An unavailable explicit choice holds the prompt. Topic preference grants no additional disclosure or tool access. [Topic configuration](006_agent_adapters.md#codex-topic-slot)
