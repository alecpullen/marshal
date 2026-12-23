# ML-09: Studio harness friction review

**Phase 2 · Studio visibility.** Design and written spec approved. Implementation requires separate approval of the execution plan.

## Goal and entry point

Use **Review harness friction** on the Studio project page to see which recorded tool-call problems recur across recent sessions. Keep this read-only view separate from Memory. Show the selected project and host on the summary and in example detail. Opening the view runs the review on demand; **Refresh** runs it again. You don't need to select, start, or resume a conversation. `/postmortem` remains the way to produce a report for one session.

## Sample and coverage

On the selected host, take up to 30 distinct sessions from the selected project's accessible stored history, ordered by most recent session activity, with a stable tie-breaker. Choose the sample before looking for reports. Include closed sessions, and don't backfill missing reports with older sessions. Use at most one saved postmortem per sampled session. Do not generate reports or scan transcripts to fill gaps.

Show the sample size, the time of the review, and coverage for each signal: for example, **12 of 30 sampled sessions had usable evidence**. A report contributes to a signal's coverage only if the host can verify its ownership and read that signal's section in a supported format with extraction recorded. A valid empty section means no occurrences recorded in that report. A missing, unreadable, unsupported, or unverifiable report or section means no usable evidence for it. A saved report describes what had been recorded when it was written; the review is not a census of all activity in a session or in the project.

## Signals and counts

Use two fixed buckets from saved postmortems:

| Signal shown in Studio | Evidence counted |
| --- | --- |
| Tool-call parse failures | Positive counts from `parse_issues` entries of kind `parse_failure`, including recorded tool-call envelope parse failures. Exclude `repair` entries. |
| Tool calls at the model output limit | Positive counts from `truncated_calls` entries with a length-limit finish reason (`length` or `max_tokens`). The finish reason indicates truncation risk; it does not prove the tool failed. |

A bucket appears as recurring only when at least two distinct sampled sessions have usable evidence with a positive count for that signal. Show the number of affected sessions and the sum of recorded occurrences for the bucket, alongside its coverage. Use report counts as stored; don't infer unique failed calls or add counts across buckets. Show up to three examples per bucket, one per affected session, choosing the most recently active affected sessions first and using a stable selection within each report. Examples illustrate the finding; the counts include all covered sessions in the sample.

## Source verification and inspection

On every review and example read, the selected host checks existing project and session access against authoritative session metadata. The project folder slug and sanitized report filename are lookup hints only. Before counting or displaying a report, match its full session identity to the authorized session in that project and verify that the saved report belongs to it. If existing metadata can't establish the link unambiguously, omit the report from coverage. In particular, two projects with the same folder name must not share evidence through a slug collision.

An example in the summary identifies the accessible session without showing report text. On open or reopen, the host verifies the same scope, exact saved report revision, and cited entry before returning a bounded excerpt. Show the session, report timestamp, signal, recorded count, and the relevant bounded redacted diagnostic detail or tool name and finish reason. Keep raw model samples, tool arguments, transcripts, unrelated report sections, and filesystem paths out of the response. The client supplies a scoped example reference, not a file path. If a report disappears, changes, or loses verifiable ownership or access, show **Source unavailable**. Don't substitute a newer report or use a cached excerpt. Offer a fresh review to recalculate the summary. A transient read failure gets a retryable error instead.

## Studio states

- Distinguish loading, no accessible sessions, insufficient usable evidence, and no recurring signals found. For a signal with fewer than two usable sessions, say there's insufficient evidence to assess recurrence. For a signal with at least two usable sessions and no recurrence, qualify the result as applying to the reports reviewed.
- When some reports or sections are unavailable, show partial coverage and any supported findings. If the review itself fails, show an error and Retry; don't present the last result as current.
- On project or host switch, close the detail and clear the prior result. On disconnect, hide the result and detail until a successful review on the selected host. Ignore replies from a superseded review, closed detail, or prior scope.

## Acceptance

1. Save postmortems for two sessions with the same supported signal and review from the project page with neither session open. Verify that Studio shows one recurring bucket, the distinct-session and recorded-occurrence counts, and two inspectable examples. Repeat one signal many times in just one session and verify it doesn't qualify on its own. With more than three affected sessions, verify that the examples stop at three distinct sessions while the counts still include the rest.
2. Use a sample with valid empty sections, a missing report, and an unreadable or unsupported report. Verify the coverage denominator, partial-results messaging, and the difference between insufficient evidence and no recurrence in the reports reviewed. Include an older session with a report beyond the 30-session limit and verify it doesn't replace a missing report in the sample.
3. Open an example, then remove or replace its report and reopen it. Verify **Source unavailable** and no cached or replacement excerpt. Refresh to obtain a new summary. Verify that no raw parse sample or tool arguments appear in an example response.
4. Review two projects with the same folder name on one host. Verify that each counts only its own verified reports, that an example reference from the other project returns no report content, and that a late reply after switching project or host can't populate the new view. Exercise a failed review and retry.

## Non-goals

No background collection, report backfill, model calls, new index, or cross-project or cross-host aggregation. No inferred root causes, new friction detectors, memory writes, or Factory orders. Existing postmortem generation stays unchanged from the user's perspective.
