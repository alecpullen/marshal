# ML-04: Project skill learning, classification, and refinement

**Status:** Specification approved by the user. No implementation plan or Factory order exists.

## Summary

ML-04 extends Marshal's existing skill system with six descriptive skill types and an explicit `/learn` flow. A user can ask Marshal to propose up to three independent, evidence-backed project skills in one run, or use a manual no-LLM path. New proposals may be workflows, checklists, templates, troubleshooting guides, standalone technical references, or command/tool recipes. Each draft can be edited, applied, or dismissed independently.

`/learn` gathers eligible evidence from the active session and, when useful, performs bounded read-only inspection of the current repository. It then uses a separate tool-free drafting pass. It never writes a skill without an explicit user apply action. A new accepted skill is an ordinary project skill discovered by the existing resolver in a later session; no parallel registry or precedence system is introduced.

The type is optional frontmatter metadata. It is displayed and filterable in the TUI and Studio skill managers, but does not affect discovery, precedence, prompt selection, loading, permissions, or execution. Existing skills are not backfilled. A missing or unrecognized type remains usable and displays as **Uncategorized**.

## Context and problem

Useful procedures, checklists, templates, troubleshooting notes, and technical explanations can be lost when an engineering session ends. Marshal already discovers project, global, built-in, and shared skills, but it does not offer an evidence-linked flow for learning new project skills or for making their kinds visible in skill management.

Persisting generated instructions without review could create inaccurate guidance, shadow an existing skill, or affect future sessions in ways the user did not intend. Repository-derived references also need auditable source boundaries. ML-04 therefore separates evidence retrieval, drafting, review, and application, preserves the existing skill stores and resolver, and requires explicit approval before a content write.

Project memories and skills remain distinct: memories capture facts and lessons in the memory system; a skill is reusable instruction or reference content that is loaded through the existing skill mechanism.

## Goals

- Provide an explicit `/learn` flow for up to three independent skill drafts per invocation.
- Support six skill types: workflow, checklist, template, troubleshooting, technical reference, and command/tool recipe.
- Ground drafts in cited evidence from the active session, bounded read-only repository inspection, or both.
- Allow file-only evidence when it supports a standalone reference or another well-grounded skill; make no drafting model call when evidence retrieval returns no usable evidence.
- Provide manual project-skill authoring and editing without an LLM.
- Require affirmative user approval before creating or changing skill content.
- Preserve the existing skill stores, precedence, discovery, and session load behavior.
- Let users classify managed project and global skills in the TUI and Studio without changing skill content or runtime behavior.
- Provide the same review and outcome through the TUI and Studio using the existing session/client seam.

## Non-goals

- Background, scheduled, or automatic skill generation or classification.
- Automatically applying a model-generated skill or refinement.
- Model-assisted generation or refinement of global skills. `/learn` authoring remains project-scoped.
- Editing or classifying built-in or shared skills.
- Changing the skill resolver, precedence, autoload behavior, prompt-selection behavior, permissions, or trust rules based on type.
- Creating a new learned-skill registry or a separate runtime source.
- Generating bundle assets, executable code, hooks, plugins, MCP servers, trust settings, or permissions.
- Executing command/tool recipes during `/learn` or when applying them. Later use remains subject to ordinary tool, sandbox, risk-classification, and approval rules.
- Searching other projects or sessions, or importing skills from another agent.
- Claiming that a skill caused a successful outcome merely because it was present during that session.

## Type vocabulary and compatibility

The optional `type` field has six recognized values. The frontmatter values use stable lowercase identifiers; management surfaces show the human-readable labels.

| Stored value | Display label |
| --- | --- |
| `workflow` | Workflow |
| `checklist` | Checklist |
| `template` | Template |
| `troubleshooting` | Troubleshooting |
| `technical-reference` | Technical reference |
| `command-tool-recipe` | Command or tool recipe |

