# An item nothing will move says so: plan

**Goal:** a running item that nothing is moving and nothing explains stops with a decision a person can answer.
**Spec:** `docs/factory-stalled-items/feature-spec.md`
**Factory key:** `factory-stalled-items`
**Needs:** none
**Base commit:** `8dba4d0a2b0251ce290d77b58585ef1332dce16a`
**Non-goals:** repairing the cause of a stall; any change to how long checks are waited for; any new command, contract field or setting.

**Assumptions, verified at the base:**

- In `web/bridge/factory_controller.go`, the pass that calls `advanceFactoryGated` returns early for a gated step, clears the lane, partner and host waits, and then returns nil at `if e == nil && factorySameInSubstance(next, i)`. That return is the only place a clean pass with nothing to do ends.
- `(*factoryQueueContext).waiting` answers the queue's own reason as a word, `""` for none and `"ci"` for an item in `checking` with no lane. `(*factoryQueueContext).waitingOn` answers one of the `contract.FactoryWaiting…` words. It says `FactoryWaitingWorker` for an item in `checking` whose checks have answered and which derives no step, and `FactoryWaitingChecks` for one whose round has no head.
- `factoryObserveState` (`web/bridge/factory_forge_errors.go`) holds the scheduler's memory per item, under `obsMu`. Nothing in it is journalled.
- `reconcile` on a `nothing_to_repair` decision (`web/bridge/factory_recovery.go`) clears the decision, restores the state from the last effect and wakes the scheduler. `reconcile` is offered on any item with a decision.
- A decision kind is worded in `factory_explain.go`, `factory_timeline.go`, `occurrences.go` and, in the app, `stopCopyOf` in `app/lib/src/model/work_item_model.dart`.

Commit each task with the subject `factory-stalled-items: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_stalled.go (new)

// factoryStalledKind is the decision an item asks when nothing is moving it and
// nothing explains the wait.
const factoryStalledKind = "stalled"

// factoryStalledAfter is how long an item goes without a step or a reason
// before it asks, on top of the item's own wait for checks.
// factoryStalledGap is the longest silence between two passes that still counts
// as one wait: after a pause of the factory or a restart the wait starts again.
const (
	factoryStalledAfter = 30 * time.Minute
	factoryStalledGap   = 10 * time.Minute
)

// factoryStall is the scheduler's memory of an item its last pass found nothing
// to do for: the version it saw, since when, and when it last looked.
type factoryStall struct {
	version  uint64
	since    time.Time
	lastSeen time.Time
}

// factoryStallPossible reports whether an item a clean pass derived nothing for
// may be stalled: it is running, holds no decision and no hold, is not ready,
// has no step in progress or prepared, and its observation carried no error.
func factoryStallPossible(i FactoryItem, obs FactoryObservation) bool

// factoryStallPatience is how long i may go without a step or a reason.
func factoryStallPatience(i FactoryItem) time.Duration

// factoryStallReason words the decision: what the factory saw, and for how long.
func factoryStallReason(i FactoryItem, waited time.Duration) string

// noteStall records that a clean pass found nothing to do for i, and raises the
// decision once that has lasted the patience and nothing explains it.
func (c *FactoryController) noteStall(i FactoryItem, obs FactoryObservation) error

// web/bridge/factory_forge_errors.go, a field of factoryObserveState

	// stalls is, per item, since when passes have found nothing to do for it
	// (factory_stalled.go). It is memory, so a restart starts the wait again.
	stalls map[string]factoryStall
```

`FactoryItem.Version` has the type `uint64`; use whatever type it declares for `version`.

## Task 1: Notice the wait and raise the decision

**Goal:** R1, R2, R3 and R6.
**Files:** `web/bridge/factory_stalled.go` (new), `web/bridge/factory_forge_errors.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_stalled_test.go` (new).

**Steps:**

1. Write the contracts above. `factoryStallPossible` uses `factoryOwnsState`, `factoryHeld` and the state `ready`, and requires every effect to be `completed`. `factoryStallPatience` adds the newest approval's `Config.CIWaitSeconds` to `factoryStalledAfter`.
2. `noteStall`, in this order:
   1. When `factoryStallPossible` is false, forget the item and return nil.
   2. Under `obsMu`, read the item's record. Start a new one with `since` now when there is none, when its `version` differs from the item's, or when `lastSeen` is more than `factoryStalledGap` ago. Set `lastSeen` to now and store it.
   3. Return nil while `now - since` is below the patience. Everything after this reads the journal, so it must not run on every pass.
   4. Build one `newQueueContext`. The wait is explained, so forget the item and return nil, when `waiting` answers anything other than `""` or `"ci"`, or when `waitingOn` answers anything other than `FactoryWaitingWorker`. One exception: `FactoryWaitingChecks` does not explain an item with a round whose newest `HeadSHA` is empty.
   5. Otherwise forget the item and call `internalUpdate` with the tag `stalled` and `factoryDecision(dst, factoryStalledKind, factoryStallReason(*dst, waited), now)`.
   Never hold `obsMu` while calling `newQueueContext`, `waitingOn` or `internalUpdate`: they take it themselves.
