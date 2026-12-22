# ML-02 — Proposal review and application

**Status:** Revised written spec ready for review; implementation planning deferred.

**Roadmap:** [Marshal Learning milestones](milestones.md) · [Hermes research reference](README.md) · [ML-01: Explicit session reflection](ml-01-explicit-reflection-spec.md) · [ML-03: Personal working preferences](ml-03-personal-preferences-spec.md)

## Context and goal

ML-01 makes `/reflect` a bounded, tool-free review of recent completed turns. Its durable Reflection entry is advisory: it does not change active knowledge. ML-02 adds the human-controlled step between a project lesson and project memory. A valid Reflection lesson becomes a durable pending suggestion, remains out of prompts until approved, and can be edited, dismissed, or safely undone after approval. ML-03 extends the same Reflection result with an optional, separately reviewed personal-preference candidate; it is not stored in this project suggestion ledger.

The repository already has scoped SQLite memories. Tentative project memories are not injected; confirmed project memories and non-stale workspace/global memories are. The Studio Memory tab can confirm, mark stale, delete and promote memory rows, while the TUI has a memory browser. Neither surface has a durable, evidence-linked suggestion lifecycle. ML-02 adds that lifecycle without replacing the existing memory store or changing the rules for shared scopes.

## Scope and relationship to ML-01

- ML-02 applies only to Reflection results produced after ML-02 is available. It does not backfill existing Reflection entries.
- It supersedes ML-01's “no approval queue” behavior only for those new results. ML-01 by itself remains an advisory-only release; its evidence selection, model request, response validation, cancellation and `/postmortem` behavior are unchanged.
- Every valid Reflection result automatically queues its project lessons, subject to the exact-match rules below. A valid result with no project lessons creates no project suggestions, even if it includes an ML-03 preference candidate. Candidates already covered by active knowledge or an existing project suggestion are reported as such rather than duplicated.
- ML-03 may add a separate preference proposal from the same `/reflect` response. It has a host-local ledger, lifecycle and client controls distinct from the project suggestion; approval or dismissal of one never decides the other. See [ML-03](ml-03-personal-preferences-spec.md).
- Suggestions in this spec remain project-scoped. Workspace/global promotion remains a separate explicit memory action. Skill installation, fleet-wide preference sharing and background reflection are out of scope.

## Proposal record and lifecycle

Persist suggestions as separate records in the project's database. Do not encode them as tentative `memories` rows. Each suggestion retains:

- A stable suggestion ID, owning project ID, and a normalized hash of the immutable original lesson. There is at most one suggestion per project and original-lesson hash, enforced transactionally.
- Its original model-generated lesson and its current, editable lesson text.
- A memory kind, initially `fact`, editable among `fact`, `architecture` and `decision` before approval.
- One immutable source record per Reflection entry: Reflection entry ID, session ID, generation, cited turn references and that candidate's model-generated rationale. Rationale is untrusted display text and is not editable in this milestone. Exact duplicates append source records rather than replacing them.
- Its state, creation/update timestamps and a revision used to reject stale edits or actions.
- On approval, the linked project memory ID and exact before/after memory snapshots sufficient to verify and undo a reuse or refresh safely.

The lifecycle is:

```text
pending ── approve ──> approved ── safe undo ──> undone
   └────── dismiss ──> dismissed
   └── approve when only shared-scope memory covers it ──> covered
```

Editing changes only the pending lesson text or kind; it does not modify the original lesson, rationale, citations, or active memory. Dismissed, covered and undone records remain as resolved history and are not automatically reopened. An exact repeated candidate may add source citations to its existing record, but does not change its resolved state.

## Creation, deduplication and evidence

For each candidate from a valid `/reflect` result:

1. Validate and retain only the source turn references ML-01 supplied. Do not add evidence from another session, generation, project, file or tool log.
2. Normalize the original lesson using the same rule as memory content deduplication (lowercase, collapse whitespace, trim; punctuation remains significant). Matching is exact after normalization; there is no semantic/fuzzy matching.
3. If an exact pending suggestion exists for this project, merge the new citations into it without replacing the user's current lesson or kind. If an exact resolved suggestion exists, retain its state and append the new citations. Do not reopen it.
4. If an exact non-stale memory already active in this project's context exists, do not create a pending suggestion. The Reflection result reports it as already covered. If an exact tentative or stale project memory exists, keep the suggestion pending; approval may reuse that row.
5. Otherwise create a pending suggestion. The result reports the number of new suggestions, merged suggestions and already-covered/already-reviewed candidates.

