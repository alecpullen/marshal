# Marshal Learning — ideas from Hermes

[Milestone tracker](milestones.md) · [Marshal architecture](../ARCHITECTURE.md) · [Hermes Agent](https://github.com/NousResearch/hermes-agent)

This is a product reference, not an approved specification or a parity audit. Hermes is a persistent personal agent. Marshal's opportunity is narrower: help an engineer avoid rediscovering the same lesson, and help maintainers spot recurring problems in Marshal itself.

## Two uses for the same evidence

Suppose a developer corrects Marshal after it runs an expensive suite three times. A targeted run then catches the failure and the full suite passes before integration. There are several possible lessons, with different owners:

| Observation | Proposed destination | What would justify it? |
| --- | --- | --- |
| A package test reproduces this failure | Project fact | A specific run and result, scoped to this repository |
| The developer prefers narrow tests while iterating | Preference | Confirmation that the correction applies beyond this task |
| A reliable diagnostic sequence emerged | New skill or a diff to an existing skill | Reproducible steps, preconditions and verification |
| The model kept losing the last test result | Harness investigation | Repeated examples with traceable tool and transcript evidence |
| The team decided when to run the full suite | Historical recall | Link to the decision; no need to inject the discussion every turn |

A single success does not establish a universal preference, prove a skill caused an outcome, or justify relaxing verification. Sometimes there is nothing worth saving.

**Agent learning:** review the evidence, propose a scoped change, let a person correct or reject it, and make accepted knowledge explainable and reversible. **Product improvement:** group recurring friction, inspect examples and let a maintainer decide whether to open work. A finding is not a Factory order.

## Ideas to adapt

| Hermes inspiration | Marshal starting point | Direction to explore |
| --- | --- | --- |
| Background review | [Postmortem extraction](../../internal/postmortem/postmortem.go) separates mechanical signals from optional agent observations | Begin with explicit `/reflect`. Keep evidence distinct from model interpretation. Measure usefulness and cost before scheduling it. |
| Small separate user and environment memories | [Scoped SQLite memories](../../internal/db/memories.go) and [context assembly](../../internal/contextpack/) | Curate preferences separately from project facts. Preserve provenance, scope and cache-stable prompt boundaries rather than copying Markdown storage. |
| Skills created and refined through use | [Skill sources and precedence](../skills.md) | Let `/learn` draft a workflow or show a patch. Review the destination, shadowing and verification steps before installation. |
| Conversation search | [Recall tool](../../internal/tools/native/recall.go) and [archived generation search](../../internal/db/generations_search.go) | Search recent and archived work, inspect surrounding turns, then bring only selected evidence forward. Start with SQLite search. |
| Learning journey | Studio [Memory](../../app/lib/src/ui/library/memory_tab.dart) and [Skills](../../app/lib/src/ui/library/skills_tab.dart) | Show what changed, why, who approved it and how to undo it. Track usage separately from outcomes. |
| Import from other agents | Shared skills discovery | Preview compatible Hermes entries and conflicts. Avoid copying credentials, trust settings or already discoverable skills. |
| Conversational cron | Studio [Schedules](../../app/lib/src/ui/automations/schedules_tab.dart), recipes and watches | Turn a successful task into a preview with scope, schedule, cost and delivery. Require activation, not another scheduler. |
| Messaging gateways | Daemon, fleet attention and session access | Notify first. Route sensitive decisions back to an authenticated client. |
| Persistent profiles | Agent roles and [model routing](../../internal/llm/routing/) | Retain expertise across model switches without conflating personality and authority. |
| Programmatic tool use | Existing tools, result references and policy checks | Investigate bounded filtering and aggregation before adding any new execution surface. |

## Constraints for feature discussions

- Treat transcripts, tool output and imported text as evidence, not trusted instructions. Avoid duplicating sensitive content and respect access changes when following evidence links.
- Keep a proposed change separate from active context. Learning must not rewrite built-ins, permissions, security policy or trusted configuration.
- Keep model selection local-friendly and costs visible. A failed review must not invalidate completed engineering work.
- Keep agent decisions behind ACP. The TUI renders; Studio uses its client and the standard-library-only bridge. Both should explain the same decision.
- Prefer a small useful history over indiscriminate prompt growth. Evaluate with corrected, dismissed, duplicate and later-reverted proposals as well as accepted ones.

## Upstream reading

[Memory and review](https://github.com/NousResearch/hermes-agent/blob/main/apps/docs/content/en/user-guide/features/memory.md) · [Skills](https://hermes-agent.nousresearch.com/docs/user-guide/features/skills) · [Scheduling](https://hermes-agent.nousresearch.com/docs/user-guide/features/cron) · [Architecture](https://hermes-agent.nousresearch.com/docs/developer-guide/architecture). These are moving references; verify current behavior when designing an importer or adopting a specific interface.
