# Session working ledger

**Status:** Design approved; implementation planning pending.

## Context

Marshal replays bounded conversation history and rebuilds working context for each model request. The context pack already has a volatile tail for per-request state such as todos, semantic snippets, and tool output. Todos track actions, but they do not reliably preserve the goal, constraints, decisions, findings, and next step needed to resume a long task. The session sheet is the existing TUI surface for session details and is read-only today. The session database and ACP session/client seam provide the persistence and UI boundaries for this feature.

The ledger is distinct from durable project memory: it belongs to one active session and is not carried into a new session.

## Goals

- Preserve compact, useful task state across prompt-history compaction and process/daemon reconnects.
- Let the agent update task state deliberately and let the user inspect and edit it.
- Keep the ledger out of the cache-stable prompt prefix.
- Make compaction a conservative fallback, not an unrestricted automatic memory-extraction pass.

## Approved design

### Record and persistence

Add a `session_working_state` table with one row per owning session:

- `session_id TEXT PRIMARY KEY REFERENCES agent_sessions(id) ON DELETE CASCADE`;
- `revision INTEGER NOT NULL`;
- `record_json TEXT NOT NULL`.

Use a versioned JSON record, following the repository's existing owner-scoped record pattern. Version 1 has these fields:

- `version`: integer, `1`;
- `goal` and `next_step`: either `null` or one ledger item;
- `constraints`, `decisions`, `findings`, `open_questions`: arrays of ledger items;
- `pending_compaction_updates`: array of suggestion records with `id`, target field, optional target item ID, operation (`replace` or `remove`), and proposed replacement item when the operation is `replace`.

A ledger item has a server-generated random UUID, text, origin (`user`, `agent`, or `compaction`), and optional source locator. A finding additionally has status (`verified` or `inferred`); a `verified` finding must include a source locator. A source locator is one of: a project-relative file path and line range; a session ID, generation and turn; or a session ID, generation/turn and tool-call identity. User edits change the item's origin to `user`.

An absent row reads as an empty version-1 record at revision `0`; the first successful write inserts revision `1`. The database row is authoritative. Reads return the record and revision. Every mutation is a patch with an expected revision; updates use a conditional write. A stale revision returns a conflict plus the current revision, and the caller rereads and rebases. There is no last-writer-wins behavior.

### Agent and user updates

Register a read/write native tool named `working_state` for the active session. Every mutation requires `expected_revision` and one `operation` from `set_goal`, `set_next_step`, `add_item`, `update_item`, `remove_item`, `apply_suggestion`, or `dismiss_suggestion`. `set_goal` and `set_next_step` require `text`; after whitespace trimming, empty text clears the field to `null`. List operations require `field` (`constraints`, `decisions`, `findings`, or `open_questions`), and updates/removals also require `item_id`. Adding/updating a finding may provide `status` and `source_locator`; `status=verified` requires a locator. Applying/dismissing a suggestion requires its suggestion ID. The service assigns IDs and `agent` origin. The tool cannot replace the entire record. Successful writes return the new revision. It uses the current session ID and does not accept a caller-selected session ID.

Expose the same read and revision-checked update operations through the ACP methods `session/working_state` and `session/working_state_update`, and add corresponding methods to `acpclient.Session`. The ACP service owns database access. Keep the service API session-scoped so a later project-level ledger can be added as a separate opt-in source/merge without changing this record's ownership or implicitly importing state into new sessions. The TUI does not access the database directly.

Add an editable section to the TUI's existing Ctrl+B session sheet. It presents the goal, constraints, decisions, findings, open questions, next step, and pending suggestions. Users can edit fields and list entries; a stale edit is rejected and offers reload/retry rather than overwriting a newer value. Browser Studio parity is deferred.

### Compaction and prompt flow

At compaction, summarize only the history about to leave the active window against the current ledger. Add non-conflicting new information with `compaction` origin. Do not edit or delete established entries. A conflicting replacement or removal is stored as a pending suggestion for the agent or user to apply or dismiss. A failed or invalid summary does not change the record or block compaction.

Load the current ledger into a new volatile context-pack section on every provider request. Render it in the working-state tail after the transcript; never insert it ahead of or rewrite earlier transcript messages. Omit lower-priority whole entries when the rendered limit is reached, in this order of importance: goal, constraints, next step, decisions, verified findings, open questions, inferred findings, pending suggestions. Do not truncate an individual item in the prompt.

### Bounds

- Serialized record maximum: 32 KiB.
- Maximum 8 entries in each list, including pending suggestions.
- Maximum 1,000 characters per item's text and per single-value field.
- Maximum rendered section: 1,200 estimated tokens.
- Reject oversize explicit updates with an actionable error. For automatic compaction updates, omit lower-priority additions rather than truncating or evicting existing/user-authored items.

## Error handling and lifecycle

- If the database is unavailable, the agent may continue without the ledger, but the tool and UI report that it was not persisted. Never claim a successful save without a successful write.
- If a stored record has an unsupported future version, expose it read-only and do not overwrite it.
- Compaction proceeds if summary generation or persistence fails; the previous record remains authoritative.
- A failed compare-and-swap returns the current revision and requires reread/rebase.
- Deleting the owning session cascades deletion of its ledger. Reopening/reconnecting the same session restores it. A new session starts empty and does not import it.

## Acceptance criteria

1. Editing the ledger in the TUI persists it across closing/reopening or reconnecting the same session; a new session has no inherited ledger.
2. A scripted multi-turn agent records constraints, a verified finding with source, and a next step, and receives them in the next request's working-state tail.
3. A compaction scenario preserves the goal and constraints, adds non-conflicting findings with compaction provenance, and stores conflicting updates as suggestions.
4. Stale-revision writes are rejected and do not overwrite a concurrent user edit.
5. Missing database, unsupported version, invalid record, size overflow, and compaction-summary failure are explicit and non-destructive.
6. A prompt-cache regression test proves that ledger changes affect only volatile tail content, not content ahead of the transcript.

## Decisions and trade-offs

- Persist the ledger per session rather than keep it runtime-only so task state survives restart. Do not carry it between sessions because that would blur the boundary with durable memory.
- Use both explicit agent updates and a constrained compaction fallback. Explicit updates provide intent; append-only fallback captures salient details the agent did not record without silently rewriting established state.
- Ship the editor in the TUI session sheet first. Studio parity is a separate follow-up.
- Use revision-based compare-and-swap to protect simultaneous agent and user edits, at the cost of requiring stale writers to reread and retry.

## Assumptions

- The active session's project database is available in normal supported runs; absent storage is a degraded mode, not a reason to block the session.
- Source locators are pointers for inspection, not proof that a claim is true. A `verified` finding must include a locator, and users can correct or remove any item.

## Explicit non-goals

- Project-level or cross-session working state.
- Browser Studio ledger editing.
- Replacing the transcript, todos, or durable memory system.
- General-purpose automatic extraction of memories at intervals or session exit.

## Open questions

None. All design decisions in this spec are settled for user review.