The field is supported in both existing TOML and YAML frontmatter forms. It is optional. Existing skills without the field, and skills with an unrecognized value, continue to load and display as **Uncategorized**. Existing entries are not automatically classified or rewritten. A person may explicitly select one of the six recognized types for a managed skill.

Type is descriptive metadata only. It supports the skill-management display/filter and helps shape `/learn` drafts. It does not change resolver ranking, selection, autoload, tool policy, prompt injection, or how the skill body is loaded.

## User flow

### 1. Start `/learn` explicitly

The user invokes `/learn` in a project session. No background process starts a learning run. A pending draft from an earlier run does not block a new explicit run; each run creates distinct draft records and never replaces an existing proposal.

Model-assisted learning may be disabled or unavailable. In that case, `/learn` offers a manual path to create a project skill from a template or edit a project skill directly. The manual path makes no model call. It may create or refine project skills only; global skills may be classified manually through skill management, not generated or refined by `/learn`.

### 2. Gather bounded evidence

The evidence set may contain:

- Eligible, completed turns from the active session, subject to the turn-evidence limits and citation contract in [ML-01](ml-01-explicit-reflection-spec.md). It does not read other sessions or raw tool logs.
- Selected read-only source excerpts from the active project, gathered as needed during the explicit `/learn` command using the existing `repo.search` and `file.read` access and safety rules.

Repository retrieval is bounded to at most **three searches**, **five source files**, and **16 KiB of selected repository excerpts** supplied to the drafting pass, in addition to the ML-01 session-evidence limit. Retrieval runs before drafting. The final drafting pass receives the gathered evidence and cannot call tools. Searches are never started in the background or outside `/learn`.

Every file excerpt shown in a proposal includes its project-relative path and captured line range. Every session excerpt has a source-turn reference. The proposal retains the captured evidence snapshot and citations for review. If a cited file changes or disappears, its evidence is marked stale; the user must inspect the final skill content and explicitly acknowledge the stale source before applying. Stale evidence does not silently appear current.

If there are no eligible session turns but bounded repository evidence exists, `/learn` may draft from that file evidence alone, including a standalone technical reference. If neither session nor repository evidence is available after retrieval, the drafting model is not called; the user may take the manual path instead.

### 3. Draft up to three independent skills

A separate tool-free drafting pass may return up to three proposals. Each proposal is independently validated and has its own lifecycle. One invalid proposal does not discard other valid proposals; invalid drafts are rejected with a clear reason.

A proposal may be:

- **New skill:** a single flat Markdown skill file under the project's `.marshal/skills/` store. It may be any recognized type, including a standalone technical-reference skill.
- **Refinement:** a patch to one exact project skill Markdown file that was present in the active session's skill context. This includes skills that entered context through autoload and skills explicitly loaded during the session. Session or file evidence must justify the proposed change. A refinement may target `SKILL.md` in an existing project bundle, but it changes only that Markdown file and never creates, removes, or modifies supporting bundle assets.

The model infers one type per proposal. The user may override the inferred type while reviewing. An optional type hint at invocation is a preference, not a constraint: the model may choose another supported type if the evidence better fits it. A model may return fewer than three drafts or none.

Each proposal includes its purpose, type, rationale, cited turns and/or files, and complete proposed Markdown or a unified diff against the captured target. A command/tool recipe is text only; `/learn` does not run commands or tools to test it.

### 4. Review drafts in TUI and Studio

Drafts remain associated with the originating session so they can be inspected after reconnect, subject to that session's normal retention and access rules. TUI and Studio show the same evidence, content, status, and actions. Each draft can be edited, applied, or dismissed independently. Editing preserves the original generated text, rationale, and citations as provenance.

The review shows:

- Draft kind (new or refinement), recognized type, and full proposed content or diff.
- Target project and exact file identity.
- Validated skill name and frontmatter result.
- Cited session turns and captured file excerpts, including path and line range; stale-source warnings and acknowledgement when applicable.
- Current resolver result for the declared skill name and the copy that would resolve after apply, including shadowing consequences.

