# ML-07 — Studio project suggestion history

**Phase 2 · Studio visibility.** Design and written spec approved. Implementation requires separate approval of the execution plan.

## Context and goal

Phase 1's ML-02 gives Studio a project-scoped suggestion ledger in **Library → Memory → Suggestions**. Studio already lists pending and resolved suggestions and offers Undo on approved rows. A resolved row tells the reader what decision was made, but does not show the evidence behind it or distinguish an approval from a memory that is still present as approved.

After reopening Studio, a person should be able to find a resolved lesson, see why it was suggested, verify what became of the linked project memory, and undo the approval when it is still safe. Reuse Suggestions in place rather than introducing a separate History page that would split review and correction across two views.

## Resolved list and detail

Keep Pending and its existing review workflow in place. Extend the existing Resolved list, retaining its ordering. Each row shows the reviewed lesson and its latest recorded resolution. Opening a row shows a detail panel with the original proposed lesson, reviewed lesson, kind, resolution, resolution time when recorded, source rationale and citations as permitted below, and current-memory status for approved suggestions. A missing timestamp is shown as unavailable; do not substitute the last refresh time. An undone row shows the time of that resolution; the feature does not reconstruct prior events.

| Recorded resolution | What it means |
| --- | --- |
| **Approved** | The approval applied a change to a linked project-memory record. Show a separate current-memory status. |
| **Covered** | The lesson was already represented at review time. This is not a claim that it is still represented. No current-memory badge or Undo. |
| **Dismissed** | The suggestion was declined, not applied. No current-memory badge or Undo. |
| **Undone** | The approval's change was reversed. This may have restored a prior record rather than removed it. No current-memory badge or Undo. |

## What is in project memory now

Only an approved suggestion gets one of the following statuses. These describe the linked record at the last successful check, not any other copy of the lesson, whether it was selected for a prompt, or whether it changed an outcome.

| Status | When to show it |
| --- | --- |
| **In memory as approved** | The linked record is in the selected project's project-scoped memory and matches the stored post-approval snapshot under the existing ML-02 Undo comparison. |
| **Changed since approval** | The linked record still belongs to that scope but no longer matches the snapshot, including changes to metadata checked by Undo. |
| **No longer in project memory** | The check confirms there is no linked record in that project-memory scope. Do not search by lesson text, follow it to a different scope, or expose anything about a record outside the selected scope. |
| **Couldn't verify** | The approval lacks usable linkage or a usable snapshot, the check failed, or the connected host cannot supply the status. This is not equivalent to missing or removed. |

The session service determines status from the existing suggestion, approval snapshot and linked memory. Studio consumes that status through ACP and the bridge; it does not infer status from the displayed lesson, separately fetched memory, or an earlier response. Existing clients can continue to use the suggestion ledger without this field. A host without support does not get a guessed positive status. No new persisted format or historical backfill is required.

Keep Undo in the resolved suggestion flow. Studio offers it only for a freshly verified **In memory as approved** result. It calls the existing ML-02 Undo operation: the server must recheck scope, resolution and snapshot at mutation time. If another client changed the linked memory first, report the refusal and refresh, without displaying success or guessing the new state. A successful Undo refreshes the row to **Undone**. Missing source evidence alone does not block reversing an unchanged approval.

## Source inspection and access

The authorized suggestion ledger supplies the original and reviewed lessons. Source material is separate: each citation must resolve to its exact recorded source on the selected host, within the selected project and the caller's existing access, including its source session and live or archived turn identity. A matching turn number in the session displaying the row, an unrelated generation, or a replay copy is not sufficient. Resolve identity and access on the service side; clients cannot select an alternate host or project by supplying a citation.

Show citations individually so that one unavailable turn does not hide other accessible evidence. Opening a citation fetches the cited turn on demand, after rechecking identity and access, and displays it read-only. Do not include surrounding turns, automatic quotes, or a stored excerpt as a fallback. If a cited turn has been deleted, is inaccessible, or cannot be identified unambiguously, show **Source unavailable** with no source text and no navigation to a substitute. The rationale is a source summary, not proof: for resolved entries, the service returns it only when the source has at least one citation and all of its citations are verified and accessible, so a mixed-access source cannot leak an unavailable turn through its summary. An unavailable source does not change the historical decision or the memory status.

## Refresh and screen states

Refresh on entry, host or project change, reconnect, and after suggestion actions. Provide a manual refresh or Retry. When opening or reopening a citation, fetch and recheck it rather than reopening cached source text. Clear displayed source text when the detail closes, the scope changes, or access is lost. Discard late responses from a previous scope or superseded request. No live polling is required.

Show loading on the first request and an empty history only after a successful read with no resolved items. Distinguish a failed read, an unavailable host or source, and denied access from an empty result. During refresh or after a recoverable same-scope read failure, previously read decisions may remain visible as stale, but suppress positive current-memory claims and disable Undo until reverified. On a scope change or loss of authorization, clear the old content rather than show it as stale. Use the existing Studio design system for list, detail, actions, and state messages, with usable list-to-detail navigation on desktop and phone.

## Acceptance

1. Run a real reflection, edit a proposed lesson, and approve it. Reopen Studio on the same host and project. The resolved row shows **Approved** and **In memory as approved**. Its detail distinguishes original and reviewed text, shows the recorded resolution time and rationale, and opens the exact cited turn. Exercise an accessible source in another session, including after it is archived.
2. Starting from an approved fixture, change its linked memory outside Suggestions. Refresh: the row stays **Approved**, shows **Changed since approval**, and no longer offers Undo. Repeat with a removed linked record and verify **No longer in project memory**, even if the same lesson exists elsewhere. A check failure or unusable snapshot yields **Couldn't verify**, not **No longer in project memory**.
3. Undo an unchanged approval. Verify the row shows **Undone**, without a current-memory badge; where the approval reused a row, the prior memory is restored. In a second case, change the record after Studio loads but before the Undo request: the server refuses, Studio reports that refusal and refreshes, and the newer memory remains intact.
4. Verify **Covered** and **Dismissed** rows remain inspectable without an active badge or Undo. When an exact citation is missing, deleted, or inaccessible, verify that no cached text, rationale containing unavailable evidence, or lookalike turn is shown. With mixed citation availability, accessible turns still open. With an unavailable citation after approval, an otherwise safe Undo remains available.
5. Verify loading, empty, stale, error, unauthorized, unavailable and retry states at desktop and phone sizes. Switch projects or hosts while requests are in flight: old rows and source text do not appear in the new scope. Fail a same-scope refresh, then reconnect: stale results make no current-memory claim and do not enable Undo; the successful refresh restores verified status and actions.

## Non-goals

No unified activity feed, separate history page, event log, or inferred actor history. No preference or skill history, Recall search entry point, cross-project or cross-host browsing, background reflection or monitoring, Factory action, or change to prompts, learning generation, or approval and Undo semantics.

## Assumptions and open questions

The suggestion ledger is the record of the latest review disposition, not a full audit trail. The existing Undo snapshot defines “as approved” so Studio and the service do not disagree over an unchanged record. Where an older record cannot prove its source identity or current-memory status, the UI reports that it cannot verify the claim rather than inventing a match.

No open design questions.
