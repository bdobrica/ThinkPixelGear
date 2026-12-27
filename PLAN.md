# ThinkPixelGear implementation plan

A developer installs ThinkPixelGear, opens a repository in Codex and sees why each real prompt received a particular model and reasoning level.

Start with [two prompts in one Codex thread](README.md#try-a-codex-session). Change one documented flag value, then investigate why configuration sometimes overrides it. The first turn should make a small diff. The second should reuse the conversation and locate the precedence rule. Enter `/why` to inspect the switch. This entire path works with local scoring, three ordinary slots and no classifier account.

Work in [checklist](TODO.md) order. The installed App Server contract and terminal spike established the dispatch paths and chose a stdio prompt loop. Complete the two-turn trial, then compare routing against a pinned baseline on a week of real work. Jev, privacy, the fourth slot, session policies and OpenCode follow that comparison.

## Install and initialize

Ship the same Go executable for manual use and the [one-line install](README.md#install). The first usable build can run from a checkout. Generate the installer once that build can complete the two-turn trial. Publishing a release is a separate action.

1. **Bundle the policy.** Embed a versioned `defaults/thinkgear.toml` using `go:embed`. A maintainer can replace this file at build time. Parse it with the runtime validator before packaging. The bundled policy must work locally without keys, a local inference runtime or agent-specific configuration changes. Never bundle user state or credentials.
2. **Install for one user.** Generate a POSIX `sh` installer per release. Map `uname` results to available OS and architecture pairs. For each binary, include its release URL and expected SHA-256 digest in the script. Download over HTTPS to a temporary file in `~/.local/bin`, verify with `sha256sum` or `shasum -a 256`, then mark executable. Stop on unsupported platforms, missing verification tools, failed downloads or a mismatch. Clean up temporary files. Define the installer function before calling it on the final line. Keep all mutations inside that function.
3. **Initialize once.** Run the verified binary’s `config init`. Use an explicit `--config` path if supplied, else `$XDG_CONFIG_HOME/thinkgear/thinkgear.toml` or `~/.config/thinkgear/thinkgear.toml`. Create the config directory with mode `0700` and the file with mode `0600` when absent. Write the complete template atomically without replacing an existing file, even on a concurrent install. Direct binary users get the same initialization on first launch. Keep `config path` and `config validate` offline.
4. **Preserve upgrades.** Replace the executable by a same-directory rename after checks succeed. Keep the existing installation usable on a staging failure. Preserve custom config byte for byte and report incompatible settings with their location. Never reset an invalid policy silently. Print the version, config path, executable path, PATH guidance if needed and the next command. No elevated privileges, profile edits, agent hooks or key prompts in the installer.

The [curl command](https://curl.se/docs/manpage.html) uses `-f` to avoid passing HTTP error pages to the shell. The installer itself is a trust decision. The embedded checksum covers the downloaded binary only. Offer the same script for inspection and a manual binary download. Exercise the release locally before documenting a live address.

On Linux amd64, build the release pair with Go 1.24 or newer. Supply the intended release version, HTTPS asset directory and a local output directory.

```sh
sh scripts/package-release.sh "$version" "$release_asset_base_url" "$output_dir"
```

The packager builds a CGO-free `thinkgear-linux-amd64`, runs its bundled policy through `config init` in staging and writes `install.sh` with the binary URL and SHA-256 digest. The installer needs `curl`, `sha256sum` or `shasum`, and the Linux file utilities including `mv -T`. It allows only HTTPS binary downloads and redirects. A failed download, verification or policy check stops before executable replacement. The output directory holds both assets for local staging or a later release.

### Installation and inspection trial

Run the release trial in a loopback-only Linux namespace with Go, Git, curl, OpenSSL and Codex CLI 0.180.0 available. For example, from the checkout with Bubblewrap and the Go module cache populated, run:

```sh
bwrap --unshare-user --unshare-net --die-with-parent \
  --ro-bind / / --tmpfs /run --dev /dev --proc /proc --bind /tmp /tmp \
  -- env GOCACHE=/tmp/thinkgear-release-go-cache GOPROXY=off PYTHONDONTWRITEBYTECODE=1 \
  python3 tests/release_install.py "$(command -v codex)"
```

The trial downloads the staged installer and binary over loopback HTTPS using the README pipeline. It checks the digest and first-use policy, then uses that installation for a README-only timeout edit and an investigation in one Codex thread. A disposable catalog contains the three ordinary slots. The built-in Codex provider points to a loopback Responses fixture that scripts the tool calls and answers. Neither a sign-in nor classifier credentials are needed. [Codex provider configuration](https://learn.chatgpt.com/docs/config-file/config-advanced)

The expected edit scores are C=0.10 and R=0.20, selecting Luna/low. The investigation adds the weight-2 follow-up to the weight-1 scope result for C=0.95 and R=0.90, selecting Astra/high. The trial recomputes both results from the saved evidence, matches the requested pair to settings readback and the actual Responses requests, and checks the corresponding watch events and offline explanations. The investigation runs the CLI with and without its config file to verify the override.

The release trial covers default, XDG and explicit policy paths and verifies that two concurrent installers publish one complete default policy. It checks that a checksum mismatch and a transfer interrupted before the advertised length preserve the previous executable, edited policy and decision records. It also checks that a blocked synthetic credential reaches neither the coding fixture nor inspection output and that inspection omits the original prompts and a tool-output marker. The [watch recovery trial](#inspect-the-decision-tree) covers two active sessions and a full history directory. The [combined adapter check](#combined-adapter-check) verifies private-marker redaction.

## First working session

Build one Go executable with a `thinkgear codex` command. Use the installed `codex app-server --stdio` as a child, exchange newline-delimited JSON-RPC and render the conversation in ThinkPixelGear’s prompt loop. Keep the agent’s sign-in and approval flow and bind one local submission to one routing decision. The first session targets text, streaming, approvals and cancellation. Attachments, resume and broader terminal parity follow as separate work. There is no listener or permanent service. Aim for a CGO-free build. Codex and Git remain external programs.

The [GEAR-050 spike](TODO.md#first-codex-session) used Codex CLI 0.180.0, a temporary Codex home and a local Responses fixture. The authenticated loopback relay between `codex --remote` and `codex app-server --listen ws://127.0.0.1:<port>` forwarded a command approval. Canceling it in the stock terminal produced an interrupted `turn/completed` on the user thread. The terminal sent Default and Plan presets that took precedence when the relay rewrote only the top-level `model` and `effort`. It also started a separate auxiliary turn. A direct stdio client sent the requested pair, declined an approval and observed completion on the same turn. Stdio gives the launcher control of admission and keeps user presets out of the first implementation. The stock UI retains richer rendering and native approval interaction. Its WebSocket transport is experimental, and a production relay would also have to identify auxiliary requests and resolve preset conflicts without weakening the user’s settings. [Codex App Server guide](https://learn.chatgpt.com/docs/app-server)

1. **Connect.** Load the user policy and check the start mode and repository restrictions before launching the host. For `--private`, initialize only the [local profile](#privacy-mode). Send `initialize`, then `initialized`. Page through `model/list`. Match ordinary bindings against supported models and efforts. Ask only about missing choices. Never query a disabled destination. Open one thread in the current directory, retain its ID and accept text while it is idle. Give the launcher exclusive control over submissions.
2. **Admit.** Recognize local controls before scoring. `/status`, `/why`, `/help`, `/exit` and a supported `/resume` are controls. A command that produces a real user prompt should route once. Use the host’s event type where available. Never classify tool results, retries, titles, compactions, agent-generated prompts or model changes as new user turns. Wait for the active turn to finish before accepting the next one.
3. **Check privacy, then collect context.** Apply [data-sharing rules](#data-privacy) before any outside call, including a model catalog refresh. Only evaluate an optional metric when enabled. If privacy applies, use only the private route. Take a small snapshot of the current task, repo and authorized models. An empty directory, unavailable Git and missing telemetry are ordinary inputs. Keep the original prompt separate from the facts used for scoring.
4. **Decide.** Evaluate local rules for scope and follow-up, combine their scores and apply constraints. Build one [decision record](#inspect-the-decision-tree). Print its ID, slot, requested model, effort and one decisive reason to the UI. Allow a hold or cancellation before submission. Never prepend routing instructions to the coding request.
5. **Apply.** Compare provider, model and effort against the host’s current settings where the installed build exposes them. Follow the [Codex contract](#codex-dispatch). For a [provider change](#provider-changes), choose the thread before setting the model. The turn fields only select a model and effort within a provider. Bind the decision to one local submission ID, then record the returned turn ID. Keep the choice fixed through the tool loop. Never change privacy boundaries in the middle of a tool call.
6. **Observe.** Stream the answer, surface approval requests to the user and handle cancellation. Wait for `turn/completed`. For ordinary sessions attach reported usage, any model reroute and the outcome separately to the same decision ID. A completed turn can still leave the user’s problem unsolved.

The line-oriented prompt loop checks the checkout before catalog lookup and shares the input reader with slot setup. After disclosure checks it gathers bounded checkout facts and evaluates the configured rule graph using the local rubrics in Go. It keeps coarse task state from prior turns and the last decision in memory. A held prompt leaves task state alone. An interrupted or failed turn clears the carried known step. A completed turn leaves task resolution based on the user's wording. Starting a private hold clears task state, local specification evidence and the last decision and closes the ordinary host. `thinkgear tree` displays the same graph offline with bindings from the user policy or bundled defaults.

The first eligible prompt opens an ephemeral thread with the host's approval and sandbox settings by default. Each admitted prompt sends one `turn/start`. ThinkPixelGear uses the thread ID and returned turn ID to match streaming events, approval requests, usage and reroute notifications, and `turn/completed`. It offers one-time reviews for command and file changes and turn-scoped permission grants. Ctrl+C or `/cancel` at an approval calls `turn/interrupt`. A lost connection ends the session with delivery or outcome unknown. `/why` expands the decision ID into its recorded rule path, scores, settings evidence and terminal outcome. It shows the latest reported input, cached input and output token counts and the destination of any reported reroute. Missing values appear as `unknown`.

### Codex dispatch

| Situation | Action |
| --- | --- |
| Standard per-turn selection (documented path) | Offer an explicit single-request mode within the active provider. Resolve and validate locally, then include `model` and `effort` in the same `turn/start` as the input. Codex makes that pair the thread’s default for later turns, so recompute on every prompt. This path has no separate pre-submit acknowledgment. If the user requires readback, keep the prompt local. |
| The installed build supports a settings update and readback | Set `capabilities.experimentalApi` at initialization. Call `thread/read` with `includeTurns: false` to confirm the idle thread, provider, model and effort. Use `thread/settings/update` for a changed model or effort, then reread. On mismatch, hold the unsent prompt. On match, send one `turn/start` with that pair and the original input. |
| Settings already match | Skip the update. Bind the chosen pair to the new turn. Always recompute on the next prompt because settings can persist. |
| Settings update reply times out | Read back the same idle thread once. Proceed only if it confirms the requested pair. Ignore a late update reply by its request ID. |
| An active turn, foreign owner or conflicting collaboration preset is present | Wait for idle or report the conflict. A `turn/steer` message joins existing work. The launcher owns the stdio connection, opens its own threads and holds input if a host reports a preset. A preset can take precedence over top-level model and effort. |
| Cancellation before submission | Keep the prompt local and retain the prior active branch. The next prompt starts with a new decision and verifies any settings that persisted. |
| Turn acknowledgment or connection is lost after submission | End the session with delivery or outcome unknown. A terminal event alone cannot bind a turn to a missing request acknowledgment. Never automatically send a second copy, including after an apparent model error. |

A settings acknowledgment confirms configuration. A service can still reroute a request. Keep **requested**, **configured** and **observed** distinct, using `unknown` when evidence is missing. Without readback, **observed** carries the weight: subscribe to `model/rerouted` and `thread/tokenUsage/updated` from the first turn and record **configured** as `unknown` when the host never confirmed it. An idle settings update and a send are two operations. Keep one writer, recheck after interruptions and never treat them as an atomic security guarantee.

Generate the installed schema with `codex app-server generate-json-schema --experimental --out <temporary-directory>`. On Codex CLI 0.180.0, `thread/settings/update` accepts `threadId`, `model` and `effort` and returns an empty object. With `includeTurns: false`, `thread/read` returns the thread ID, provider, status and nullable `thread.model` and `thread.reasoningEffort`. A local stdio probe verified model and effort readback, an effort-only update and `thread/start` with `ephemeral: true`. The latter controls persistence and grants no privacy guarantee. The generated schema exposes `tokenUsage.last.cachedInputTokens` in `thread/tokenUsage/updated`. Check the installed contract again before relying on experimental methods on other builds. The [App Server guide](https://learn.chatgpt.com/docs/app-server) documents per-turn selection. The [turn contract](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/turn.rs) describes preset precedence.

## Model settings

Use a trusted user config outside the repository. A repository may supply evidence but cannot enable networking, change endpoints or bind a model. The first two TOML blocks together describe the bundled policy. Use [Jev](#decision-services) with those two metrics directly. Add [sensitive](#sensitive-work) and [privacy](#privacy-mode) independently. Use [catalog IDs](https://learn.chatgpt.com/docs/models) appropriate to the release. Codex CLI 0.180.0 advertised the IDs below and `gpt-6.3-astra`. At startup, choose a replacement for any unavailable ordinary model or effort. ThinkPixelGear saves the choices together once all three slots resolve. A user can reuse a model across ordinary slots. OpenCode has separate provider and variant bindings.

```toml
schema_version = 1

[router]
metrics = ["complexity", "reasoning"]
decision_provider = "local"
default_slot = "medium"
complexity_cuts = [0.33, 0.66]
decision_timeout_ms = 1000

[inspection]
history_turns = 100

[sharing]
protected_paths = ["**/.env*", "**/secrets/**", "**/*.pem"]

[escalation]
failed_attempts = 2
minimum_complexity = 0.75
minimum_reasoning = 0.80
corrections = 2
correction_reasoning = 0.75
active_hours = 6
active_reasoning = 0.70
decay_per_progress = 1

[switching]
minimum_cached_tokens = 16000
downgrade_margin = 0.15
cross_provider_history = "fresh"

[models.low]
provider = "openai"
id = "gpt-6-luna"
reasoning_levels = ["low", "medium", "high"]
default_reasoning = "medium"

[models.medium]
provider = "openai"
id = "gpt-6.2-sol"
reasoning_levels = ["low", "medium", "high"]
default_reasoning = "medium"

[models.high]
provider = "openai"
id = "gpt-6.2-astra"
reasoning_levels = ["low", "medium", "high"]
default_reasoning = "medium"
```

Complexity and reasoning are the only required metrics. An omitted `metrics` has that same default. Treat the list as a set. Reject duplicates, unknown names and missing core metrics. For a disabled optional metric, skip its extra questions, model lookup, credentials and capability checks. Leave it absent from scores. Never convert an explicit unavailable mode into an ordinary submission.

Order reasoning levels from least to most effort. The bundled policy restricts each slot to three levels as the starting policy to test. A binding may use any count and native names from the catalog, including a single fixed option. Codex CLI 0.180.0 advertised `low, medium, high, xhigh, max, ultra` for the three ordinary models and `persistent` for `gpt-6.3-astra`, with defaults that differ per model, so always set effort explicitly rather than relying on the model default. An empty list means omit the control only when the host can reliably use its native default. Validate each level and the default against the catalog. Check tools, input types and usable context size before switching. Never manufacture a missing variant. A catalog entry alone cannot prove entitlement. Widen a ladder only after [re-anchoring the rubric vectors](#score-calculation) and checking the result in the [early comparison](#evidence-and-evaluation).

## Compound rules

Scope, follow-up and bootstrap use built-in local rubrics with weights and named vectors from TOML. A custom rule list requires scope, follow-up and their ordinary choice labels. Include bootstrap to use its rubric. An omitted rule list or omitted complexity cuts use the bundled values. `thinkgear config validate` checks the same policy offline without writing the file. The launcher checks edits before each ordinary prompt and holds input if the policy is invalid. A missing optional metric cannot prevent a base rule from running. A `configured` rule uses the selected decision service when enabled and eligible. A `local` rule always uses its built-in rubric.

Each named choice contributes a vector in **complexity, reasoning** order. Complexity measures capability and reasoning measures effort. Confidence describes the reliability of a judgment and stays separate. This block continues the preceding TOML.

```toml
[[rules]]
id = "scope"
evaluator = "configured"
inputs = ["prompt_summary", "repo_profile", "task_state"]
question = "What kind of change or investigation is required?"
weight = 1.0
[rules.choices]
one_known_edit = [0.10, 0.20]
specified_implementation = [0.50, 0.60]
open_investigation = [0.95, 0.90]
unclear = [0.50, 0.50]

[[rules]]
id = "followup"
evaluator = "configured"
when = "task.same_task && task.has_prior_turn"
inputs = ["prompt_summary", "repo_profile", "task_state"]
question = "Is the next step a known fix or an investigation?"
weight = 2.0
[rules.choices]
known_fix = [0.10, 0.20]
investigation = [0.95, 0.90]
unclear = [0.50, 0.50]

[[rules]]
id = "bootstrap"
evaluator = "configured"
needs = ["scope"]
when = "repo.is_new && scope.choice != 'one_known_edit'"
inputs = ["prompt_summary", "specification_summary"]
question = "Does the available plan settle the design and name the next testable change?"
weight = 2.0
[rules.choices]
actionable = [0.50, 0.60]
design_missing = [0.95, 0.90]
```

The first two questions can run together on a follow-up. Missing history at startup makes `followup` ineligible. The bootstrap question waits for scope and uses the winning label to choose its branch. Treat a plan-only checkout as new. If scope is unclear, evaluate the plan when available.

The evaluator visits each rule after its declared `needs`. Validation checks references, required inputs, types and cycles before activation. Omitted `needs`, `when` or `inputs` use the built-in defaults for that rubric. Set `when = "true"` for an unconditional branch or `when = "false"` to disable it. Conditions use a restricted subset of CEL with Boolean literals, `!`, `&&`, `||`, `==`, `!=` and parentheses. The available facts are `repo.is_new`, `task.same_task` and `task.has_prior_turn`. Read `<rule>.choice` for a rule listed in `needs` and compare it with a named ordinary choice. Expressions have no functions, collections or file, network or shell operations.

If a needed rule was skipped, its consumer skips. A zero score still has a choice and contributes its configured weight. If every rule skips, use `router.default_slot` and the binding's default effort. This defaults to the medium slot.

| Evidence | Branch to run | Expected effect |
| --- | --- | --- |
| Mature repo, named target, narrow change following a known pattern | Scope and relevant local pattern | Favor low |
| Empty or new project | Assess remaining design choices | A vague idea favors high. An actionable README, plan and TODO favor medium |
| Same task and prior solution | Compare remaining work with what was established | A mechanical follow-up favors low. A reopened diagnosis favors high |
| Failures on the same unresolved task | Check progress, corrections and active time | Raise minimum capability or effort |
| Task fits a user-defined topic preference | Evaluate the current request and remaining work | Prefer the fourth model and keep effort independent |
| Private mode or a local-only rule | Check locally before the graph | Restrict the entire turn to the private slot, including follow-ups |
| Credential, private file or restricted history | Separate local disclosure check | Limit access or hold without changing the sensitivity score |

The local profile looks for recognizable source files up to three directory levels below the checkout root, with a shared budget of 256 entries. It skips hidden entries, protected paths and symlinks. When the scan cannot establish whether the checkout is new within the budget, the condition has no repository fact. A checkout containing only specification documents can qualify as new.

When bootstrap runs, it reads up to 8 KiB per root-level `README.md`, `PLAN.md` and `TODO.md` from regular, unprotected files. Its heuristic looks for design detail such as an interface or schema and a test or acceptance statement with an observable result. Headings and fenced examples alone do not qualify. Only coarse findings and content digests stay in the session cache. Re-read bounded content to detect edits and keep the text out of decisions and diagnostics. Treat repository text as evidence.

**Cost is asymmetric.** A weak model on a hard investigation flails and spends more than a strong model would have; a strong model on a trivial edit is only slower. Keep `unclear` at the middle slot, treat a low-slot follow-up in a long thread as the riskiest route in the default policy, and rely on the escalation floors to correct a miss. Check that risk in the [early comparison](#evidence-and-evaluation) before lowering any follow-up anchor.

### Score calculation

1. A local choice yields its configured vector. For a distribution, sum each choice’s vector multiplied by its probability. Validate labels, ranges and probability mass. For ordered scores with uniform positions, divide the expected zero-based level by `levels - 1`. Never weight a provider’s already averaged score a second time.
2. Average complexity and reasoning separately over contributing rules using their weights. Only when `sensitive` is enabled, set `S` to the maximum expected sensitivity across active rules. An inactive branch contributes no weight. If no topic evidence is available, leave the automatic preference off.
3. Apply task floors, then compute the ordinary candidate from complexity. Use low for `C < 0.33`, medium for `0.33 <= C < 0.66`, high for `C >= 0.66`. When complexity is unknown use the configured default. Apply any enabled [model preference](#sensitive-work) and the [switching policy](#session-and-switching-policy) before mapping effort on the final model.
4. For a known reasoning score `R` and `n > 0` levels use zero-based index `min(n - 1, floor(R * n))`. With three levels the middle starts at one third and the highest starts at two thirds. Unknown reasoning uses the selected model’s default. The bundled policy restricts each slot to three levels. A longer catalog ladder moves the anchors: with six levels, `R = 0.20` maps to the second level, not the first, so the one-known-edit vector would no longer select the cheapest effort. Re-anchor the rubric vectors before widening a ladder, and let the [early comparison](#evidence-and-evaluation) decide whether to.

**Worked example.** Suppose scope assigns 75% to one known edit and 25% to specified implementation. Its vector is `(0.20, 0.30)`. In an established repository, a follow-up classified as investigation contributes `(0.95, 0.90)` with weight 2. That gives `C = (0.20 + 2 × 0.95) / 3 = 0.70` and `R = (0.30 + 2 × 0.90) / 3 = 0.70`. Select Astra at high effort. Change the second choice to known fix and the result becomes Luna at low effort.

**Tune one weight.** Keep the investigation evidence fixed and reduce the follow-up weight from 2 to 1. Complexity drops to `(0.20 + 0.95) / 2 = 0.575` and reasoning to `(0.30 + 0.90) / 2 = 0.60`. That selects Sol at medium effort. The original explanation must still show Astra. The offline replay shows the change without another model call.

## Inspect the decision tree

Make inspection part of the scoring path from the first working turn. Compile each validated policy revision into one graph. Pin a revision for the duration of a turn. Apply a valid edit at the next idle boundary. Report invalid edits and hold the next submission until corrected. Both execution and display use the same node IDs, edges, predicates, weights, cuts and model bindings. The terminal can display a tree with references to shared nodes. Evaluate each node at most once. Create one decision per user turn, even when the host runs many tools.

For the [README example](README.md#inspect-a-decision), this is the path through the default rules. The two active nodes reach the same judgment independently. A skipped branch contributes no weight.

```mermaid
flowchart TD
    A["t42 · Established repository"] --> B["scope · Open investigation"]
    A --> C{"Same task with prior turn?"}
    B --> D{"New project with design work?"}
    D -->|No| E["bootstrap · Skipped"]
    C -->|Yes| F["followup · Investigation"]
    B -->|"Weight 1"| G["Complexity 0.95 · Reasoning 0.90"]
    F -->|"Weight 2"| G
    G --> H["High slot · High effort"]
    H --> I["Request Astra · Check host evidence"]
```

| View | What it answers |
| --- | --- |
| `thinkgear tree` | Which rules *could* run now? Show the validated policy offline without starting the agent or evaluating a prompt. Include dependencies, conditions, possible choices, score vectors, weights, thresholds and eligible bindings. Show disabled optional features separately. |
| Inline status and `/why` | Why this selection? Print a short decision ID and decisive reason before dispatch. Expand the most recent turn in memory. Keep the text out of model context. |
| `thinkgear explain --last` or `thinkgear explain <decision-id>` | What actually happened? Overlay the recorded path on its original policy snapshot. Show taken and skipped branches, evidence, arithmetic, fallback and final host observations. Never rerun a classifier. |
| `thinkgear watch` | Follow new decisions for this checkout. Show the selection and host confirmation when Codex acknowledges a turn, then the completion or unknown outcome under the same decision ID. Label stock hook and OpenCode shadow recommendations. |

**Record the evidence as it happens.** Each node records the result of its condition, dependency IDs, evaluator actually used, label or validated distribution, contribution before and after weighting, elapsed time and a reason for skips, missing evidence or fallback. Record the denominator, thresholds crossed, floors, cache effect, optional override and effort mapping. Show requested, configured and observed values separately. Keep unknowns explicit. Use the same event for text and structured views. Show the recorded calculations without asking a model to explain them.

**Preserve the original decision.** Version the event schema. Give each ordinary decision a stable local ID, policy hash and a compact snapshot of the safe graph structure and numeric parameters. Keep only allowlisted identifiers, normalized condition results and reason codes. Omit prompts, explanations from providers, files, raw predicates containing user text and credentials. If policy edits change the graph, show the recorded version and label the mismatch. Use `replay` for an explicit comparison. Never silently substitute the current tree.

**Keep observation local.** Save one decision record after each ordinary turn submission attempt and one shadow recommendation per observed stock Codex prompt in owner-only JSONL under `$XDG_STATE_HOME/thinkgear/history` or `~/.local/state/thinkgear/history`. Keep launcher decisions held before submission in memory. Eligible ordinary holds contribute only a reason code to [evaluation](#saved-evidence). Keep the journal outside the checkout. The default retention is 100 records per checkout, with a configurable range from 0 to 1000. Apply retention at each save. Scope `--last` to the current checkout and show the session in the saved explanation. Use the full decision ID when short IDs appear in multiple sessions. `thinkgear history clear` deletes the current checkout's journal, live updates and saved hold codes.

Watch polls the journal and a separate owner-only file of recent acknowledged starts. Both use the same per-checkout retention limit. The start stores the safe selection and any verified settings readback. The journal adds terminal status and any reported reroute. The viewer reads without taking the launcher’s writer lock or sending replies. It can recover missed starts from retained final records, and a lost acknowledgment yields delivery unknown. If storage fails, keep `/why` in memory and report the gap. Observation cannot trigger resubmission.

Run `python3 tests/watch_workflow.py /path/to/thinkgear /path/to/codex` in a loopback-only Linux network namespace. The fixture holds a tool continuation open while watch reads the selection and confirmation, then pauses the text watcher while the launcher finishes and submits a second prompt. It compares rule IDs, cutoffs, the selection override and a skipped reason across the views and checks single-request acknowledgments, history disabled and redaction. It also holds open two turns in separate Codex sessions sharing a checkout and kills one viewer after both acknowledgments. Each original prompt reaches the fixture once, the surviving viewer reports both completions, and the full decision IDs resolve to the correct saved turns.

To include the history capacity check, mount an empty 1 MiB tmpfs for the trial:

```sh
bwrap --unshare-user --unshare-net --die-with-parent \
  --ro-bind / / --tmpfs /run --dev /dev --proc /proc --bind /tmp /tmp \
  --size 1048576 --tmpfs /run/history-test \
  -- env PYTHONDONTWRITEBYTECODE=1 python3 tests/watch_workflow.py \
  "$(command -v thinkgear)" "$(command -v codex)" --history-volume /run/history-test
```

The fixture fills only the disposable mount. It verifies a disk-full diagnostic, a completed turn with an in-memory `/why`, unchanged earlier records and successful saves after space is freed.

Use `--json` on `tree`, `explain` and `watch`. The current `version` is 1. `tree` exports the compiled `policy` and its eligible bindings. `explain` exports the original `policy`, recorded `steps`, scores and dispatch evidence, and reports whether the current policy differs. With `watch --json`, stdout carries one object per line. Each event carries a `decision_id`. A `selection` contains the requested pair and selection source. A `host_confirmation` contains the acknowledged turn ID and any separate settings readback. A `completion`, `outcome` or `shadow_recommendation` carries a `decision` with the same evidence as `explain`. Missing settings readback in a confirmation appears as `configured: null`. Use `--mermaid` on `tree` and `explain` for flowcharts with escaped labels.

All exports use the same redaction. With `history_turns = 0` disable recording and streaming, retain `/why` in memory and offer deletion of existing history. For private work show only a volatile local mode indicator and the permitted destination in the launcher. No IDs, history, exports or watch events for private turns.

## Sensitive work

Add `"sensitive"` to `router.metrics` to enable a fourth destination for topics where the user prefers a different model. Set `sensitive_at = 0.70` under `[router]` or accept that default. Configure a binding advertised by the destination Codex provider. The binding below illustrates GLM-5.4. Use the actual provider ID and available levels from [Z.ai’s Codex setup](https://docs.z.ai/devpack/tool/codex). Hosted [content policies](https://docs.z.ai/api-reference/api-code) and agent permissions still apply.

This is the most machinery for the narrowest need: the third coordinate, threshold, one-shot and pin commands and the cross-provider history policy exist to serve it. It costs nothing while disabled and no earlier milestone depends on it. The [early comparison](#evidence-and-evaluation) decides whether the ordinary path is worth extending this way.

```toml
[models.sensitive]
provider = "ZAI"
id = "glm-5.4"
reasoning_levels = ["low", "high", "max"]
default_reasoning = "max"
```

With this metric enabled, a rule may add a third coordinate, sensitivity. Two-value choices still work and imply zero topic preference. For a local trial, add `sensitive_phrases = ["synthetic quotation"]` to `[router]` and the topic variants below to the corresponding `[rules.choices]` tables. The local evaluator matches configured phrases in the current prompt after disclosure checks. It ignores case and collapses whitespace. If a phrase matches and an active rule has a variant for its chosen ordinary label, the variant supplies the score vector. Rule dependencies keep using the ordinary label. With no matching variant, the rule uses its ordinary vector. `tree` shows the available vectors and cutoff. `/why` records the maximum from active topic choices and the selected route. Both keep the matched text out of inspection output.

| Rule | Ordinary choice | Topic variant | Complexity, reasoning, sensitivity |
| --- | --- | --- | --- |
| `scope` | `one_known_edit` | `quoted_fixture_edit` | `[0.10, 0.20, 1.00]` |
| `scope` | `open_investigation` | `quoted_fixture_investigation` | `[0.95, 0.90, 1.00]` |
| `followup` | `known_fix` | `quoted_known_fix` | `[0.10, 0.20, 1.00]` |
| `followup` | `investigation` | `quoted_investigation` | `[0.95, 0.90, 1.00]` |

For the [worked example](#score-calculation), a future distribution of 80% quoted investigation and 20% ordinary investigation preserves both 0.70 scores and gives `S = 0.80`. It selects the fourth slot at max effort with the example ladder. A quoted fixture edit alone gets low effort. When the metric is off, omit the topic variants and retain the first two coordinates of ordinary choices. Each base rule still requires its ordinary choices. Disabling the metric preserves the stored vectors and binding.

The following decision order includes both optional features. Without them the ordinary path goes straight from local disclosure checks to complexity and reasoning.

```mermaid
flowchart TD
    P{"Private mode required?"} -->|Yes| L{"Local profile verified?"}
    L -->|No| Q["Hold locally"]
    L -->|Yes| R["Run in private session"]
    P -->|No| A["Score permitted inputs"]
    A --> B{"Explicit selection?"}
    B -->|Yes| C["Use one-shot choice or pin"]
    B -->|No| D{"Topic enabled and threshold met?"}
    D -->|Yes| E["Prefer fourth slot"]
    D -->|No| F["Select by complexity and cache"]
    C --> G{"Destination available and allowed?"}
    E --> G
    F --> G
    G -->|Yes| H["Choose supported effort and thread"]
    G -->|No| I["Apply fallback policy"]
    H --> J["Verify and submit once"]
```

- **Automatic choice.** With this metric enabled outside private mode, when `S >= sensitive_at` (initially 0.70), prefer the fourth slot regardless of complexity or cache. Reevaluate the next turn. A routine follow-up can go straight back to Luna. Model history, elapsed time, API keys and provider errors never raise `S` on their own.
- **Manual choice.** In the launcher, `/sensitive` selects this slot for the next attempted prompt. Local controls do not consume it. `/model <slot> [effort]` pins a choice until changed or the logical session ends. An explicit effort must appear in the model's catalog. By default the reasoning score maps onto the pinned slot's ladder. A one-shot selection takes priority over a pin. `/auto` clears both. In private mode decline remote selections without queuing them. Treat `/model private` as entry into the full privacy mode. Only the privacy exit controls may end it. No command modifies the user’s prompt.
- **Unavailable binding.** If the automatic fourth-slot choice is missing or unsupported, display the reason and use the eligible ordinary candidate, subject to all data and access limits. For an explicit request, keep input local and explain the missing binding. If no permitted route exists, hold. A provider refusal after dispatch ends that attempt. Never automatically resubmit it to a different provider.

## Provider changes

Set `switching.cross_provider_history` to `fresh` or `fork`. Both policies apply only to non-private work in strict dispatch mode. Same-provider model switches use the active thread. Before a cross-provider send, the launcher checks the destination catalog with `model/list`.

| Codex policy | How to continue |
| --- | --- |
| `fresh` (default) | Start an empty thread with the target provider and pair. It is ephemeral unless the launcher is saving the session. Reuse an independent thread on a return to its provider when the settings can be verified. A follow-up with a same-task cue is held until the user chooses the existing provider or confirms separate history with `/history fresh <provider>`. |
| `fork` (opt-in) | Start the session with the fourth slot configured and this policy enabled so Codex saves the ordinary threads. Before each transfer, use `/history fork <provider>` to allow the next prompt to share the active conversation with that destination. Fork through the latest terminal turn, then route from the verified child. Returning requires its own authorization and fork from the latest branch. |

The [Codex App Server contract](https://learn.chatgpt.com/docs/app-server) ties a thread to its provider. ThinkPixelGear uses `thread/start` or `thread/fork` with the target provider, checkout, model and effort. It keeps the original host configuration and verifies the effective approvals, sandbox, workspace and execution environment before submission. It verifies the returned provider and branch and reads back the model and effort. Codex CLI 0.180.0 requires a saved source for `thread/fork`. The two branches use local thread metadata for routing and have separate cache histories.

Fork authorization covers the active branch's messages, tool output and summaries through its latest turn. The grant is bound to the source and destination, consumed by the next prompt attempt and cleared on privacy entry. A failed preflight holds the prompt. Switching never replays input after submission. The launcher disables Codex cross-session memory use and generation on threads it opens for provider switching. Separate threads can read the shared checkout under the same permissions.

## Privacy mode

Add `"privacy"` to `router.metrics` independently of `"sensitive"`. Append the following settings and set `models.private.id` to an installed, tool-capable model during setup. An empty list of levels requests native effort. Supply supported levels and a default when available.

```toml
[models.private]
provider = "ollama"
# Set id from the installed local catalog.
reasoning_levels = []

[privacy]
on_exit = "reset"
# Set archive_recipient to a native age public recipient.
# ollama_models defaults to the user's ~/.ollama/models.
```

Privacy answers “Where may this work run?” Evaluate this local yes-or-no condition before the first network call. Never include it in a weighted score. The launcher owns the mode across turns, tool calls and retries. Privacy stays on until an explicit exit succeeds. A `sensitive` topic can still be private. When both apply, only the local destination is eligible. Local rules may choose its reasoning effort. No score, cache hit, pin, classifier or retry may choose a remote destination.

### Enter and work locally

The first profile targets Linux with unprivileged Bubblewrap namespaces, a trusted Ollama installation with Responses support, the Codex CLI, and age. Configure `privacy.archive_recipient` with a native age public recipient. The ordinary agent must have no access to the matching identity. Run `thinkgear doctor` before using the profile. It probes a new loopback-only namespace, the local tool executables, the archive recipient, and Ollama's installed model metadata. No configured host endpoint is reused.

1. **Enter before disclosure.** Support `thinkgear codex --private` at startup and `/privacy on` while idle. A user-configured local-only project or input rule may also require entry. Accept these controls in the launcher before passing a prompt to the host. Wait for or cancel outstanding work and confirm completion. Never forward a queued prompt across a change of mode. Stop the previous host and clear ordinary pins and task state. Display `PRIVATE`, the provider, model and working directory only after verification.
2. **Verify the destination.** Use an installed model from a dedicated local profile. [Codex supports Ollama and LM Studio](https://learn.chatgpt.com/docs/config-file/config-advanced). Loopback alone proves little because a local server can forward to a cloud backend. For [Ollama](https://docs.ollama.com/faq), verify a local model and local-only mode, such as `OLLAMA_NO_CLOUD=1` on the server. No automatic downloads or remote fallbacks. If the model or isolation is unavailable, keep the prompt local and explain why.
3. **Isolate the conversation.** Start a separate Codex process with private state and a fresh `thread/start` with `ephemeral` set to `true` when supported. Verify the provider, model and permissions. Disable memory read and generation, saved input history and prompt telemetry through the [host configuration](https://learn.chatgpt.com/docs/config-file/config-reference). Never seed it from a previous transcript. Keep all private turns in that conversation until exit.
4. **Cover every request.** Run inference, any judging, titles, compaction, summaries, subagents and tools locally or disable the feature. Disable Jev, OpenAI Decisions, external search, remote MCP, status uploads and networked hooks. Exclude cloud credentials. Restrict outbound access for the host, model runtime and tools to required local services. Do not claim private mode if the adapter cannot enforce this. Keep ThinkPixelGear’s per-turn state in memory and exclude it from JSONL, replay, analytics and error reports.
5. **Keep the files separate.** Use an isolated local copy of the necessary project files for writing. Keep private logs, outputs, generated files and instructions outside the ordinary agent’s readable paths. A linked worktree alone may share Git metadata. Preserve the user’s changes for local review. Never copy changes back automatically. The user can choose specific reviewed changes later.

For the first trial, run a preloaded model, Codex and its tools inside one offline environment with only loopback allowed. Give it its own home, temporary files and project copy. Keep the ordinary host outside that environment with no access to its storage. Verify a local tool succeeds while a harmless external request is blocked. A model setting or tool sandbox alone cannot cover all these processes.

Before entry, store a content-free lock in trusted local launcher state for this project. Check it before starting a host. After a crash or incomplete exit, require a fresh private start or an explicit reset. Never restore buffered prompts or drafts. Clear the lock only after a successful exit.

### Exit and start fresh

| Action | Behavior |
| --- | --- |
| `/privacy off` | Reset by default. Close the private execution context and start a new ordinary session on the next prompt with no carried conversation. Do not send a summary or make a model call just to exit. |
| `/privacy off --summary` | Draft a short note inside the local context. Show it for editing before any release. Carry only the reviewed text into a new session, under the conditions below. |
| Local model failure, unsafe destination or uncertain transition | Stay private or hold. A user may still exit by reset without asking the local model to summarize. Never retry a private request in ordinary mode. |

Stop new input, settle active tools and background tasks, invalidate queued messages and reject late events from the old session. For an explicit summary request, prepare the draft locally before shutdown. Close the private host. Clear conversation references, model pins, score traces, cached-token observations, prior summaries and task state. The pending draft is the only permitted exception. Restore the ordinary checkout only if it cannot expose private files. Recheck local-only rules. If a rule still requires privacy, report the reason and withhold ordinary dispatch.

Use a new logical session and a new native thread ID. Ignore the ordinary `cross_provider_history` policy even when it says `fork`. Never resume the old ordinary thread automatically. Do not use [Codex forks](https://learn.chatgpt.com/docs/app-server), transcript trimming or [OpenCode compaction](https://opencode.ai/docs/compaction/) for sanitization. A fork copies history and compaction can retain exact recent text. Reset controls what the next session receives. It does not erase existing logs, artifacts or earlier disclosures.

The offline runtime stops Codex, Ollama and remaining tools before encrypting the project copy to the configured age recipient. Share only the encrypted artifact with the ordinary filesystem. A successful export and shutdown precede lock clearance. Keep the decryption identity in the private review environment.

### Optional summary

Keep this feature separate from the reset path. The local model may propose a plain-language objective, non-identifying result and next step. Omit raw logs, code excerpts, credentials, personal details, unique identifiers, absolute paths and tool arguments. Treat the draft as untrusted text. Run local disclosure checks again after editing. Review matters because a summary can still reveal private facts.

Hold the pending draft in launcher memory only. At the next eligible user turn, resolve the destination locally without a remote classifier. Show the exact note, provider and model. Allow edit, discard or explicit approval. If approved, attach the note once as a separate user-visible context item alongside the unchanged new prompt. In Codex this can be a labeled text item in the new `turn/start` input array. Drop the local copy on submission, even if delivery is uncertain. Never send the note to a classifier or insert it directly into a tool’s arguments. If the destination changes, recheck and obtain fresh approval. Discard the pending note on cancellation, failure, restart or reentry into private mode. If the draft fails or the user declines it, offer a clean reset. Never substitute raw messages.

“One use” describes ThinkPixelGear’s delivery. An approved note may remain in the receiving thread and affect later tool calls. Approval covers that destination only. Keep the note out of later classifier inputs and require fresh consent before sharing that thread with another provider. Use reset to carry no conversation forward. If an adapter cannot distinguish pending, approved and submitted notes, support reset alone.

## Data privacy

The prompt loop checks credential-shaped text and matches exact pasted decision credential values from the launcher environment. It checks named paths, `@path` references and resolved symlink targets against `sharing.protected_paths`. Relative globs apply within the checkout and `**` spans path segments. An omitted list uses the bundled patterns. These checks use path metadata and display a fixed reason for each hold. Codex enforces its own tool sandbox. `--private` and a protected checkout skip catalog lookup. A session-local private request holds ordinary input until `/privacy off`.

Enforce baseline disclosure checks even when both optional metrics are disabled. Check the repository, resolved paths, attachments and proposed outgoing fields before remote classification and coding dispatch. Honor every active privacy lock even after a config edit. A local-only requirement or explicit private request without a usable private route must remain unsent. Keep credentials and disallowed content out of decision requests and local diagnostics. A private path can limit the eligible destinations. It does not add to `S`. Equally, a high `S` grants no extra access to files, tools or history.

Outside private mode, if only classifier sharing is restricted, use local judgments. If coding disclosure is disallowed or cannot be established, the launcher must withhold the input. Preserve actual history restrictions across resume, fork, compaction and tool results. The fourth slot itself creates no persistent privacy state. Shadow mode cannot enforce a host’s data boundaries.

## Decision services

Local rules are the default. Jev is the first remote option. OpenAI Decisions is an independent alternative. Both work with complexity and reasoning alone. Use one configured service per decision, including follow-ups. Private mode bypasses both, regardless of provider settings.

### Credentials and activation

The Jev evaluator requires explicit TOML field approval in a user config outside the checkout. An unset `JEV_BASE_URL` selects direct TypeSafe. Only the documented HTTPS origin and decision URL select the hosted gateway. Requests use the selected service's key. A redirect ends the request. ThinkPixelGear reads the endpoint selection from its process environment. [Hosted Jev access](https://jevtypesafeai.com/get-jev)

1. **Save a key.** `thinkgear auth set jev` and `thinkgear auth set openai` read from a terminal with echo disabled and store or replace an entry using Linux Secret Service through `secret-tool`. Jev has separate entries for direct TypeSafe and the hosted gateway. With no available store, supply a process environment override.
2. **Choose the service.** `thinkgear decisions use jev` and `thinkgear decisions use openai` check for a usable key source, show the destination and proposed field names, and request explicit approval. After confirmation they update the routing provider and its own allowlist in the trusted user policy. A prior field list for that service is proposed again on activation. Saving a key alone leaves scoring and field approval as they were.
3. **Observe and disconnect.** `thinkgear auth status` shows the selected evaluator, both credential sources and their approved fields offline. `thinkgear decisions use local` stops external scoring. `thinkgear auth remove jev` targets the selected Jev endpoint and `thinkgear auth remove openai` targets OpenAI Decisions. Both report when an environment override still exists. Revocation belongs to the provider.
4. **Separate credentials.** Use `TYPESAFE_API_KEY` or the explicit hosted gateway key for Jev. Use `THINKGEAR_OPENAI_API_KEY` for Decisions, or select `OPENAI_API_KEY` explicitly with `THINKGEAR_OPENAI_KEY_ENV=OPENAI_API_KEY`. The chosen environment source takes precedence over the stored entry. ThinkPixelGear excludes the decision credentials from launched agents and tools. Keep keys out of history, diagnostics, exports, URLs and provider errors. Only the trusted Go evaluator constructs bearer headers. For independently launched agents, prefer the credential store.

Treat an unavailable key, rejected credential or missing field permission as a local fallback. Indicate the reason once and show it on the affected nodes. Never send the state to a different classifier automatically.

### Rule evaluation

| Evaluator | Minimal integration |
| --- | --- |
| [TypeSafe Jev](https://docs.typesafe.ai/introduction/quickstart) | POST `https://api.typesafe.ai/v1/systemone` with `state` and keyed questions. Use Choice for the named vectors, [Score](https://docs.typesafe.ai/primitives/score) for ordered rubrics and Noul for a binary probability. Map keys back to stable rule IDs. |
| [Hosted Jev gateway](https://jevtypesafeai.com/jev/api) | POST `https://jevtypesafeai.com/api/v1/decide` with the same Choice request using the gateway credential. |
| [OpenAI Decisions](https://developers.openai.com/api/docs/guides/decisions) | POST `https://api.openai.com/v1/decisions` with [API authentication](https://developers.openai.com/api/reference/overview#authentication), `gpt-6-luna`, coarse state as `input`, and named questions. Scope uses a choice, follow-up uses ordered score levels and bootstrap uses a predicate. Map choice probabilities, zero-based level probabilities and the predicate probability with its complement to the configured rule vectors. Handle [individual refusals](https://developers.openai.com/api/reference/resources/decisions/methods/create) as missing evidence. The decision model is independent of the coding model. |

For example, set `decision_provider = "jev"` under `[router]` and `remote_fields = ["prompt_summary", "repo_profile", "task_state"]` under `[sharing.jev]`. This permits the scope and follow-up batch. The bootstrap rubric stays local because it needs `specification_summary`. The equivalent OpenAI setting lives under `[sharing.openai]`. A missing or empty list permits no classifier calls. Never reuse approval across providers.

Send a field only if the rule needs it, the user allows it for that service and current disclosure checks permit it. Only batch questions allowed to see the same state. Use a short sanitized task description and coarse repository facts. Omit raw files, full conversation, secrets, absolute paths and handoff notes. If required meaning or fields are unavailable, evaluate that rule locally. A classifier can express a topic preference. It cannot authorize disclosure or select an endpoint.

For both services, `prompt_summary` consists of fixed local indicators such as whether the prompt asks for an investigation or identifies a known fix. `repo_profile` reports whether the checkout is new. `task_state` reports whether the request is a follow-up and can include the coarse resolution of that task. `specification_summary` contains only the design and acceptance findings. The batch preview shows the exact state and the rule IDs. Both adapters map their answers to the ordinary choice labels. Any topic variants still require a local phrase match. The explanation captures the validated probabilities, expected vectors and total request latency without storing the outgoing state.

Evaluate dependent branches only when needed. Apply one `router.decision_timeout_ms` deadline to the entire graph, initially one second. A request failure stops further classifier batches for that turn. A missing, malformed or refused answer, or a choice or score with confidence below 0.5, falls back to the local rubric for that rule. Accepted judgments from other rules still contribute. Preserve independent privacy limits. An unavailable judgment supplies no evidence for a topic preference. Record the fallback and missing fields. The 0.5 confidence cutoff is a starting heuristic. OpenAI predicates report a probability without a separate confidence value.

## Session and switching policy

For ordinary Codex work, `codex --save` opts into Codex’s local transcript and a small launcher checkpoint. The checkpoint stores the logical session ID, active and independent branch IDs, provider, last finished turn, and coarse task state. It stores fingerprints for the Codex home, reported account scope, provider routing, disclosure policy and effective thread access. It excludes prompts, tool output, raw permissions and credentials. Use the original working directory within the same checkout. Checkpoints use the user state directory and are independent of decision history retention.

`codex --resume SESSION_ID` and `/resume SESSION_ID` reopen saved ordinary sessions in a fresh strict launcher. The launcher checks the current protected paths and cross-provider history policy before loading the native thread. It verifies the provider, branch, idle state, terminal turn, workspace, sandbox and approvals before restoring task state. It reopens independent branches only when the current history policy permits reuse. Provider API keys can expose only an authentication mode to this check. Classifier field permissions come from the current user policy at the next evaluation. Explicit selections, history grants, routing observations and topic judgments expire on exit. Privacy entry closes the ordinary checkpoint and reset starts a fresh conversation.

`/task reset` clears the follow-up state while keeping the conversation. An ordinary task counts one attempt per finished turn and one failure per result tagged `/stuck` or `/corrected`. `/ok` and `/abandon` clear the task counters. Local follow-up cues keep the counters on the same task. An apparent new objective starts new counters. A correction such as “Try a different approach” can count on the current prompt, and explicit progress such as “We confirmed the cause” reduces both failure and correction counts by `decay_per_progress`. Unknown outcomes supply no failure or progress evidence.

The task clock measures submitted turns through completion, including any approval wait during a turn. Gaps between turns are excluded. `/status` shows ordinary session age, time in ordinary turns and current task time separately. Only the current task clock contributes to escalation. Ordinary session checkpoints save the current task counters and clock. Private turns and turns with a pending private handoff are excluded.

| Signal | Starting policy to test |
| --- | --- |
| At least two `/stuck` or `/corrected` tags on the same goal after decay | Set floors of 0.75 complexity and 0.80 reasoning. Tool retries and failing tests inside a turn supply no failure tags. |
| Two explicit corrections at the same goal | Raise reasoning to at least 0.75. Decay the counter after progress. |
| Six active hours and an unresolved task with failures | Raise reasoning to at least 0.70. Eight productive hours across several tasks should leave a new small edit cheap. |
| Last comparable request reused at least 16,000 input tokens | For an adjacent downgrade within 0.15 below its boundary, retain the current eligible model. Recalculate effort. Apply this only between ordinary slots. Skip it on escalation, explicit selection or a known task change. A cache never keeps the fourth slot active after the match ends. |

Set `failed_attempts`, `corrections` or `active_hours` to zero under `[escalation]` to disable the corresponding trigger. Floor scores range from zero to one. A `decay_per_progress` of zero keeps the counters until an accepted result, a reset or a new objective. Floors apply after weighted scoring. `/why` and saved explanations show the base arithmetic, task evidence and adjusted scores. Slot pins and explicitly pinned efforts take precedence. Topic preference and disclosure checks use their own rules.

With 32,000 fresh cached tokens, a high slot can stay high at `C = 0.60` and drops to medium at `C = 0.45`. The current prompt must carry a local same-task cue. The lower edge of the margin is inclusive. Set `minimum_cached_tokens` and `downgrade_margin` under `[switching]`. A zero value for either disables retention.

The launcher uses `tokenUsage.last.cachedInputTokens` from the last successful turn on the active ordinary branch. The report must be less than five minutes old, and the previous model and provider must still match the slot binding. Codex may repeat an earlier request’s usage under a new turn ID. The cumulative token count must advance to establish a new reading. It never supplies the cached-token count. Context compaction clears the displayed usage until a report with an advancing total and valid counts arrives. A missing or invalid latest report, context compaction or a reported reroute makes the observation ineligible for cache retention. Cache evidence expires on task reset, private entry and session exit. `/why` and saved explanations report the source, age, token count and thresholds when a reading is considered. The rule preserves the complexity score and maps effort from the current reasoning score. A shared prefix can help reuse, and keeping a thread alone gives no guarantee.

## Agent integrations

**Stock Codex.** `thinkgear install codex` adds a bundled [command hook](https://learn.chatgpt.com/docs/hooks) for `UserPromptSubmit` to the user hooks file. The user reviews and trusts it in `/hooks`. `thinkgear uninstall codex` removes the registration. The hook leaves stdout empty and records a local recommendation using the current prompt and checkout evidence. It leaves transcript, catalog and provider access to Codex. A launcher child marker suppresses the bundled hook's scoring in `thinkgear codex`. Use the [stdio launcher](#first-working-session) for live switching and privacy enforcement.

**OpenCode V2 with Z.ai.** Embed a thin [TypeScript server plugin](https://opencode.ai/docs/build/plugins/) with `go:embed`. Exchange bounded JSON with the Go executable over stdin/stdout. Keep policy, scoring and state in Go. Check the installed plugin API and the actual [Z.ai account type](https://docs.z.ai/devpack/tool/opencode). Z.AI and Z.AI Coding Plan can be separate providers. Use advertised [variants](https://opencode.ai/docs/models/) for effort.

`thinkgear install opencode` uses global plugin discovery and binds the plugin to the absolute path of the installed binary. `thinkgear doctor` and `thinkgear doctor opencode` read the latest local capability report from that profile. A successful registration means the plugin can attach a callback. Compatibility requires evidence that the host invokes the prompt and primary model resolution hooks, plus a matching Z.ai catalog for live routing. The default adapter mode records local recommendations. A trusted user policy can [opt in to live routing for one checkout](README.md#route-within-one-zai-provider).

1. The [prompt hook](https://opencode.ai/docs/build/plugins/server/#prompt-admission) sees a draft before attachment resolution. It passes text and correlation IDs to a short-lived Go process over JSON stdio. The request is limited to 512 KiB with up to 64 KiB of text. Duplicate callbacks for a draft share its in-flight scorer or reuse its cached choice. The helper applies local scoring and uses the journal lock to deduplicate the session and message pair against retained recommendations. The journal stores a digest of the pair. Prompt-driven commands use the same path. Local controls stay in OpenCode. A missing or timed-out helper leaves native admission intact. These recommendations describe drafts, and do not establish which prompts the host eventually delivers.
2. The Go scorer returns the configured binding for the selected slot. It uses the same reasoning calculation with a separate OpenCode variant ladder. Bindings require the matching checkout and exact Z.ai provider ID. Live routing is disabled with the `privacy` metric or disabled history. OpenCode rechecks the catalog for an enabled model and any explicit variant, and checks tool support, modalities, context and endpoint compatibility before changing models.
3. The `experimental.model.resolve` hook handles `primary` requests only. It rechecks the session location and matches a draft by session and message ID in OpenCode's committed transcript. An idle marker or completed final reply establishes a fresh boundary. Tool continuations reuse the active choice when the transcript still identifies the same prompt and OpenCode still selects the same native model and variant. An inbox cancellation discards only the matching draft. A terminal execution event retires drafts confirmed delivered before that event. A queued draft can wait through tool work and activate when its own prompt is delivered. Steering during unfinished work or any ambiguous boundary keeps the native selection and the local recommendation.

The capability report shows the last override applied by the resolver. OpenCode's assistant message is the evidence for the served model and variant. The recommendation journal retains the scored decision and proposed settings. An authorized Z.AI Coding Plan trial on OpenCode 2.6.7 verified GLM-5.4 at `low` across a topic-matched prompt and its read-tool continuation, followed by GLM-5.3 Flash at `high` for an ordinary follow-up in the same session.

A prompt hook lacks a typed rejection API. Configure OpenCode to enforce the checkout's provider, tool and attachment policy, including on auxiliary requests. The [loopback regression](tests/opencode_overlap.py) tests OpenCode's provider and protected-file denials and checks queueing, cancellation and steering while a permitted read is in progress. Run it with `python3 tests/opencode_overlap.py /path/to/thinkgear /path/to/opencode`.

**OpenCode privacy is unavailable.** OpenCode V2 supports [local models](https://opencode.ai/docs/models/#local). The ThinkPixelGear plugin runs inside an ordinary host profile that owns durable prompt admission, tool execution and provider requests. The [same-provider resolver](https://opencode.ai/docs/build/plugins/server/#model-resolve) keeps that provider. `install opencode` and both `doctor` commands report the limitation before a prompt or capability report is needed. The loopback regression verifies that a locked checkout skips scoring while OpenCode still delivers a synthetic prompt to its selected provider. Private execution would require a separate controlled host with fresh sessions, verified local inference, and enforced isolation of background requests, storage, tools and workspaces, followed by a fresh ordinary session after private shutdown.

Make `install` and `uninstall` reversible. Use `doctor` to report the available features. Preserve unrelated configuration. Make the active mode and its limits visible.

## Evidence and evaluation

Extend the [local decision records](#inspect-the-decision-tree) with usage, task counters, outcome and the selected pair. Keep the ordinary candidate, any enabled topic score, selection source and provider change separate from disclosure policy. A blocked ordinary request may record at most a local reason code. Keep private sessions and pending handoff notes out of evaluation.

**Start before the optional features.** Once the first session can record decisions, run one week of real work alternating routed sessions with one pinned to `medium`, tag each outcome with `/ok` or `/stuck`, and compare accepted outcomes, corrections, elapsed time and tokens per accepted task with a minimal `thinkgear stats`. Routing that does not beat the pin on the developer’s own tasks is a reason to tune the rules, not to add Jev, privacy, the fourth slot or more adapters. Track low-slot follow-ups in long threads separately. The items below extend that record; they do not replace the early comparison.

### One-week routing comparison

1. Pick a checkout for the week and run `thinkgear stats` before starting. If it already contains ordinary turns, use a separate worktree for the trial so existing results stay intact. Keep other sessions out of that checkout during the week. Use the same user state and Codex setup throughout. Set `decision_provider = "local"`, `metrics = ["complexity", "reasoning"]` and enough `history_turns` to retain the whole week in the trial policy. Run `thinkgear config validate` before the first session. Keep the bindings, effort ladders and weights fixed for both groups.
2. Record the start and end dates. Do real tasks as they come up in fresh `thinkgear codex` sessions. Leave the first session automatic, enter `/model medium` before the first prompt of the next session, and alternate for the week. Keep each session in its assigned group. The medium pin uses the usual reasoning score to pick effort. Check the first `/why` in each session and use the same local tests or review criteria to judge results in both groups. Tag each result when you can judge it. Keep a turn count per session and check for journal write errors.
3. Use five prior user turns in the same Codex thread as the cutoff for this trial's long-thread sample. For each same-task follow-up that `/why` shows was automatically routed to `low` at that depth, note its saved decision ID and whether the result needed a correction. Attribute rework to the low result it corrected. The correction cue in `stats` belongs to the prompt that asks for the rework. Use `thinkgear explain <decision-id>` to review contributing rules, cache retention and reported reroutes. Keep prompts and file contents out of the notes.
4. Run `thinkgear stats` from the trial checkout after the week. Compare `automatic` with `pin` using accepted, stuck and unknown counts, corrections per turn, elapsed time per accepted task and tokens per accepted task. Keep token coverage and differences in the kinds of tasks visible. Check the totals against the session counts and report missing evidence. Summarize the long-thread sample as corrected out of reviewed, with unresolved cases called out separately.

Record the aggregate results and decisions here after the trial. State whether the evidence supports further work on each of Jev, privacy, the fourth slot and OpenCode, and whether to widen the effort ladder. Name the first rule weight to tune if the saved explanations point to one. If the results are inconclusive, record what evidence is missing and defer the change.

### Saved evidence

`/ok`, `/stuck`, `/corrected` and `/abandon` update the latest finished decision from the current launcher when its record is still retained. They write only the user’s outcome tag under the journal lock. Untagged results have an unknown user outcome regardless of the host status. These controls work without a model or classifier request.

`thinkgear stats` reads the retained history for the current checkout offline. It groups attempts by selection source and compares measured samples. An always-pinned sample requires the same ordinary slot pin for every retained turn in that launcher session. Automatic turns are grouped by their configured decision provider, including local fallbacks from a semantic policy. Older automatic records with no saved evaluator setting and turns from mixed pins appear under other ordinary work. The fourth-slot row counts submitted or possibly submitted selections and shows their outcomes. Shadow recommendations, private sessions and attempts with a pending private handoff stay outside the report.

- Each accepted tag is a proxy for one accepted task. All retained elapsed time in the group contributes to time per accepted task. The total includes decision, dispatch and time spent waiting for tools or approvals. Rework adds the elapsed time for turns with a correction cue or a corrected tag, counted once per turn. The signal cannot establish how much work inside a turn was spent on rework.
- Decision latency measures evaluation and selection through the cache rule. Model switches compare the requested provider and model of adjacent recorded submissions in the same launcher session with a finished predecessor and identifiable bindings. The pair belongs to the later turn’s group. Effort changes do not count as model switches.
- A cache read is a turn whose latest saved token report contains cached input. The report sums those cached tokens, which are already part of input. Reported tokens per accepted task require usage on every turn in the group. These reports cover the latest recorded usage in each turn. Earlier provider requests within a turn may also have consumed tokens.
- Classifier calls count actual outgoing decisions requests recorded by the evaluator. Activity counts Codex `willRetry` notices and distinct completed tool items on turns with a terminal event. Those counts describe events exposed by the host. Coverage shows when older history or an uncertain turn provides no observation.
- Quota shows the last observed Codex account windows in each group. The shared account snapshot can include other work and supplies no per-task charge. Time per accepted task remains available where subscription prices or metering are absent.
- Local disclosure and preflight holds in eligible ordinary checkouts write only a fixed reason code to a separate owner-only file. It uses the same `history_turns` limit as the decision journal. `thinkgear history clear` clears both. No decision or turn IDs, reason text or payloads are saved for a hold. Private locks, protected checkouts and pending handoffs suppress these counts.

See the [comparison workflow](README.md#compare-routed-and-pinned-turns).

`thinkgear replay [--last|DECISION_ID]` reads the current checkout's retained decisions and the current user policy or a candidate passed with `--config`. Replay fixes each rule's recorded choice or distribution, then applies the revised vectors, weights, cuts and effort ladders. It preserves explicit pins, applies revised task thresholds to the recorded counters after progress decay, and uses saved topic evidence and cache readings when the revised policy needs them. It reports original and revised scores and selections and names the first changed contribution or routing stage. A branch that needs an unrecorded judgment or condition fact makes the revised score unevaluable. If the cache decision needs a missing reading, replay can still show the ordinary candidate.

The comparison uses each turn's original evidence independently. Classifier settings, matchers, progress cues, accumulated history and host preflight stay outside the simulation. The reported model and effort are policy projections. The command reads the policy and journal without writing either or starting a classifier, model or tool.

### Controlled worktree comparison

The [GEAR-031 runner](tests/routing_comparison.py) creates a disposable Git repository with a small Python CLI and a fixed starting commit. Each policy gets an independent detached worktree and fresh Codex thread for each task. The first task requests a one-line README correction. The second implements the planned JSON flag and checks it with and without a config file alongside the existing plain output. The third reproduces the config override, explains the merge and leaves a clean worktree. The prompts and acceptance checks are fixed in the runner.

The three pins use the same reasoning ladders and local evaluator as automatic local routing. The Jev policy uses the same bindings and changes only the evaluator and its field approval. It allows up to six seconds for a hosted judgment and shares `prompt_summary`, `repo_profile` and `task_state`. The start order rotates across tasks. Code executes in the Codex sandbox with network and approvals disabled. A preflight checks that the synthetic workspace is writable and a probe in the Codex profile is unreadable to tools. [Codex permission profiles](https://learn.chatgpt.com/docs/permissions)

Run on Linux with Git, Python 3 and Codex CLI 0.180.0. With authorization for the Codex account and hosted Jev key, provide `JEV_API_KEY` in the process environment and give the runner the path to the Codex sign-in file. The runner uses a disposable Codex profile and removes the scratch worktrees and state when it finishes. Allow 15 submitted turns and up to three hosted classifier requests. A turn can make additional coding-provider requests for tools.

```sh
go build -o /tmp/thinkgear-comparison ./cmd/thinkgear
python3 tests/routing_comparison.py /tmp/thinkgear-comparison "$(command -v codex)" \
  --auth-file "${CODEX_HOME:-$HOME/.codex}/auth.json" > comparison.jsonl
```

Compare the `measured` rows by task and policy. Each `accepted` outcome passed the independent diff and task checks. Use elapsed time, latest reported usage and decision latency together, and count validated Jev judgments separately from fallback. A missing reroute leaves the served model unknown. The `shadow` rows give a local recommendation for each starting task and never enter the outcome or cost comparison. The `fixture` rows from loopback testing establish that admission, checks and reporting work. Each policy has one sample per task, so use the live rows to describe this sample and keep broader conclusions for repeated work. One-turn cells provide no evidence about model switches or long threads.

#### Live sample on December 27, 2026

The authorized Codex 0.180.0 and hosted Jev run used fixture commit `8e3e001817290cd326a12d6d942048bda62922a8`. All 15 turns completed and passed acceptance. Local routing and Jev both requested low at low effort, medium at medium effort and high at high effort for the atomic, specified and exploratory tasks respectively. Jev made three requests and supplied two scope judgments. It fell back locally on the atomic task at 0.47 confidence against a 0.5 cutoff.

| Policy | Accepted | Atomic / specified / exploratory (s) | Seconds per accepted task | Reported tokens per accepted task | Mean decision (ms) | Tool items |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Always-low | 3/3 | 6.06 / 19.23 / 18.54 | 14.61 | 10,058 | 0.15 | 10 |
| Always-medium | 3/3 | 9.41 / 29.29 / 17.41 | 18.70 | 12,670 | 0.23 | 21 |
| Always-high | 3/3 | 7.83 / 22.38 / 17.85 | 16.02 | 12,259 | 0.16 | 18 |
| Local routing | 3/3 | 8.71 / 22.05 / 17.41 | 16.05 | 11,700 | 0.22 | 18 |
| Hosted Jev routing | 3/3 | 7.09 / 21.69 / 17.51 | 15.43 | 12,532 | 1176.21 | 15 |

Always-low had the shortest average elapsed time and fewest reported tokens in this sample. All 15 turns reported usage and cache reads, with no retry notices or observed reroutes. The observed weekly account window stayed at 8% and billing cost was unknown. The timings and latest usage can reflect cache reuse across cells and variation in tool activity.

The separate local shadow recommendations matched both automatic policies on all three requested pairs. Each pin differed from the shadow recommendation on two of three pairs. These counts describe disagreement at the same starting state.

### Combined adapter check

Run the [combined workflow](tests/combined_workflow.py) on Linux with Git, Python 3, Bubblewrap, Codex CLI 0.180.0, OpenCode V2 2.6.7, Ollama 0.40.26 and age 1.2.1. Put `ollama`, `age` and `age-keygen` on PATH and point `OLLAMA_MODELS` to a store preloaded with the tool-capable `qwen3:1.7b` model. The runner creates disposable homes and checkouts, uses loopback provider fixtures for ordinary turns and runs the private tool trial with local Ollama. It uses no account credentials.

```sh
CGO_ENABLED=0 go build -trimpath -o /tmp/thinkgear-combined ./cmd/thinkgear
go version -m /tmp/thinkgear-combined
readelf -l -d /tmp/thinkgear-combined
bwrap --unshare-user --unshare-net --die-with-parent --ro-bind / / \
  --tmpfs /run --dev /dev --proc /proc --bind /tmp /tmp -- \
  env PYTHONDONTWRITEBYTECODE=1 timeout 350 python3 tests/combined_workflow.py \
  /tmp/thinkgear-combined "$(command -v codex)" "$(command -v opencode)" \
  "${OLLAMA_MODELS:-$HOME/.ollama/models}"
go test -race -cover ./...
go vet ./...
```

The Linux amd64 executable had no dynamic interpreter or dynamic section. The fixture checks the installed policy and plugin against their embedded sources, exercises the stock Codex hook and verifies removal of both integrations.

- **Admission.** The Codex provider fixture checks one initial request per prompt, keeps a tool continuation on its original pair and verifies a fresh ordinary thread after private reset. The OpenCode regression checks separate queue entries, cancellation before delivery, and native selection during ambiguous steering. Go tests cover duplicate admissions and cancellation or lost acknowledgments in Codex.
- **Variants.** OpenCode assistant messages and loopback requests agree on the advertised `low` and `high` choices. The regression exercises native provider and protected-read denials. Go tests cover variant-ladder validation, omitted variants at the helper boundary and exact session and message deduplication.
- **Replay.** With no hosts on PATH, the fixtures check a changed Codex scope vector and a changed OpenCode variant. Both preserve the original explanation and saved bytes. Stats count the two accepted ordinary Codex turns and exclude both adapters' shadow recommendations. Go tests cover saved probability distributions, missing branch evidence, pins, topic overrides and cache thresholds.
- **Privacy.** Codex is the supported private adapter. The local tool verified outbound network denial and exclusion of a protected fixture file, then wrote a marker recovered through local decryption of the age archive. The runner checks ordinary provider requests, Codex state, launcher diagnostics, saved reports, the checkout and the ciphertext for private markers after reset. OpenCode's [private-mode limitation](#agent-integrations) is checked before admission.

### OpenCode admission and resolver checks

Build `/tmp/thinkgear-combined` as above and run from the repository root with Node.js 24, Python 3, Git and OpenCode V2 2.6.7 on PATH. Pass `--previous /path/to/older/thinkgear` to the Python runner to exercise a managed plugin upgrade.

```sh
bwrap --unshare-user --unshare-net --die-with-parent --ro-bind / / \
  --tmpfs /run --dev /dev --proc /proc --bind /tmp /tmp -- \
  env PYTHONDONTWRITEBYTECODE=1 timeout 90 sh -c '
    node tests/opencode_callbacks.mjs "$1" &&
    python3 tests/opencode_overlap.py "$1" "$2"
  ' sh /tmp/thinkgear-combined "$(command -v opencode)"
```

The [callback fixture](tests/opencode_callbacks.mjs) drives the installed plugin and real Go scorer through duplicate callbacks and cancellation while the scorer's reply is held. The fixture injects callback timing that the public OpenCode API does not expose.

The [host fixture](tests/opencode_overlap.py) checks variants and exact provider matching with both Z.ai provider IDs enabled against loopback. OpenCode 2.6.7 can omit the assistant's variant field after a model switch with no ladder. The loopback request verifies that effort in this case matches a native request using the target model's default.

Defer SQLite, a daemon and learned profiles until a concrete bottleneck appears.

## ThinkPixel boundary

Keep ThinkPixelGear’s implementation and these four documents together in its own project. The [umbrella repository](https://github.com/bdobrica/ThinkPixel#repository-purpose) coordinates components. Its [catalog](https://github.com/bdobrica/ThinkPixel/blob/main/catalog/components.yaml) assigns governed model routing, budgets, credentials and accounting to ThinkPixelLLMGW.

For standalone experiments, use the agent’s existing provider path. A governed environment that cannot authorize a strictly local path must report private mode unavailable. In a governed deployment, ThinkPixelGear could supply a **preference** to ThinkPixelAR among models allowed by ThinkPixelAG. AR owns the session and harness. LLMGW retains final authority over model access. ThinkPixelTG retains tool authority. Preserve the governed path for classifier calls too, or keep them local. Do not place long-lived credentials in disposable agent compute.

The [platform priority](https://github.com/bdobrica/ThinkPixel/blob/main/docs/development/ALIGNMENT.md) remains independent of this experiment. Before proposing catalog registration, establish a real component boundary and check the [runtime’s pinned Codex contract](https://github.com/bdobrica/ThinkPixelAR/blob/main/TODO.md). ThinkPixelAR pins Codex 0.155.0 while this experiment verified 0.180.0; reconcile the two before supplying any preference. No platform change is needed for the local trial.
