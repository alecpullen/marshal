# Factory park busy — implementation plan

**Goal:** a park that comes too soon is tried again, and an uncertain one settles once the worker is idle.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-park-busy`
**Needs:** none.
**Authored against:** `main` at `afce89c3a`.

## Non-goals

- Changing `statusStaleAfter` or `workerRunning`.
- Parks refused for ownership, session or runtime reasons.

## Assumptions (verified at the base)

- `web/bridge/factory_workers.go`: `confirmFactoryRuntimeIdle` answers
  `fmt.Errorf("factory: turn is not confirmed idle")` in three places. The second follows a pending request whose
  question could not be read. `ParkFactoryWorker` returns that error as it is.
- `web/bridge/factory_controller.go`: `finishEffect(ctx, dispatched, …)` handles a step's error `runErr`, testing
  typed errors in order, `ErrFactoryUnreachable` first and then `ErrFactoryUncertain`.
- `web/bridge/factory_recovery.go`: `reconcile` settles the item's last uncertain effect. `settleDrainRefusal(item, e)`
  there puts a refused step back to `prepared`, clears a `recovery` decision and restores the state with
  `factoryStateAfterRecovery`. `recoveryStopConfirmed(item, obs)` answers whether every worker that is not parked is
  idle.
- `TestCancelReconcileHoldsParkWhileWorkerNotProvenIdle` in `web/bridge/factory_cancel_reconcile_test.go` and
  `TestSlowParkDoesNotBlockOtherItemsInTick` in `web/bridge/factory_async_dispatch_test.go` have fixtures to reuse.

## Contracts

```go
// web/bridge/factory_park_busy.go

// errFactoryWorkerBusy is a park refused because the worker's turn or work is
// not confirmed idle yet. Nothing was done to the worker.
var errFactoryWorkerBusy = errors.New("factory: turn is not confirmed idle")

// factoryParkBusyLimit is how long after a park step was created a busy worker
// is waited for before the person is asked.
const factoryParkBusyLimit = 10 * time.Minute

// factoryParkWaits reports whether e is a park that runErr refused as busy and
// that is still inside the limit.
func factoryParkWaits(e FactoryEffect, runErr error, now time.Time) bool

// requeuePark puts a park that did not run back to prepared.
// The caller holds c.mu.
func (c *FactoryController) requeuePark(item FactoryItem, e FactoryEffect) error

// settleBusyPark puts an uncertain park back to prepared, clears its recovery
// decision and restores the item's state, with one history entry
// "park_settled".
func (c *FactoryController) settleBusyPark(item FactoryItem, e FactoryEffect) (FactoryItem, error)
```

## Task 1: try a busy park again

**Goal:** a refused park raises no question while the worker finishes.

**Files:** `web/bridge/factory_park_busy.go` (new), `web/bridge/factory_park_busy_test.go` (new),
`web/bridge/factory_workers.go`, `web/bridge/factory_controller.go`.

**Steps:**

1. Create the file with the error, the limit, `factoryParkWaits` and `requeuePark`. `requeuePark` changes only the
   step's status, and only when that step is still the last one and `dispatched`. It writes no history entry.
2. In `confirmFactoryRuntimeIdle`, return `errFactoryWorkerBusy` for the unknown session and for the running turn.
   Leave the pending-request branch as it is (D4). The text does not change.
3. In `finishEffect`, **before** the `ErrFactoryUnreachable` test, when `factoryParkWaits(e, runErr, c.now())` holds,
   call `requeuePark` and return. Do not wake the scheduler: the next ordinary pass tries it again.

**Tests:**

- `TestBusyParkIsTriedAgain`: refused twice and then allowed, the item parks. It never has a decision, and its
  history has no `recovery` entry.
- `TestBusyParkAsksAfterTheLimit`: with the clock past the limit, the recovery question is raised as today.
- `TestOtherParkErrorsAreUnchanged`: an ownership error still raises the question at once.
- `TestParkWithAPendingQuestionIsUnchanged`: the refusal still names the question.

**Verify:** `go test ./web/bridge -run 'Park' -count=1` passes.

## Task 2: settle a park that is already uncertain

**Goal:** "Check again" and start-up recovery free an item stuck on this question.

**Files:** `web/bridge/factory_park_busy.go`, `web/bridge/factory_park_busy_test.go`,
`web/bridge/factory_recovery.go`.

**Steps:**

1. Write `settleBusyPark` after `settleDrainRefusal`'s pattern, without its delegated branch.
2. In `reconcile`, directly **after** the block that calls `settleDrainRefusal`, add: when the last effect is an
   uncertain `park`, the item is not `stopping`, the effect is not `c.executing`, the observation has no error and
   `recoveryStopConfirmed(item, obs)` holds, return `settleBusyPark(item, e)`.

**Tests:**

- `TestCheckAgainSettlesAnUncertainPark`: with an idle worker, the question clears and the next passes park it.
- `TestCheckAgainKeepsAnUncertainParkWhileBusy`: with a running turn, the question stays.
- `TestStoppingItemParkIsUnchanged`: a stopping item takes today's path.

**Verify:** `go test ./web/bridge -run 'Park|CheckAgain|Reconcile' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
