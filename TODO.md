# ThinkPixelGear implementation checklist

Follow the [working agreement](AGENTS.md). Work in checklist order. Each ID identifies one local change and stays stable when a new step is inserted. The trials describe the intended behavior. All ThinkPixelGear commands here are proposed until their corresponding items land.

## First Codex session

**Milestone 1.** A developer opens a real checkout, gets a small edit, then asks an investigative follow-up in the same thread. Both routes are inspectable using only complexity and reasoning. See [first working session](PLAN.md#first-working-session) and [Codex dispatch](PLAN.md#codex-dispatch). The contract check and the terminal-shape spike come first; they decide how the loop is built.

- [x] **GEAR-001** Connect `thinkgear codex` to the installed App Server over stdio. Initialize it, page through the model catalog and expose supported efforts. Verified with Codex CLI 0.180.0 and a protocol test that checks pagination and the absence of thread or turn requests.
- [ ] **GEAR-049** Generate the installed App Server schema with `codex app-server generate-json-schema --experimental --out <temporary-directory>` on Codex CLI 0.180.0. Record whether `thread/settings/update` exists, which fields `thread/read` returns, whether `thread/start` accepts `ephemeral` and the cached-input usage field. Set the [dispatch](PLAN.md#codex-dispatch) path for GEAR-005 and GEAR-006 from the result. The public guide documents only per-turn selection.
- [ ] **GEAR-050** Spike the [mediated terminal](PLAN.md#agent-integrations) for one day. Run `codex app-server --listen ws://127.0.0.1:<port>` under thinkgear, mediate the socket for `codex --remote`, rewrite `model` and `effort` on one `turn/start`, and observe `turn/completed`, one approval request and a collaboration preset. Weigh stock-UI fidelity against the experimental transport and compare with the stdio loop. Record the choice and its limits in PLAN. Build no scoring.
- [x] **GEAR-040** [Embed a default policy](PLAN.md#install-and-initialize). Added offline `config init` and `config path` and first-launch initialization. Verified the three ordinary bindings, two-value vectors and preservation of a custom weight on reinitialization.
- [x] **GEAR-002** Resolve the [ordinary slots](PLAN.md#model-settings) against the catalog and save explicit remaps together. Verified the bundled slots on Codex CLI 0.180.0 and tested a two-model catalog with ID reuse, missing efforts, cancellation and no lookups or setup prompts for disabled destinations.
- [ ] **GEAR-003** Add the prompt loop in the shape GEAR-050 chose, the local controls and [disclosure checks](PLAN.md#data-privacy). Confirm `/status` and `/why` cause no model turn. Hold explicit requests for unconfigured sensitive or private routes. Try a dummy credential with both metrics disabled.
- [ ] **GEAR-004** Collect bounded repo facts and prior task state. Apply the built-in scope and follow-up rubrics in Go. Check the same short follow-up with a known resolution and with a still-unknown cause. Show the decisive rule, model and effort.
- [ ] **GEAR-041** Show [the tree and the actual path](PLAN.md#inspect-the-decision-tree). Render built-in rules offline with `thinkgear tree`. Record the evaluated and skipped nodes and print a decision ID. Confirm `/why` expands the same numbers from memory without a second evaluation.
- [ ] **GEAR-006** Create one idle thread and offer standard single-request selection on the documented path: include `model` and `effort` in the same `turn/start` as the input. Explain that there is no pre-submit acknowledgment and check that strict mode keeps input local when GEAR-049 found no settings update. Recompute on every prompt because the host keeps the pair as thread defaults.
- [ ] **GEAR-005** On builds where GEAR-049 found `thread/settings/update`, apply the chosen settings when needed. Compare readback before admission, including an effort-only change. Hold on mismatch. Confirm a repeated pair needs no settings write. Skip and record the gap when the method is absent.
- [ ] **GEAR-007** Submit one original input through `turn/start` and display the streamed answer. Preserve host approvals, handle cancellation and return to the prompt only at a terminal event. Check that one user turn with multiple tool calls has one routing decision.
- [ ] **GEAR-008** Carry task state and host observations forward. Run the [README trial](README.md#try-a-codex-session) on an authorized live Codex session. Verify the first diff and the second answer against the repository. Compare the requested model with the evidence in `/why`.

**Try it.** Run `thinkgear tree` and `thinkgear codex` in a CLI repository. Ask for the documented flag edit, use `/why`, then ask why the value might be ignored. Inspect the diff, both explanations and a single thread ID. No classifier key is needed.

## Install and inspect

**Milestone 1B.** A developer can [install in one line](README.md#install), edit the default rules and [follow decisions](README.md#inspect-a-decision) while working. Inspection needs no optional metric or classifier.

- [ ] **GEAR-042** Generate the [release installer](PLAN.md#install-and-initialize) for the first supported target. In a disposable home, pipe a locally staged script to `sh`. Verify the binary digest, installed paths, default config and first launch. Reinstall after an edit and check the file is unchanged.
- [ ] **GEAR-009** Add `thinkgear config validate` and load weighted, named choices from TOML. Reject unknown fields, invalid thresholds and malformed vectors. Reproduce the [worked example](PLAN.md#score-calculation), including the exact cut points.
- [ ] **GEAR-010** Compile conditional dependencies with a restricted evaluator. Detect missing inputs and cycles. Add the bootstrap branch and bounded local plan evidence. Compare an empty project with a specified one. Verify the tree shows skipped branches with zero contribution to the denominator.
- [ ] **GEAR-017** Save [ordinary decisions](PLAN.md#inspect-the-decision-tree) with bounded retention and deletion. Implement `thinkgear explain --last` and lookup by ID. Edit the policy, then verify the old path still displays its original weights. Setting history to zero must leave `/why` usable.
- [ ] **GEAR-043** Add `thinkgear watch` in a second terminal. Match selection, host confirmation and completion by ID. Check that a tool loop produces one decision and that a slow viewer leaves submission unaffected.
- [ ] **GEAR-044** Render JSON for all inspection commands, line-delimited JSON for watch and Mermaid for both configured and recorded trees. Compare the same branch IDs, threshold, override and skipped reason across views. Keep raw prompts and dummy key markers out of all exports.

**Try it.** Install into a clean home. Open two terminals in the same repository. Run `thinkgear watch` in one and the first Codex trial in the other. Compare `/why`, `thinkgear explain --last` and `thinkgear tree`. Edit one weight. The current tree and future decisions should use the edit. The historical explanation should remain unchanged.

### Installation and inspection check

- [ ] **GEAR-045** Run install, first launch, routing, inspection and reinstall together. Verify the default path works without optional provider lookups. Compare the saved arithmetic with the actual routing result on an edit and an investigation. Review coverage of config preservation and redaction.
- [ ] **GEAR-046** Close concrete gaps with a bad checksum, an interrupted download, a concurrent initialization, a full history directory or two active sessions. A failed upgrade must preserve the previous binary and policy. A failed viewer must never duplicate a prompt.

## Measure early

**Milestone 1C.** After the first session can record decisions, a developer can compare routing with a pinned baseline on a week of real work before funding any optional feature. See [evidence and evaluation](PLAN.md#evidence-and-evaluation).

- [ ] **GEAR-051** Add `/model <slot> [effort]` as a pin for the three ordinary slots, and `/ok` and `/stuck` as local controls that tag the last recorded decision. A pinned turn records `selection source = pin` and the same usage fields as a routed one. Confirm neither control submits a prompt and that `/why` shows the pin.
- [ ] **GEAR-052** Add a minimal `thinkgear stats` that groups recorded ordinary turns by selection source and outcome: count, corrections, elapsed time and tokens per accepted task. Read the JSONL only; no classifier, network or model call. Keep private turns out and track unknown outcomes separately.
- [ ] **GEAR-053** Run one week of real work alternating routed sessions with one pinned to `medium`. Compare the groups. Check low-slot follow-ups in long threads for corrections. Record in PLAN whether to continue to Jev, privacy, the fourth slot and OpenCode, whether to widen the [effort ladder](PLAN.md#model-settings), and which weight to tune first.

**Try it.** Pin `medium` for one session and route the next. Tag each accepted result with `/ok`. Run `thinkgear stats`. If routing does not beat the pin on accepted outcomes, tokens or time on your own tasks, stop and tune the rules before adding features.

## Connect Jev

**Milestone 1D.** A developer who wants [Jev](README.md#add-jev) can use it with the original two metrics. It follows the early comparison; build it when local rules misjudge real turns. The next two milestones are optional and independent of Jev. Keep the local disclosure checks in every path. See [decision services](PLAN.md#decision-services).

- [ ] **GEAR-047** Add [credential management](PLAN.md#credentials-and-activation) with `thinkgear auth set jev`, `auth status` and `auth remove jev`. Check masked entry, replacement, environment precedence and a missing credential store. Verify a dummy key never appears in config, traces or child environments.
- [ ] **GEAR-048** Add `thinkgear decisions use jev` and `decisions use local`. Check that storing a key makes no remote request. Show the proposed fields, decline once and confirm no change. Approve only the Jev fields and preserve unrelated config.
- [ ] **GEAR-013** Add an opt-in Jev evaluator. Preview the outgoing fields, batch eligible questions and map distributions back by rule ID. Try one authorized ordinary follow-up with both optional metrics off. Check two judgments, their combined score and added latency in `/why`. Keep the local path independent of this credential.
- [ ] **GEAR-014** Use one classifier deadline and local fallbacks for missing judgments. Confirm a missing key, authentication error, timeout or refusal causes a visible local fallback. A coding provider rejection must never trigger automatic resubmission.

**Try it.** When authorized, save a key, inspect `thinkgear auth status` and enable Jev. Ask an ordinary follow-up and inspect `/why` for the evaluator, contributions and latency. Switch to local scoring, repeat and verify the external calls stop.

## Private sessions

**Milestone 2A.** A developer who enables `privacy` alone can troubleshoot a log on a local model and return to a new ordinary session. Ship [reset](PLAN.md#exit-and-start-fresh) first. Add the [reviewed summary](PLAN.md#optional-summary) independently. Use synthetic data throughout the trial. If `thinkgear doctor` reports private mode unavailable on the development machine, record the limitation and continue with 2B and Milestone 3.

- [ ] **GEAR-034** Validate the [private profile](PLAN.md#enter-and-work-locally) with `thinkgear doctor` and at startup. Check a locally installed model, tools, restricted network access and isolated storage. Set a local lock before entering. Try an absent model and a cloud-backed alias on a loopback endpoint. Keep both requests unsent.
- [ ] **GEAR-035** Support `thinkgear codex --private` and idle `/privacy on`. Open a fresh local host, conversation and isolated project copy. Try a short coding task and follow-up on an installed model. Verify no remote classifier, model, auxiliary or tool traffic. Confirm a private turn produces no watch event, saved explanation or export.
- [ ] **GEAR-036** Implement `/privacy off` with a clean reset. Stop outstanding work, clear routing state and start the next prompt in a new ordinary thread. Confirm a private file remains available for local review and inaccessible to the ordinary agent. Check no summary call occurs.
- [ ] **GEAR-037** Add `/privacy off --summary` for supported hosts. Draft and check the note locally. Let the user edit, discard or approve the exact text and destination. Inspect one delivery as visible context beside the untouched prompt. Changing providers must invalidate approval.
- [ ] **GEAR-038** Recover safely from interruption. Cancel during a local tool call, inject a delayed result and restart with a pending note. Verify an interrupted exit stays locked. A restart after a completed exit must forget the draft. An explicit reset must discard pending text and never replay a prompt.

**Try it.** Follow the [private workflow](README.md#work-privately) using different synthetic markers in a log, tool output and a private file. Confirm the follow-up can use them locally. Inspect the first ordinary request after reset for all three markers. Expect none. Repeat with an approved note about empty date fields. Only that note should cross. Decline the note on a third run.

## Tune the decisions

**Milestone 2B.** A user can choose GLM-5.4 by task topic with local or remote scoring. It follows the early comparison and no earlier milestone depends on it. See [compound rules](PLAN.md#compound-rules) and [sensitive work](PLAN.md#sensitive-work).

- [ ] **GEAR-011** Extend the ordinary `/model` pin from GEAR-051 to the [fourth slot](PLAN.md#sensitive-work), add one-shot `/sensitive` and `/auto`, and add the optional third coordinate. Test both sides of the threshold with only `sensitive` enabled, then disable it and verify standard two-value scoring. A matching topic overrides cache preference, then an unrelated typo returns to ordinary routing. An unavailable explicit choice must stay unsent.
- [ ] **GEAR-012** Support [provider changes](PLAN.md#provider-changes) for GLM-5.4 on a configured Codex Z.ai provider. Verify a fresh thread receives no earlier conversation. Exercise opt-in forks in both directions with harmless text. Verify the policy never allows a fork at a privacy boundary. Confirm the latest branch, effort, approval policy and sandbox before submission.

**Try it.** Enable only `sensitive` and try the [GLM examples](README.md#when-to-prefer-glm-54). Check the selected slot and effort independently. Turn the option off and confirm the original two-metric tree returns.

### Optional features check

- [ ] **GEAR-015** Exercise all four configurations with neither optional metric, each alone and both together. Confirm privacy takes precedence and Jev receives no private data. Compare a public moderation fixture, an unrelated API-key placeholder and the same fixture in private mode. Check both exit paths with the marker trial. Review coverage of input integrity, effort changes, history sharing and one decision per turn. Leave unperformed provider-specific checks open.
- [ ] **GEAR-016** Close concrete gaps from that run, starting with conflicting presets, lost acknowledgments and cancellation between update and send. Recheck pins, `/auto` and a disabled metric with an active privacy lock. Demonstrate that uncertain delivery never causes an automatic duplicate.

## Adapt across sessions

**Milestone 3.** A developer can resume, understand an escalation, compare switch costs and observe the stock CLI without changing its choices. See [session policy](PLAN.md#session-and-switching-policy), [agent integrations](PLAN.md#agent-integrations) and [evaluation](PLAN.md#evidence-and-evaluation).

- [ ] **GEAR-018** Persist minimal ordinary task state. Add explicit session resume and task reset. Reject private thread IDs. Restore provider, active branch, data permissions and task state. Reevaluate the next topic independently. A second checkout cannot inherit a pending choice.
- [ ] **GEAR-019** Use the GEAR-051 outcome tags to track failed attempts, corrections, progress and active task time. Apply configurable floors and decay. Compare a productive eight-hour session with an unresolved task after two failed approaches.
- [ ] **GEAR-020** Read the last comparable cache observations and implement the downgrade rule. Check a near-boundary downgrade with fresh, missing and stale data. A required upgrade must still occur.
- [ ] **GEAR-021** Embed a reversible, recommendation-only Codex hook. Support `thinkgear install codex` and `thinkgear uninstall codex`. Check the trusted hook leaves stdout empty, makes no model change and preserves other hooks. Suppress duplicate scoring inside the launcher. Label shadow recommendations clearly in watch and explain.
- [ ] **GEAR-022** Implement OpenAI Decisions behind the same rule contract. Check `auth set openai` and `decisions use openai` with separate credentials and fresh field approval. Try an authorized ordinary example, map names and score scales, then exercise a per-question refusal locally. Never retry by silently changing services.

**Try it.** Resume a stalled task, inspect `thinkgear explain --last`, then start a new task. Check the failure floor clears. Compare the launcher with a recommendation from an ordinary Codex session.

### Session and provider check

- [ ] **GEAR-023** Run the resume, escalation, cache, fallback, hook and classifier paths together. Inspect the coverage gaps most likely to change a route or disclose data.
- [ ] **GEAR-024** Add focused recovery checks for stale usage after compaction, interrupted persistence, a changed account and a provider-side model reroute. Drop stale decisions and mark missing observations unknown.

## OpenCode and Z.ai

**Milestone 4.** A compatible OpenCode V2 session automatically routes each eligible turn within one Z.ai provider. See [agent integrations](PLAN.md#agent-integrations).

- [ ] **GEAR-025** Embed a thin TypeScript plugin and implement reversible install and removal. Detect the actual hook surface, provider ID, models and variants. In `thinkgear doctor`, explain whether live or shadow mode is available. Verify user config survives uninstall.
- [ ] **GEAR-026** Pass a bounded admission event to the Go process over JSON stdio. Deduplicate session and message IDs. Confirm one decision for a prompt-driven command and none for a local control.
- [ ] **GEAR-027** Apply the pending choice only to matched primary resolutions. Preserve provider identity and supported variants. Inspect messages on two authorized Z.ai turns, one matching GLM-5.4 and one ordinary follow-up. Confirm tool continuations reuse the active choice.
- [ ] **GEAR-028** Separate queued, cancelled and active messages. Test a rapid prompt during a tool call. Use observation on ambiguous correlation. Ensure the resolver never changes provider and that the host enforces the project’s data policy.
- [ ] **GEAR-039** Check [OpenCode privacy support](PLAN.md#agent-integrations) separately. Offer it only through a controlled local host with fresh sessions and enforced isolation. Run the marker trial if supported. Otherwise verify `doctor` reports the limitation before private input and the plugin never claims to secure a cloud session.

**Try it.** Run `thinkgear install opencode`, check the selected Z.ai provider in `thinkgear doctor`, then use OpenCode normally. Compare a small edit and an investigation. Inspect the served messages even if the session picker stays unchanged.

## Measure whether routing helps

**Milestone 5.** A user can change a policy offline and decide whether switching improved real tasks, extending the [early comparison](#measure-early) with offline replay and controlled samples. See [evidence and evaluation](PLAN.md#evidence-and-evaluation) and the [ThinkPixel boundary](PLAN.md#thinkpixel-boundary).

- [ ] **GEAR-029** Add `thinkgear replay` for offline policy changes. Reproduce the [weight change](PLAN.md#score-calculation) from high to medium while keeping the original explanation intact. Mark missing branches unevaluable. Verify no classifier, inference or tool request occurs.
- [ ] **GEAR-030** Extend `thinkgear stats` with decision latency, switch frequency, cache reads and time or cost per accepted task against always-low, medium, high and local-only baselines. Include classifier calls, retries, tool iterations and rework. Show quota and time where subscriptions hide prices. Summarize accepted, corrected, abandoned and unknown outcomes. Count fourth-slot selections separately from blocked ordinary requests. Exclude all private sessions.
- [ ] **GEAR-031** Compare a small authorized sample of atomic, specified and exploratory work in isolated worktrees. Hold the starting commit and acceptance criteria fixed. Compare fixed slots, local routing and an enabled semantic policy. Keep shadow disagreements separate from measured outcomes.
- [ ] **GEAR-032** Run the final combined workflow across the available adapters and offline analysis. Review coverage of admission correlation, variant mapping and replay. Repeat the marker trial with each supported private adapter and inspect local traces for leakage. Build the Go executable with CGO disabled on the target machine and check the embedded adapters.
- [ ] **GEAR-033** Close the remaining gaps in duplicate admission, cancellation, absent variants and cross-provider rejection with focused cases. Record only reproducible setup and material limitations in user-facing docs.

**Try it.** Change the downgrade threshold, replay recent ordinary decisions and inspect which turns would differ. Use completed, comparable tasks to decide whether the classifier and extra switches earn their cost.
