# On-demand project evidence recall

**Status:** Design approved; implementation planning pending.

## Context

Marshal already has separate ways to find project evidence. `codebase_search` searches the active project's indexed files semantically when an embedder is configured and lexically otherwise, and returns file path/line references. `transcript_read` pages the live transcript or an archived generation and can search archived project turns with generation/turn attribution. Archived turns store a separate `tool_calls` payload, but the current FTS index searches turn content only, and the live transcript renderer shows a tool-call count rather than the result body. These source-specific tools do not provide one on-demand cross-source search and full-source retrieval for prior conversation and recorded tool results.

## Goals

- Let the agent search for earlier evidence when it needs it, without searching/injecting evidence on every turn.
- Search the active project's indexed workspace, stored project-session history, and retained tool results.
- Return source-specific locations so a snippet can be checked against its original source.
- Reuse existing indexing, transcript persistence, and search behavior rather than creating duplicate stores.

## Approved design

### `evidence_search` tool

Add one read-only native tool named `evidence_search` with:

- required `query`, a non-empty query string of at most 1,000 characters;
- optional `sources`, a subset of `workspace`, `history`, and `tool_results`, defaulting to all three;
- optional `path`, a project-relative prefix filter applied only to workspace results. Reject absolute paths and paths that escape the active project.

The tool is on-demand: no per-turn retrieval job, automatic context injection, background index, or persistent memory write is triggered. Existing `codebase_search` and `transcript_read` remain available for source-specific searching, paging, and full-source inspection.

### Sources and retrieval

- **Workspace:** Reuse the active project's existing codebase index and retrieval sources used by `codebase_search`. Honor its path filtering, normal project indexing exclusions, and semantic-when-configured/lexical-fallback behavior.
- **History:** Search the active project's archived session turns with the existing FTS-backed history store. Include current live-session content that is not yet archived. Archived history is project-scoped because the session database belongs to the active project.
- **Tool results:** For the current live session, search structured tool-call nodes and their result bodies from the session transcript tree. For archived sessions, index the stored `tool_calls` payload alongside turn content in the existing FTS-backed history store. Do not treat tool-call audit summaries as full outputs, and do not claim to search a result body that was not retained.

Each source ranks its own hits with its existing method. Do not compare file semantic scores to FTS scores or imply a single cross-source relevance ranking. Render results grouped by source, with each group's own ranking preserved. De-duplicate repeated references to the same source location within a group. De-duplicate a live hit against its archived copy by stable source identity.

### Results and bounds

The response contains a status for each requested source (`searched`, `no index`, `unavailable`, or `failed`) and zero or more bounded excerpts. `searched` means the source completed successfully, whether or not it produced a hit; an empty successful source has no excerpts. Each excerpt carries a typed locator:

- workspace: project-relative path plus start/end lines;
- conversation: session ID, generation sequence, turn sequence, role, and timestamp;
- tool result: session ID, generation/turn (or live-turn) identity, tool name, and stable tool-call ID. If the stored source has no stable call ID, report it as unavailable instead of returning an unresolvable hit.

Use `file.read` to inspect workspace hits. Extend `transcript_read` with an optional `tool_call_id` selector: with `session_id` plus `generation_seq` and `turn_seq`, it returns that archived call's full retained result; with the current `session_id` and live `turn_seq`, it returns the live call node's result. The result uses the existing transcript character cap and reports truncation. Conversation hits continue to use `transcript_read` paging/turn selectors. A result without a valid locator is omitted and reported as unavailable; never fabricate a reference.

Hard limits: at most 5 results per source (15 total), 1,200 characters per excerpt, and 12,000 characters for the complete response. Lower-ranked whole results are omitted when the response cap is reached; excerpts are not cut mid-rune. An empty query is rejected rather than treated as a broad search.

### Project and trust boundary

Search only the active project's indexed workspace and stored project-session history. Do not query other projects, global memories, the user's unrelated files, or paths outside the active project. Treat returned file and transcript content as untrusted evidence: retrieval does not make it an instruction or an automatically verified fact.

## Error handling and lifecycle

- A missing workspace index is reported as `no index`; history/tool-result sources may still return results.
- If semantic search is unavailable, workspace search uses the existing lexical fallback and identifies that method. History and tool-result search do not require an embedding provider.
- A failure in one source does not discard results from other sources. The response identifies the failed/unavailable source so a partial result is not presented as complete.
- Distinguish no matches from an unavailable source, a missing index, and a database/search error.
- Archived tool results are searchable only when retained in project history. If a call is no longer available, return no fabricated excerpt and report that the source is unavailable.
- The tool is read-only. It neither edits the workspace nor changes ledger/memory state.

## Acceptance criteria

1. A fixture containing an indexed workspace file, archived conversation, and retained tool result is found through one `evidence_search` call with the correct source-specific locator for each hit.
2. A file locator opens the matching lines through `file.read`; a history/tool-result locator identifies the exact session/generation/turn/call from which the excerpt came and can be inspected through `transcript_read`.
3. Current live-session evidence is searchable before it becomes archived; the same source is not returned twice from live and archived copies.
4. A query never returns another project's workspace or history, even when that other project has a matching entry.
5. Missing index, empty results, partial source failure, history DB failure, semantic-unavailable lexical fallback, and unretained tool output produce distinct truthful source statuses.
6. A scripted turn that does not request `evidence_search` incurs no evidence search and receives no automatic evidence injection.
7. Result count, excerpt, response-size, and UTF-8 boundaries respect the specified caps.

## Decisions and trade-offs

- Add one cross-source tool while retaining `codebase_search` and `transcript_read`. The unified entry point helps the agent recall prior evidence across sources; the existing tools remain better for focused follow-up and paging.
- Reuse source-specific retrieval and present source groups rather than fabricate a global rank across incomparable scores.
- Use existing project indexing and archived transcript storage; only extend the history search index to include retained tool-result content. This avoids a new embedding/indexing subsystem but cannot recall outputs that were never retained.
- Keep retrieval on-demand to avoid per-request token/cost overhead and irrelevant automatic snippets.

## Assumptions

- The active session's database and project identifier scope workspace/session search to one project.
- Stored archived tool-result payloads contain enough identity to build the stated session/turn/call locator. Where they do not, the result must be marked unavailable rather than given an approximate reference.
- The current `codebase_search` index continues to honor project indexing exclusions; evidence recall does not broaden them.

## Explicit non-goals

- Automatic evidence retrieval on every prompt.
- Cross-project or global search.
- A new vector index for transcripts or tool output.
- Replacing `codebase_search`, `transcript_read`, or `file.read`.
- Saving search results as durable memory or treating retrieved claims as verified automatically.

## Open questions

None. All design decisions in this spec are settled for user review.
