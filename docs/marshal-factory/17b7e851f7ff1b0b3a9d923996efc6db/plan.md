# Factory collect ended turn — settle a restart-collected turn that ended without a report

**Factory key** `factory-collect-ended-turn`
**Needs** None. **Not alongside** None.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `1ddc2e77b`.
**Executed as** one commit per task, `factory-collect-ended-turn: task N — <title>`.

**Goal** A worker turn that kept running through a daemon restart, and then ended
without a new final report, is settled through the bounded stall re-dispatch.
It must not be re-collected forever. The item then reaches a step boundary and
its worker moves to the current build.

**Tech stack** Go (cgo for tree-sitter), the `web/bridge` factory, SQLite.

Read AGENTS.md and docs/ARCHITECTURE.md before editing. Re-read every anchor
named here on your execution base, because line numbers drift.

## Global constraints

- `web/` is standard library only. The only visible change is a new waiting-reason
  string in the existing `rolling` entry.
- Old journals stay byte-stable: no new stored field. Reuse `StallRetries`,
  `StallCause` and `Checkpoint` as `settleStreamStalled` writes them.
- Already-journalled texts are unchanged.
- Tests use `testenv.Run`, injected clocks and fake hosts; no real daemon, forge
  or provider. Never enable `MARSHAL_CREDENTIALS_LIVE_TEST`.

## Review focus

- Only a collection that proves the journalled turn ended settles. A cancelled
  context, a read error, or a running turn still leaves the effect `dispatched`
  with nothing journalled (#601's behaviour).
- The settlement is bounded by `factoryStallRetryLimit`, charges no repair round,
  and raises no decision until the budget is spent.
- A delegated continuation settles the same way `settleStreamStalled` already
  handles one (back to `prepared`).
- A replayed or duplicate collection cannot settle the same effect twice: the
  version guard and the `last.ID == e.ID && Status == "dispatched"` check hold.

## Task 1 — An ended turn with no new report settles through the stall re-dispatch

**Files**
- `web/bridge/factory_workers.go` (`Collect`)
- `web/bridge/factory_synthesize.go` (`resolveTurnReport`; read only, unless a
  sentinel belongs there)
- `web/bridge/factory_recovery.go` (`applyCollected`, `factoryNoNewReport`)
- `web/bridge/factory_controller.go` (`settleStreamStalled`; reuse it, adding a
  caller-side cause only)
- `web/bridge/factory_collect_ended_turn_test.go` (new)

- [ ] Write failing tests first:
  - `TestCollectedEndedTurnWithoutReportIsRedispatched`: a fake host whose
    `CollectTurn` reports the journalled turn ended (not running, last turn ID
    matches) with no new final report. Assert the effect goes back to `prepared`,
    `StallRetries` is 1, history gains a `stall_retry` naming the cause, and there
    is no decision and no `turn_collecting_failed`.
  - `TestCollectedEndedTurnWithoutReportPastBudgetFails`: same setup at
    `StallRetries == factoryStallRetryLimit`. Assert a confirmed worker failure
    whose reason says the turn ended without a report.
  - `TestCollectedRunningTurnWithoutReportStaysInFlight`: the #601 case, a
    no-report result that does not prove the turn ended. Assert the effect stays
    `dispatched` and nothing is journalled. Keep
    `factory_collect_no_report_test.go` passing unchanged.
- [ ] In `Collect`, after the turn is proven ended, wrap a "no new final report"
  result from `completeWorkerTurn` in a new sentinel, `ErrFactoryTurnEndedNoReport`.
  It must still satisfy `errors.Is(err, ErrFactoryInvalidResult)`, so other
  callers are unaffected.
- [ ] In `applyCollected`, check the new sentinel before `factoryNoNewReport`.
  Settle with `settleStreamStalled(latest, e, "the turn ended without a report",
  "")` under `c.mu` as that function requires, then `c.Wake()`. A plain
  `factoryNoNewReport` keeps returning without journalling.
- [ ] Run `go test ./web/bridge -run 'Collect|Stall|NoReport' -count=1`, then
  `scripts/test.sh`.

## Task 2 — The worker rolls, and a held collection is named in the restart status

**Files**
- `web/bridge/roll.go` (`rollWaiting`, the waiting-reason constants)
- `web/bridge/factory_controller.go` (`parkStaleWorker`; read only, to confirm
  the boundary)
- `web/bridge/roll_test.go` or a new `roll_collecting_test.go`

- [ ] Write failing tests first:
  - `TestStaleWorkerRollsAfterEndedTurnSettles`: an item whose worker runs an
    older build, with an ended no-report collected turn. After Task 1's
    settlement completes the re-dispatched step, `parkStaleWorker` parks the
    stale worker.
  - `TestRollWaitingNamesEndedCollection`: an item whose newest effect is in
    `turn_collecting` (`factoryCollectingTurn` non-empty) while the worker's
    registry reports no busy turn. Assert `rollWaiting` returns the new constant
    `rollWaitingCollecting = "collecting a turn that has ended"`, not
    `rollWaitingStep`.
- [ ] Add `rollWaitingCollecting` and return it from `rollWaiting` for a factory
  worker in that state. This needs a read of the item's journal through the
  fleet's factory seam: add the narrowest method the seam needs, and do not
  import the controller into the roll loop.
- [ ] Run `go test ./web/bridge -run 'Roll|Stale' -count=1`, then
  `go test ./web/bridge/contract/...` (no contract change expected), then
  `scripts/test.sh`.
