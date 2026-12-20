# Factory recovery: resilient startup, safe turn collection, continuation collection, and restart coverage — plan

**Factory key** `factory-recovery-1-startup-and-collect`
**Needs** None.
**Not alongside** None.
**Spec** `01-factory-recovery-startup-collect-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-recovery-1: task N — <title>`.

**Goal** Prevent a single failing item from wedging `Recover()`, fix
`applyCollected`'s silent-wedge and missing `Wake()`, enable restart turn
collection for dispatched delegated continuations, and auto-recover `describe`
and `park` restart casualties.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md`, `web/bridge/factory_recovery.go`,
`web/bridge/factory_restart_recovery.go`, `web/bridge/factory_restart_proof.go`,
`web/bridge/factory_restart_recovery_test.go`,
`web/bridge/factory_collect_restart_test.go`, and
`web/bridge/factory_workers.go` (lines 620–725 and 1630–1810) before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Old journals remain byte-stable (`TestFactoryJournalBytesStable`).
- Tests run cleanly under `go test -race`.

## Review focus

- A failing `reconcile` on item A does not prevent item B from recovering or
  prevent `c.admitAfterRecovery()` from running; a cancelled `ctx` still aborts
  without admitting.
- `applyCollected` never leaves an effect silently stuck in `dispatched` when
  `CompleteFactoryEffect` fails, and calls `c.Wake()` after journaling any
  collected result.
- A live continuation whose `TurnID`/`PreTurn` were recorded is collected across
  restarts, while a dead continuation worker still falls through to
  `delegatedUncertain` (`TestFactoryRestartLeavesADelegatedTurnToItsContinuation`).
- `describe` and `park` restart casualties re-prepare once under the existing
  single-recovery bound, while `verify_criteria` remains owned by
  `settleCriteriaInterrupted`.

## Task 1 — Isolate per-item errors in `Recover()` and harden `applyCollected`

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_recovery_resilience_test.go` (new)

- [ ] Add failing tests in `web/bridge/factory_recovery_resilience_test.go`:
  - `TestRecoverAdmitsFactoryDespiteOneFailingItem`: store has item A (whose
    `reconcile` hits a store/observe failure) and item B (healthy queued item);
    assert `Recover(ctx)` still reconciles item B, calls `admitAfterRecovery()`
    (`c.isReady() == true`), and returns the joined error for item A; also
    assert `Recover` with a cancelled `ctx` returns `context.Canceled` and keeps
    `c.isReady() == false`.
  - `TestApplyCollectedJournalsUncertainOnCompleteErrorAndWakes`: feed an
    invalid/incompatible `FactoryOutcome` to `applyCollected` so
    `CompleteFactoryEffect` returns an error; assert the effect moves from
    `dispatched` to `uncertain` with `turn_collecting_failed` and a `recovery`
    decision, and `c.wake` receives a signal; also assert a successful
    `applyCollected` signals `c.wake`.
- [ ] Update `FactoryController.Recover` (`web/bridge/factory_recovery.go:90-129`)
  to check `ctx.Err()` per iteration, ignore `ErrFactoryConflict`, log and
  append non-conflict item errors into `errs`, call `c.admitAfterRecovery()`
  when `ctx.Err() == nil`, and return `errors.Join(errs...)`.
- [ ] Update `applyCollected` (`web/bridge/factory_recovery.go:984-1084`) so a
  `CompleteFactoryEffect` error transitions the effect to `uncertain` (and sets
  `last.Delegated.State = factoryDelegatedUncertain` whenever `last.Delegated != nil`)
  with `turn_collecting_failed` and a `recovery` decision, do the same
  `Delegated.State = factoryDelegatedUncertain` update on the `err != nil`
  uncertain branch when `last.Delegated != nil`, and ensure every journal update
  in `applyCollected` invokes `c.Wake()`.
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestRecover|TestApplyCollected|TestCollect|TestFactoryRecovery'`

## Task 2 — Collect dispatched continuations across restarts and recover `describe`/`park` restart casualties

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_workers.go`
- `web/bridge/factory_restart_recovery.go`
- `web/bridge/factory_recovery_resilience_test.go`
- `web/bridge/factory_restart_recovery_test.go`

- [ ] Add failing tests:
  - `TestCollectDelegatedContinuationAcrossRestart` (in
    `factory_recovery_resilience_test.go`): an `implement` effect with
    `Delegated.State == factoryDelegatedDispatched`, `ContinuationID`,
    `TurnID`, and `PreTurn` recorded on a live worker is collected by
    `reconcileDelegated` → `collectWorkerEffect` → `Collect`, completing the
    effect with `Outcome.Continuation == d.ContinuationID`; when the worker is
    absent, `reconcileDelegated` still journals `delegatedUncertain`.
  - `TestFactoryRestartRecoversDescribeAndPark` (in
    `factory_restart_recovery_test.go`): restart casualties of kind `describe`
    and `park` are re-prepared with `factoryRestartRecoveryKind` and no
    `recovery` decision, respecting the single-recovery bound.
- [ ] Update `factoryCollectableTurn` (`web/bridge/factory_recovery.go:878-883`)
  to accept `e.Delegated != nil` when `e.Delegated.State` is
  `factoryDelegatedDispatched` or `factoryDelegatedUncertain`, and wire
  `c.collectWorkerEffect(item, e)` into `reconcileDelegated` (`:702-720`) when
  `recoveryOutcome` does not already settle the continuation.
- [ ] Update `factoryWorkers.Collect` (`web/bridge/factory_workers.go:633-702`)
  to support `factoryDelegatedDispatched` / `factoryDelegatedUncertain`,
  validating `Delegated` identity, stamping `result.Continuation`, and checking
  legacy continuation IDs when `!resolved.Synthesized` (reusing shared helper
  logic with `Continue` where clean).
- [ ] Add `describe` and `park` cases to `recoverRestartCasualty`
  (`web/bridge/factory_restart_recovery.go:37-55`).
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestCollect|TestFactoryRestart|TestRecover|TestFactorySubagent|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`