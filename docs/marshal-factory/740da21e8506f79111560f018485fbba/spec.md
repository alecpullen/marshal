# ML-05: Recent and archived conversation recall

**Status:** Specification ready for user review. No implementation plan or Factory order exists.

## Summary

ML-05 provides a user-operated Recall surface in the TUI and Marshal Studio. A person searches the available user messages and final assistant answers in conversation history for the active project, inspects a match with nearby turns, and can explicitly quote one or more turns into the unsent draft of the current session.

Recall searches live transcripts and archived generations without an LLM or embedding call. It does not expose tool output or other non-conversation data, search other projects or fleet hosts, or silently add history to model context. Only the user's explicit decision to quote and later send material carries it into a new model turn.

## Problem

Marshal can search archived turns through existing history facilities and inspect a live transcript separately. There is no unified, user-facing way to find an earlier decision across recent and archived work, inspect its original context, and bring selected evidence into a current conversation. Searching only the archive can miss recent work; searching only the live transcript misses earlier generations.

Recall must make its corpus and any partial results clear, preserve source identity, and respect current access and retention rules. It should make no model call merely to search or display results, and it must not change the current prompt or unsent draft unless the user explicitly quotes turns.

## Goals

- Provide explicit plain-text phrase search across available live transcripts and archived generations for the active project.
- Search user messages and final assistant answers only.
- Let a person inspect the full matching turn and bounded nearby conversation from its original session and generation.
- Let a person quote multiple selected turns, with source citations, into the current session's unsent draft without replacing existing text.
- Expose the same behavior in TUI and Studio through the session/ACP boundary; clients must not access history storage directly.
- Keep search, ranking, inspection and quoting deterministic and independent of LLMs and embeddings.
- Apply existing authorization and retention rules, and label incomplete searches rather than implying complete coverage.

## Non-goals

- Agent-callable historical search or automatic insertion of history into model context.
- Searching source files, tool output or arguments, skill text, Factory records, memories, skills, images, external services, or any non-conversation artifact.
- Cross-project, cross-host or fleet-wide search.
- Semantic search, embedding search, LLM summarization, model-generated answers, or model-based ranking.
- Date or session filters in v1; all available eligible history in the active project is searched.
- Editing, restoring or undeleting source conversations, changing retention policy, or creating active knowledge records.
- Replacing existing transcript inspection or archived-search capabilities.

## User experience and behavior

### Entry points and search

- In the TUI, the user opens Recall with `/recall`. In Studio, the user opens Recall from the active session.
- Opening the surface does not search. The user enters a query to begin.
- The query is plain text and interpreted as one literal adjacent phrase. FTS operators or other query syntax are not exposed. For example, `daemon reconnect` looks for that phrase, not two terms appearing anywhere in a turn.
- Search covers all available eligible conversation history for the active project: live transcripts and archived generations. No session or date filter is provided in v1. Result metadata identifies the source session and date, as well as generation, turn and role.
- Results are ordered by text relevance, with newest-first ordering for ties. Show 10 results per page and an explicit load-more action. The query and ordering remain stable across pages.
- Each result shows a snippet of up to 500 characters around the matching phrase, with the match highlighted and an ellipsis where text was omitted. The snippet is not the full turn; opening the result provides the full matching turn.
- Empty or whitespace-only input does not run a search. An empty result names the scope searched. If any promised corpus (live transcripts or archived generations) is unavailable, show results from the available part with a clear partial-search warning; never present partial results as a complete search. If no source can be searched, report the failure rather than showing an ordinary no-match state.

### Eligible history

Recall searches only user messages and final assistant answers. It excludes tool output, tool arguments, skill text and non-final assistant narration. The same eligibility rule applies to search matches, nearby-turn context, and quote selection. Search and inspection use the active project's existing history access; they do not grant access to another project, host, or otherwise inaccessible session.

### Inspect a result

- Opening a result displays the complete matching eligible turn in a scrollable view, preserving its original role and text.
- Initially show one preceding and one following eligible turn from the same session and generation, when available. Clearly separate and label each turn.
- The user can load more adjacent eligible turns on request, in bounded chunks of five turns at a time. Do not cross session or generation boundaries.
- Preserve the query and selected result when returning to the result list.
- If a source is deleted, expired, or becomes inaccessible, refuse inspection and explain that the source is no longer available. Do not substitute another turn or use an identifier to bypass access checks.

### Quote to the current draft

- The user may select multiple eligible turns, including turns from different sessions, and choose **Quote to draft**.
- Append the quoted material after any existing unsent composer text, separated clearly; never replace the existing draft. Include a visible citation for every quoted turn identifying its session, generation and turn. Citations are not counted toward the quote-text size limit.
- The combined quoted text is capped at 8 KiB. Include selected turns in the user's selection order, preserving whole turns where they fit; if the limit cuts off a turn, truncate visibly and include an explicit marker. Do not silently omit or truncate text. The user can edit the resulting draft.
- Quoting never sends a message. The user must use the ordinary send flow. A quote only affects a model turn if the user later sends that draft.
- If a selected source becomes unavailable or the composer cannot be updated, report the failure and leave the draft unchanged. A source citation is for navigation and provenance, not an access-control bypass.

### Busy sessions and reconnect

