# Direct repair of clear Factory CI failures

## Goal

Save paid review calls on candidates with a clear, locally reproducible CI failure. After a published candidate fails a supported check, let the approved implementer diagnose and repair it before Factory commissions a review. CI and review still have to clear the existing readiness gate.

## D1. Recognize one reliable failure class

Start with named Go test failures in a required GitHub Actions check. Classify the log tail already fetched by the forge adapter. Use a pure Go function. No additional forge reads, models, commands or changes to project CI are needed.

A direct route requires all of the following:

- The current observation succeeded and confirms the open draft PR, recorded head and expected PR base. The round belongs to the current approval and has no attached review, including a carried review.
- CI evidence is complete and for that head. Every approved required check is present and terminal. The existing CI evaluator returns failed. All non-success actionable rows must satisfy the supported failure class. Mixed, missing, pending, blocked and stale evidence cannot trigger direct repair. Ordinary handling remains authoritative for those cases.
- Each failed row is an exact approved check key, with kind check_run, positive app ID, nonempty run ID, completed status and failure conclusion. Generic commit statuses, optional failures and error conclusions remain on the existing path.
- Each failed row has an anchored Go test failure line naming a Test function or subtest and a subsequent Go package failure summary. The match must be unambiguous enough to name the package and test together. Start with ordinary Go test output as produced by Marshal's Go tests job. Accept plain and GitHub timestamp-prefixed lines. Require a completed Go test failure block and reject ambiguous package association, mixed build or setup failures, runner errors, panics, timeout markers, cancellation and dependency or network failures. A missing or truncated block falls back. An isolated FAIL line, a quoted example, a stack trace or an exit code alone supplies insufficient evidence.

Treat log text as untrusted. Extract only bounded Go package and test identifiers. Keep the original log and check link available through the existing check display. Never interpret log content as a command or authorization. Classifier uncertainty selects the existing path.

## D2. Reuse the implementation loop

Make the routing decision at the existing post-publish CI boundary, after higher-priority pause, conflict, delivery and revision handling. For a qualifying head, derive the existing implement step, through its ordinary allowance and convergence checks and worker resume or replacement. Use the approved implementer route. Journal the source round, approval revision, head and check run IDs with the selected repair evidence. There is no synthetic review, extra allowance, or new effect kind.

Allow one direct CI repair per approval revision. Count the prepared implementation effect in the journal, so restarts, worker replacements, repeated polls and retries cannot mint more shortcuts. A resume solely to prepare that repair reserves no implementation round. Bind its continuation to the source head and approval. At the repair dispatch boundary, reevaluate current CI evidence using the existing observation flow. A rerun that changed the evidence requires a fresh routing decision. If the implementer has already resumed, use the existing park boundary before switching roles or returning to the CI wait. Stale approval or head uses the existing revision or recovery flow. Uncertain dispatch uses existing reconciliation.

The next candidate follows the normal CI and review path. If it still fails, ordinary failed-CI handling applies. A failed repair with no progress follows the existing stops and human decisions. The absence of a review must continue to count as no review in convergence, backlog, PR evidence and readiness.

## D3. Give the implementer a short diagnostic

For this repair, prompt with the failed check names, their safe links where available, and the parsed package/test pairs. Limit the summary to eight pairs and 2 KiB total. Mark any display truncation. Omit raw log tails for the direct route. Ask the implementer to reproduce locally, repair the candidate within the approved scope, run relevant tests and use the existing needs_input outcome if the failure is unreproducible or looks like infrastructure. Keep prior review evidence, approved requirements and normal report instructions wherever they already apply.

Record one history entry at implementation preparation naming the source round and why the reviewer was skipped. Use the existing journal, and leave the Checks view reporting real CI and review evidence. Publish and readiness continue to require all existing checks.

## D4. Verification

Use saved log-shaped fixtures and the existing scripted Factory controller harness. Demonstrate one eligible sequence with zero reviewer invocations on the broken head, one implementer repair and the normal review on the subsequent passing head. Measure the difference against the current sequence using scripted call counts. Include failure and recovery cases. Production dollar or token savings require live usage data and are outside this implementation.
