# Factory recovery: resilient startup, safe turn collection, continuation collection, and restart coverage

**Factory key** `factory-recovery-1-startup-and-collect`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

Four recovery bugs in `web/bridge/factory_recovery.go`,
`web/bridge/factory_restart_recovery.go`, and `web/bridge/factory_workers.go`
can stall individual items—or the entire factory—across daemon restarts:

1. **Startup `Recover()` wedges the entire factory on a single failing item.**
   `FactoryController.Recover` (`web/bridge/factory_recovery.go:90-129`) returns
   immediately on the first error from `ocr_interrupted` or
   `c.reconcile(ctx, item, false, "")`, skipping `c.admitAfterRecovery()`
   (`:127`). Because `admitAfterRecovery()` is the only place `c.ready = true`
   is set, one broken or conflicting item leaves the whole factory stuck in
   `"waiting"` indefinitely.
2. **`applyCollected` silently wedges items on `CompleteFactoryEffect` failure
   and never wakes the scheduler.**
   In `applyCollected` (`web/bridge/factory_recovery.go:1059-1084`), if
   `CompleteFactoryEffect` returns `cerr != nil`, `applyCollected` returns
   without journaling `uncertain` or a recovery decision—leaving the effect
   stuck in `Status == "dispatched"` with no collector running. Additionally,
   `applyCollected` never calls `c.Wake()` after journaling a collected outcome,
   leaving the item idle until the next 15–60s poll tick.
3. **Delegated continuations are never collected across restarts despite
   recording `TurnID` and `PreTurn`.**
   `factoryWorkers.Continue` (`web/bridge/factory_workers.go:1687-1690`) calls
   `w.recordTurn(...)` explicitly so a restart mid-continuation can collect the
   running turn. However, `factoryCollectableTurn` (`factory_recovery.go:878-883`)
   rejects `e.Delegated != nil`, `Collect` (`factory_workers.go:649-653`)
   rejects `effect.Delegated != nil`, and `reconcileDelegated`
   (`factory_recovery.go:702-720`) never invokes `collectWorkerEffect`. As a
   result, every restart mid-continuation falls back to `delegatedUncertain`.
4. **Restart casualty recovery misses read-only/idempotent `describe` and `park`.**
   `recoverRestartCasualty` (`web/bridge/factory_restart_recovery.go:37-55`)
   recovers `review`, `implement`, and forge kinds (`publish`, `create_pr`,
   `set_ready`, `set_draft`, `update`), while `verify_criteria` is handled by
   `settleCriteriaInterrupted`. However, `describe` (a read-only PR narration
   turn that forbids HEAD movement, identical in safety to `review`) and `park`
   (already idempotent in `ParkFactoryWorker` / `parkAbsentFactoryWorker`) are
   left unrecovered, raising unnecessary human `recovery` stops after a
   non-drained restart.

## Decisions

### D1 — Isolate per-item errors in `Recover()` and always admit unless cancelled

In `FactoryController.Recover` (`web/bridge/factory_recovery.go:90-129`):
- If `ctx.Err() != nil`, abort and return `ctx.Err()` without admitting.
- For each item, ignore `ErrFactoryConflict` (another writer won, matching
  `tick()`), log and collect any other per-item error via `errors.Join`, and
  continue recovering every remaining item in the store.
- Call `c.admitAfterRecovery()` after finishing the loop (unless `ctx.Err() != nil`),
  then return `errors.Join(errs...)`.

### D2 — Harden `applyCollected` error handling and call `c.Wake()`

In `applyCollected` (`web/bridge/factory_recovery.go:984-1084`):
- When `CompleteFactoryEffect` returns `cerr != nil`, journal the effect as
  `uncertain` with `turn_collecting_failed` and a `recovery` decision naming
  `cerr.Error()` (never silently returning while leaving `Status == "dispatched"`).
- Call `c.Wake()` after every successful journal update in `applyCollected`
  (`collected`, `collected_delegated`, `collected_uncertain`).

### D3 — Collect dispatched delegated continuations across restarts

- Extend `factoryCollectableTurn(e FactoryEffect)` (`factory_recovery.go:878-883`):
  allow `e.Delegated == nil`, OR `e.Delegated != nil && (e.Delegated.State == factoryDelegatedDispatched || e.Delegated.State == factoryDelegatedUncertain)`
  provided `e.TurnID != ""`, `e.PreTurn != nil`, and the worker (preferring the
  delegated worker if set, else `e.Worker`) is present.
- In `reconcileDelegated` (`factory_recovery.go:702-720`), for
  `factoryDelegatedDispatched` / `factoryDelegatedUncertain`, if
  `c.recoveryOutcome` did not already settle the continuation from
  `continuationEvidence`, attempt `c.collectWorkerEffect(item, e)` before
  falling through to `delegatedUncertain`. If the worker's runtime is gone (not
  live), `collectWorkerEffect` returns `false` and `reconcileDelegated` keeps
  its exact existing `delegatedUncertain` behavior (preserving
  `TestFactoryRestartLeavesADelegatedTurnToItsContinuation`).
- In `factoryWorkers.Collect` (`web/bridge/factory_workers.go:633-702`), when
  `effect.Delegated != nil`:
  - accept `factoryDelegatedDispatched` and `factoryDelegatedUncertain`
    (still refusing `factoryDelegatedWaiting` / `factoryDelegatedPrepared`),
  - verify `effect.Delegated.WorkerID == worker.AgentID && effect.Delegated.SessionID == worker.SessionID`,
  - after the turn ends, resolve the report and check legacy continuation ID
    matching `effect.Delegated.ContinuationID` (when `!resolved.Synthesized`),
    and stamp `result.Continuation = effect.Delegated.ContinuationID` before
    completing checkout checks (matching `Continue()`).

### D4 — Auto-recover `describe` and `park` restart casualties

In `recoverRestartCasualty` (`web/bridge/factory_restart_recovery.go:37-55`):
- Add `case e.Kind == "describe":` calling `c.reprepareRestartCasualty(item, e, boot, "the description runs again for the same head")`.
- Add `case e.Kind == "park":` calling `c.reprepareRestartCasualty(item, e, boot, "parking the worker is idempotent and runs again")`.
- Keep `verify_criteria` handled by `settleCriteriaInterrupted` as today, and
  keep `factoryRestartCasualty`'s single-recovery bound unchanged.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes (`TestFactoryJournalBytesStable`).
- Existing tests in `factory_recovery_test.go`, `factory_restart_recovery_test.go`,
  `factory_collect_restart_test.go`, `factory_collect_no_report_test.go`, and
  `factory_subagent_check_test.go` must remain green.