- Search and inspection are read-only and remain available while the current session is busy.
- Quote to draft may update only the unsent composer; it must not edit, interrupt, or append to the in-flight prompt.
- Preserve the Recall query, result position and inspection state across a temporary reconnect to the same session. Do not restore it when the user opens a different session. Recall state is view state, not durable knowledge.

## Architecture and access boundaries

- The TUI and Studio use the same session/ACP-backed service for search and source navigation. Neither client queries the database or search index directly.
- The service scopes every search to the active project's available history and enforces the existing session visibility and retention rules on search, inspection and quote operations.
- Live transcript and archived-generation results use a canonical session, generation and turn identity. A turn that moves from live history into an archive remains searchable once, not twice.
- Conversation content is untrusted evidence. Displaying or quoting it does not elevate it to an instruction, override the current user request, or change tool policy.
- Search, ranking, inspection, pagination and quoting make no model or embedding calls. The only path from Recall into a model context is the user explicitly sending a draft that contains a quote.

## Persistence and lifecycle

Recall creates no memory, skill, preference, suggestion or other active-knowledge record, and does not modify source turns. The current query and selection are transient view state, retained only for reconnect to the same session. Citations and quoted content added to the composer follow the ordinary draft lifecycle; source history remains governed by its existing retention and deletion behavior.

```text
open Recall -> enter literal phrase -> inspect results -> inspect source context
                                                      -> quote selected turns to draft
                                                      -> edit/send through normal session flow
```

## Failure behavior

- **No query:** do not search; keep the empty search state.
- **No matches:** show an empty state that names the active-project corpus searched.
- **Partial corpus unavailable:** show available results with a prominent partial-search warning that identifies the unavailable portion where possible. Do not imply the results are complete.
- **All sources unavailable:** show a search error, not a no-match state.
- **Source deleted, expired or inaccessible:** do not expose its text; refuse stale inspection or quoting and explain the source is unavailable.
- **Truncated snippet, context or quote:** mark every omission visibly. Provide pagination or load-more behavior where applicable; never imply an excerpt is complete.
- **Reconnect:** retain view state only for the same session. No model call or search rerun is needed just to restore it.
- **Quote failure:** leave the unsent draft unchanged and report the failure. Never send quoted material automatically.
- **Concurrent session turn:** allow search and inspection. Quote only into the unsent composer under existing draft/session concurrency rules; never modify an in-flight prompt.

## Acceptance criteria

1. A fixture with eligible matches in a live transcript and archived generations returns each accessible turn once, including after rollover; canonical source identity prevents duplicates.
2. Only user messages and final assistant answers are searchable and quoteable. Tool output, arguments, skill text and non-final assistant narration do not appear in results or adjacent context.
3. Queries are literal adjacent phrases, not FTS syntax or all-term searches. Empty input makes no request. Ranking is relevance-first with newest-first ties; pagination returns 10 results at a time.
4. Results include source session/date, generation, turn and role. Snippets are bounded to 500 characters around the match, visibly mark omissions, and highlight the matching phrase.
5. Inspection displays the complete matching turn, one eligible turn before and after when available, and loads additional context in bounded five-turn chunks without crossing source boundaries.
6. Multi-turn quotes may span sessions, append to existing draft text without replacing it, include citations for each source and obey the 8 KiB text cap with visible truncation. Quoting never sends a message or changes the in-flight prompt.
7. A stale, deleted or inaccessible source cannot be inspected or quoted by using a remembered or guessed identifier. A quote failure leaves the draft unchanged.
8. When live or archived history is unavailable, partial results are clearly labeled; if no corpus is available, the feature reports an error rather than a complete empty result.
9. TUI `/recall` and the Studio active-session action use the same session/ACP boundary and provide equivalent search, inspect and quote behavior without client-side storage access.
10. Recall view state survives temporary reconnect only to the same session; busy-session search and inspection remain read-only, and quote updates only the unsent composer.
11. Searching, ranking, inspecting and quoting make no LLM or embedding call and do not alter active knowledge or prompt context. Only a subsequently sent, user-edited draft can carry quoted content into a model turn.
12. Deterministic service and UI tests cover match eligibility, relevance/tie ordering, pagination, snippets, context boundaries, source access/retention, partial failures, live/archive deduplication, reconnect, busy sessions, quote limits and atomic quote failure. A TUI and Studio walkthrough finds an older decision and quotes it into a later message.

## Existing behavior to preserve

- Existing live transcript inspection and archived full-text search remain available; ML-05 adds a unified user-facing flow rather than removing those capabilities.
- Archived conversation search remains bounded and text-based through SQLite FTS5 or its existing search seam; the user-facing query is a literal phrase, not raw FTS syntax.
- The TUI remains a renderer/client of the ACP seam. Studio remains an external client using its existing contract and host/session interfaces.
- Existing project/session access controls and source retention remain authoritative.
- Prompt-prefix stability: Recall does not rewrite a prior turn or inject historical content into the active prompt. Only an explicitly quoted and later sent message contributes selected history to a new turn.

## Dependencies and sequencing

ML-05 builds on existing live-transcript access, archived turn persistence and full-text search. It is independent of ML-01 through ML-04 and introduces no dependency on reflection, memory suggestions, preferences or skills. Before implementation, the plan must identify how live and archived turns are joined and deduplicated, how eligible user/final-assistant turns are distinguished, how the shared session service enforces access for search and source navigation, and how both clients append cited excerpts to their unsent drafts without touching an in-flight prompt. Planning remains gated on approval of this spec; Factory submission remains separately gated.
