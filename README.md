# ThinkPixelGear

ThinkPixelGear picks a model and reasoning effort for each coding prompt. Ask for a small edit, then investigate a bug in the same conversation. Each turn gets a fresh choice, and you can inspect the rules behind it.

| Workflow | What ThinkPixelGear does |
| --- | --- |
| `thinkgear codex` | Selects a model and effort before submitting each prompt. Uses your Codex sign-in, provider, sandbox and approvals. |
| Stock Codex | Records local recommendations while Codex controls the model and effort. |
| OpenCode V2 | Records local recommendations by default. Can route matched primary turns within one configured Z.ai provider. |
| Private Codex on Linux | Runs a fresh offline session with verified local inference, an isolated workspace and an encrypted exit archive. |

The default policy scores complexity and reasoning locally and chooses among `low`, `medium` and `high`. Your coding agent still uses its configured provider. The default setup needs only your usual agent access. Classifier accounts, topic routing and private inference are optional.

## Install and start

With Go 1.24 or newer and a working `codex` on your PATH, run this from the ThinkPixelGear source checkout.

```sh
GOBIN="$HOME/.local/bin" go install ./cmd/thinkgear
export PATH="$HOME/.local/bin:$PATH"
thinkgear config init
```

On Linux or macOS (`amd64` or `arm64`), install the latest published GitHub Release directly:

```sh
curl -q -fsSL --proto '=https' --proto-redir '=https' \
  https://github.com/bdobrica/ThinkPixelGear/releases/latest/download/install.sh | sh
```

To install a specific version tag, replace `latest/download` with `download/vX.Y.Z`. The installer verifies the downloaded binary's SHA-256 checksum before execution, installs it under `~/.local/bin`, and preserves any existing policy. [Release packaging](docs/adr/001_standalone_cli.md)

Switch to the project you want to work on and run `thinkgear codex`. The launcher checks its three slots against the installed Codex catalog. If a model or effort is unavailable, choose from the options shown. You can reuse the same model in several slots. App Server behavior was verified with Codex CLI 0.180.0. Use `thinkgear codex --catalog` to list the models and efforts your installed Codex advertises.

## Route two turns in Codex

These examples assume your project has a documented timeout flag. Substitute a real example from your checkout and enter the prompts one at a time.

| Prompt | Expected default route |
| --- | --- |
| “Change `--timeout 10` to `--timeout 30` in the first README example. Leave the code alone.” | Low slot, low effort for one known edit |
| “Why does that flag sometimes get ignored? Trace the path from parsing through config loading.” | High slot, high effort for an unresolved investigation |

Enter `/why` after each turn to see the scores, the requested pair and Codex's settings readback. The served model stays unknown unless Codex reports a reroute. Check `git diff` after the edit, and `/status` to see the active thread. For a fixed-slot session with automatic effort, enter `/model medium` before your first prompt; for a fully fixed model and effort baseline (which also skips external classifier calls), enter `/model medium medium`. Use `/auto` to restore automatic selection.

Codex tool approvals appear in the terminal. Use the displayed `/approve` or `/decline` command, Ctrl+C to cancel a turn, and `/help` for the full control list. Interactive terminals support bracketed paste and `Shift+Enter` for multiline prompts; in terminals without those modes, use `/multiline` and finish with `/send` or `/end` (or `/cancel` to discard). Strict mode holds the prompt when it cannot verify settings. For a compatible host that supports per-turn selection but lacks settings readback, `thinkgear codex --single-request` explicitly sends the pair and prompt together. [Dispatch and session behavior](docs/adr/003_codex_turns_and_sessions.md)

To resume later, start with `thinkgear codex --save`. Copy the `s-…` ID from `/status` after a finished turn, then run `thinkgear codex --resume "$session_id"` with that ID from the same directory.

## Inspect and tune decisions

Run the inspection commands from the same checkout.