Persist only stable references, not copied transcript excerpts. The detail view opens the source session at the cited turn or turns, whether the cited generation is active or archived, when they remain accessible. If all cited turns have been deleted, keep the suggestion and show the source as unavailable, but disable approval; dismissal remains possible. If at least one cited turn remains accessible, the user can inspect the available evidence and decide.

Render the original lesson and all rationales as inert text. While a suggestion is pending, only its current lesson text and kind are editable; its original lesson, source rationales and source references are immutable. Build source navigation only from validated session/generation/turn identifiers. A suggestion can be read or changed only through the project/session that owns it.

## Approval, scope and undo

Approval is the user's confirmation. The server applies the proposal atomically and records the result:

- With no exact memory row in this project, create a confirmed, project-scoped memory using the reviewed lesson and kind. It becomes eligible for subsequent prompts; it does not rewrite a prompt already in progress.
- If an exact tentative or stale project row exists, reuse it and make it confirmed, updating its kind, source-session reference and update time. Retain the prior row state for undo.
- If an exact confirmed project row appeared after the suggestion was queued, explicit approval refreshes its kind, source-session reference and update time, but preserves the existing wording. Retain the prior row state for undo.
- If an exact non-stale workspace/global row appeared after the suggestion was queued, do not mutate it or create a project duplicate. Resolve the suggestion as `covered` and explain that the shared memory is unchanged.

When a user requests undo, compare the linked project row with the exact state ML-02 applied. If unchanged and still project-scoped, delete a row created by this approval, or restore the saved prior state of a row reused/refreshed by it. Mark the suggestion undone. If the row has since changed, been marked stale or promoted, report that undo is unsafe and leave both the row and suggestion state unchanged. Undo never deletes or rewrites a workspace/global memory.

All state transitions and memory changes are server-side operations scoped to the owning project. Approve, dismiss and undo must be idempotent under repeated or concurrent requests. A transition from `pending` has one winner; retries observe the committed state rather than applying a second memory mutation.

## Client surfaces and data flow

The agent side owns selection, scope checks, database writes and state transitions. The TUI renders through `internal/acpclient`; Studio calls the project's session through the standard-library-only web bridge contract and its client. Both clients use the same semantics and read-after-write state.

- Extend the existing TUI memory browser and Studio Library Memory tab; do not add a new screen. Show pending suggestions separately from active memories and resolved history.
- Suggestion details show current and original lesson, kind, rationale, source session/generation, cited turns and source availability. Provide edit/kind selection, approve and dismiss for pending suggestions; provide undo for an approved suggestion only while safe. Resolved records are readable but not automatically actionable.
- Append a server-generated summary to the Reflection entry indicating which candidates were newly queued, merged into existing suggestions, or already covered/reviewed. This is a result-time summary; later status changes appear in the memory surfaces.
- Approval affects context assembly only at the next normal prompt boundary. It must not rewrite earlier messages or alter an in-flight prompt prefix.

## Session contract

Add distinct agent-side session operations to list suggestions and their source availability, edit a pending suggestion, approve it, dismiss it, and undo a safe approval. Each operation is addressed through the current session; the owning project is derived server-side, never trusted from a caller-supplied project path. Listing includes pending suggestions and resolved history, with pending items separate from active memories. Mutations return the updated suggestion or a clear state/conflict error.

The validated Reflection result may also contain the optional ML-03 `possible_preferences` candidate. ML-02 does not reinterpret or reclassify project lessons as preferences and makes no second model call. The same Reflection detail can show the independent ML-03 preference proposal, but its storage and state transitions are owned by the host preference ledger. Candidate creation must be idempotent and recoverable from the structured Reflection record; a preference-ledger failure must not silently change the project's suggestion state. The Studio bridge and TUI must present distinct controls and IDs so action on one record cannot mutate the other.

