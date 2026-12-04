# Factory queue 1: lanes

Run several factory items at once, up to a number of lanes the person sets, and
park the worker of an item that waits on the person. The
[specification](../factory-queue-spec.md) §2.2, §3 and §7.1 (host settings,
queue) is the contract; the [design](../factory-queue-design.md), decisions
9–12, gives the reasons.

- **Authored against**: `main` at `5d1c29ea`.
- **Executed as**: one commit per task, `factory-queue-1: task N — <title>`.
- **Depends on**: nothing. Plans 2 and 4 may run beside it.

## Findings

All read from `main`; nothing was run.

1. **The tick is a global single flight.** `FactoryController.tick`
   (`web/bridge/factory_controller.go:896`) returns as soon as any item has a
   dispatched or uncertain effect (the loop at line 976), then `factoryPick`
   (line 872) chooses one item: the oldest active one by `ApprovedAt`, else the
   oldest queued one. Only that item advances.
2. **`implement` and `review` already run concurrently with the loop.**
   `dispatch` (line 1092) runs every effect in a goroutine but waits for it
   unless the kind is `implement` or `review`. Concurrency is held back only by
   finding 1.
3. **Parking frees a slot and keeps the session.** `Fleet.ParkFactoryWorker`
   (`factory_workers.go:961`) confirms idleness, stops the runtime and calls
   `slots.release()`. The `resume` effect reloads it; its outcome only clears
   `Parked` (`factory_controller.go`, the `"park", "resume"` case of the outcome
   switch).
4. **After a resume, the next step is always `implement`.** The next-step
   switch treats `resume` like `create_pr` (line ~301). That is right for the
   paths that use it today and wrong for a worker resumed to publish.
5. **A decision freezes the item, worker and all.** `AdvanceFactory` returns
   early when `Decision != nil` (line 190). A failed or questioning implementer
   stays live and holds its agent slot until the person acts; plan 22's item
   did exactly this on 2026-12-04.
6. **`retry` refuses a live worker it cannot see idle** (the retry branch of
   `FactoryController.command`, line ~1578), and a parked worker is not live,
   so a retry of a parked item passes that check as it should.
7. **`pollDelay`** (line 850) takes the first checking or ready item's
   `ciPollSeconds`, not the smallest.
8. **The slot limit lives on the fleet** (`queue.go`, `slots.limit`), set from
   `--max-concurrent` (`cmd/webbridge/main.go:141`; 0 means 4). The factory
   store opens at `<state>/factory/v1` (`main.go:976`).

## Decisions

1. **A lane is held while a worker is live or a `spawn`/`resume` is in
   flight** (spec §3.1). The count is derived from the items each tick; nothing
   about lanes is journalled.
2. **A spawn or resume waiting for a lane stays `prepared`.** It is not an
   error and writes nothing; the next tick tries again.
3. **The tick visits every item** in the spec's §3.2 order. Synchronous effects
   still run one after another inside the tick.
4. **A waiting item's park records `resumeTo`**, derived by running
   `AdvanceFactory` on a copy of the item with its decision cleared, and a
   resume after that decision continues into it (spec §3.3).
5. **Host settings are the factory store's**, in a file beside the journal, not
   in the journal: they are not an item's history.

## Non-goals

- Ranks and edges (plan 2). Until plan 2, rank is approval time.
- Any Studio surface (plan 5). The settings are reachable over HTTP only.

## Contracts