| Command | What it shows |
| --- | --- |
| `thinkgear tree` | Configured rules, weights, cutoffs and bindings |
| `thinkgear watch` | New decisions, host confirmations and turn outcomes in a second terminal |
| `thinkgear explain --last` | The last recorded decision, including taken and skipped rules |
| `thinkgear stats` | Retained routed and pinned turns, outcomes, timings and available usage |

Use `thinkgear explain <decision-id>` to look up the full ID shown by `/why` or `watch`. Add `--json` to `tree`, `explain` or `watch` for structured output. `tree` and `explain` also accept `--mermaid` for a flowchart.

To compare a rule change offline, copy the user policy and edit a weight or cutoff in the copy.

```sh
candidate=$(mktemp)
cp "$(thinkgear config path)" "$candidate"
# Edit the policy at "$candidate" before running replay.
thinkgear --config "$candidate" replay --last
```

Replay compares the candidate against the saved evidence. The original explanation remains available. To apply a change to your sessions, edit the trusted user policy shown by `thinkgear config path` and run `thinkgear config validate`. Keep the live user policy outside the working checkout.

Tag outcomes with `/ok`, `/stuck`, `/corrected` or `/abandon`. Compare automatic and whole-session pinned work with `thinkgear stats`. The [evaluation ADR](docs/adr/008_routing_evaluation.md) describes the one-week comparison.

History retains 100 ordinary decisions per checkout by default. It excludes prompts, file contents, keys and private turns. Set `history_turns = 0` under `[inspection]` to stop new saves while keeping `/why` available, or run `thinkgear history clear` to delete existing records for the checkout. [Decision evidence and storage](docs/adr/007_decision_evidence.md)

## Optional workflows

### Observe stock Codex or OpenCode

```sh
thinkgear install codex
# In stock Codex, open /hooks to review and trust the command.
```

For OpenCode V2, run `thinkgear install opencode`, then open or reload OpenCode. Submit an ordinary prompt and run `thinkgear doctor opencode` to check observed callbacks and advertised variants. OpenCode 2.6.7 was used for verification.

Run `thinkgear watch` in the checkout to see **Shadow recommendation** entries. Remove the integration with `thinkgear uninstall codex` or `thinkgear uninstall opencode`. To enable live OpenCode routing, configure the [checkout and Z.ai slot bindings](docs/adr/006_agent_adapters.md#opencode-routing-setup). **OpenCode owns prompt delivery even when the plugin skips scoring. Private mode is unavailable in OpenCode.**

### Use a classifier or a topic preference

To use Jev or OpenAI Decisions, [configure its credential](docs/adr/005_opt_in_classifiers.md#setup), then run `thinkgear decisions use jev` or `thinkgear decisions use openai` and review the proposed fields. Eligible rules send only the approved coarse state. `/why` shows their contribution and any local fallbacks. Run `thinkgear decisions use local` to return to local scoring.

To prefer a particular model for a topic, configure the [Codex topic slot](docs/adr/006_agent_adapters.md#codex-topic-slot). For example, a configured quotation fixture can prefer GLM-5.4 while unrelated edits still use the ordinary slots. Use `/sensitive` to select the topic slot for one prompt.

### Work privately in Codex

Configure the [offline profile](docs/adr/004_verified_private_codex.md#setup) with Linux Bubblewrap, a preloaded Ollama model and an age recipient. Run `thinkgear doctor`, then start with `thinkgear codex --private` or enter `/privacy on` while the launcher is idle. Wait for the verified private workspace and model before entering confidential input. Privacy takes precedence over topic preference and pins.

Use `/privacy off` to save an encrypted workspace archive and start fresh in the ordinary checkout on the next prompt. Review and copy any private edits separately. In strict mode, `/privacy off --summary` can draft a note locally. Review the exact text and destination, then use `/summary approve` to send it once with your next prompt or `/summary discard` to continue without it.

See the [architecture decision records](docs/adr/) for design decisions, trade-offs and verification.
