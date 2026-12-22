# Factory stop settles — implementation plan

**Goal:** a stopping item whose turn was cancelled during a collection finishes stopping on the next passes.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-stop-settles`
**Needs:** none.
**Authored against:** `main` at `0cf919ef7`.

## Non-goals

- Changing `recoveryStopConfirmed`, `applyCollected` or `reconcile`.
- Settling uncertain steps on items that are not stopping.

## Assumptions (verified at the base)

- `tick` in `web/bridge/factory_controller.go` runs named steps through `c.passStep(name, func() error)`. One is
  `settleCompletionStops`, just before the `c.tickObs` map is made.
- `scheduleItem` returns at once when `factoryEffectInFlight(i)` is true, and an `uncertain` effect counts as in
  flight.
- `(c *FactoryController) reconcile(ctx, item, attest bool, reason string) (FactoryItem, error)` in
  `web/bridge/factory_recovery.go` completes the step and journals `stop_observed_idle` when the item is
  `stopping`, the step is `implement`, `describe` or `review`, and `recoveryStopConfirmed(item, obs)` holds.
- `(c *FactoryController) executing(id string) bool` in the same file says whether this process still runs an
  effect. `c.logItemError(id, err)` logs one item's failure.
- `web/bridge/factory_stop_collection_test.go` has `stopDuringCollectionFixture`, `collectionController` and
  `cancelledTurnError`. `tickUntil` is in `factory_restart_worker_test.go`, and `loopEffects` is in
  `factory_controller_test.go`.

## Contracts

```go
// settleCancelledStops finishes each stopping item whose last step is an
// uncertain worker turn, once its workers are observed idle.
func (c *FactoryController) settleCancelledStops(ctx context.Context) error

// factoryStopUnsettled reports whether the item is stopping and its last
// effect is a worker turn whose outcome is uncertain.
func factoryStopUnsettled(i FactoryItem) bool
```

## Task 1: settle cancelled stops on each pass

**Goal:** the scheduler finishes the stop without a command.

**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_stop_collection_test.go`.

**Steps:**

1. In `factory_recovery.go`, below `recoveryStopConfirmed`, add:

   ```go
   // factoryStopUnsettled reports whether the item is stopping and its last
   // effect is a worker turn whose outcome is uncertain. The scheduler skips
   // an item with an uncertain effect, so nothing else finishes this stop
   // before the next daemon start (factory stop settles D1).
   func factoryStopUnsettled(i FactoryItem) bool {
   	if i.State != "stopping" || len(i.Effects) == 0 || len(i.Workers) == 0 {
   		return false
   	}
   	e := i.Effects[len(i.Effects)-1]
   	return e.Status == "uncertain" && (e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review")
   }

   // settleCancelledStops finishes each stopping item whose last step is an
   // uncertain worker turn, once its workers are observed idle. Without that
   // proof the item is left as it is for the next pass: reconcile is not
   // called, because it would raise a recovery decision over the person's stop
   // (factory stop settles D1, D2).
   func (c *FactoryController) settleCancelledStops(ctx context.Context) error {
   	for _, item := range c.store.List() {
   		if err := ctx.Err(); err != nil {
   			return err
   		}
   		if !factoryStopUnsettled(item) || c.executing(item.Effects[len(item.Effects)-1].ID) {
   			continue
   		}
   		obs, err := c.effects.Observe(ctx, item)
   		if err != nil || !recoveryStopConfirmed(item, obs) {
   			continue
   		}
   		if _, err := c.reconcile(ctx, item, false, ""); err != nil && !errors.Is(err, ErrFactoryConflict) {
   			c.logItemError(item.ID, err)
   		}
   	}
   	return nil
   }
   ```

2. In `tick`, directly after the `settleCompletionStops` step, add:

   ```go
   	// A stop that cancelled a turn being collected leaves that step uncertain,
   	// and the scheduler below skips it, so it is finished here.
   	if err := c.passStep("settleCancelledStops", func() error { return c.settleCancelledStops(ctx) }); err != nil {
   		return err
   	}
   ```

3. In `factory_stop_collection_test.go`, add these tests. Build the state with
   `stopDuringCollectionFixture` and `applyCollected(item, e, FactoryOutcome{}, cancelledTurnError())`, and the
   second controller with `loopEffects` as `TestStopDuringCollectionSettles` does. Do not call `reconcile`.
   - `TestStopDuringCollectionSettlesByPassesAlone`: with an idle observation, `tickUntil` reaches `stopped`,
     the worker is parked, the history has `stop_observed_idle`, and no decision is open.
   - `TestCancelledStopWaitsWhileWorkerBusy`: with `TurnIdle: false`, `settleCancelledStops` leaves the item
     `stopping` with the same version and no decision.
   - `TestCancelledStopSkipsOtherStates`: an item in `implementing` with an uncertain step keeps its version.

**Verify:** `go test ./web/bridge -run 'StopDuring|CancelledStop' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

## Integration notes

`factory-pause-close` (#694) also changes what a stop means. If it has merged, keep its state names and apply
the same rule to the state a stop passes through before it is paused.
