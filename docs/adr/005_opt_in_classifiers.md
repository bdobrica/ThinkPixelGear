# 005. Opt in to external decisions per field

Status: Accepted

## Context

Local rules need to work offline. An external judgment can refine scope or follow-up, but it introduces disclosure, latency and independent failure modes.

## Decision

Use local scoring by default. Optionally select Jev or OpenAI Decisions for eligible rules in the same evaluator. Run disclosure checks first. Separate the credential source from consent to send fields. Activation previews the destination and field names, then saves the approved allowlist in user policy. Each request shows its outgoing state. The default field set is `prompt_summary`, `repo_profile` and `task_state`, all coarse local facts (`prompt_summary` includes coarse intent, question/uncertainty, multi-objective, design, cross-component, backward-compatibility, diagnostic and size-bucket flags without raw text or identifiers). Bootstrap also needs approval for `specification_summary` to use the service. Raw prompts, files and transcripts stay outside classifier state. Private routing bypasses these services.

Batch only rules allowed to see the same inputs. Share one deadline across the turn, one second by default. Apply valid answers through the named rule vectors. A missing field or key, failed request, refusal, malformed answer or low-confidence judgment falls back locally for affected rules. Inspect accepted contributions, latency and fallback reasons with `/why`. The classifier cannot grant access or change endpoints.

## Setup

On Linux with Secret Service and `secret-tool`, run `thinkgear auth set jev` or `thinkgear auth set openai` for masked key entry. An environment override takes precedence over the stored entry. Set it in the launcher's environment using your usual secret setup.

| Evaluator | Endpoint selection | Environment key |
| --- | --- | --- |
| Direct TypeSafe Jev | Leave `JEV_BASE_URL` unset | `TYPESAFE_API_KEY` |
| Hosted Jev | Set `JEV_BASE_URL=https://jevtypesafeai.com/api/v1/decide` | `JEV_API_KEY` |
| OpenAI Decisions | Fixed `/v1/decisions` endpoint with `gpt-6-luna` as the decision model | `THINKGEAR_OPENAI_API_KEY` |

The Jev endpoints use separate keys. For OpenAI Decisions, `THINKGEAR_OPENAI_KEY_ENV=OPENAI_API_KEY` explicitly selects the conventional variable. ThinkPixelGear excludes selected classifier keys from the Codex child environment. Keep keys out of TOML and command arguments.

Run `thinkgear decisions use jev` or `thinkgear decisions use openai`, then confirm the proposed fields. `thinkgear auth status` shows sources and field grants. `thinkgear decisions use local` stops external scoring. Remove a stored key with `thinkgear auth remove jev` or `thinkgear auth remove openai`, and clear environment overrides separately.
