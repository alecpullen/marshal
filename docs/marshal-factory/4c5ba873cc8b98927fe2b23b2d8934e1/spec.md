# ML-03 — Personal working preferences

**Status:** Written spec ready for user review. ML-01 and ML-02 are revised to support this design and need review again. Implementation planning is deferred.

**Roadmap:** [Marshal Learning milestones](milestones.md) · [Hermes research reference](README.md) · [ML-01: Explicit session reflection](ml-01-explicit-reflection-spec.md) · [ML-02: Proposal review and application](ml-02-proposal-review-spec.md)

## Context and goal

A correction in one project may reveal a useful local convention, but it does not by itself establish a preference that applies everywhere. ML-03 gives Marshal a separate, human-controlled way to capture how a person prefers to work across projects without confusing that preference with a project fact, an authored instruction, or an active permission.

A single explicit `/reflect` may propose one **possible preference** from its bounded session evidence. It is a tentative inference, not a fact about the user. The user can edit it and explicitly confirm that it should apply across projects on this host. If no model is available or the user does not want preference inference, they can write a preference themselves or turn an existing project suggestion into a preference proposal without another model call.

Approved preferences are stored separately from project/workspace/global memories and authored instructions. They are low-priority defaults, visible to projects served by the same local Marshal user/daemon, and never shared with remote fleet hosts in v1.

## Scope and relationship to ML-01 and ML-02

- ML-03 extends the existing `/reflect` response contract with an optional, distinct `possible_preferences` result. It uses the same explicit invocation, evidence snapshot, configured model, tool-free request, deadline and cancellation lifecycle as the project lessons. It makes no additional inference call.
- Preference inference occurs only as part of a person-triggered `/reflect`; there is no scheduled, automatic or background model use. The user can disable preference inference while retaining the existing project-lesson review. No automatic fallback model is selected.
- A valid candidate may be derived from one session, but must be clearly worded as a possible working preference and cite the source turns. The user, not the model, confirms whether it applies across projects.
- ML-02 continues to own the project-scoped lesson suggestion. ML-03 creates a separate host-scoped preference proposal from a preference candidate, shown alongside—but independent from—the project suggestion in its review detail. Approving, editing or dismissing either does not silently change the other.
- Only `/reflect` results created after ML-03 is available can produce inferred preference proposals. Existing Reflection entries are not rescanned. A user may still manually create a preference or convert an existing ML-02 project suggestion into a separate preference proposal.
- ML-01 and ML-02 remain prerequisites for inference proposals; manual preference creation and management work without a model or a Reflection run.

## Preference, proposal and scope model

Keep three concepts distinct:

1. **Preference proposal:** a reviewable, host-local suggestion, not included in prompts. It has a stable ID, normalized-content fingerprint, origin (`reflection` or `project-suggestion`), state, revision and timestamps. An inferred proposal retains its original model text, rationale, Reflection ID, source session/generation and cited turn references as immutable provenance, plus separately editable proposed text. A project-suggestion conversion retains a link to the source suggestion and has user-reviewed wording. Editing a proposal never changes its origin evidence.
2. **Active preference:** a distinct host-local record containing the user's wording, active state and provenance to the proposal/source, or an explicit manual-authoring event. It is not a `memory` row and is not project/global memory. A person entering a preference directly is the explicit authorization to create it; it becomes active on save. Only active records are included in future prompt snapshots.
3. **Forgotten tombstone:** a minimal non-active record that prevents an identical preference from being proposed again automatically. It contains no preference wording or rationale; retain only the identifier, normalized fingerprint, lifecycle timestamps and the minimal source reference needed to explain its origin. The source Reflection itself remains governed by normal session retention unless the user deletes that session.

Use a host-local SQLite preference ledger, separate from project memory records and project suggestion records. The ledger belongs to the local Marshal user/data boundary. A preference is available to projects that same local user/daemon serves, but is not copied to or synchronized with remote fleet hosts. A remote host has its own independent ledger. Cross-host sharing is explicitly deferred.

