# 006. Keep host adapters thin and preserve native authority

Status: Accepted

## Context

A developer may prefer stock Codex or OpenCode's interface. Live selection needs an event that can be tied to the actual prompt and verified against what the host supports.

## Decision

The stock Codex `UserPromptSubmit` hook records a local shadow recommendation. The user reviews and trusts it in Codex. The launcher suppresses its own bundled hook to score only once. Live Codex routing stays in the [stdio launcher](003_codex_turns_and_sessions.md).

The OpenCode V2 plugin sends bounded prompt drafts over JSON stdio to the same Go evaluator for local recommendations. A checkout-scoped policy can opt into live overrides for primary requests within one exact Z.ai provider. The resolver matches a committed prompt by session and message ID, reuses its choice for tool continuations, and keeps queued and cancelled drafts separate. Duplicate callbacks coalesce. Ambiguous steering or unsupported bindings keep the native selection. With an omitted variant ladder, keep the native variant for the same model or use the target model's default on a model change.

## OpenCode routing setup

Install and reload the plugin, then inspect `thinkgear doctor opencode` after a normal host turn. Use a matching absolute checkout and provider ID in the user policy. Configure OpenCode's native provider, tool and attachment restrictions before enabling routing. OpenCode owns admission and can deliver a prompt when scoring is skipped. **Private mode is unavailable in OpenCode.**

```toml
[opencode]
checkout = "/absolute/path/to/checkout"
provider = "zai-coding-plan"

[opencode.low]
id = "glm-5.3-flash"
variants = ["low", "high", "max"]
```

Use catalog-supported IDs and variants. Set `provider = "zai"` for standard API access, or `"zai-coding-plan"` for Coding Plan access. Add `[opencode.medium]`, `[opencode.high]` and, with the topic metric, `[opencode.sensitive]` as needed. Unbound slots keep the host selection. Removing the OpenCode tables restores recommendation mode. The doctor report shows a resolver override. The assistant message provides host evidence for the model and any reported variant. [OpenCode regression](../../tests/opencode_overlap.py)

## Codex topic slot

Add `"sensitive"` to the existing `router.metrics` list, set `sensitive_phrases = ["synthetic quotation"]` in `[router]`, and add a third coordinate to named topic choices. For example, add `quoted_fixture_edit = [0.10, 0.20, 1.00]` and `quoted_fixture_investigation = [0.95, 0.90, 1.00]` to the scope rule's existing choices. The follow-up equivalents are `quoted_known_fix` and `quoted_investigation`. The maximum matched sensitivity chooses the fourth slot at the default cutoff of 0.70. Reasoning still chooses effort.

Bind `[models.sensitive]` to an advertised Codex model, for example `id = "glm-5.4"` with `provider = "ZAI"`, `reasoning_levels = ["low", "high", "max"]` and `default_reasoning = "max"`, when that provider and ladder are configured in Codex. Keep the provider credential in the host's supported secret setup. A different provider uses the launcher’s explicit [history policy](003_codex_turns_and_sessions.md#consequences).
