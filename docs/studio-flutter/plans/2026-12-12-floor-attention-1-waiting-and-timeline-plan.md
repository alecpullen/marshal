# Floor attention 1: who an item waits on, and its timeline (Go)

Factory: `key: floor-attention-1`, `needs: []`, `notAlongside: []`.

**Spec:** [floor-attention.md](../floor-attention.md), decisions D2 and D7.
**Authored against:** `main` at `a734260d`.
**Runs after:** nothing in this programme. Legibility plan 1 (the status
projection) is already on `main`.

## Goal

The bridge serves two new facts, derived on request and never stored:

- On every `FactoryItemStatus`: who has the item's next move (`waitingOn`)
  and since when (`waitingSince`).
- On a new route, `GET /api/factory/items/{id}/timeline`: the item's spans of
  time by kind, and their totals.

## Non-goals

- Any app change. Plans 3–5 read these fields.
- Journalling anything new, except the one event Task 3 adds if it is missing.
- A forge call. Like the statuses route, both facts come from the journal,
  the controller's last observation and the scheduler's own rules.

## Assumptions

- `factoryAPI.Statuses` (`web/bridge/factory_status.go`) builds one
  `contract.FactoryItemStatus` per item from `factoryResumeTo`,
  `factoryStopCause`, `factoryNextRound`, `factoryRetryNeedsRounds`, the
  fleet's `factoryWorkerFacts` and `factoryHold`, and the controller's
  `LastObservation`.
- `FactoryController.factoryQueueWaiting(i)` (`web/bridge/factory_controller.go`)
  answers the scheduler's first waiting reason for an owned item: `person`,
  `need`, `not_alongside`, `ci`, `lane`, or empty when the item is running or
  is ready without a decision.
- The controller keeps the items the forge cannot currently be read for in
  `c.obs.failing`, guarded by `c.obsMu`. `factoryHealth` counts them
  (`web/bridge/factory_health.go`).
- A decision is journalled by `factoryDecision` (`factory_controller.go`),
  which appends a history event whose kind is the decision kind. Commands
  journal their own events through `p.event` in the controller's command
  handling (`case "answer"` and its siblings in `factory_controller.go`).
- Every `FactoryEffect` has `CreatedAt`. Its completion is the history event
  `effect_completed` that names it by `EffectID`.
- Routes are registered on `s.mux` in `web/bridge/factory_http.go`, beside
  `GET /api/factory/statuses`.
- Contract types live in `web/bridge/contract`. A change there regenerates
  the app's Dart module: run `go test ./web/bridge/contract/dartgen -run
  TestDartContractIsCurrent -update`.
- `web/` imports nothing from `marshal/internal/...` (`TestWebIsStdlibOnly`).

## Contracts

In `web/bridge/contract/factory_status.go`, `FactoryItemStatus` gains:

```go
// WaitingOn is who has the item's next move, from a closed vocabulary:
// person, worker, checks, forge, need, lane, none.
WaitingOn string `json:"waitingOn,omitempty"`
// WaitingSince is when the item began waiting on WaitingOn, or zero when
// it is not known.
WaitingSince time.Time `json:"waitingSince"`
```

And the vocabulary:

```go
const (
	FactoryWaitingPerson = "person"
	FactoryWaitingWorker = "worker"
	FactoryWaitingChecks = "checks"
	FactoryWaitingForge  = "forge"
	FactoryWaitingNeed   = "need"
	FactoryWaitingLane   = "lane"
	FactoryWaitingNone   = "none"
)
```

In a new file `web/bridge/contract/factory_timeline.go`:

```go
// FactoryTimelineSpan is one stretch of an item's time of one kind.
type FactoryTimelineSpan struct {
	Kind       string    `json:"kind"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"` // zero while the span is open
	EffectID   string    `json:"effectId,omitempty"`
	DecisionID string    `json:"decisionId,omitempty"`
}

// FactoryTimeline is GET /api/factory/items/{id}/timeline.
type FactoryTimeline struct {
	ItemID string                `json:"itemId"`
	Since  time.Time             `json:"since"`
	Until  time.Time             `json:"until"`
	Spans  []FactoryTimelineSpan `json:"spans"`
	// Totals is seconds per kind within [Since, Until].
	Totals map[string]int64 `json:"totals"`
}