If a source turn is no longer accessible, its link must respect normal session access and deletion rules; the proposal cannot use a link to expose a deleted or inaccessible transcript. The user must confirm the final draft content directly if its citation can no longer be inspected. Captured repository excerpts remain available with the draft and are marked stale if the source changes or disappears.

### 5. Apply, validate, and undo content changes

Applying a draft requires a trusted project and explicit confirmation of the displayed final content and destination. New skill content is written only as one flat Markdown file beneath the trusted project's `.marshal/skills/` store. A refinement changes only its selected skill Markdown file, including the `SKILL.md` of a bundle when selected. The operation refuses invalid names, paths outside the project skill store, ambiguous targets, built-in/shared/global targets, or a target whose contents changed since review. A new draft never creates a bundle or supporting file.

Marshal validates the written skill using the existing parser and naming rules, then checks how the ordinary resolver will select it. Failed validation or resolution verification is not reported as success; writes are atomic where possible and prior bytes are retained for recovery. A newly applied skill affects later discovery only; the current session's skill index and loaded content are not changed.

An applied content change can be reverted only while its target still exactly matches the content ML-04 applied. Revert restores the previous bytes for a refinement or removes a new file, and refuses to overwrite subsequent content edits.

### 6. Classify existing managed skills

TUI and Studio skill management display the type of each skill, show missing or unknown values as **Uncategorized**, and allow filtering by type. The surfaces allow a user to explicitly assign or change the type of a Marshal-managed **project** or **global** skill. They do not offer this action for built-in or shared skills.

Changing a type is a direct, user-authorized metadata save with clear feedback; it requires no LLM call or separate model review. Project type edits require a trusted project. Undo restores the prior type only if the current type still equals the value ML-04 set; it preserves unrelated content edits and refuses if the type has since been changed again. Existing skill content and resolution remain unchanged by a type edit.

## Scope and trust boundaries

- New and refined skill content through `/learn` is project-scoped. Global skills can be classified but are not generated or refined by this flow.
- Project writes require the repository to be trusted. Trust does not follow from evidence or a skill proposal.
- Global type edits write only to Marshal's user-owned global skill store. Built-in and shared skill stores remain read-only.
- Repository inspection is read-only and uses normal `repo.search` and `file.read` policy and path handling. The drafting model receives only the bounded selected evidence; it cannot search or call tools.
- Source transcript references and snapshots remain subject to session retention and access control. Repository excerpt snapshots belong to the originating draft and are not a general file archive.
- Skill content remains ordinary instruction text. Approval grants no capabilities, changes no tool policy, and runs no code.
- The TUI renders through the existing ACP client seam. The Studio uses its existing client and standard-library-only bridge contract; no internal Go types cross into `web/`.

## Persistence and lifecycle

Each `/learn` run is a distinct session-owned result containing zero to three independently reviewable drafts and any per-draft validation errors. The evidence snapshot, source references, original proposal, user-edited proposal, target identity, and lifecycle outcome are retained under the session's normal retention rules.

```text
explicit /learn -> bounded retrieval -> tool-free drafting
                                      ├─ draft A -> edit -> apply or dismiss
                                      ├─ draft B -> edit -> apply or dismiss
                                      └─ draft C -> edit -> apply or dismiss
applied content -> safely reverted only if the applied file is unchanged
manual type edit -> immediate metadata save -> undo if the type is unchanged
```

A later explicit `/learn` can create another set of drafts while older drafts remain pending. It never silently overwrites them. A completed result is shown after reconnect without rerunning retrieval or drafting. Drafts are not active skills and do not enter prompt context; only an applied skill is available to normal discovery in a later session.

## Failure behavior

