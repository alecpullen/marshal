# The factory names what an item is really waiting for: plan

- **Goal:** an item's status names the need that holds it back from ready, the route it runs on now, and a turn that outlived a restart in plain words.
- **Spec:** `docs/factory-wait-wording/feature-spec.md` (W1–W3)
- **Base commit:** `85422604d` on `main`. Every anchor below was checked there.
- **Non-goals:** changing when an item becomes ready, restacks or repairs; new contract fields; app changes.
- **Assumptions:** `contract.FactoryWaitingNeed`, `WaitingItems` and `WaitingReason` already exist and the app already draws them, so no Dart is regenerated.

Everything is in `web/bridge`, which is standard library only.

## Contracts

In `web/bridge/factory_queue_context.go`:

```go
// readyNeeds is the needs that keep a finished item from ready: the ones
// factoryNeedsMet reports as still waiting, then the failed ones, when i is in
// checking and factoryReadyNeedsMet refuses it. It answers nil for an item in
// any other state, one with no needs, and one whose needs are all met. It does
// not look at the item's own checks: the caller asks checksAnswered first.
func (q *factoryQueueContext) readyNeeds(i FactoryItem) []string

// readyNeedsReason says, in words, that an item has finished its own work and
// which need it waits for: the first of ids by its factoryNeedLabel, and how
// many more there are. ids must not be empty.
func readyNeedsReason(view factoryItemView, ids []string) string
```

In `web/bridge/factory_provider_pool_schedule.go`, signatures unchanged, doc
comments updated:

```go
// factoryItemPoolRoute is the route the item's newest implement or review turn
// drew from its pool, or nil when that turn drew from none: a turn from before
// the item was pinned to a model does not name the route it runs on now.
func factoryItemPoolRoute(item FactoryItem) *FactoryProviderPoolRoute

// factoryItemPoolReason is the PoolReason of the turn factoryItemPoolRoute
// names, or "" when that turn drew from no pool (background lanes D4).
func factoryItemPoolReason(item FactoryItem) string
```

## Task 1: A finished item names the need it waits for

**Goal:** a checking item whose checks answered and whose needs are not met reports `need`, with the needs and a reason.

**Files:** `web/bridge/factory_queue_context.go`, `web/bridge/factory_status.go`, `web/bridge/factory_waiting_answered_test.go`

**Steps:**

1. Add `readyNeeds` beside `checksAnswered`. Return nil unless `q` is not nil, `i.State == "checking"` and `len(i.Needs) > 0`. Take the view from `q.needView()`; when `factoryReadyNeedsMet(view, i)` is true return nil. Otherwise return `waiting` followed by `failed` from `factoryNeedsMet(view, i)`, in a new slice.
2. Add `readyNeedsReason` beside `checksAnsweredReason`. The text is the contract:

   ```go
   // one need
   "its own work is done; it can be marked ready once " + label + " is ready"
   // more than one
   "its own work is done; it can be marked ready once " + label + " and N more are ready"
   ```

   `label` is `factoryNeedLabel(view, ids[0])` and `N` is `len(ids)-1`.
3. In `waitingOn`, inside the existing `if q.checksAnswered(i, since, now)` branch, return `contract.FactoryWaitingNeed, since` when `q.readyNeeds(i)` is not empty, before the `FactoryWaitingWorker` return. It goes inside that branch, not in `waiting`, so an item whose checks still run keeps waiting on its checks.
4. In `factoryItemStatus` (`factory_status.go`), where `st.WaitingItems` is set for a need or not-alongside wait: when `queue.waiting(item)` names no items and `st.WaitingOn` is `need`, set `st.WaitingItems` to `queue.readyNeeds(item)`.
5. Straight after that, when `next == ""`, `st.WaitingOn` is `need`, `st.WaitingReason` is still empty and `queue.readyNeeds(item)` is not empty, set `st.WaitingReason` to `readyNeedsReason(queue.needView(), ids)`. The paused and held reasons are set above and win.

