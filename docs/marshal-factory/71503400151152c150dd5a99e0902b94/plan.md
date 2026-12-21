# Plan: Report synthesis resilience — timeout clarity, transient retry, route fallback, automatic report retry

Builds on Factory core 1 (`6225524c`, PR #630), which fixes synthesis correctness and reclassifies transport/timeout/provider errors in `resolveTurnReport` as `ErrFactoryUncertain` (and preserves cancellation). Do not redo any Core 1 item. This plan adds resilience only. None of these tasks re-runs the worker's turn.

## Task 1 — Name a timeout as a timeout, and stop the 60s cap from cutting a slow answer
Files: `internal/agent/report_synth.go`, `internal/acp/synthesize.go`, tests beside each.
The host bounds one `host/synthesize_report` call with `hostSynthesizeTimeout = 60 * time.Second` (`internal/acp/synthesize.go:26`), covering the first answer, any repair attempt and any retry. A model that is slow to write a ~10 KB report can hit it, the provider closes the stream, and `synthesizeCall` reports the misleading `the answer stream ended without a completion signal (N bytes received)`.
1. In `synthesizeCall`, when the stream ends without a Done event and `ctx.Err() != nil`, return that context error wrapped as `synthesis timed out after <elapsed>` (keeping `errors.Is(err, context.DeadlineExceeded)`), not the stream message.
2. Make the bound per attempt, not per call: `hostSynthesizeAttemptTimeout = 90 * time.Second` around each `synthesizeCall`, with an overall `hostSynthesizeTimeout = 5 * time.Minute` ceiling. No new config key.
3. Tests: a fake provider that closes its channel after the deadline yields the timeout error, not the stream error; a call that would have exceeded 60s but finishes inside 90s succeeds; the overall ceiling still stops a loop of slow attempts.

## Task 2 — Retry transient stream failures inside `SynthesizeFactoryReport`
Files: `internal/agent/report_synth.go`, `internal/agent/report_synth_test.go`
1. Add `synthesizeTransient(err error) bool`: true for `the answer stream ended without a completion signal`, `the answer stream was interrupted before it finished`, and provider errors the existing capacity/limit helpers treat as transient (HTTP 429/5xx, connection reset, EOF); false for the caller's own `context.Canceled`, for the timeout error of an exhausted overall ceiling, and for `synthesizeSchemaRejected` errors.
2. In the attempt loop (the `synthesizeCall` error branch returns immediately today), retry a transient error up to `synthesizeMaxTransientRetries = 2` with bounded backoff (1s, 3s, ctx-aware). A transient retry does not consume a repair attempt and does not append to the conversation.
3. Tests: one cut stream then success gives `Attempts == 1`; two cut streams then success passes; three cut streams returns the error; cancellation stops at once; a schema rejection is not retried here.

## Task 3 — Re-synthesize the same finished turn, then fall back to the other role's route
Files: `web/bridge/factory_synthesize.go`, `web/bridge/factory_synthesize_test.go`
Synthesis always uses the item's implementer route (`factory_synthesize.go:490`), so one flaky provider blocks every report for that item.
1. In `resolveTurnReport`, when `synthesizeReport` fails with a Core 1 `ErrFactoryUncertain`-class error (not a semantic rejection), call it again up to `factoryResolveReportRetries = 2` more times with ctx-aware backoff on the same `turn` evidence.
2. If those fail and the item's reviewer route names a different model than the implementer route, make one final attempt with the reviewer route. No new config; if both routes are the same model, skip it.
3. Never retry a semantic `ErrFactoryInvalidResult`; preserve cancellation and yield exactly as Core 1 does.
4. Tests: transport failure then success returns the report with no `worker_failed` entry; persistent failure on one route then success on the other returns the report and records which route answered; same-model routes make exactly 3 calls; semantic failure is not retried.

## Task 4 — Retry the report automatically before asking a person
Files: `web/bridge/factory_controller.go`, `web/bridge/factory_self_resolve_test.go` (or the existing recovery test file)
1. When a finished worker turn's report still cannot be synthesized and the final error is the transient class, derive the existing bounded report retry (`next: resume` on the parked worker) automatically, at most `factoryTransientReportRetries = 3` per effect with the existing backoff style, before raising `report_rejected`. The decision text states how many automatic attempts were made.
2. No new decision kind or journal field; reuse the existing effect/retry bookkeeping so old journals stay byte-stable.
3. Tests: a transient failure advances to `resume` with no `needs_input`; after the cap it parks with a decision naming the attempts; a semantic rejection parks immediately.

## Verification
- `go test ./internal/agent -run TestSynthesize -v`
- `go test ./internal/acp -run TestSynthesize -v`
- `go test ./web/bridge -run 'TestFactorySynth|TestResolveTurnReport|TestFactoryTransientReport|TestWebIsStdlibOnly' -v`
- `go vet ./...`

## Scope
No wire contract changes, no `contract.g.dart` regeneration, `web/` stays standard-library only.