3. In the pass, replace `return nil` under `if e == nil && factorySameInSubstance(next, i)` with `return c.noteStall(i, obs)`.
4. `factoryStallReason` starts with one of two sentences and ends with the time waited in whole minutes:
   - newest round with no head: `Round N has no pushed commit, so no check can run on it, and nothing is working on it.`
   - otherwise: `Nothing is working on this item, and the factory found no next step for it.`
   - then: `It has been like this for M minutes.`

**Tests** in `factory_stalled_test.go`. Drive `noteStall` on a controller with an injected clock, the way `factory_waiting_answered_test.go` builds one:

- `TestStalledItemAsksAfterThePatience`: an item in `checking`, reviewed, with finished checks and no step, raises `stalled` once the patience has passed, and not one minute before.
- `TestStalledRoundWithoutAHeadAsks`: an item in `checking` whose newest round has no head raises `stalled`, and the reason names the round.
- `TestStallStartsAgainOnAChange`: a new item version halfway through starts the patience again.
- `TestStallStartsAgainAfterAGap`: a gap longer than `factoryStalledGap` starts it again.
- `TestExplainedWaitIsNeverStalled`: a table of a pending required check, an unmet need, a target wait, a provider pause and a check awaiting a person; none raises a decision after ten hours of passes.
- `TestReadyAndHeldItemsAreNeverStalled`: neither raises one.

**Verify:** `go test ./web/bridge -run 'Stall|Waiting|CIWait'`

## Task 2: Answer and word the decision in the bridge

**Goal:** R4 and R5 on the bridge's side.
**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_explain.go`, `web/bridge/factory_timeline.go`, `web/bridge/occurrences.go`, `web/bridge/factory_stalled_test.go`.

**Steps:**

1. In `factory_recovery.go`, let the `nothing_to_repair` block that clears a decision on `reconcile` also take `factoryStalledKind`. For a stalled item, journal the event kind `stalled_rechecked` with the message `check again cleared the stalled decision; the factory looks for the item's next step again`. The event and message for `nothing_to_repair` stay as they are.
2. In `factory_explain.go`, give the kind the sentence `Nothing is moving this item.`, recommend `reconcile` when it is admitted, and return the cause `environment` from `factoryCauseOf`.
3. Add the kind to `factoryTimelineDecisionKinds` and to the comment that lists the kinds.
4. In `occurrences.go`, give it the words `Nothing is moving this item`.

**Tests** in `factory_stalled_test.go`:

- `TestCheckAgainClearsAStalledDecision`: `reconcile` clears it, journals `stalled_rechecked` and leaves the item running.
- `TestStalledItemOffersItsWaysOut`: `factoryAdmittedActions` contains `reconcile`, `retry` and `stop`.
- `TestStalledItemIsExplained`: the explanation carries the sentence above and recommends `reconcile`.

Add the kind to the list in `TestAnyDecisionAnsweredOnAReadyItemDraftsBeforeWork`.

**Verify:** `go test ./web/bridge -run 'Stall|Explain|Timeline|Occurrence|AnyDecisionAnswered'`

## Task 3: Word it in the Studio

**Goal:** R4 in the app.
**Files:** `app/lib/src/model/work_item_model.dart`, `app/test/model/work_item_model_test.dart`.

**Steps:**

1. In `stopCopyOf`, add the case `'stalled'` with the title `Nothing is moving this item` and an empty explanation, so the card shows the bridge's own reason, as `repeated_failure` does.
2. Change nothing else: the card, its buttons and the *Needs you* row come from the decision's admitted actions.

**Tests:** one test that `stopCopyOf('stalled', …)` gives that title, and one that the ask built for an item with a `stalled` decision shows the bridge's reason and offers *Check again*. Put them beside the existing tests for the other stop kinds.

**Verify:** `cd app && flutter test test/model/work_item_model_test.dart test/model/inbox_model_test.dart`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/bridge/...
cd app && flutter analyze
```

Then run the app's model tests with the command in Task 3.

**Integration note:** the memory starts empty after a restart, so the first decision can come 30 minutes plus the check wait after the deploy at the earliest. `idleItems` in the health answer stays as it is.
