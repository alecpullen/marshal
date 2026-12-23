# ML-08: Studio project Recall

**Phase 2 · Studio visibility.** Written spec approved. Implementation requires separate approval of the execution plan.

## Context and goal

ML-05 Recall searches eligible conversation turns across a project, but Studio opens it from a conversation and the bridge's Recall routes require a session. If you remember the wording of a decision but not which conversation held it, you should be able to find and read it from the project page, even with no conversation open. Studio's top-bar search continues to find conversations by name and navigate to places; it does not search transcript text.

## Project-page search

Add **Search past conversations** to the Studio project page on desktop and phone. Open a read-only search view with the project and host visible in both the results and turn detail. Start with an empty field and prompt for a phrase; a blank or whitespace-only submission makes no request. Submit one literal phrase at a time. Reuse ML-05's eligibility, ranking, bounded snippets, pagination, and deduplication over live transcripts and archived generations. Search eligible submitted user turns and final assistant answers, not replay copies, tool output, or other project data. The search includes accessible stored conversations whether open or closed.

Show the matched text in a bounded snippet and identify the source conversation and turn using existing Recall metadata. Keep the query and results when you return from a turn to the results in the same view. Opening a result fetches the exact turn by its canonical Recall reference and shows it with ML-05's bounded context from the same conversation and generation. Use the same controls to request more eligible turns on either side. Do not enter a conversation to show this detail or offer to quote into a draft from this view.

## Scope and source verification

Provide project-scoped search and context reads through the bridge to the agent side of ACP, using the same ML-05 search and turn resolver as the session-scoped flow. The project is the one selected on the target host, not one inferred from a hit or from a conversation. The service checks the caller's existing access to that project and its conversation sources on each search, page, inspection, and context expansion. Reject a reference from outside that scope without returning content. A page request belongs to its original project, host, and submitted query. Use stored history without selecting, starting, or resuming a session, including when the project has no running sessions. Keep existing session-scoped Recall and quote behavior unchanged.

Opening, reopening, or expanding a turn rechecks the exact source. If the turn is missing, no longer accessible, or no longer resolves to that identity, show **Source unavailable**, hide the affected snippet and any open detail text for that result, and let the user return to the results or rerun the search. Do not show a cached excerpt or substitute a similar turn. Treat a read failure that does not resolve the source's status as a retryable error, not confirmation that the turn is gone.

## Screen states and refresh

- Show loading for the initial search, each next page, and each context read. A new submitted phrase clears results and detail from the prior search. Ignore replies from superseded queries, closed details, or a prior scope.
- Show **No matches** only after a complete successful search with no hits. If one corpus cannot be searched, name it (live transcripts or archived generations) and show the available results, even if there are zero. If neither corpus can answer, show an error and Retry. A failed next-page request preserves the already loaded same-query pages while access remains intact; it does not look like the end of the list.
- On a project or host switch, clear the query, results, and detail and discard in-flight replies. On disconnect, clear displayed snippets and turn text, invalidate pending reads, and keep only the submitted phrase for manual Retry on the same host. Retry runs a fresh search, without restoring cached turns or pages. On loss of project authorization, clear the view and show access denied. If the connected host does not support project Recall, show that the feature is unavailable there; do not fall back to opening a session.

## Decisions and non-goals

Use the project page rather than expanding the top-bar search because the page supplies a visible host and project scope. Keep the new flow read-only so you can inspect a decision without picking a destination draft. Quote-to-draft stays in the existing in-thread flow. No changes to TUI Recall, conversation content, prompts, or learning behavior. No cross-project or cross-host search, background reads, new index or persisted format, embeddings, or model calls.

## Acceptance

1. With no session open in Studio and no running session for the project, find a decision in a closed conversation by its literal wording. Inspect the matching turn and its neighbors, then return to the results. Verify the flow creates, starts, or resumes no session and does not edit a draft. Exercise the entry on desktop and phone.
2. Search for a phrase in eligible live and archived turns. Verify a submitted turn replayed during rollover appears once, a distinct submitted turn with the same words can appear separately, and pagination and context expansion retain the same scope. Verify top-bar search and in-thread Recall, including quote-to-draft, still behave as before.
3. Delete a matched source or revoke access between search and inspection; repeat during context expansion. Verify **Source unavailable** with no cached or substitute text for that result. Reject a reference outside the selected project, including a reference to a conversation on another host.
4. Exercise the initial, loading, complete empty, partial with and without hits, failed search, failed page, unavailable host capability, and denied states. A recovered same-host retry starts a fresh search. Switch project and host, and disconnect during in-flight search or inspection: old replies and text do not reappear.

## Assumptions and open questions

Existing ML-05 eligibility, context limits, and stored history define what this view can show. No new corpus or retention policy is required. No open design questions.