```go
// web/bridge/contract/factory.go
type FactoryHostSettings struct {
	Lanes int `json:"lanes"`
}
type FactoryHostSettingsState struct {
	Settings  FactoryHostSettings `json:"settings"`
	SlotLimit int                 `json:"slotLimit"`
	Effective int                 `json:"effective"` // min(lanes, slotLimit)
	ETag      string              `json:"etag"`
}
type FactoryQueueStatus struct {
	Lanes int                 `json:"lanes"`
	Held  int                 `json:"held"`
	Items []FactoryQueueEntry `json:"items"`
}
type FactoryQueueEntry struct {
	ItemID  string   `json:"itemId"`
	Rank    string   `json:"rank,omitempty"`
	Lane    bool     `json:"lane"`
	Waiting string   `json:"waiting,omitempty"` // lane | need | not_alongside | ci | person
	On      []string `json:"on,omitempty"`      // the items a need or not_alongside wait names
}
// FactoryEffect gains:
//	ResumeTo string `json:"resumeTo,omitempty"`

// web/bridge/factory_store.go
func (s *FactoryStore) HostSettings() (FactoryHostSettings, string, error)
func (s *FactoryStore) PutHostSettings(v FactoryHostSettings, ifMatch string) (FactoryHostSettings, string, error)

// web/bridge/factory_controller.go
func factoryHoldsLane(i FactoryItem) bool
func factoryLanesHeld(items []FactoryItem) int
func factoryScheduleOrder(items []FactoryItem) []FactoryItem
func factoryResumeTo(i FactoryItem, now time.Time) string
func (c *FactoryController) Queue() FactoryQueueStatus
// beside SetPullRecorder:
func (c *FactoryController) SetSlotLimit(n int)
```

## Task 1: Lanes are counted

**Goal.** The controller can say how many lanes each item holds, and the host
setting exists.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_store.go`,
`web/bridge/factory_controller.go`, `web/bridge/factory_http.go`,
`web/bridge/factory_store_test.go`, `web/bridge/factory_controller_test.go`,
`web/bridge/contract/factory_tags_test.go`, `cmd/webbridge/main.go`,
`app/lib/src/client/contract.g.dart` (regenerated)

**Steps.**
1. Add the contract types and `ResumeTo`. Add them to the tag test's table and
   regenerate the Dart module.
2. `HostSettings` reads `host-settings.json` beside the journal; a missing file
   is `{lanes: 1}`. The ETag is the SHA-256 of the stored bytes, or of the
   default's. `PutHostSettings` refuses a stale `ifMatch` with
   `ErrFactoryConflict`, refuses `lanes < 1`, and writes by rename.
3. `factoryHoldsLane` is true when any worker is not parked, or the last effect
   is a `spawn` or `resume` that is prepared, dispatched or uncertain.
4. The controller takes the slot limit through `SetSlotLimit`, called by
   `cmd/webbridge` after `NewFactoryController` with the same value the fleet
   uses (4 when the flag is 0).
5. Routes: `GET`/`PUT /api/factory/host-settings`, answering
   `FactoryHostSettingsState`; `PUT` takes `If-Match` and answers 412 on a stale
   one.
6. Tests: `TestFactoryHostSettingsDefaultIsOneLane`,
   `TestFactoryHostSettingsRefusesAStaleETag`,
   `TestFactoryHostSettingsAboveTheSlotLimitIsCapped`,
   `TestFactoryHoldsLaneOnlyWithALiveWorker` (live, parked, spawn prepared,
   CI waiting, ready).

**Verify.** `go test ./web/bridge -run 'TestFactoryHostSettings|TestFactoryHoldsLane' -count=1 && go test ./web/bridge/contract/... -count=1`

## Task 2: The tick schedules every item

**Goal.** Items advance independently, a spawn or resume waits for a lane,
and one lane keeps one live worker at a time.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_controller_test.go`

**Steps.**
1. Write the failing test first: `TestFactoryTwoLanesRunTwoItems`, with
   `loopEffects` scripted so item A's `implement` blocks until released. With
   two lanes, item B reaches its own `implement` while A's is dispatched. Watch
   it fail on the global early return.
2. Replace the global early return and `factoryPick` with
   `factoryScheduleOrder` (spec §3.2). The tick walks that order; an item with a
   dispatched or uncertain effect is skipped, not a reason to stop. Keep the
   closure, stop and delegated-continuation passes before it, unchanged, but
   make `advanceDelegated` skip an item rather than return after one dispatch
   only when that dispatch belongs to the same item.
3. Before dispatching a `spawn` or `resume`, compare `factoryLanesHeld` with
   the effective lanes. When none is free, leave the effect prepared and move
   on. Today's "prepared effect → dispatch" path is the one place this check
   lives.
4. `pollDelay` takes the smallest `ciPollSeconds` among checking and ready
   items.