const (
	FactorySpanWorking   = "working"
	FactorySpanReviewing = "reviewing"
	FactorySpanChecks    = "checks"
	FactorySpanPerson    = "person"
	FactorySpanLost      = "lost"
	FactorySpanQueued    = "queued"
)
```

In `web/bridge`:

```go
// factoryWaitingOn answers who has item's next move and since when.
func (c *FactoryController) factoryWaitingOn(i FactoryItem, now time.Time) (string, time.Time)

// factoryTimeline derives item's spans that overlap [since, until].
func factoryTimeline(i FactoryItem, since, until time.Time) contract.FactoryTimeline
```

## Task 1: Who an item waits on

**Goal:** every status carries `waitingOn` and `waitingSince`, from the same
rule the queue uses.

**Files:**
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_status.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_waiting_test.go` (new)
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Add the two fields and the constants from Contracts to the contract.
2. Add `factoryWaitingOn` on `FactoryController`, next to
   `factoryQueueWaiting`. It answers, in this order:
   - **none**: the item's state is `draft`, `closed`, `stopped` or merged
     (any state `factoryOwnsState` does not own). The time is zero.
   - **person**: the item holds a decision. The time is the decision's
     `CreatedAt`.
   - **forge**: the item's id is in `c.obs.failing`, read under `c.obsMu`.
     The time is that entry's `since` (`factoryObserveFailing`,
     `web/bridge/factory_forge_errors.go`).
   - **worker**: the last effect's status is `dispatched`, or `prepared`
     while the item holds a lane. The time is that effect's `CreatedAt`.
   - Otherwise it maps `factoryQueueWaiting`'s answer:
     - `need` and `not_alongside` become **need**;
     - `lane` stays **lane**;
     - `ci` becomes **checks**.
     The time is the most recent `effect_completed` event in the history,
     or the item's `ApprovedAt` when it has none.
   - An empty answer from `factoryQueueWaiting` on an owned item becomes
     **checks** when the state is `checking`. Otherwise it becomes **worker**,
     because the scheduler is about to dispatch.
3. In `factoryAPI.Statuses`, when `a.controller` is non-nil, set `WaitingOn`
   and `WaitingSince` from `factoryWaitingOn(item, now)`.
4. Regenerate the Dart contract.

**Tests** (`factory_waiting_test.go`, with a controller over an in-memory
store, built the way `factory_status_http_test.go` builds its fixtures):
- `TestWaitingOnPersonSinceTheDecision`: an item with a question decision
  answers person and the decision's time.
- `TestWaitingOnWorkerWhileAnEffectRuns`: a dispatched implement answers
  worker and its `CreatedAt`.
- `TestWaitingOnChecksWhileCheckingWithoutALane`.
- `TestWaitingOnNeedForANotAlongsidePartner`: `not_alongside` maps to need.
- `TestWaitingOnForgeWhileObservationsFail`.
- `TestWaitingOnNoneOnceClosed`.
- `TestStatusesCarryWaitingOn`: the route's JSON has `waitingOn` for every
  item.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'WaitingOn|Statuses'