Preference records are not authored project instructions. They cannot select tools, alter trust, change permission policy, weaken security rules, or outrank explicit instructions.

## Inference and proposal creation

The existing `/reflect` request remains one tool-free model call. Extend its validated JSON contract with an optional `possible_preferences` array of zero or one item. Each item contains:

- `preference`: concise proposed behavior, phrased as a tentative, general working preference rather than a project fact;
- `rationale`: concise evidence-based reason it may apply beyond the current task;
- `turns`: one or more distinct references from the bounded evidence snapshot.

Do not infer a preference from a bare outcome, an assistant's unverified claim, or a correction that only establishes project-specific correctness. One-session evidence is permitted but must be labeled as an inference requiring cross-project confirmation. Reject malformed fields, invalid citations, more than one preference candidate, or tool-call responses under the same whole-response validation policy as ML-01. An empty preference array means no preference was inferred. The result remains advisory and changes no active behavior.

Candidate inference is included in the one explicit `/reflect` request by default; the command itself is the user's opt-in to a bounded review. A local user setting can disable this optional field. This default never schedules or triggers a model call outside a person-invoked `/reflect`, and it adds no second call. Disabling preference inference does not disable project lessons. If preference inference is disabled or no LLM is available, all manual preference operations below remain available and make no LLM call. If the configured model call itself cannot run, ML-01's existing failure behavior applies; no result or proposal is fabricated.

For each valid candidate, the agent side creates or deduplicates a separate pending preference proposal, then exposes it in the same Reflection review detail as a **Possible preference**. The project suggestion and preference proposal have separate IDs, revisions, state transitions and controls. The person may edit the preference wording before approval, approve it as a cross-project default, or dismiss it; the same person can independently leave, edit, approve or dismiss the project suggestion.

The preference candidate and its validated source references are persisted with the Reflection result so proposal creation can be retried deterministically if the host preference ledger is temporarily unavailable. Use an idempotency key derived from the Reflection entry and candidate index; reconnect/re-read may reconcile the ledger from that already validated result, but must never call a model again. Report a ledger persistence failure clearly and do not claim a preference proposal was saved until it is durable. Project suggestion atomicity remains as defined by ML-02.

## Deterministic no-LLM paths

The preference manager and the ML-02 suggestion detail provide two user-driven paths that never invoke a model:

- **Create manually:** the user enters the preference wording and saves it as an active preference. That direct user-authored action is the explicit authorization; no model rationale, inference, proposal step or fabricated citations are attached.
- **Propose a project suggestion as a preference:** the user selects an existing ML-02 suggestion and creates a separate pending preference proposal prefilled with its current reviewed lesson. The user must review/edit and explicitly confirm the cross-project scope before approval. This does not approve, dismiss, edit or otherwise mutate the project suggestion.

These paths are available whether preference inference is disabled, provider access is unavailable, or the user simply prefers to author the preference. Existing active-preference duplicate handling applies to manual creation and inferred or converted proposals alike.

## Deduplication and lifecycle

Normalize preference text for exact matching by lowercasing, collapsing internal whitespace and trimming leading/trailing whitespace; punctuation remains significant. Do not use semantic similarity or another model call. Enforce uniqueness transactionally within the local host ledger.

- If the exact normalized wording matches an active preference, report that it is already covered; do not create or alter an active record.
- If it matches a pending proposal, merge new Reflection citations into that proposal without overwriting its edited wording, original text, rationale or state.
- If it matches an approved, dismissed, forgotten or otherwise resolved record, retain that state and provenance; do not automatically reopen it. New evidence may be appended to an existing proposal's source list without changing the person's decision. A forgotten tombstone remains text-free.
- Similar but non-identical preferences remain separate. Combining or rewriting them is a user action, not an automatic merge.

Lifecycle:

```text
inferred / converted proposal ── approve ──> active preference ── edit / forget ──> active / forgotten
           └────── dismiss ──> dismissed
manual create ────────────────────────────> active preference
exact duplicate of active ───────────────> covered
```

