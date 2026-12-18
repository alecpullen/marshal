# Agent-directed durable memory

**Status:** Design approved; implementation planning pending.

## Context

Marshal previously ran periodic and exit-time automatic memory extraction, which created many tentative, short-lived, and stale records. The context-diet design removed that background extraction and the `memory.write` tool. Prompt injection remains curated-only: confirmed memories, or memories promoted to workspace/global scope, may be injected; stale memories are excluded.

The existing memory database already stores project-scoped rows, confidence, scope, source session, and learned-agent/step provenance. Existing memory review surfaces let a person confirm or promote records. This feature restores an intentional agent-controlled save path without restoring automatic extraction or allowing the model to curate its own memories.

## Goals

- Let the agent explicitly save reusable project knowledge when it judges that useful.
- Keep unreviewed agent-authored memories out of future prompts.
- Let each user choose between saving tentative drafts without interruption and requiring approval for each save.
- Reuse the current database, provenance, deduplication, and curation surfaces.

## Approved design

### `memory.save` tool

Register a read/write native tool named `memory.save` with these inputs:

- `kind`: one of `fact`, `architecture`, or `decision`;
- `content`: non-empty memory text, at most 2,000 characters.

The tool obtains the active project and session ID from its runtime; the caller cannot select a project, session, confidence, or scope. It writes project-scoped tentative memories through the existing `DB.SaveMemoryWith` path, including the active session as provenance. The tool cannot confirm, promote, or mark memories stale.

The tool returns whether it created a draft or matched an existing record, and identifies the record so the agent can accurately report the result. It does not claim that a memory is curated or will be injected.

### User-global policy

Add `[memory] save_policy` to the user-global Marshal config with exactly these values:

- `draft` — default; the agent's explicit save call writes a tentative row without interrupting the turn;
- `approve` — each save requires a one-off person approval before any database write occurs.

Expose the setting in the existing settings surface. Project config cannot set or override it. Unknown values produce a config diagnostic and use the safe `approve` behavior until corrected.

In `approve` mode, the policy forces a one-off approval for every `memory.save` call; broad tool-allow rules cannot bypass it and approval cannot be remembered as a blanket grant. Denial, timeout, or cancellation writes nothing. In `draft` mode, the selected memory policy authorizes `memory.save` without a per-call prompt; an explicit deny rule can still block it. This policy affects only `memory.save` and does not bypass permission checks for any other tool.

### Curation and prompt injection

Use existing memory review, confirmation, and scope-promotion flows. Agent-created rows always begin tentative. Prompt construction continues to inject only records allowed by the existing curated-only filter; a draft is not injected. The agent cannot turn a draft into an injected memory by editing tool arguments or saving a duplicate.

If normalized content matches an existing row, reuse existing deduplication. Return the existing row rather than creating a duplicate. Preserve its confidence and scope: a save does not confirm a tentative row, promote a project row, or revive a stale row. Existing source/provenance refresh behavior remains in force.

Do not add another memory store or a scheduled extraction pass.

## Error handling and lifecycle

- Empty, oversized, or unsupported-kind input is rejected with a clear validation error before writing.
- In `approve` mode, denial, timeout, and cancellation produce no write and an explicit non-saved result.
- An invalid policy is diagnosed and fails closed to `approve`; no implicit draft write occurs.
- Missing project/database access or a failed write returns an error. The tool must not report success unless persistence succeeded.
- Existing curated rows retain their confidence and scope on a matching save. A stale match stays stale.
- Tentative records remain subject to current memory review/deletion and retention limits.

## Acceptance criteria

1. With the default `draft` policy, an explicit agent save creates a tentative, project-scoped row with source-session provenance and does not add it to the prompt context.
2. After a person confirms/promotes that row through existing curation, normal curated-memory injection behavior applies.
3. With `approve`, an accepted one-off request writes the row; denial, timeout, or cancellation writes no row. A broad tool allow rule does not bypass the approval.
4. Project config cannot change the user-global setting; an invalid setting is diagnosed and does not silently permit draft saves.
5. Duplicate content returns the matching row without duplicating it or changing its confidence/scope, including when the existing row is curated or stale.
6. Invalid kind/content, missing database, and write failures are reported without claiming a save.
7. No background or exit-time memory extraction runs, and the removed `memory.write` tool name is not reintroduced.

## Decisions and trade-offs

- Use an explicit agent tool instead of background extraction. This records a memory only when the agent recognizes a reusable fact, reducing low-signal automatic writes at the cost of relying on the agent to call the tool.
- Default to `draft` because saving is explicit and drafts are excluded from prompts; requiring approval remains a user-selectable stricter policy.
- Force one-off approval in `approve` mode even when generic tool allow rules exist, preserving the meaning of the selected memory policy.
- Keep writes project-scoped and leave sharing to person-controlled promotion, avoiding model-selected workspace/global reach.
- Reuse existing memory curation and injection rather than building a second UI or retrieval policy.

## Assumptions

- The existing global settings surface can expose one scalar memory policy without creating a project-level control.
- Existing memory deduplication and curation semantics remain authoritative and are not changed by this feature.

## Explicit non-goals

- Periodic, compaction-time, or exit-time automatic extraction.
- Agent-controlled confirmation, stale-state changes, or workspace/global promotion.
- Automatic injection of tentative memories.
- A new memory browser or a new memory persistence schema.

## Open questions

None. All design decisions in this spec are settled for user review.