5. Tests: `TestFactoryOneLaneRunsOneWorkerAtATime` (three queued items; never
   two live workers); `TestFactoryWaitingForCIHoldsNoLane` (A waits for CI, B
   starts at one lane: spec §3.1's one difference);
   `TestFactoryStartedWorkOutranksNewWork` (A's repair and B's start compete
   for one lane; A wins); `TestFactoryUncertainItemHoldsOnlyItself`;
   `TestFactoryPollDelayIsTheSmallest`.
6. Run the whole factory suite: every existing controller, recovery,
   completion and revision test must pass unchanged. A test that encoded the
   global single flight on purpose is rewritten to the one-lane equivalent and
   named in the commit message.

**Verify.** `go test ./web/bridge -run 'Factory' -count=1`

## Task 3: A waiting item parks its worker

**Goal.** An item that stops for the person gives back its slot and lane, and
resumes into the step it was waiting for.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_controller_test.go`,
`web/bridge/factory_recovery.go`, `web/bridge/factory_recovery_test.go`

**Steps.**
1. Write the failing test first: `TestFactoryRefusedReportParksThenPublishes`,
   plan 22's case. An implementer's report is refused (`worker_failed`); the
   worker is observed idle; the controller journals `park` with `resumeTo` =
   `publish`; a `retry` leads to `resume`, then `publish`, never `implement`.
2. In the tick, for an item with a decision, a live worker observed idle, and
   no effect in flight, journal `park` for that worker with
   `ResumeTo: factoryResumeTo(item, now)` and the history event
   `parked_waiting`, then dispatch it. `factoryResumeTo` runs `AdvanceFactory`
   on a copy with the decision cleared and answers the effect kind it derives,
   or empty.
3. In the next-step switch, after a `resume` whose matching park carries
   `resumeTo` for the decision that was just cleared, the next step is that
   kind. Otherwise keep today's rule.
4. Anywhere the next step needs the implementer's checkout or session
   (`implement`, `publish`, `seed`) and the implementer is parked, derive
   `resume` first, as `set_ready` already does.
5. Recovery: a `park` or `resume` left dispatched by a crash reconciles as it
   does today; check that `resumeTo` survives replay.
6. Tests: `TestFactoryQuestionParksAndResumesIntoImplement`,
   `TestFactoryUnobservableWorkerIsNotParked`,
   `TestFactoryParkedWaitingSurvivesRestart`,
   `TestFactoryRetryOfAParkedItemIsAccepted`.

**Verify.** `go test ./web/bridge -run 'Factory' -count=1`

## Task 4: The queue is readable

**Goal.** A client can see the lanes and why each item waits.

**Files.** `web/bridge/factory_controller.go`, `web/bridge/factory_http.go`,
`web/bridge/factory_http_test.go`

**Steps.**
1. `Queue()` builds `FactoryQueueStatus` from the store: for each owned item,
   whether it holds a lane, and the first reason it waits, in this order:
   `person` (a decision), `ci`, `lane`. Plans 2 and 3 add `not_alongside` and
   `need`.
2. Route `GET /api/factory/queue`.
3. Tests: `TestFactoryQueueReportsLanesAndReasons`.

**Verify.** `go test ./web/bridge -run 'TestFactoryQueue' -count=1`

## Final verification

1. `gofmt -l web/ cmd/` prints nothing; `go vet ./...`;
   `CGO_ENABLED=1 go build ./...`.
2. `scripts/test.sh` from the repository root.
3. Mutation: restore the global early return in the tick and watch
   `TestFactoryTwoLanesRunTwoItems` fail; drop the lane check before a spawn and
   watch `TestFactoryOneLaneRunsOneWorkerAtATime` fail; drop `resumeTo` and
   watch `TestFactoryRefusedReportParksThenPublishes` fail.
4. On a throwaway daemon with its own state and two lanes, queue two small items
   on a scratch repository and record, in the PR description, the
   `/api/factory/queue` answers while both run.

## Integration notes

- Plan 2 replaces approval time with rank inside `factoryScheduleOrder` and adds
  the not-alongside wait; plan 3 adds the need wait and `restack`.
- The Studio's Factory Floor shows one active order today; it reads items, not
  the controller, so it keeps working and plan 5 adds lanes to it.
