# ThinkPixelGear

*The right intelligence for every turn.*

Give your coding agent a task. ThinkPixelGear picks a model and reasoning level before each turn and shows which rules led to that choice. Inspect the full decision tree, watch decisions as you work or check whether the agent confirmed the requested model.

ThinkPixelGear is a [ThinkPixel](https://github.com/bdobrica/ThinkPixel) companion in development. You can set up the three ordinary Codex slots, run a Codex session with local model and effort selection, and inspect saved decisions offline. The [checklist](TODO.md) tracks the checkout trials, additional inspection tools and a one-week comparison against a pinned baseline.

## Set up the Codex slots

With Go 1.24 or newer and `codex` on your PATH, run this from a ThinkPixelGear checkout.

```sh
go run ./cmd/thinkgear codex
```

`thinkgear codex` checks the `low`, `medium` and `high` slots against the installed Codex App Server's catalog. If a configured model or effort is unavailable, choose from the options shown. You can use the same model in several slots. Press Enter to cancel setup. Once all three slots resolve, ThinkPixelGear saves your explicit choices, prints the bindings and opens the prompt loop.

Type a prompt to see its decision ID, selected slot, model, effort and decisive rule. Codex receives the original input and streams its answer. Enter `/why` to see the last decision’s rules, weighted scores, cutoffs, turn status and any reported token usage or reroute. Run `go run ./cmd/thinkgear tree` to see the configured local rules and ordinary bindings offline.

The first prompt that passes disclosure checks opens an idle, ephemeral Codex thread by default. In strict mode, ThinkPixelGear reads the settings, updates them if needed and checks that Codex reports the requested model and effort. It holds the prompt when it cannot verify the pair. Run `thinkgear codex --single-request` to send the model and effort with the original input in one request. That mode has no separate settings acknowledgment.

If the settings update reply times out, strict mode uses a fresh readback of the same idle thread. It sends the prompt only if the requested pair is verified. ThinkPixelGear sends turns through its own stdio session and holds prompts if Codex reports a collaboration preset. A cancellation received before submission keeps the prompt local. The next prompt gets a fresh decision and settings check. If the launcher loses the turn acknowledgment after submission, it ends the session with delivery unknown and never replays the prompt.

Codex applies its configured provider, sandbox and approval policy. When it asks for approval, review the displayed action and enter the numbered `/approve` or `/decline` command. The launcher offers one-time decisions and turn-scoped permission grants. It declines requests it cannot present for review. During a turn, press Ctrl+C to cancel. You can also enter `/cancel` at an approval prompt. The input prompt returns when Codex reports that the turn finished.

ThinkPixelGear holds prompts such as `Read .env.local` under the bundled disclosure policy. Enter `/status` for the current mode, `/help` for controls or `/exit` to leave.

Use `/model <slot> [effort]` to pin a slot and `/auto` to restore automatic selection. When the [fourth slot](#when-to-prefer-glm-54) is configured, `/sensitive` selects it for one prompt. Enter the [offline private profile](#work-privately) with `/privacy on` or `thinkgear codex --private`. If verification fails, the launcher holds input until an explicit reset or a new private start.

Run `go run ./cmd/thinkgear codex --catalog` to see every advertised model and its supported and default reasoning efforts.

The first launch creates the user policy from the bundled defaults. Use `thinkgear config init` to do that offline, `thinkgear config path` to print its location and `thinkgear config validate` to check an existing file offline. All three accept an override such as `thinkgear --config /path/to/thinkgear.toml config validate`. Initialization preserves an existing policy.

## Install

The [release installer](PLAN.md#install-and-initialize) supports Linux amd64. Use the published HTTPS address of `install.sh` for `$THINKGEAR_INSTALL_URL` once a release is available. You can inspect the script before running it or download the binary directly.

```sh
curl -q -fsSL --proto '=https' --proto-redir '=https' "$THINKGEAR_INSTALL_URL" | sh
```

The installer checks the downloaded binary's SHA-256 digest before running it. It installs `~/.local/bin/thinkgear` and creates `thinkgear.toml` from the bundled defaults in `$XDG_CONFIG_HOME/thinkgear` or `~/.config/thinkgear`. To pick a different policy path, pipe to `sh -s -- --config /path/to/thinkgear.toml`. Rerunning it preserves your edits. If the download fails or the digest differs, you can still use the previously installed binary and policy. A successful install prints the installed paths and any needed PATH change. You can also use `~/.local/bin/thinkgear` directly.

Start with **complexity and reasoning only**. Local rules choose among low, medium and high. You need your usual coding agent access. No classifier key, fourth model or local inference server is required.

To verify a staged release with a disposable Codex profile, run the [installation and inspection trial](PLAN.md#installation-and-inspection-trial).

## Try a Codex session

Open a CLI repository with a README and a working Codex sign-in. Run `thinkgear tree` to inspect the defaults offline, then `thinkgear codex`. The launcher checks the installed model catalog. If a suggested model or effort is unavailable, choose an advertised replacement. You can reuse the same model for several slots.

Suppose the README includes a `--timeout 10` example. Substitute a real flag from your project and enter each prompt after the previous turn finishes.

| What you type | Slot · effort | Why |
| --- | --- | --- |
| “Change `--timeout 10` to `--timeout 30` in the first README example. Leave the code alone.” | Low · low | One known edit |
| “Why does that flag sometimes get ignored? Trace the path from parsing through config loading.” | High · high | The cause and affected files are unknown |
| Optional follow-up — “Add the missing example for the case you found.” | Low · low | The investigation settled the behavior |

After the edit, run `git diff` and check that only the README example changed. After the investigation, compare the answer with the parsing and config code. Enter `/why` after each turn to compare the requested pair with Codex’s settings readback, any reported reroute and the latest token counts. The observed model stays `unknown` when Codex reports no reroute. Use `/status` to check the thread ID across both turns.

## Resume a task

Start with `thinkgear codex --save`. After the first finished turn, copy the `s-…` session ID from the terminal or `/status`. Exit and run `thinkgear codex --resume SESSION_ID` from the same directory. You can also use `/resume SESSION_ID` before the first prompt in a new strict session.

Resume returns to the saved provider and branch with the prior task state. The next prompt gets a fresh model and topic decision. Pins, one-shot choices and history grants expire on exit. Use `/task reset` when you start a new objective in the same conversation. It clears the task state and saves the reset.

Codex keeps the transcript in its own local state. ThinkPixelGear stores an owner-only checkpoint under `$XDG_STATE_HOME/thinkgear/sessions` or `~/.local/state/thinkgear/sessions` on Linux, macOS and the BSDs. Resume checks the saved checkout, provider, reported account scope, sandbox, approvals and last turn. It requires the same protected paths and cross-provider history policy. Private conversations stay outside this feature. See the [session policy](PLAN.md#session-and-switching-policy) for the resume checks.

## Inspect a decision

| What you want to see | Command |
| --- | --- |
| The configured local rules, weights, cutoffs and bindings | `thinkgear tree` |
| The last decision’s evaluated and skipped rules and scores | `/why` in the session |
| The last recorded decision, including skipped branches | `thinkgear explain --last` |
| A specific saved decision | `thinkgear explain <decision-id>` |
| New choices, host confirmations and completions | `thinkgear watch` |
| How a revised policy scores saved evidence | `thinkgear replay` |
| Delete the saved decisions for this checkout | `thinkgear history clear` |

Copy the full decision ID shown by `/why` for lookup. A short ID such as `t42` also works when it identifies a single saved decision in the checkout.

Run `thinkgear watch` in a second terminal in the same checkout before submitting a prompt. When Codex acknowledges the turn, watch shows the selection and acknowledgment under one decision ID, including settings readback in strict mode. The same ID appears on completion and in `explain`. Tool continuations keep that ID. A lost acknowledgment appears as delivery unknown, and the served model appears as unknown unless Codex reports a reroute. The launcher runs independently of the viewer, which can miss updates that age out of retention while it is paused.

Use `thinkgear tree --json` and `thinkgear explain --last --json` to export the configured and recorded evidence. Use `thinkgear watch --json` for one event per line with a shared `decision_id`. Add `--mermaid` to `tree` or `explain` to generate a flowchart. The exports omit prompts, file contents, keys and private turns.

For the investigative follow-up, `/why` might show the following path for decision `t42`.

| Rule | What happened | Complexity | Reasoning |
| --- | --- | ---: | ---: |
| `scope` | Open investigation, weight 1 | 0.95 | 0.90 |
| `followup` | Same task with an unresolved cause, weight 2 | 0.95 | 0.90 |
| `bootstrap` | Skipped because the repo is established | — | — |
| Result | High slot, high effort | 0.95 | 0.90 |

The explanation also shows the configured cutoffs, any override and the requested, configured and observed model. Missing host evidence appears as `unknown`. Change a rule and compare `thinkgear tree` with `thinkgear explain --last`. The saved explanation flags the policy change and shows the original weights and cutoffs.

Try “Build a CSV importer” in an empty checkout, then try it in a fresh session after adding these two files to the same checkout.

- `PLAN.md` with “The CSV schema names the id and email columns.”
- `TODO.md` with “Verify a row with no id exits with status 2.”

With the bundled policy, the empty project selects high and the specified project selects medium. Enter `/why` after each turn to see the bootstrap choice. A narrow README typo skips bootstrap and adds zero weight from that branch.

The owner-only journal keeps the most recent 100 ordinary decisions per checkout by default. It lives in `$XDG_STATE_HOME/thinkgear/history` or `~/.local/state/thinkgear/history` on Linux, macOS and the BSDs. It omits prompts, file contents, keys, private turns and attempts with a pending private handoff. Set `history_turns` under `[inspection]` to change retention on the next save. A value of `0` stops new saves and watch updates and leaves `/why` available. Use `thinkgear history clear` to remove previously saved decisions and live updates.

If history storage fills up, the launcher reports the save failure and keeps the latest decision available through `/why` for that session. Previously saved decisions remain available through `explain`.

Enter `/ok` when you accept the latest recorded result, `/corrected` when you had to fix it, `/stuck` when the work is still unresolved or `/abandon` when you stop pursuing it. Each control updates the tag locally. See the user outcome and Codex’s turn status in `/why` and `thinkgear explain`.

With the bundled policy, two results tagged `/stuck` or `/corrected` on the same task raise the complexity and reasoning floors for its next follow-up. Explicit corrections such as “That approach didn’t work” can raise reasoning on their own. Progress cues such as “We confirmed the cause” reduce the failure and correction signals. Use `/ok`, `/abandon` or `/task reset` to clear the task counters. `/status` shows session age, time spent in ordinary turns and time spent on the current task. Time raises effort only when the current task has a tagged failure. See the [escalation settings](PLAN.md#session-and-switching-policy).

On a same-task follow-up near a slot boundary, ThinkPixelGear can keep the previous model and choose a fresh effort from its ladder. By default this requires at least 16,000 cached input tokens reported by Codex less than five minutes ago. `/why` and `thinkgear explain` show the score-based slot and why the cache rule kept or skipped the previous model. Set `downgrade_margin = 0` under `[switching]` to disable retention.

After Codex compacts a turn, its token usage appears as `unknown` until Codex reports a newer cumulative total with valid usage. The compacted turn is ineligible for cache retention on the next prompt.

### Replay a policy change

Copy your policy to a separate file and change a weight or cutoff. Run this command from the original checkout.

```sh
thinkgear --config /path/to/candidate.toml replay --last
```

Omit `--last` to compare all retained decisions, or pass a decision ID to pick one. Omit `--config` to try the current user policy. Replay opens the journal read-only and compares the original and revised scores, slot, model and effort. For the [worked example](PLAN.md#score-calculation), changing the follow-up weight from 2 to 1 moves the selection from Astra at high effort to Sol at medium effort. `thinkgear explain --last` still shows the original choice.

Replay uses the saved judgments, task counters and available cache readings. A newly active branch with no saved judgment, or a guard that needs a missing fact, appears as **Unevaluable**. Projected bindings come from the candidate policy. See the [replay evidence limits](PLAN.md#saved-evidence).

## Compare routed and pinned turns

Run `thinkgear stats` from the checkout where you worked. To collect an always-low, always-medium or always-high baseline, open a fresh session and enter `/model low`, `/model medium` or `/model high` before the first prompt. Keep that pin for the session. For the local-only routing baseline, leave selection automatic with `decision_provider = "local"`. Local-only refers to scoring. Codex uses its configured coding model. Use automatic sessions with Jev or OpenAI enabled to measure a semantic routing policy.

The report uses retained turns and user tags. Untagged results count as unknown. Time per accepted task divides the group's elapsed time across all outcomes by its number of `/ok` tags. Rework counts turns tagged `corrected` or containing a detected correction cue, including the elapsed time for those turns. Token totals use the latest saved usage for each turn and require complete turn coverage for a per-accepted figure.

Decision timing, requested model switches, cache reads, classifier calls, Codex retry notices and completed tool items appear with their available evidence. The latest reported account quota is shown when present. Use elapsed time per accepted task for subscription comparisons where billing cost is unknown. A separate count reports local ordinary holds. See the [measurement details](PLAN.md#saved-evidence).

For GEAR-053, follow the [one-week trial](PLAN.md#one-week-routing-comparison) to keep the groups comparable and check whether low-slot follow-ups in long threads lead to rework.

For GEAR-031, the [controlled worktree comparison](PLAN.md#controlled-worktree-comparison) runs three synthetic tasks across the three pinned slots, local routing and hosted Jev. It applies the same acceptance checks in each worktree and reports shadow recommendations separately.

## Observe stock Codex

From a stable installation of the ThinkPixelGear binary, run `thinkgear install codex`. In Codex, open `/hooks` and review and trust the ThinkPixelGear command. The registration is in `$CODEX_HOME/hooks.json` or `~/.codex/hooks.json`. [Codex hook review](https://learn.chatgpt.com/docs/hooks#review-and-trust-hooks)

Run `thinkgear watch` in a second terminal in the same checkout, then submit a small edit in stock Codex. The watcher follows new journal entries. Use `thinkgear explain --last` to see the last recommendation and its scored rules. Both views label it **Shadow recommendation**. Codex keeps control of the prompt and its model and effort. The hook evaluates the current prompt locally with the default user policy and skips recording for protected paths, credential-shaped prompts, active private checkout locks and disabled history.

Run `thinkgear uninstall codex` to remove the registration. Use `thinkgear codex` when you want active model selection or the offline privacy controls.

## Check OpenCode compatibility

Run `thinkgear install opencode` from a stable installation of the ThinkPixelGear binary, then open or reload OpenCode V2. The command installs or updates the bundled plugin under `$XDG_CONFIG_HOME/opencode/plugins/thinkpixelgear` or `~/.config/opencode/plugins/thinkpixelgear`. Rerun it if you move the binary.

Run `thinkgear doctor opencode` to read the most recent report from that OpenCode profile. It shows the default and last observed primary provider, the separate Z.AI and Z.AI Coding Plan catalogs, and each model's advertised variants. It distinguishes hook registration from actual invocation. Run it again after your next normal OpenCode turn to check which hooks fired. [OpenCode variants](https://opencode.ai/docs/models/#variants)

**OpenCode privacy is unavailable.** Keep private input out of OpenCode and use the [verified offline Codex workflow](#work-privately) for that work. OpenCode owns prompt delivery even when the plugin skips scoring. Enabling the `privacy` metric limits the plugin to recommendations.

Submit a short prompt or a custom command that submits a prompt. In the same checkout, `thinkgear explain --last` shows the local **Shadow recommendation** and its scored rules. `thinkgear watch` follows new recommendations. Local controls such as changing the selected model create no recommendation. The bridge scores text up to 64 KiB and respects the history setting. Protected paths, credential-shaped prompts and active private checkout locks skip scoring. The local journal stores scores and a deduplication digest. [OpenCode prompt hooks](https://opencode.ai/docs/build/plugins/server/#prompt-admission)

### Route within one Z.ai provider

The adapter starts in recommendation mode. To opt in for a checkout, edit the user policy shown by `thinkgear config path`. Use the absolute checkout root and catalog IDs reported by `thinkgear doctor opencode`. Select a model from the same provider in OpenCode. Use `zai` for standard API access or `zai-coding-plan` for Coding Plan access, with credentials managed in OpenCode. [Z.ai OpenCode setup](https://docs.z.ai/devpack/tool/opencode)

```toml
[opencode]
checkout = "/absolute/path/to/checkout"
provider = "zai-coding-plan"

[opencode.low]
id = "glm-5.3-flash"
variants = ["low", "high", "max"]

[opencode.sensitive]
id = "glm-5.4"
variants = ["low", "high", "max"]
```

Set `opencode.medium` and `opencode.high` the same way for those slots. List variants in increasing effort order. With no list, OpenCode keeps the selected variant for the same model and uses the target model's default when the model changes. The sensitive binding uses the [topic metric and matching rule variants](PLAN.md#sensitive-work). Unbound slots, unsupported choices and ambiguous turns keep the host selection. Run `thinkgear config validate` after editing.

Queued prompts can get their own selection after the current reply finishes. Cancelling an inbox item preserves the active choice and other queued choices. A prompt steered into unfinished tool work leaves the resulting request on OpenCode's selected model and variant. The draft's local recommendation remains available.

Before enabling routing, configure OpenCode's `provider.use` allowlist for primary and auxiliary requests and use `tool.use` policies to hard-deny access to protected files. Check the effective tool permissions and attachment handling for the checkout. The adapter applies `sharing.protected_paths` to local scoring. OpenCode enforces the actual data and tool boundaries. [OpenCode policies](https://opencode.ai/docs/policies/)

`thinkgear doctor opencode` shows the last resolver override. Check the assistant message for the served model and variant, since OpenCode's session picker can retain the original selection. `thinkgear explain --last` shows the saved recommendation. Remove the `[opencode]` settings and their slot tables to return to recommendation mode on the next prompt. [OpenCode model resolver](https://opencode.ai/docs/build/plugins/server/#model-resolve)

Run `thinkgear uninstall opencode` and reload OpenCode to remove the plugin. Your OpenCode configuration and other plugins stay intact. [OpenCode plugin discovery and reload](https://opencode.ai/docs/plugins/)

## Add Jev

Jev can score eligible rules with complexity and reasoning alone. On Linux with `secret-tool` and an available Secret Service, run `thinkgear auth set jev` to save or replace a key with masked entry. With `JEV_BASE_URL` unset, this uses the direct TypeSafe entry. Obtain that key from the [TypeSafe console](https://console.typesafe.ai).

For the independent hosted gateway, set `JEV_BASE_URL=https://jevtypesafeai.com/api/v1/decide` before storing the gateway key and when running ThinkPixelGear. The origin `https://jevtypesafeai.com` also selects the hosted endpoint. Each endpoint has a separate stored entry. [Hosted Jev access](https://jevtypesafeai.com/get-jev)

Use your usual secret environment setup if the store is unavailable. Set `TYPESAFE_API_KEY` for direct access or `JEV_API_KEY` for hosted access. The selected environment key takes precedence. Run `thinkgear auth status` to see the endpoint, credential source and approved fields. Run `thinkgear auth remove jev` to clear the stored entry for the selected endpoint. Clear any environment override separately.

Run `thinkgear decisions use jev` and review the endpoint and proposed fields. By default it proposes `prompt_summary`, `repo_profile` and `task_state` for scope and follow-up. If your policy already has a Jev field list, the command proposes that list. Enter `y` to approve the fields in your user policy outside the checkout. Press Enter to cancel.

Open `thinkgear codex` and ask an ordinary coding question and a same-task follow-up. Before each Jev request, the launcher shows the destination, rule IDs and outgoing state. The state contains coarse local facts about the request, checkout and task. `/why` reports each accepted distribution, its weighted contribution and the time spent waiting for Jev. Run `thinkgear decisions use local` to use local scoring in your next session.

All Jev batches for a turn share `router.decision_timeout_ms` (1000 ms by default). Adjust it in the existing `[router]` table if the gateway needs more time. If a key or field is unavailable, the request fails, or an answer is missing, invalid or below 0.5 confidence, the affected rules score locally. The launcher prints each fallback reason once before submission and shows it on the affected rules in `/why`. A coding provider rejection ends the attempt without resubmitting the prompt.

Keep credentials out of TOML and command arguments. Field approval is separate from saving a key.

## Add OpenAI Decisions

Use a separate OpenAI API key for the classifier. On Linux with `secret-tool` and an available Secret Service, run `thinkgear auth set openai` to save it with masked entry. You can also supply `THINKGEAR_OPENAI_API_KEY` through your usual secret environment setup. The environment value takes precedence over the stored key.

If you prefer the name `OPENAI_API_KEY`, set it to the Decisions key and export `THINKGEAR_OPENAI_KEY_ENV=OPENAI_API_KEY` for ThinkPixelGear. With that selection, ThinkPixelGear removes `OPENAI_API_KEY` from the Codex child environment. Use your Codex sign-in or separate coding-provider credentials for the coding session.

Run `thinkgear decisions use openai` and review the endpoint and proposed fields. By default it proposes the three fields used by scope and follow-up. Approve once to save them in your user policy outside the checkout. The next eligible prompt in `thinkgear codex` shows the exact coarse state before sending it. The classifier uses `gpt-6-luna` independently of the coding model. [OpenAI Decisions API](https://developers.openai.com/api/docs/guides/decisions)

Use `/why` or `thinkgear explain --last` to inspect the accepted scores, latency and any local fallbacks. Each missing, invalid, refused or low-confidence answer falls back for its own rule. `thinkgear auth status` shows the key source and approved OpenAI fields. Use `thinkgear decisions use local` to stop external scoring and `thinkgear auth remove openai` to clear the stored entry.

## Choose optional metrics

Edit the file shown by `thinkgear config path`, then run `thinkgear config validate`. Enable either option independently using the [model settings](PLAN.md#model-settings).

| Add to `router.metrics` | When it matters | Extra binding |
| --- | --- | --- |
| [`sensitive`](PLAN.md#sensitive-work) | You prefer a different model for particular topics | `models.sensitive`, for example GLM-5.4 |
| [`privacy`](PLAN.md#privacy-mode) | Work must stay on this machine | `models.private`, an installed local model |

If both apply, privacy wins. If you request private mode without configuring it, the launcher holds the prompt and explains what is missing.

## Work privately

Run `thinkgear doctor` from the checkout to check the private profile. It uses Linux Bubblewrap, the installed Codex CLI, Ollama with a preloaded tool-capable model, and age. Enable `privacy` in the trusted user policy and configure [the private binding and archive recipient](PLAN.md#privacy-mode). Keep the age identity offline or protected separately from the ordinary agent.

Suppose you need to diagnose a customer log locally, then ask a cloud model to help write a regression test. Enable `privacy` and configure the local model once.

| Command | What happens |
| --- | --- |
| `/privacy on` | Open a fresh local session. Wait for the local model and private workspace to be confirmed before pasting the log. Follow-ups stay local. |
| `/privacy off` | End private work and reset. The next prompt starts an empty ordinary conversation. Nothing from the private conversation is forwarded. |
| `/privacy off --summary` | Draft a short note locally. Review, edit and approve the exact text and destination before it accompanies the next prompt in a fresh session. |

A useful note might be “Empty date fields cause the parser to reject an entire row. Add a regression test with synthetic data.” In strict Codex mode, enter the next ordinary prompt and review the exact note and destination. Use `/summary edit <text>` to revise it, `/summary approve` to send it once with the prompt, or `/summary discard` to send the prompt alone. The approved text can remain in the receiving session’s history.

**Privacy takes precedence.** Even if the topic would normally select GLM-5.4, private mode uses the local model. Jev, OpenAI Decisions and remote tools stay off. If local execution is unavailable, the launcher keeps the prompt unsent. Use `thinkgear codex --private` to begin locally from the outset. After an interrupted exit, the launcher waits for a new private session or an explicit reset.

Plain reset closes the private host and prints the path to an encrypted `.tar.age` workspace archive. Decrypt it with the matching age identity in your private review environment. Copy specific reviewed files back if desired. The next ordinary turn starts with an empty thread in the original checkout. See [privacy mode](PLAN.md#privacy-mode) and its [implementation steps](TODO.md#private-sessions).

After an interruption, a checkout lock can hold the next launch. Use `/privacy on` to open a fresh offline workspace or `/privacy off` to clear the lock. A completed export has a `.tar.age` suffix. An interrupted export may leave a `.partial` file, and pending summary text is lost on restart.

## When to prefer GLM-5.4

With `sensitive` enabled, the fourth slot expresses a **per-turn topic preference**. For a local trial, add `"sensitive"` to `router.metrics`, set `sensitive_phrases = ["synthetic quotation"]` under `[router]` and add the [topic choices and binding](PLAN.md#sensitive-work). Use a fourth model and effort ladder advertised by your current Codex provider. The local matcher uses whole phrases in the current prompt, ignoring case and whitespace differences.

| Request | Suggested route under that example policy |
| --- | --- |
| Fix a typo in the synthetic quotation in the public moderation fixture | Fourth slot with low effort |
| Investigate why the synthetic quotation is classified inconsistently | Fourth slot with the highest configured effort |
| Fix a typo in the fixture loader’s help text | Resume normal complexity routing |
| Document how to set an API key using a placeholder | Normal routing. The word “key” has no effect on model preference |

Use `/sensitive` for one prompt, or `/model sensitive [effort]` to pin the slot. Without a pinned effort, the reasoning score maps onto the chosen slot's ladder. `/auto` clears the pin and any one-shot request. Check the maximum topic score and the selection source with `/why`. If an automatic topic match is unavailable, the launcher explains its ordinary fallback. An unavailable explicit choice holds the prompt locally.

To switch to GLM-5.4, add Z.ai as a provider in Codex and use that provider ID in `models.sensitive`. Keep your ordinary provider as the Codex default. If you supply a custom model catalog, include the models for all four configured slots. Run `thinkgear codex` in strict mode for provider switches. The launcher checks the destination model and effort and verifies the checkout, approvals and sandbox before sending. [Z.ai Codex setup](https://docs.z.ai/devpack/tool/codex)

Set `env_key = "ZAI_API_KEY"` in Codex’s `[model_providers.ZAI]` table and supply that variable through your usual secret environment setup. To keep it out of tool shells, include `ZAI_API_KEY` in Codex’s `shell_environment_policy.exclude`. Use `https://api.z.ai/api/v1` with `wire_api = "responses"`. [Codex configuration reference](https://developers.openai.com/codex/config-reference/)

Under `[switching]`, `cross_provider_history = "fresh"` starts a separate conversation on Z.ai and reuses the earlier ordinary thread on return. A follow-up that appears to rely on the latest conversation is held. Use `/history fresh ZAI` and re-enter the prompt to continue with separate history, or pin an eligible slot on the current provider.

To share history, set `cross_provider_history = "fork"` before starting the session. Codex saves the threads locally so it can copy their messages, tool output and summaries. Use `/history fork ZAI` to authorize one transfer from the active branch, then enter the prompt. To return with continuity, separately authorize `/history fork openai` using your ordinary provider's actual ID. Each authorization applies to the next prompt attempt. `/why` shows the switch and `/status` shows the active provider and thread. Privacy entry clears this session and its pending authorization. [Provider changes](PLAN.md#provider-changes)

## Choose how much to automate

- **Codex launcher** controls new turns through Codex App Server. The [stock Codex hook](#observe-stock-codex) records local recommendations.
- **OpenCode with Z.ai** can route matched primary turns and tool continuations within a configured Z.ai provider. [OpenCode setup](#route-within-one-zai-provider)
- **Local rules** work without a classifier account. Opting into Jev or OpenAI Decisions sends only the fields you enable to a separate service. Codex or OpenCode still sends the coding request through its configured provider.

**Data-sharing rules apply even with both optional metrics off.** A credential or private path can restrict disclosure. It never selects GLM-5.4 on its own. Shadow mode only observes the host. Use the launcher for privacy controls.

## Adjust the policy

Edit the weights and named score vectors for `scope`, `followup` and `bootstrap`, or change `router.complexity_cuts`. Use `needs` to declare rule dependencies and `when` to gate a branch on [routing facts and dependency choices](PLAN.md#compound-rules). Run `thinkgear config validate` and `thinkgear tree` to check the edited policy. A running session uses the policy on the next ordinary prompt and holds that prompt if the file is invalid. `/why` shows the branches, weights and cuts used for the last decision.

In the [worked example](PLAN.md#score-calculation), reducing the follow-up weight from 2 to 1 changes both model and effort. The [inspection guide](PLAN.md#inspect-the-decision-tree) explains what each view records. The [implementation checklist](TODO.md) gives a quick trial for each milestone. [AGENTS.md](AGENTS.md) describes the local development workflow.
