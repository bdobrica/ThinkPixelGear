# ThinkPixelGear implementation checklist

Follow the [working agreement](AGENTS.md). Work in checklist order. Each ID identifies one local change and stays stable when a new step is inserted. The trials describe the intended behavior. All ThinkPixelGear commands here are proposed until their corresponding items land.

## First Codex session

**Milestone 1.** A developer opens a real checkout, gets a small edit, then asks an investigative follow-up in the same thread. Both routes are inspectable using only complexity and reasoning. See [first working session](PLAN.md#first-working-session) and [Codex dispatch](PLAN.md#codex-dispatch).

- [x] **GEAR-001** Connect `thinkgear codex` to the installed App Server over stdio. Initialize it, page through the model catalog and expose supported efforts. Verified with Codex CLI 0.180.0 and a protocol test that checks pagination and the absence of thread or turn requests.
- [x] **GEAR-049** Generated the experimental schema on Codex CLI 0.180.0. Verified settings updates, model and effort readback, an effort-only update and ephemeral thread creation over stdio. Recorded the cached-input field and both [dispatch paths](PLAN.md#codex-dispatch).
- [x] **GEAR-050** Compared the mediated stock terminal and stdio on Codex CLI 0.180.0 using a local fixture. Observed approvals, terminal events, preset precedence and a separate auxiliary turn. Chose the [stdio loop](PLAN.md#first-working-session) for the first session.
- [x] **GEAR-040** [Embed a default policy](PLAN.md#install-and-initialize). Added offline `config init` and `config path` and first-launch initialization. Verified the three ordinary bindings, two-value vectors and preservation of a custom weight on reinitialization.
- [x] **GEAR-002** Resolve the [ordinary slots](PLAN.md#model-settings) against the catalog and save explicit remaps together. Verified the bundled slots on Codex CLI 0.180.0 and tested a two-model catalog with ID reuse, missing efforts, cancellation and no lookups or setup prompts for disabled destinations.
- [x] **GEAR-003** Added the local prompt preview, controls and [disclosure checks](PLAN.md#data-privacy). Verified `/status` and `/why`, optional route holds, protected paths and dummy credentials with both metrics disabled. The preview sends only ordinary catalog requests during setup.
- [x] **GEAR-004** Added bounded checkout facts and in-memory task state to the local scope and follow-up rubrics. Verified that the same short follow-up recommends Luna at low effort after a known fix and Astra at high effort while the cause is unresolved. The preview shows the decisive rule and repeats the recommendation with `/why`.
- [x] **GEAR-041** Added the offline [built-in routing tree](PLAN.md#inspect-the-decision-tree) and session decision IDs. Verified that repeated `/why` shows the same evaluated and skipped nodes, weights, scores and cutoffs without advancing the decision ID.
- [x] **GEAR-006** Opened one idle, ephemeral thread and added `--single-request` to prepare `turn/start` with the original input, model and effort together. Verified two different pairs on one Codex CLI 0.180.0 thread and a strict hold without readback. The launcher computes a fresh pair for each prompt.
- [x] **GEAR-005** Added strict settings readback on the idle thread. Verified a model change, an effort-only change and a repeated pair without a settings write on Codex CLI 0.180.0 and in protocol tests. The tests also check that a mismatch or missing method holds the input and that `/why` retains the gap.
- [x] **GEAR-007** Submit one original input through `turn/start`, stream the answer and return to the prompt at the matching terminal event. Verified one routing decision for a turn with two tool calls, command approval declines and Ctrl+C on Codex CLI 0.180.0 using a local fixture. Protocol tests cover both dispatch modes, one-time approval responses and a disconnect after submission.
- [x] **GEAR-008** Carried task state between admitted turns and matched Codex usage and reroute notifications to the active turn. Ran the [README trial](README.md#try-a-codex-session) on an authorized live Codex 0.180.0 session in a disposable checkout. Verified the README-only edit, the explanation of config precedence and both requested pairs against `/why`. Both turns reported usage and had no reroute evidence. Protocol tests exercise a reported reroute and reject unrelated events.

**Try it.** Run `thinkgear tree` and `thinkgear codex` in a CLI repository. Ask for the documented flag edit, use `/why`, then ask why the value might be ignored. Inspect the diff, both explanations and a single thread ID. No classifier key is needed.

## Install and inspect

**Milestone 1B.** A developer can [install in one line](README.md#install), edit the default rules and [follow decisions](README.md#inspect-a-decision) while working. Inspection needs no optional metric or classifier.

- [ ] **GEAR-042** Generate the [release installer](PLAN.md#install-and-initialize) for the first supported target. In a disposable home, pipe a locally staged script to `sh`. Verify the binary digest, installed paths, default config and first launch. Reinstall after an edit and check the file is unchanged.
- [x] **GEAR-009** Added offline `thinkgear config validate` and shared TOML weights, named scores and cuts between `tree` and ordinary routing. Verified rejection of unknown fields, invalid thresholds and malformed vectors. Tests reproduce the [worked example](PLAN.md#score-calculation) and both sides of the model and effort cut points. A protocol fixture verified that an invalid edit holds the prompt and a corrected policy changes the next route on the same thread.
- [x] **GEAR-010** Compiled the local rule graph with restricted CEL conditions and validation for missing inputs, dependency references and cycles. Added bootstrap scoring from bounded local plan evidence. Verified high for an empty checkout and medium for a specified checkout using the same CSV prompt and a local App Server fixture. The tree shows the configured edges and `/why` reports zero weight for skipped branches.
- [ ] **GEAR-017** Save [ordinary decisions](PLAN.md#inspect-the-decision-tree) with bounded retention and deletion. Implement `thinkgear explain --last` and lookup by ID. Edit the policy, then verify the old path still displays its original weights. Setting history to zero must leave `/why` usable.
- [ ] **GEAR-043** Add `thinkgear watch` in a second terminal. Match selection, host confirmation and completion by ID. Check that a tool loop produces one decision and that a slow viewer leaves submission unaffected.
- [ ] **GEAR-044** Render JSON for all inspection commands, line-delimited JSON for watch and Mermaid for both configured and recorded trees. Compare the same branch IDs, threshold, override and skipped reason across views. Keep raw prompts and dummy key markers out of all exports.

**Try it.** Install into a clean home. Open two terminals in the same repository. Run `thinkgear watch` in one and the first Codex trial in the other. Compare `/why`, `thinkgear explain --last` and `thinkgear tree`. Edit one weight. The current tree and future decisions should use the edit. The historical explanation should remain unchanged.

### Installation and inspection check

- [ ] **GEAR-045** Run install, first launch, routing, inspection and reinstall together. Verify the default path works without optional provider lookups. Compare the saved arithmetic with the actual routing result on an edit and an investigation. Review coverage of config preservation and redaction.
- [ ] **GEAR-046** Close concrete gaps with a bad checksum, an interrupted download, a concurrent initialization, a full history directory or two active sessions. A failed upgrade must preserve the previous binary and policy. A failed viewer must never duplicate a prompt.

## Measure early

**Milestone 1C.** After the first session can record decisions, a developer can compare routing with a pinned baseline on a week of real work before funding any optional feature. See [evidence and evaluation](PLAN.md#evidence-and-evaluation).

- [ ] **GEAR-051** Add `/ok` and `/stuck` as local controls that tag the last recorded decision. Confirm neither control submits a prompt. GEAR-011 supplied `/model <slot> [effort]`, selection source and usage in the in-session `/why` view.
- [ ] **GEAR-052** Add a minimal `thinkgear stats` that groups recorded ordinary turns by selection source and outcome: count, corrections, elapsed time and tokens per accepted task. Read the JSONL only; no classifier, network or model call. Keep private turns out and track unknown outcomes separately.
- [ ] **GEAR-053** Run one week of real work alternating routed sessions with one pinned to `medium`. Compare the groups. Check low-slot follow-ups in long threads for corrections. Record in PLAN whether to continue to Jev, privacy, the fourth slot and OpenCode, whether to widen the [effort ladder](PLAN.md#model-settings), and which weight to tune first.

**Try it.** Pin `medium` for one session and route the next. Tag each accepted result with `/ok`. Run `thinkgear stats`. If routing does not beat the pin on accepted outcomes, tokens or time on your own tasks, stop and tune the rules before adding features.

## Connect Jev

**Milestone 1D.** A developer who wants [Jev](README.md#add-jev) can use it with the original two metrics. It follows the early comparison; build it when local rules misjudge real turns. The next two milestones are optional and independent of Jev. Keep the local disclosure checks in every path. See [decision services](PLAN.md#decision-services).

- [ ] **GEAR-047** Add [credential management](PLAN.md#credentials-and-activation) with `thinkgear auth set jev`, `auth status` and `auth remove jev`. Check masked entry, replacement, environment precedence and a missing credential store. Verify a dummy key never appears in config, traces or child environments.
- [ ] **GEAR-048** Add `thinkgear decisions use jev` and `decisions use local`. Check that storing a key makes no remote request. Show the proposed fields, decline once and confirm no change. Approve only the Jev fields and preserve unrelated config.
- [x] **GEAR-013** Added opt-in Jev evaluation with a TOML field allowlist, outgoing state preview and batching by input fields. An authorized live trial through the hosted Jev gateway with both optional metrics off returned scope and follow-up judgments in one request. Verified their combined score and latency in `/why`, exact input delivery to a local Codex fixture and a return to local scoring.
- [x] **GEAR-014** Applied one Jev deadline across dependent batches and added visible local fallback reasons. Offline fixtures verified missing credentials, authentication errors, timeouts, refusals and low-confidence or malformed judgments. Valid sibling judgments still count. A coding provider rejection ended the attempt after one submission of the original input.

**Try it.** Provide a key and enable field sharing as described in [Add Jev](README.md#add-jev). Ask an ordinary follow-up and inspect `/why` for the evaluator, contributions and latency. Switch to local scoring, repeat and verify the external calls stop.

## Private sessions

**Milestone 2A.** A developer who enables `privacy` alone can troubleshoot a log on a local model and return to a new ordinary session. Ship [reset](PLAN.md#exit-and-start-fresh) first. Add the [reviewed summary](PLAN.md#optional-summary) independently. Use synthetic data throughout the trial. If `thinkgear doctor` reports private mode unavailable on the development machine, record the limitation and continue with 2B and Milestone 3.

- [x] **GEAR-034** Added `thinkgear doctor` and private entry checks for an offline Linux Bubblewrap profile, an installed Ollama model with tools, and an age archive recipient. Entry sets an owner-only checkout lock. In a real loopback-only namespace, missing-model and cloud-alias fixtures held both prompts before Codex started.
- [x] **GEAR-035** Added `thinkgear codex --private` and idle `/privacy on` with a separate offline host, ephemeral thread and temporary checkout copy. Codex CLI 0.180.0 with local Qwen3 1.7B at effort `none` wrote a synthetic private file and read it on the follow-up. Verified no routing decision, encrypted shutdown, and a blocked outbound socket in the same Bubblewrap profile.
- [x] **GEAR-036** Plain `/privacy off` closes the isolated execution, saves the encrypted workspace and clears the lock before a new ordinary thread starts. In a real Codex trial with offline Qwen3 and a loopback ordinary provider, the ordinary requests used distinct threads and carried none of the private log, tool output, file contents or summary. Verified the private edit by decrypting the archive locally.
- [x] **GEAR-037** Added `/privacy off --summary` in strict mode with local drafting, disclosure checks, and edit, discard and approve controls. Actual local Qwen3 and a loopback ordinary provider verified that the edited note reached the chosen destination once alongside the unchanged prompt. Protocol tests cover discard and a policy change during review.
- [x] **GEAR-038** Verified cancellation during a synthetic local tool call, rejection of delayed events from the canceled turn, and restart after killing the launcher during private work. The checkout stayed locked even with the privacy metric disabled. Explicit reset cleared the lock without replay, and restart after a completed summary exit forgot the pending draft.

**Try it.** Follow the [private workflow](README.md#work-privately) using different synthetic markers in a log, tool output and a private file. Confirm the follow-up can use them locally. Inspect the first ordinary request after reset for all three markers. Expect none. Repeat with an approved note about empty date fields. Only that note should cross. Decline the note on a third run.

## Tune the decisions

**Milestone 2B.** A user can choose GLM-5.4 by task topic with local or remote scoring. It follows the early comparison and no earlier milestone depends on it. See [compound rules](PLAN.md#compound-rules) and [sensitive work](PLAN.md#sensitive-work).

- [x] **GEAR-011** Added the optional [fourth slot](PLAN.md#sensitive-work), local topic phrases and the maximum third coordinate. Added `/model <slot> [effort]`, one-shot `/sensitive` and `/auto`. A local Codex fixture verified scores below and at the cutoff after a cached-token report, an unrelated typo returning to ordinary routing, two-value scoring after disabling the metric and holds for unavailable explicit choices. Provider switching and cache retention remain covered by GEAR-012 and GEAR-020.
- [x] **GEAR-012** Added [provider changes](PLAN.md#provider-changes) for GLM-5.4 on a configured Codex Z.ai provider. Codex CLI 0.180.0 with two loopback providers verified empty fresh history, separate thread reuse, authorized forks in both directions from the latest branch and a clean privacy reset. Verified the selected effort, checkout, approvals and sandbox before sending. Protocol tests hold mismatched provider, branch and access settings.

**Try it.** Enable `sensitive` as the only optional metric and try the [topic examples](README.md#when-to-prefer-glm-54). With a configured Z.ai slot, use harmless markers to compare a fresh switch and an explicitly authorized fork. Check the selected slot, effort and branch with `/why`. Turn the option off and confirm the original two-metric tree returns.

### Optional features check

- [ ] **GEAR-015** Exercise all four configurations with neither optional metric, each alone and both together. Confirm privacy takes precedence and Jev receives no private data. Compare a public moderation fixture, an unrelated API-key placeholder and the same fixture in private mode. Check both exit paths with the marker trial. Review coverage of input integrity, effort changes, history sharing and one decision per turn. Leave unperformed provider-specific checks open.
  - Offline, run `go test ./cmd/thinkgear -run '^TestOptionalMetricsMatrix$'`. The Codex and Jev fixtures cover all four metric combinations. The public topic uses the fourth slot only when enabled, the API-key placeholder uses ordinary routing, and the private hold calls neither fixture. The test checks exact input, effort readback, discarded history authorization and a fresh ordinary thread after reset. Existing protocol tests cover authorized forks and one submission through a tool loop.
  - [ ] Complete the private marker trial with a verified local model and isolated workspace after GEAR-034 through GEAR-038. The fixture checks that the current hold rejects the summary exit and clears on plain reset. The private log, tool output and file trial, reviewed summary delivery, and live GLM-5.4 provider check remain open.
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