-count=1` passes. So does `go test ./web/bridge/contract/dartgen -run
TestDartContractIsCurrent`.

## Task 2: The timeline derivation

**Goal:** `factoryTimeline` derives an item's spans from its journal alone.

**Files:**
- `web/bridge/factory_timeline.go` (new)
- `web/bridge/factory_timeline_test.go` (new)
- `web/bridge/contract/factory_timeline.go` (new)

**Steps:**
1. Add the contract file from Contracts.
2. `factoryTimeline(i, since, until)` walks the item's effects and history
   once, in time order, and emits spans:
   - **Effect spans.** For each effect, the span runs from `CreatedAt` to
     the `At` of its `effect_completed` event, or stays open (zero `End`)
     when there is none and the effect is `dispatched` or `prepared`.
     - `review` is **reviewing**.
     - `implement`, `resume`, `restack`, `seed`, `publish`, `create_pr`,
       `spawn`, `set_draft`, `set_ready` and `stack` are **working**.
     - `park` emits no span: parking is the factory's bookkeeping, not work.
     - An effect whose status is `uncertain` is **lost** from its
       `CreatedAt` until the event that settled it, or open while it is still
       uncertain.
   - **Decision spans.** Each history event whose kind is a decision kind
     opens a span at its `At`:
     - `recovery` is **lost**;
     - every other kind is **person**.
     The span ends at the first later event that clears it: an `answer`,
     `retry`, `recover`, `approve` or `accept` event, or a `restack_not_run`
     or `*_cleared` event. With none, the span stays open while the item
     still holds that decision. Otherwise it ends at the next effect's
     `CreatedAt`.
   - **Checks spans.** From a `publish` effect's completion to the next
     effect's `CreatedAt`, while no decision span covers it. A
     `factoryEventCIWait` (`ci_wait`) event inside it does not split it.
   - **Queued span.** From the item's `ApprovedAt` to the first effect's
     `CreatedAt`, when the first effect is not `stack`. Otherwise, to the
     `stack` effect's completion.
   - Where a decision span and an effect span overlap, the decision span
     wins and the effect span is cut at its start. Where two decision spans
     overlap, the later one wins.
   - A stretch of time none of these rules covers gets no span.
3. Clip every span to `[since, until]` and drop the empty ones. Fill `Totals`
   with the clipped seconds per kind.

**Tests** (`factory_timeline_test.go`, items built in code, times fixed):
- `TestTimelineEffectSpans`: implement, then review, then publish give
  working, reviewing, working, with their exact bounds.
- `TestTimelineQuestionIsPersonUntilAnswered`.
- `TestTimelineUncertainRestackIsLostUntilSettled`. This is the Direct
  models 6 shape from 2026-12-12: an implement that asked, an answer, a
  restack journalled uncertain, `restack_not_run`, and a retry.
- `TestTimelineChecksAfterPublish`.
- `TestTimelineQueuedBeforeTheFirstSpawn`.
- `TestTimelineOpenSpanHasZeroEnd`.
- `TestTimelineClipsAndTotals`: a range that cuts two spans gives the clipped
  totals.
- `TestTimelineLeavesUnaccountedGapsEmpty`.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run Timeline -count=1`
passes.

Parallel-safe with: Task 1.

## Task 3: The route, and the checks event if it is missing

**Goal:** `GET /api/factory/items/{id}/timeline?since=` answers the item's
timeline.

**Files:**
- `web/bridge/factory_http.go`
- `web/bridge/factory_timeline.go`
- `web/bridge/factory_timeline_http_test.go` (new)
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Register the route beside `GET /api/factory/items/{id}`.
   - It reads the item from the factory API's store.
   - It answers 404 with `{"error":"unknown factory item"}` when the item is
     missing.
2. `since` is an RFC 3339 time. When it is absent, `since` is twelve hours
   before now. When it is unparsable, the route answers 400.
   - `until` is the controller's now (`statusNow`).
   - A `since` more than three days back is raised to three days back.
3. Check that Task 2's checks span has a reliable start. Today it starts at
   the `publish` effect's completion.
   - If the controller enters `checking` at any point other than right after
     a publish, journal one new history event, `checks_started`, at the
     moment it does. Task 2 then starts the span there.
   - If it does not, add nothing, and record in the commit message that the
     publish completion is the start.
4. Regenerate the Dart contract.

**Tests:**
- `TestTimelineRouteAnswersTheItem`.
- `TestTimelineRouteDefaultsToTwelveHours`.
- `TestTimelineRouteRefusesABadSince`.
- `TestTimelineRouteCapsTheRangeAtThreeDays`.
- `TestTimelineRouteUnknownItem`.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'TimelineRoute' -count=1`
passes. So do `go test ./web/bridge -run TestWebIsStdlibOnly` and the Dart
contract currency test.

## Final verification

- `gofmt -l web/` prints nothing, and `go vet ./web/...` passes.
- `CGO_ENABLED=1 go test ./web/bridge/... -count=1` passes.
- `cd app && flutter test test/client` passes against the regenerated
  contract.
- Against a daemon built from this branch,
  `curl -s <web>/api/factory/statuses` shows `waitingOn` on every item. For an
  item that waited on a person, `curl -s <web>/api/factory/items/<id>/timeline`
  shows a `person` span ending at its answer.