A proposal is independently editable until approval. For an inferred proposal, its original model wording, rationale and citations are immutable; approval applies only the latest user-reviewed wording. A proposal citing deleted or inaccessible source turns remains visible but cannot be approved when all cited evidence is unavailable. It may still be dismissed. Directly created preferences have no transcript citation requirement because the user's action is the evidence; project-suggestion conversions retain their source link and revalidate it before approval.

Approval creates a confirmed active preference in the host ledger. Editing an active preference or forgetting it is a direct user action in the preference manager; neither requires a new model review. Edits take effect at the next normal prompt boundary. Forgetting removes the preference text, rationale and other copied content from active storage and prompt snapshots, leaves only the minimal tombstone, and takes effect at the next prompt boundary. It does not delete the source Reflection session. No undo operation is specified for forgotten preferences.

## Prompt behavior and conflict precedence

At each normal turn boundary, snapshot active preferences from the local ledger into a distinct **Personal preferences** prompt section. Do not inject pending proposals, dismissed items, tombstones, stale/replaced text, or the proposal's model rationale. Preference changes during an active turn do not rewrite its prompt or cache-stable prefix; the next turn sees the new snapshot. Preferences are not added to project memory, project files or authored instructions.

Treat every preference as a low-priority default. System/developer policy, the current user request and applicable project instructions take precedence. A preference never grants or removes permissions, changes trust, or overrides a safety rule. If two active preferences appear to conflict and the difference matters to the current task, do not choose by recency, infer a winner, or make another background model call: ask the user for clarification. If the conflict is irrelevant, proceed without treating either preference as a binding instruction.

## TUI, Studio and session boundaries

The agent side owns storage, deduplication, source validation, prompt snapshots and state transitions. TUI and Studio use the same session/service semantics; the TUI renders through the ACP client seam, and Studio uses the standard-library-only bridge contract. Neither client independently decides scope or edits prompt content.

Extend the existing TUI memory browser and Studio Library Memory surface with a clearly separate **Preferences** section. Show pending proposals, active preferences and resolved history distinctly. For inferred proposals, show the tentative label, editable wording, rationale, cited turns and source navigation. For manually created preferences, identify the user as the author and do not display fictional evidence. Provide review/edit/approve/dismiss for pending proposals, and direct edit/forget for active preferences. Display source unavailability and persistence/provider failures as explicit states. Do not add a new screen or create duplicate visual treatment for existing memory items.

All operations derive the local user's host identity and preference ledger server-side. A project/session cannot read or mutate a different host's ledger. TUI and Studio display the same state after reconnect. Existing session/project authorization and source retention rules continue to apply.

## Atomicity and failure behavior

- Validate Reflection output and citations before saving any candidate. Invalid model output creates no preference proposal; ML-01's whole-result failure behavior applies.
- Persist each proposal idempotently by Reflection ID and candidate index. A transient host-ledger failure must not lose the validated candidate: retain the structured candidate with the durable Reflection entry and reconcile from it on reconnect/read without re-inference. Until reconciliation commits, report that the proposal is not yet available for review. A failed manual create, conversion, edit, approval or forget leaves its previous durable state unchanged and returns a clear error.
- Approval checks proposal revision, source availability where applicable, host ownership and deduplication within one ledger transaction. Concurrent or repeated requests have one committed effect; stale revisions are rejected without overwriting edits.
- If an identical active preference appears after a proposal is queued, approval resolves the proposal as covered and does not silently overwrite or refresh the existing preference. The user can edit the active record directly if desired.
- Editing or forgetting an active preference and recording its new state is atomic. If prompt snapshot loading fails, do not silently use a stale or partially applied preference set; surface an unavailable status through the existing session error path.
- Provider failure, user cancellation, timeout, invalid response or disabled inference never prevents manual management and never triggers an automatic provider switch or background retry. Normal `/reflect` behavior and completed engineering work remain unaffected.

## Verification and release gates