- **No evidence:** do not call the drafting model; offer the manual path. File-only evidence is sufficient when it supports a draft.
- **No reusable knowledge:** report no proposal; do not create an empty skill.
- **Model disabled or unavailable:** use the manual project-only authoring path; do not call a model.
- **Bounds reached:** stop repository retrieval at the configured caps and show the exact evidence gathered; do not exceed the limits.
- **Invalid model output or citation:** reject that draft independently; retain other valid drafts from the same run.
- **Cancellation or timeout:** retain completed session work and existing drafts; create no partial new draft or skill write and do not retry automatically.
- **Busy session:** decline `/learn` while another turn or active `/learn` run owns the session busy state; do not queue it. Pending review drafts do not block a later explicit run.
- **Search/read failure:** report which retrieval step failed; do not claim a source was inspected. Draft only from remaining evidence if it still supports the proposal, otherwise return no draft.
- **Stale evidence:** retain the captured excerpt, mark its source changed/missing, and require explicit user acknowledgement before apply.
- **Changed target or resolution conflict:** require fresh review against the current target/resolver state; never merge, overwrite, or apply silently.
- **Write, validation, resolver, or undo failure:** report a clear error, preserve recoverable content, and leave unrelated files and metadata untouched.
- **Client disconnect:** do not cancel the session-owned retrieval/review; reconnect shows completed results without rerunning model calls.

## Acceptance criteria

1. A scripted session with reusable knowledge produces at most three independent drafts from a bounded evidence set, with accurate turn and file citations and a tool-free final drafting pass.
2. A session with no turns but sufficient repository evidence can produce a file-cited technical reference; if retrieval yields no usable evidence, the drafting model is not called.
3. Repository inspection never exceeds three searches, five source files, or 16 KiB of selected repository excerpts; proposals report the exact paths and line ranges inspected.
4. Model-disabled use supports manual project-skill creation/editing without an LLM; `/learn` never writes global skill content.
5. New skill proposals create one flat Markdown file. A refinement changes one project skill Markdown file, including a bundle's `SKILL.md` without modifying supporting assets.
6. The fixed type vocabulary is parsed and displayed; absent or unknown values remain loadable and appear as Uncategorized. No automatic type backfill occurs.
7. A user can edit the type of a managed project or global skill in TUI or Studio; filters and details agree across both surfaces. Built-in/shared skills cannot be classified through Marshal.
8. Type metadata does not change discovery, precedence, prompt selection/loading, authority, permissions, or execution. A type edit is immediate and undo restores only the prior type when safe.
9. TUI and Studio show the same draft evidence, stale warnings, content/diff, type, destination, shadowing preview, and independent lifecycle state after reconnect.
10. Applying a content draft requires a trusted project and explicit confirmation; invalid/ambiguous targets, stale target contents, untrusted projects, path escapes, and built-in/shared/global targets are refused without unintended writes.
11. The ordinary resolver is checked after apply; current-session skill state remains unchanged; safe content undo refuses to overwrite subsequent file edits.
12. One invalid draft does not discard valid drafts from the same run. Cancellation, timeout, retrieval failures, concurrent invocation, disconnect, save failure, and stale evidence have deterministic injected tests; live-model wording is not a release gate.
13. A TUI/Studio walkthrough demonstrates manual and model-assisted drafting, repository evidence and citations, type filtering/editing, apply, next-session discovery, safe refusal, and undo. No Factory order is submitted as part of this milestone.

## Existing behavior to preserve

- The four skill sources, identity rules, and precedence in [`docs/skills.md`](../skills.md).
- Existing `/skills` discovery, install, remove, load, autoload, and resolver display behavior.
- Project writes remain constrained to trusted project-managed locations; shared and built-in skills remain read-only.
- A session's skill index and loaded skill body do not mutate mid-session.
- Skill type is optional metadata and never becomes a permission or policy input.
- The TUI remains on the ACP client seam and `web/` remains standard-library-only.

## Dependencies and sequencing

ML-04 depends on the active-session evidence and citation contract in [ML-01](ml-01-explicit-reflection-spec.md), the review and safe apply conventions in [ML-02](ml-02-proposal-review-spec.md), and the current skill resolver and managed project/global stores. Its optional type metadata does not depend on ML-03's preference store. The implementation plan must be authored only after the referenced specifications and this revised spec are approved. No plan, branch push, Factory dry-run, or Factory submission is part of this design review.
