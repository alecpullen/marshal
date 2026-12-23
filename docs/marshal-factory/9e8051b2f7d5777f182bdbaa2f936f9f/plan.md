# A restart before a worker is prompted: implementation plan

**Goal.** A daemon restart during the work that comes before a worker's prompt, such as
the OCR pass, puts the step back to be sent again, and OCR runs again with it.

**Spec.** `docs/factory-restart-before-prompt/feature-spec.md`, decisions D1 to D4.

**Base.** `main` at `2acab12fc`.

**Non-goals.** No change to the shutdown order in `cmd/webbridge`, to a turn cancelled
after its prompt was sent, or to effects that are not worker turns.

## Contracts

No exported name changes. One helper is added in `web/bridge/factory_ocr.go`:

```go
// factoryOCRRunCancelled reports whether run was cut short by a cancellation,
// such as a daemon restart. It holds no evidence, so a later review step on the
// round replaces it instead of reusing it.
func factoryOCRRunCancelled(run *FactoryOCRRun) bool {
	return run != nil && run.State == factoryOCRStateUnavailable && run.ReasonCode == "cancelled"
}
```

`ErrFactoryNotStarted` (`web/bridge/factory_effects.go`) keeps its text and gains a
second producer: a worker turn cancelled before its prompt was sent.

## Task 1: A turn cancelled before its prompt was not started

**Goal.** `Execute` and `Continue` report `ErrFactoryNotStarted` for it (D1, D4).

**Files.** `web/bridge/factory_workers.go`, `web/bridge/factory_effects.go`,
`web/bridge/factory_ocr_integration_test.go`.

**Steps.**

1. In the deferred error handler of both `factoryWorkers.Execute` and
   `factoryWorkers.Continue`, make this the first statement, before the
   `errFrameTooLarge` check:

   ```go
   if err != nil && !dispatched && ctx.Err() != nil {
   	// The step was cancelled before its prompt was sent, by a restart: no
   	// turn exists, so the same step is sent again by the next daemon.
   	result.FailureCode = ""
   	err = fmt.Errorf("%w: %v", ErrFactoryNotStarted, err)
   	return
   }
   ```

   `%v` is deliberate: the wrapped error's type must not select another settlement.
   `ctx` must be the function's own parameter, not a shorter-lived child context.
2. Check that in both functions `dispatched = true` comes before the call that sends
   the prompt. It does at the base commit; do not move it.
3. Extend the doc comment of `ErrFactoryNotStarted` with the second producer.
4. In `TestFactoryOCRShadow`, the subtest "cancellation stops the pass and the review"
   also requires `errors.Is(err, ErrFactoryNotStarted)` and
   `!errors.Is(err, ErrFactoryRefused)`. Its other assertions stay.
5. Add a subtest "a failure without a cancellation is still refused": make the
   reviewer's checkout check fail with a live context, as the "replaced checkout"
   subtest does, and require `ErrFactoryRefused` and not `ErrFactoryNotStarted`.

**Verify.** `go test ./web/bridge -run 'TestFactoryOCRShadow|TestDrainRefused' -count=1`

## Task 2: The controller puts the step back, even while closing

**Goal.** The journal holds a prepared step and no question after the restart (D1, D2).

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_drain_refusal_test.go`.

**Steps.**

1. In `finishEffect`, the check after `c.mu.Lock()` that returns nil when `c.closing`
   is set becomes `if c.closing && !errors.Is(runErr, ErrFactoryNotStarted)`. Say in a
   comment that `Quiesce` waits for running steps before it reads the journal, so this
   write lands first and the step is not made uncertain.
2. Nothing else in the settlement changes: `settleNotStarted` already returns the step
   to prepared, or a continuation to a prepared continuation.
3. Add `TestCancelledBeforePromptIsSentAgain`, with a small effects adapter whose
   `Execute` waits for its context to end and then returns an error wrapping
   `ErrFactoryNotStarted`. Two subtests, over the item `newRefusalWorld` journals:
   - "the signal arrives first": dispatch with a cancellable context and cancel it.
     The effect becomes prepared, the item has no decision, its state and its number of
     rounds and effects do not change, and the history has a `dispatch_refused` event.
   - "the controller is closing": dispatch, then call `Quiesce`. The effect is
     prepared, not uncertain, the item has no decision, and there is no
     `shutdown_uncertain` event or `recovery` event.

**Verify.** `go test -race ./web/bridge -run 'TestCancelledBeforePrompt|TestDrainRefused|TestUncertainWorkerTurn|Quiesce' -count=1`

## Task 3: A cancelled OCR run is run again

**Goal.** The step that is sent again gets its OCR evidence (D3).

**Files.** `web/bridge/factory_ocr.go`, `web/bridge/factory_ocr_test.go`,
`web/bridge/factory_ocr_integration_test.go`.

**Steps.**

1. Add `factoryOCRRunCancelled` from the contracts.
2. `factoryOCRRunReusable` answers false for a cancelled run. Its doc comment says so,
   and still says that every other settled run is reused.
3. `factoryOCRRunAdopt` does not adopt a cancelled run: it changes nothing and answers
   false. The later effect then starts its own run, which the start guard already
   allows when the round's run belongs to another effect.
4. `factoryOCRStartGuard` and `factoryOCRSetAsideGuard` each refuse a run when the
   round holds one for the same effect. Both now let a cancelled run with the same key
   (`factoryOCRRunSameKey`) be replaced. A cancelled run with another key, and every
   other settled run, is refused as today. The running case does not change.
5. Tests in `factory_ocr_test.go`: in `TestFactoryOCRRun`, a cancelled run is not
   reusable, and `interrupted` still is; a start over a cancelled run of the same key
   records the running state; a start over a complete run is still refused; a
   set-aside over a cancelled run of the same key is recorded. In
   `TestFactoryOCRRunAdopt`, a cancelled run is not adopted and the journal's version
   does not change.
6. Add the subtest "a review sent again after a cancellation runs OCR again" to
   `TestFactoryOCRShadow`: cancel the first run during `session/ocr_review`, as the
   cancellation subtest does, then call `run` again with a live context and no
   cancelling hook. OCR was called twice in all, the round's run is complete, and the
   reviewer was prompted once.

**Verify.** `go test ./web/bridge -run 'TestFactoryOCR' -count=1`

## Final verification

- `gofmt -l web` prints nothing, and `go vet ./web/... ./cmd/webbridge` is clean.
- `go build ./cmd/webbridge`
- `scripts/test.sh`

**Integration.** The journal's format does not change. An item that already stopped this
way still needs its Retry; that retry then runs OCR again.
