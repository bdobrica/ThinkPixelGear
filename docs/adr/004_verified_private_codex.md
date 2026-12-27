# 004. Isolate private Codex work and reset on exit

Status: Accepted

## Context

Private work needs a verified execution boundary for inference, tools and conversation state. A local model name or an ephemeral conversation on its own cannot establish that boundary.

## Decision

Check disclosure before external scoring or delivery. Otherwise ordinary Codex still screens protected paths, symlink targets and credential-shaped input. Privacy is an independent, sticky mode that takes precedence over topic preference, pins and classifier settings. An unavailable private profile leaves input unsent.

Use Linux Bubblewrap, a separate Codex process and workspace, and preloaded tool-capable Ollama inference in a loopback-only namespace. Exclude protected files and ordinary credentials. Disable external classifiers, remote tools and cross-session memory. A content-free checkout lock survives an interrupted session. Restart requires fresh private entry or explicit reset.

On a normal exit, stop private execution and encrypt its workspace to an age public recipient before clearing the lock. The next ordinary prompt starts a fresh thread in the original checkout. Private edits remain in the encrypted archive for local review. The strict-mode summary path can draft a note locally and hold it in memory. The user must approve the exact text and destination before it accompanies the next original prompt once. The note can persist in the receiving transcript. Private turns and handoff attempts stay out of decision history.

## Setup

Install Codex, Ollama with Responses support, Bubblewrap and age. Preload the intended model before entering private mode. In the existing `[router]` table, set `metrics = ["complexity", "reasoning", "privacy"]` or include `"privacy"` alongside any enabled topic metric. Add these tables to the user policy and replace the example model and recipient with your values.

```toml
[models.private]
provider = "ollama"
id = "qwen3:1.7b"
reasoning_levels = []

[privacy]
on_exit = "reset"
archive_recipient = "YOUR_AGE_PUBLIC_RECIPIENT"
```

The model store defaults to `~/.ollama/models`. Set `privacy.ollama_models` to use a different local store. Keep the matching age identity out of the ordinary agent's reach. Run `thinkgear config validate` and `thinkgear doctor` before using `thinkgear codex --private`.

The [combined workflow](../../tests/combined_workflow.py) exercises a protected file, outbound network denial, a private edit recovered from the archive and clean ordinary restart with synthetic markers. It requires a loopback-only outer Linux namespace and a preloaded model store.
