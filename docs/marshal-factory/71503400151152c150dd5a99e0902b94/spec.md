# Spec: Report synthesis resilience

## Observed (item `6225524c`, PR #630, 2026-12-20 08:16Z)
An implementer turn finished and its report synthesis failed with `report synthesis: the answer stream ended without a completion signal (9760 bytes received)`. `resolveTurnReport` wrapped it as `ErrFactoryInvalidResult`, the item became `needs_input` / `report_rejected`, and only a person could clear it. The work was complete (3 commits in the checkout); only the read of its report was lost.

## Likely cause
The host caps one synthesis call at 60 seconds (`hostSynthesizeTimeout`, `internal/acp/synthesize.go:26`) across every attempt. A slow model writing a ~10 KB report can be cut by that deadline, and the cut surfaces as a stream that ended without a completion signal. A provider dropping the connection looks the same. The first task makes the two distinguishable and removes the cap as a cause; the rest cover a genuine drop. This is a hypothesis from the code, not yet confirmed against the failing call's timing.

## Principle
A transient failure while reading a finished turn's report is the factory's to retry, not the person's to decide. A person is asked only after bounded automatic recovery is exhausted, and is then told how many attempts were made.

## Layers (cheapest first)
1. Say what happened (timeout vs dropped stream) and give each attempt room to finish.
2. Retry the call on a transient stream failure without spending a repair attempt.
3. Re-synthesize the same turn, then try the reviewer route when it names a different model.
4. Retry the report automatically at the controller before raising a decision.

## Relation to other work
Factory core 1 (`6225524c`): this builds on its error classification and must not change its correctness fixes. A later plan may have workers submit their own report, which would remove the synthesis hop; this plan hardens the hop that remains.

## Non-goals
Re-running the worker's turn; retrying semantic rejections; new decision kinds, wire types or journal fields; non-streaming synthesis (the Codex backend requires streaming).

## Constraints
`web/` stays standard-library only; old journals stay byte-stable; every retry is bounded, ctx-aware and reflected in the final decision text.