Edits and state-changing operations include the suggestion revision last read by the client. A stale revision is rejected without mutation so two clients cannot silently overwrite one another. Approval and source navigation revalidate project ownership and cited-turn availability on the agent side. The current `session/memory_suggestions` operation is specifically for cross-project memory-promotion hints and must keep that meaning; ML-02 uses separate suggestion operations. Studio's standard-library-only bridge contract exposes the same list/edit/approve/dismiss/undo semantics.

## Atomicity and failure behavior

The valid Reflection entry, its candidate suggestion inserts/updates, and the transcript branch tip are one durable commit. If any part fails, none of those changes are visible or persisted. Existing ML-01 behavior for provider failure, cancellation, timeout, invalid output, stale evidence and unavailable persistence remains: no partial Reflection entry and no proposal changes. There is no automatic retry.

Suggestion edits, approve/dismiss transitions, memory writes, and undo are each atomic. A failed operation leaves its previous state intact and returns a clear status to the client. A source that disappears between display and approval is revalidated by the agent side; approval is refused if every cited turn has become unavailable. No action may read or mutate another project's suggestion or memory.

## Verification and release gates

Use injected providers, isolated project databases and persisted sessions; live model wording is not a gate.

| Case | Acceptance check |
| --- | --- |
| Auto-queue and reconnect | A valid Reflection with project lessons creates durable pending suggestions automatically. TUI and Studio read the same records after reconnect; a result with no project lessons creates none. Older Reflection entries are unchanged. When ML-03 is enabled, its optional preference candidate is independently available in the same detail and survives reconnect without changing project-suggestion state. |
| No premature activation | Pending and dismissed suggestions never enter the context pack. Approving a new suggestion creates a confirmed project memory visible to the next normal prompt, not the current prompt. |
| Edit and evidence | Edit lesson/kind, reload, and verify the original lesson, rationale and turn references remain unchanged. Source navigation reaches only cited turns in the owning project, including after rollover into archived generations. |
| Source deletion | Delete cited source turns. The suggestion remains, shows unavailable evidence, and cannot be approved when all citations are gone; it can still be dismissed. |
| Exact dedup | Repeated pending candidates merge citations without overwriting user edits. Resolved candidates do not reopen. Active memory suppresses a new suggestion. Similar-but-not-exact lessons remain distinct. |
| Apply and undo | New approval creates one confirmed project memory. Tentative/stale project rows are reused; a matching confirmed project row is refreshed only on explicit approval and keeps its wording. Shared-scope rows are not changed. Undo removes/restores only an unchanged linked project row; a changed/promoted/stale row is left untouched with a clear refusal. |
| Concurrency and atomicity | Concurrent duplicate reflections and repeated approvals create no duplicate suggestions or memories. Inject each persistence failure and verify the Reflection entry, branch tip, proposal state and memory row remain all-or-nothing. |
| Client states | Both clients cover pending, empty, dismissed, approved, undone, covered, loading, stale, unavailable and failure states using existing UI conventions. |

## Decisions, assumptions and non-goals

- **Separate suggestions from memories:** pending items need editable content, immutable evidence, review state and a reversible apply record; they are not active memory rows.
- **Automatic queue, explicit application:** new valid Reflection candidates are queued without a second user action, but only a person can approve them into active project context.
- **No reclassification of project lessons:** The project memory kind defaults to `fact` and the reviewer can select an existing kind. ML-03 adds a distinct optional preference candidate to ML-01's same tool-free Reflection response; ML-02 does not transform or duplicate it into a project lesson.
- **Exact dedup only:** use normalized text equality, not embeddings or a model decision. Preserve the first proposal's user edits when merging later evidence.
- **No historical migration:** previous Reflection entries are not converted; rerunning `/reflect` is the available path to create a suggestion from new evidence.
- **Scope and source safety:** proposals never widen scope, copy cited transcript text, or retain inaccessible source content. A source-less item cannot be approved.
- **Out of scope for this project-suggestion ledger:** active personal-preference storage and prompt injection (specified separately in ML-03), skills, general activity analytics, cross-session recall, semantic deduplication, restore/reopen controls for resolved project suggestions, shared-scope application, background review, new TUI/Studio screens, and any Factory side effect.

**Open design questions:** None. Implementation planning and Factory submission remain deferred until the written spec is reviewed and separately authorized.
