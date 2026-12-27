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

- [x] **GEAR-042** Generated the Linux amd64 [release installer](PLAN.md#install-and-initialize). A disposable loopback HTTPS trial verified the binary digest, installed paths, bundled defaults, all three slots at Codex startup and byte-for-byte policy preservation on reinstall. A checksum mismatch kept the prior installation usable.
- [x] **GEAR-009** Added offline `thinkgear config validate` and shared TOML weights, named scores and cuts between `tree` and ordinary routing. Verified rejection of unknown fields, invalid thresholds and malformed vectors. Tests reproduce the [worked example](PLAN.md#score-calculation) and both sides of the model and effort cut points. A protocol fixture verified that an invalid edit holds the prompt and a corrected policy changes the next route on the same thread.
- [x] **GEAR-010** Compiled the local rule graph with restricted CEL conditions and validation for missing inputs, dependency references and cycles. Added bootstrap scoring from bounded local plan evidence. Verified high for an empty checkout and medium for a specified checkout using the same CSV prompt and a local App Server fixture. The tree shows the configured edges and `/why` reports zero weight for skipped branches.
- [x] **GEAR-017** Saved [ordinary decisions](PLAN.md#inspect-the-decision-tree) with bounded checkout-scoped retention and `thinkgear history clear`. A Codex CLI 0.180.0 trial with a loopback provider verified offline lookup by ID and `--last`, the original weights after a policy edit, and `/why` with history set to zero. Protocol tests cover storage failure, retention and private handoff exclusion.
- [x] **GEAR-043** Added [live watch updates](README.md#inspect-a-decision) with one ID for selection, host confirmation and completion. A Codex CLI 0.180.0 loopback trial verified one decision through a tool continuation and another submission while the viewer was paused. Protocol tests verified that a lost acknowledgment reports delivery unknown without a false confirmation.
- [ ] **GEAR-044** Render JSON for all inspection commands, line-delimited JSON for watch and Mermaid for both configured and recorded trees. Compare the same branch IDs, threshold, override and skipped reason across views. Keep raw prompts and dummy key markers out of all exports.

**Try it.** Install into a clean home. Open two terminals in the same repository. Run `thinkgear watch` in one and the first Codex trial in the other. Compare `/why`, `thinkgear explain --last` and `thinkgear tree`. Edit one weight. The current tree and future decisions should use the edit. The historical explanation should remain unchanged.

### Installation and inspection check

- [ ] **GEAR-045** Run install, first launch, routing, inspection and reinstall together. Verify the default path works without optional provider lookups. Compare the saved arithmetic with the actual routing result on an edit and an investigation. Review coverage of config preservation and redaction.
- [ ] **GEAR-046** Close concrete gaps with a bad checksum, an interrupted download, a concurrent initialization, a full history directory or two active sessions. A failed upgrade must preserve the previous binary and policy. A failed viewer must never duplicate a prompt.

## Measure early

**Milestone 1C.** After the first session can record decisions, a developer can compare routing with a pinned baseline on a week of real work before funding any optional feature. See [evidence and evaluation](PLAN.md#evidence-and-evaluation).

- [x] **GEAR-051** Added `/ok` and `/stuck` to tag the latest recorded result. Protocol tests verified replacement of tags, visibility in `/why` and offline explanations, and zero extra App Server requests.
- [x] **GEAR-052** Added offline [`thinkgear stats`](README.md#compare-routed-and-pinned-turns) for counts, corrections, elapsed time and tokens per accepted task by selection source. A loopback Codex trial verified routed and pinned groups, separate unknown outcomes, missing usage and an unchanged journal. Tests cover checkout scope and exclusion of shadow and private records.
- [ ] **GEAR-053** Run the [one-week trial](PLAN.md#one-week-routing-comparison) on real work, alternating routed sessions with one pinned to `medium`. Compare the groups. Check low-slot follow-ups in long threads for corrections. Record in PLAN whether to continue to Jev, privacy, the fourth slot and OpenCode, whether to widen the [effort ladder](PLAN.md#model-settings), and which weight to tune first.

**Try it.** Pin `medium` for one session and route the next. Tag each accepted result with `/ok`. Run `thinkgear stats`. If routing does not beat the pin on accepted outcomes, tokens or time on your own tasks, stop and tune the rules before adding features.

## Connect Jev

**Milestone 1D.** A developer who wants [Jev](README.md#add-jev) can use it with the original two metrics. It follows the early comparison; build it when local rules misjudge real turns. The next two milestones are optional and independent of Jev. Keep the local disclosure checks in every path. See [decision services](PLAN.md#decision-services).

- [x] **GEAR-047** Added [credential management](PLAN.md#credentials-and-activation) with `thinkgear auth set jev`, `auth status` and `auth remove jev`. Direct TypeSafe and hosted Jev have separate entries. Disposable fixtures verified masked entry, replacement, cancellation, environment precedence, missing-store guidance and redaction in policy, traces and child environments.
- [x] **GEAR-048** Added `thinkgear decisions use jev` and verified `decisions use local`. A CLI trial with Internet sockets blocked verified offline key storage, a field preview, a decline that left the policy untouched and approval of Jev fields while preserving unrelated settings.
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

- [x] **GEAR-015** Verified all four optional-metric configurations with `go test ./cmd/thinkgear -run '^TestOptionalMetricsMatrix$'`. The Codex and Jev fixtures check exact input, effort readback, history authorization, one decision per prompt, and zero classifier calls in private mode. With both metrics enabled, live Codex routed the public moderation fixture to Z.ai GLM-5.4 at low effort. The same fixture completed on offline Qwen3, and an API-key placeholder used the ordinary route. The marker trial verified clean reset, one approved summary delivery, and a declined summary that left only the new prompt in the ordinary request.
- [x] **GEAR-016** Hold on a reported collaboration preset, verify idle settings after a lost update reply, and keep a canceled prompt local before send. A fault-injected Codex CLI 0.180.0 trial with a loopback provider verified one exact submission after settings readback, none for the canceled prompt or preset conflict, and no replay after a lost turn acknowledgment. Tests rechecked pins, `/auto`, and disabling the privacy metric while the checkout lock was active.

## Adapt across sessions

**Milestone 3.** A developer can resume, understand an escalation, compare switch costs and observe the stock CLI without changing its choices. See [session policy](PLAN.md#session-and-switching-policy), [agent integrations](PLAN.md#agent-integrations) and [evaluation](PLAN.md#evidence-and-evaluation).

- [x] **GEAR-018** Persist minimal ordinary task state. Add explicit session resume and task reset. Reject private thread IDs. Restore provider, active branch, data permissions and task state. Reevaluate the next topic independently. A second checkout cannot inherit a pending choice.
- [x] **GEAR-019** Added task-local escalation from outcome tags, corrections, progress and active turn time. Tests compare a productive eight-hour scenario with two unresolved attempts and check the time boundary and configurable floors. A Codex CLI 0.180.0 loopback trial verified escalation after resume, decay after progress and an offline explanation of the applied floors.
- [x] **GEAR-020** Retain the previous ordinary model on an eligible adjacent downgrade and recalculate effort. Tests cover fresh, missing, stale and repeated usage, task changes, compaction and selection precedence. A Codex CLI 0.180.0 loopback trial verified retention with fresh usage, a downgrade when the provider omitted usage, a required upgrade and the saved explanation.
- [x] **GEAR-021** Added [reversible Codex hook registration](README.md#observe-stock-codex) and labeled recommendations in watch and explain. A trusted Codex CLI 0.180.0 loopback trial verified empty hook stdout, the stock model and effort, one decision per launcher prompt, and continued execution of an existing trusted hook after uninstall.
- [x] **GEAR-022** Added [OpenAI Decisions](README.md#add-openai-decisions) with a separate credential, explicit field approval and shared rule evaluation. One authorized synthetic request returned low confidence and fell back locally. Fixtures verified masked key entry, approval and cancellation, named choice, score and predicate mapping, a per-question refusal with a valid sibling, and saved explanations.

**Try it.** Resume a stalled task, inspect `thinkgear explain --last`, then start a new task. Check the failure floor clears. Compare the launcher with a recommendation from an ordinary Codex session.

### Session and provider check

- [x] **GEAR-023** Ran a saved task through resume, escalation, warm-cache retention and downgrade on missing usage with Codex CLI 0.180.0 and loopback fixtures for Jev and OpenAI Decisions. Verified local fallback, one submission per admitted prompt, stock hook isolation, and redacted previews and records. Added regression checks for revoked sharing fields on resume and classifier redirects.
- [x] **GEAR-024** Clear stale token usage after compaction and keep compacted turns ineligible for cache retention. Fault-injection tests verified that interrupted writes preserve the last checkpoint, a changed account holds resume before thread access, and `/why` and `explain` distinguish requested settings, confirmed settings and reported reroutes.

## OpenCode and Z.ai

**Milestone 4.** A compatible OpenCode V2 session automatically routes each eligible turn within one Z.ai provider. See [agent integrations](PLAN.md#agent-integrations).

- [x] **GEAR-025** Embed a TypeScript plugin with reversible install and removal. In `thinkgear doctor`, report live and shadow compatibility from the host's registered and observed hooks, provider IDs, model catalog and variants. Verified both callbacks with OpenCode 2.6.7 and a loopback model, and confirmed that uninstall preserves user config and neighboring plugins.
- [x] **GEAR-026** Pass bounded prompt drafts to a local Go scorer over JSON stdio and deduplicate session and message pairs under the journal lock. OpenCode 2.6.7 with a loopback model recorded one shadow recommendation for an expanded custom command and none for a local model switch. Verified concurrent duplicate handling and native delivery after the helper timed out.
- [x] **GEAR-027** Added [checkout-scoped OpenCode routing](README.md#route-within-one-zai-provider) for matched primary resolutions and advertised variants within the selected Z.ai provider. An authorized Coding Plan trial on OpenCode 2.6.7 verified GLM-5.4 at `low` for the topic prompt and read-tool continuation, then GLM-5.3 Flash at `high` for the ordinary follow-up. The saved assistant messages and provider requests agreed.
- [x] **GEAR-028** Separated queued, cancelled and active messages by native message ID. The OpenCode 2.6.7 [loopback regression](tests/opencode_overlap.py) verified a delayed tool continuation, independent queued choices, cancellation, and native selection for ambiguous steering. Verified that OpenCode denied a protected read and blocked a disallowed provider for primary and auxiliary requests.
- [x] **GEAR-039** Report [OpenCode privacy](PLAN.md#agent-integrations) as unavailable at install and in `doctor`. The OpenCode 2.6.7 [loopback regression](tests/opencode_overlap.py) verified the warning before the first prompt and after routing was observed. A synthetic checkout lock skipped scoring while native delivery continued, confirming that the plugin leaves prompt delivery to OpenCode.

**Try it.** Run `thinkgear install opencode`, open or reload OpenCode V2, then check `thinkgear doctor opencode`. [Bind the slots](README.md#route-within-one-zai-provider) for the checkout, then compare a small edit and an investigation. Inspect the served messages even if the session picker stays unchanged.

## Measure whether routing helps

**Milestone 5.** A user can change a policy offline and decide whether switching improved real tasks, extending the [early comparison](#measure-early) with offline replay and controlled samples. See [evidence and evaluation](PLAN.md#evidence-and-evaluation) and the [ThinkPixel boundary](PLAN.md#thinkpixel-boundary).

- [x] **GEAR-029** Added `thinkgear replay` for offline policy changes. Verified the [weight change](PLAN.md#score-calculation) from high to medium, the original read-only explanation, and unevaluable branches when saved evidence is missing. Offline checks confirmed replay needs no classifier, inference or tool request.
- [x] **GEAR-030** Extended [`thinkgear stats`](README.md#compare-routed-and-pinned-turns) with measured fixed-slot and local-only baselines, time per accepted task, decision latency, model switches, cache reads, classifier calls, host retry and tool counts, rework and observed quota. Added corrected and abandoned tags and reason-only ordinary hold counts alongside fourth-slot outcomes. The offline Codex trial covered the pinned slots, a tool continuation, cache and quota reports, and an unchanged journal during stats. Protocol tests also cover private exclusions and missing evidence.
- [x] **GEAR-031** Ran the [controlled worktree comparison](PLAN.md#controlled-worktree-comparison) on a fixed synthetic commit. All 15 authorized live runs passed their acceptance checks across the three pinned slots, local routing and hosted Jev. Jev supplied two judgments and fell back locally once. The plan records timing and usage, with the three shadow recommendations reported separately. The loopback check also verified one initial request per prompt and ten tool continuations.
- [x] **GEAR-032** Ran the [combined adapter check](PLAN.md#combined-adapter-check) with the CGO-disabled Linux amd64 executable. Verified stock Codex, the Codex launcher, OpenCode, both installers and offline replay and stats. Repeated the private Codex marker trial with local Ollama, recovered the private edit from the encrypted archive and found no markers in ordinary requests or inspected traces. Recorded coverage of admission, variant mapping and replay.
- [x] **GEAR-033** Coalesced duplicate OpenCode callbacks for the same draft. The [focused checks](PLAN.md#opencode-admission-and-resolver-checks) verified one scorer for repeated callbacks, cancellation during its reply, native behavior for omitted or unadvertised variants, and exact provider matching with both Z.ai provider IDs available.

**Try it.** Change the downgrade threshold, replay recent ordinary decisions and inspect which turns would differ. Use completed, comparable tasks to decide whether the classifier and extra switches earn their cost.