Use isolated host ledgers, isolated projects and injected providers. Do not require live credentials, a remote fleet host or a live model's wording.

| Case | Acceptance check |
| --- | --- |
| Reflection contract | One explicit `/reflect` makes at most one tool-free configured-model call. A candidate has valid cited turns and is labeled tentative; no candidate is fabricated from a test result alone. Disabled preference inference still returns project lessons without a second call. Invalid or excess preference output rejects the whole response. |
| Independent proposals | A Reflection can create a project suggestion and a separate preference proposal. Editing, approving or dismissing either leaves the other unchanged. Reconnect in TUI and Studio shows the same state. |
| Confirmation and scope | A one-session candidate is never active before explicit approval. Approval creates only a host-local preference, visible to projects served by that local user/daemon and absent on a remote-host fixture. No project/global memory row or project file is written. |
| No-LLM paths | With preference inference disabled and with no provider configured, directly create an active preference and convert an existing project suggestion into a separate pending preference proposal without a provider call. Manual creation takes effect as the explicit user action; conversion still requires review/approval and leaves the source suggestion unchanged. |
| Dedup and evidence | Exact normalized duplicates merge citations without overwriting edits or reopening resolved proposals. Active duplicates are covered, punctuation-distinct candidates stay separate, deleted inferred sources block approval, and manual proposals work without fabricated citations. |
| Lifecycle and privacy | Directly edit an active preference and verify the next prompt boundary sees the new wording, not the current prompt. Forget it and verify the next boundary omits its text; the ledger retains only the minimal tombstone and source session retention remains independent. |
| Prompt precedence | Inspect prompt assembly for a distinct Personal preferences section, exclusion of proposals/tombstones, stable in-turn snapshot, and instruction precedence. Conflicting preferences are not auto-resolved; when material, the agent asks the user. Preferences never affect permission/trust checks. |
| Persistence and concurrency | Inject ledger failures at proposal creation and mutation boundaries. A durable Reflection candidate reconciles on reconnect without another inference call; no mutation claims success before commit. Concurrent duplicate creation/approval, stale edits and retries produce one consistent result. |
| Client states | TUI and Studio cover empty, pending, edited, active, dismissed, covered, forgotten, inaccessible source, loading, stale revision, unavailable provider/ledger and error states using their existing UI conventions. |

## Decisions, assumptions and non-goals

- **A preference is not a global memory:** it has a distinct host-local ledger and prompt section, so project facts and personal working defaults retain different meaning and lifecycle.
- **One-session inference is only a proposal:** user confirmation is required to establish cross-project scope. Only one possible preference is accepted per Reflection, limiting overgeneralization. Similar proposals are not semantically merged.
- **Model use is explicit and bounded:** inference is folded into the user-triggered `/reflect` call, with no background/scheduled calls, extra provider call, or automatic provider switching. Candidate inference defaults on only within that explicit command and a local toggle disables it; direct user-authored paths remain deterministic and available.
- **Local-host boundary:** v1 shares preferences only among projects served by the same local Marshal user/daemon. Fleet-wide preference synchronization is a later design, not an implied side effect.
- **Prompt precedence:** preferences are low-priority defaults and never change authority. Conflicts are resolved by the user only when they affect the task.
- **Storage/reconciliation assumption:** the host-local preference ledger is a distinct SQLite store from project-scoped memories/suggestions. Since a Reflection result and its preference proposal cross storage boundaries, the validated candidate remains durably attached to the Reflection and is reconciled idempotently by its Reflection ID/index; this is deterministic persistence work, not background inference.
- **Out of scope:** fleet sync, background or scheduled reflection, additional model calls or model routing, semantic preference deduplication, automatic preference inference from all sessions, project-wide preference propagation, preference-driven permission/trust changes, skill learning, general analytics, deleting source sessions as part of forgetting, and Factory work.

**Open design questions:** None. This spec and the linked ML-01/ML-02 revisions are ready for review. No implementation plan or Factory handoff is authorized by this document.
