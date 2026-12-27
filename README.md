# ThinkPixelGear

*The right intelligence for every turn.*

Give your coding agent a task. ThinkPixelGear picks a model and reasoning level before each turn and shows which rules led to that choice. Inspect the full decision tree, watch decisions as you work or check whether the agent confirmed the requested model.

ThinkPixelGear is a [ThinkPixel](https://github.com/bdobrica/ThinkPixel) companion in development. You can set up the three ordinary Codex slots, inspect the catalog and preview local model and effort recommendations. Live turns and [inspection tools](TODO.md#install-and-inspect) are planned. A one-week [comparison against a pinned baseline](TODO.md#measure-early) then decides which optional features earn their cost.

## Set up the Codex slots

With Go 1.24 or newer and `codex` on your PATH, run this from a ThinkPixelGear checkout.

```sh
go run ./cmd/thinkgear codex
```

`thinkgear codex` checks the `low`, `medium` and `high` slots against the installed Codex App Server's catalog. If a configured model or effort is unavailable, choose from the options shown. You can use the same model in several slots. Press Enter to cancel setup. Once all three slots resolve, ThinkPixelGear saves your explicit choices, prints the bindings and opens a local preview.

Type a prompt to see its decision ID, recommended slot, model, effort and decisive rule. In a checkout with a README, try “Change the documented flag from 10 to 30.” Then try “Why does that flag sometimes get ignored?” Enter `/why` to see the last decision’s evaluated and skipped rules, weighted scores and cutoffs. Run `go run ./cmd/thinkgear tree` to see the built-in rules and configured ordinary bindings offline.

To try the follow-up rule, enter “The cause is known. The config loader overrides the flag.” followed by “Keep going.” Then enter “Investigate why the flag is ignored. The cause is still unknown.” and repeat “Keep going.” The bundled rubrics recommend low effort for the known fix and high effort for the open investigation.

The first prompt that passes disclosure checks opens an idle, ephemeral Codex thread. In the default strict mode, ThinkPixelGear reads the thread settings, updates them if needed and checks that Codex reports the requested model and effort. It holds the prompt when it cannot verify the pair. Enter `/why` for the requested and confirmed settings. The preview keeps every prompt local, so observed execution stays unknown.

Run `thinkgear codex --single-request` to preview how the requested model and effort would travel with the original input in one request. That mode has no separate pre-submit acknowledgment.

The preview still holds prompts such as `Read .env.local` under the bundled disclosure policy. Enter `/status` for the current mode, `/help` for controls or `/exit` to leave.

`/sensitive` holds the next prompt. `/privacy on` holds ordinary input until `/privacy off`. Start in that held state with `thinkgear codex --private`, which also skips catalog lookup. Private execution and the sensitive destination are planned.

Run `go run ./cmd/thinkgear codex --catalog` to see every advertised model and its supported and default reasoning efforts.

The first launch creates the user policy from the bundled defaults. Use `thinkgear config init` to do that offline, or `thinkgear config path` to print its location. Both accept an override such as `thinkgear --config /path/to/thinkgear.toml config init`. Initialization preserves an existing policy.

## Install

The release instructions will replace `$THINKGEAR_INSTALL_URL` with the published HTTPS address. The installer is still planned.

```sh
curl -fsSL "$THINKGEAR_INSTALL_URL" | sh
```

It installs `~/.local/bin/thinkgear` and creates `thinkgear.toml` from the bundled defaults in `$XDG_CONFIG_HOME/thinkgear` or `~/.config/thinkgear`. Rerunning it preserves your edits. It prints the installed paths and any needed PATH change. You can also use `~/.local/bin/thinkgear` directly.

Start with **complexity and reasoning only**. Local rules choose among low, medium and high. You need your usual coding agent access. No classifier key, fourth model or local inference server is required.

## Try a Codex session

This trial is for the planned live session. Open a CLI repository with a README and a working Codex sign-in. Run `thinkgear tree` to inspect the defaults offline, then `thinkgear codex`. The launcher checks the installed model catalog. If a suggested model or effort is unavailable, choose an advertised replacement. You can reuse the same model for several slots.

Suppose the README includes a `--timeout 10` example. Substitute a real flag from your project and enter each prompt after the previous turn finishes.

| What you type | Slot · effort | Why |
| --- | --- | --- |
| “Change `--timeout 10` to `--timeout 30` in the first README example. Leave the code alone.” | Low · low | One known edit |
| “Why does that flag sometimes get ignored? Trace the path from parsing through config loading.” | High · high | The cause and affected files are unknown |
| Optional follow-up — “Add the missing example for the case you found.” | Low · low | The investigation settled the behavior |

The agent replies and edits files as usual. ThinkPixelGear prints a short explanation beside each turn. The explanation stays out of the model input. Enter `/why` to inspect the last decision without submitting another prompt.

## Inspect a decision

| What you want to see | Command |
| --- | --- |
| The built-in rules, weights, cutoffs and bindings | `thinkgear tree` |
| The last decision’s evaluated and skipped rules and scores | `/why` in the session |
| Each new decision in a second terminal in the same project | `thinkgear watch` |
| The last recorded decision, including skipped branches | `thinkgear explain --last` |
| A specific decision as a diagram | `thinkgear explain t42 --mermaid` |
| A stream for your own tools | `thinkgear watch --json` |

For the investigative follow-up, `/why` might show the following path for decision `t42`.

| Rule | What happened | Complexity | Reasoning |
| --- | --- | ---: | ---: |
| `scope` | Open investigation, weight 1 | 0.95 | 0.90 |
| `followup` | Same task with an unresolved cause, weight 2 | 0.95 | 0.90 |
| `bootstrap` | Skipped because the repo is established | — | — |
| Result | High slot, high effort | 0.95 | 0.90 |

The explanation also shows the configured cutoffs, any override and the requested, configured and observed model. Missing host evidence appears as `unknown`. Change a rule and compare `thinkgear tree` with `thinkgear explain t42`. The old decision still shows the policy that ran.

Try “Build a CSV importer” in an empty directory, then in one with a README, plan and TODO specifying the schema and tests. Inspect the `bootstrap` branch. The blank project should favor high and the specified one medium.

Ordinary history stays local and omits prompts, file contents and keys. Set `history_turns = 0` under `[inspection]` to keep only the in-session view. Private turns never enter the saved history or watch stream.

## Add Jev

To use Jev for eligible judgments, get a key from the [TypeSafe console](https://console.typesafe.ai). The [setup steps](TODO.md#connect-jev) work independently of both optional metrics. Run these commands separately from installation.

```sh
thinkgear auth set jev
thinkgear decisions use jev
thinkgear auth status
```

Paste the key at the hidden prompt. The first command saves it in the operating system’s credential store. The second shows the proposed fields and asks permission to share them. The third reports the credential source and allowed fields without revealing the key. On a machine without a credential store, supply `TYPESAFE_API_KEY` through your environment and skip the first command. Keep keys out of the command line and TOML.

For OpenAI Decisions, substitute `openai` for `jev` in the first two commands. The optional environment override is `THINKGEAR_OPENAI_API_KEY`. Use `thinkgear decisions use local` to stop external classification and `thinkgear auth remove jev` to forget the saved key. A missing key or timeout leaves local routing available. Check `/why` to see which rules ran locally and why.

## Choose optional metrics

Edit the file shown by `thinkgear config path`, then run `thinkgear config validate`. Enable either option independently using the [model settings](PLAN.md#model-settings).

| Add to `router.metrics` | When it matters | Extra binding |
| --- | --- | --- |
| [`sensitive`](PLAN.md#sensitive-work) | You prefer a different model for particular topics | `models.sensitive`, for example GLM-5.4 |
| [`privacy`](PLAN.md#privacy-mode) | Work must stay on this machine | `models.private`, an installed local model |

If both apply, privacy wins. If you request private mode without configuring it, the launcher holds the prompt and explains what is missing.

## Work privately

Suppose you need to diagnose a customer log locally, then ask a cloud model to help write a regression test. Enable `privacy` and configure the local model once. The proposed launcher provides three controls.

| Command | What happens |
| --- | --- |
| `/privacy on` | Open a fresh local session. Wait for the local model and private workspace to be confirmed before pasting the log. Follow-ups stay local. |
| `/privacy off` | End private work and reset. The next prompt starts an empty ordinary conversation. Nothing from the private conversation is forwarded. |
| `/privacy off --summary` | Draft a short note locally. Review, edit and approve the exact text and destination before it accompanies the next prompt in a fresh session. |

A useful note might be “Empty date fields cause the parser to reject an entire row. Add a regression test with synthetic data.” Check the note for customer details, log excerpts and tool output before approving it. The approved text can remain in the receiving session’s history. Skip the note when no context needs to cross.

**Privacy takes precedence.** Even if the topic would normally select GLM-5.4, private mode uses the local model. Jev, OpenAI Decisions and remote tools stay off. If local execution is unavailable, the launcher keeps the prompt unsent. Use `thinkgear codex --private` to begin locally from the outset. After an interrupted exit, the launcher waits for a new private session or an explicit reset.

Resetting the conversation does not erase files or past provider records. Private edits stay in a separate workspace until you choose what to bring back. See [privacy mode](PLAN.md#privacy-mode) and its [implementation steps](TODO.md#private-sessions).

## When to prefer GLM-5.4

With `sensitive` enabled, the fourth slot expresses a **per-turn content preference**. Use it for tasks where you prefer a model with fewer content restrictions. You decide which categories qualify. For example, you might prefer GLM-5.4 when a moderation test must preserve quoted language exactly.

| Request | Suggested route under that example policy |
| --- | --- |
| Add one synthetic quotation to a public moderation fixture | GLM-5.4 with low effort |
| Investigate why that set of quotations is classified inconsistently | GLM-5.4 with max effort |
| Fix a typo in the fixture loader’s help text | Resume normal complexity routing |
| Document how to set an API key using a placeholder | Normal routing. The word “key” has no effect on model preference |

Use `/sensitive` to request the fourth slot for just the next prompt. Use `/model sensitive` to pin it, and `/auto` to restore automatic selection. Every destination still has its own [provider policies](https://docs.z.ai/api-reference/api-code). The slot gives the model no extra permissions.

Outside private mode, a switch from OpenAI to Z.ai needs a different Codex thread. A fresh thread shares no earlier conversation. An optional fork preserves history and can send it to the other provider. [Choose the history policy](PLAN.md#provider-changes) separately from the model.

## Choose how much to automate

- **Codex launcher** controls new turns through Codex App Server. The ordinary Codex hook can record recommendations in shadow mode. Its documented output cannot switch the pending prompt’s model.
- **OpenCode with Z.ai** uses a planned plugin for compatible V2 installations. The experimental resolver can select GLM-5.4 when the active provider offers it. Effort control depends on the selected model’s variants.
- **Local rules** work without a classifier account. Opting into Jev or OpenAI Decisions sends only the fields you enable to a separate service. Codex or OpenCode still sends the coding request through its configured provider.

**Data-sharing rules apply even with both optional metrics off.** A credential or private path can restrict disclosure. It never selects GLM-5.4 on its own. Shadow mode only observes the host. Use the launcher for privacy controls.

## Adjust the policy

Use `thinkgear replay` to compare an edited policy with recorded decisions offline. In the [worked example](PLAN.md#score-calculation), reducing the follow-up weight from 2 to 1 changes both model and effort. The [inspection guide](PLAN.md#inspect-the-decision-tree) explains what each view records. The [implementation checklist](TODO.md) gives a quick trial for each milestone. [AGENTS.md](AGENTS.md) describes the local development workflow.