**Tests**, all in `factory_waiting_answered_test.go`, using `answeredCheckingItem`:

- Rename `TestCheckingItemWhoseChecksAnsweredIsTheWorkers` to `TestFinishedItemWaitsOnTheNeedItBuildsOn`. It now asserts `need` from both the status and `c.factoryWaitingOn`, `WaitingItems` holding exactly the need's id, a reason containing `the need` and `once`, and `Health().IdleItems == 0`.
- `TestAnsweredItemWithNoNeedsIsTheWorkers`: the same fixture with `Needs` cleared through `s.Update` reports `worker`, a reason containing "about to derive", and `IdleItems == 1`. This is the old test's behaviour, kept.
- `TestFinishedItemKeepsAHeldNeedsReason`: with `Hold` set on the need, the status is `need` and the reason is the one `factoryNeedHeldReason` gives.
- `TestFinishedItemCountsItsOtherNeeds`: with two unmet needs the reason ends "and 1 more are ready" and `WaitingItems` has both.
- `TestRunningReviewIsNotCountedIdle` is unchanged and still passes.

Update the comment on `answeredCheckingItem` to say the item is waiting for its need.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'FinishedItem|AnsweredItem|RunningReview|WaitingOn' -count=1` passes.

**Commit:** `factory-wait-wording: task 1 — a finished item names the need it waits for`, with the trailer `Plan-step: 1`.

## Task 2: The status names only the route the newest turn drew

**Goal:** an item pinned after a pool turn reports no pool route.

**Files:** `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_provider_pool_schedule_test.go`

**Steps:**

1. In `factoryItemPoolRoute`, walk the effects from the newest as now, skipping only those `factoryPooledTurn` refuses. The first implement or review effect decides: return nil when its `PoolRoute` is nil, and a copy of it otherwise.
2. Give `factoryItemPoolReason` the same walk, returning `""` when that effect's `PoolRoute` is nil and its `PoolReason` otherwise.
3. Replace both doc comments with the ones in Contracts.

**Tests**, in `factory_provider_pool_schedule_test.go`, building `FactoryItem` values directly:

- `TestItemPoolRouteIsTheNewestTurns`: an implement effect with a route followed by one without gives nil and `""`; the reverse order gives the route and its reason.
- `TestItemPoolRouteSkipsOtherSteps`: an implement effect with a route followed by `publish` and `park` effects still gives the route.
- `TestFactoryProviderPoolStatusReportsUse` is unchanged and still passes.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'PoolRoute|ProviderPool' -count=1` passes.

**Commit:** `factory-wait-wording: task 2 — the status names only the newest turn's route`, with the trailer `Plan-step: 2`.

## Task 3: Plain words for a turn that outlived a restart

**Goal:** the collecting reason reads as a sentence a person understands.

**Files:** `web/bridge/factory_recovery.go`

**Steps:**

1. Change the constant to exactly:

   ```go
   const factoryTurnCollectingReason = "Marshal restarted while this step was running; it is finishing"
   ```

2. Leave the event kind `turn_collecting` and every use of the constant as they are.

**Tests:** none new. `factory_turn_collecting_test.go` and `roll_collecting_test.go` compare against the constant and still pass.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'Collecting' -count=1` passes, and `git grep -n 'through a restart; collecting' -- web` finds nothing.

**Commit:** `factory-wait-wording: task 3 — plain words for a turn that outlived a restart`, with the trailer `Plan-step: 3`.

## Final verification

```bash
gofmt -l web
go vet ./web/...
CGO_ENABLED=1 go test ./web/... -count=1
```

`gofmt` prints nothing and the rest pass.

## Integration note

No contract, route or stored field changes, so an older app reads the new status
correctly: it already draws a `need` wait and its `waitingItems`. The app's
tests carry the old restart sentence as their own fixture text and do not depend
on the bridge's.
