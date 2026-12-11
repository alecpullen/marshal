# Factory legibility 1: the item status projection

**Spec:** [spec.md](spec.md) — the seeded copy of
`docs/studio-flutter/factory-legibility.md` (branch `docs/factory-legibility`,
draft PR #250) — decisions D1, D2 and D4.
**Authored against:** `main` at `59140ebd`.
**Runs after:** the forge-resilience pull request, #249 (branch
`fix/factory-forge-resilience`) has merged. That PR changes where
`scheduleItem` takes its observation, and task 3 stores that observation.
Re-check task 3's anchor against `main` before starting.

## Goal

The bridge serves, for every factory item, the facts the Studio needs to
explain a stop:
- why the item stopped;
- what it continues into;
- whether a retry must grant rounds;
- the newest worker's state;
- the retained checkout's unpushed commits;
- the forge's last word on mergeability.

The bridge also accepts a retry that grants no rounds when the allowance is not
spent. The app's client and store read the new route.

## Non-goals

- Any change to how stop cards are drawn: that is plan 2.
- Any forge call on the new route. It reads the journal, the controller's
  memory and local `git` only.
- Changing `contract.FactoryItem` or any type in `web/bridge/contract/factory.go`.
  `TestFactoryContractJSONTagsArePinned` pins those, and the journal's bytes
  depend on them.

## Assumptions

- `factoryResumeTo(i FactoryItem, now time.Time) string`
  (`web/bridge/factory_controller.go`) returns the effect kind an item
  continues into once its decision is cleared, or "".
- `factoryLastAttested(i FactoryItem) bool` (`web/bridge/factory_recovery.go`)
  reports an operator-attested last effect. PR #247 may change how an
  attestation is journalled: it adds an attested `park` effect. Use whatever
  `factoryLastAttested` reports after that PR. Do not re-derive it.
- `factoryAllowance(i FactoryItem) int` sums `i.Grants[].AdditionalRounds`.
- `ErrFactoryInvalidResult` (`web/bridge/factory_effects.go`) has the text
  `factory worker result invalid`.

## Contracts

New file `web/bridge/contract/factory_status.go`, package `contract`:

```go
// FactoryItemStatus is what the bridge derives about one factory item when it
// is asked: why it stopped, what it continues into, and what its worker and
// retained checkout hold. It is served beside the journal record, never stored.
type FactoryItemStatus struct {
	ItemID           string               `json:"itemId"`
	Cause            string               `json:"cause,omitempty"`
	Next             string               `json:"next,omitempty"`
	NextRound        int                  `json:"nextRound,omitempty"`
	RetryNeedsRounds bool                 `json:"retryNeedsRounds"`
	Worker           *FactoryWorkerStatus `json:"worker,omitempty"`
	CheckoutHead     string               `json:"checkoutHead,omitempty"`
	Unpushed         int                  `json:"unpushed"`
	UnpushedKnown    bool                 `json:"unpushedKnown"`
	Mergeable        string               `json:"mergeable,omitempty"`
	ObservedAt       time.Time            `json:"observedAt"`
}

// FactoryWorkerStatus is the newest worker of an item as the fleet holds it.
type FactoryWorkerStatus struct {
	AgentID string `json:"agentId"`
	Role    string `json:"role"`
	// State is "live" (a runtime is running), "parked" (the item gave it
	// back and its checkout is kept) or "stopped" (neither).
	State string `json:"state"`
}

// FactoryStatuses is GET /api/factory/statuses: one status per item the
// factory holds, keyed by item id.
type FactoryStatuses struct {
	Statuses map[string]FactoryItemStatus `json:"statuses"`
}
```

Cause values, as constants in the new file `web/bridge/factory_status.go`:

```go
const (
	factoryCauseWorkerStopped    = "worker_stopped"
	factoryCauseReportRejected   = "report_rejected"
	factoryCauseStepFailed       = "step_failed"
	factoryCauseChecksBlocked    = "checks_blocked"
	factoryCauseForgeRetrying    = "forge_retrying"
	factoryCauseForgeUnreachable = "forge_unreachable"
)

const (
	factoryWorkerLive    = "live"
	factoryWorkerParked  = "parked"
	factoryWorkerStopped = "stopped"
)

func factoryStopCause(i FactoryItem) string
func factoryNextRound(i FactoryItem, next string) int
func factoryRetryNeedsRounds(i FactoryItem, next string) bool
func (c *FactoryController) LastObservation(id string) (FactoryObservation, time.Time, bool)
func (f *Fleet) factoryWorkerFacts(ctx context.Context, i FactoryItem) (worker *FactoryWorkerStatus, head string, unpushed int, known bool)
func (a *factoryAPI) Statuses(ctx context.Context) FactoryStatuses
```

The bridge package's alias, in `web/bridge/factory_types.go` beside the existing
aliases:

```go
FactoryItemStatus   = contract.FactoryItemStatus
FactoryWorkerStatus = contract.FactoryWorkerStatus
FactoryStatuses     = contract.FactoryStatuses
```

Dart, in `app/lib/src/client/bridge_client.dart` and
`app/lib/src/model/factory_store.dart`:

```dart
Future<Map<String, FactoryItemStatus>> factoryStatuses();   // BridgeClient
FactoryItemStatus? statusOf(String host, String id);        // FactoryStore
```

## Task 1: The status contract

**Goal:** the three contract types exist, are in the shared fixture, and the
Dart module is regenerated.

**Files:**
- `web/bridge/contract/factory_status.go` (new)
- `web/bridge/factory_types.go`
- `web/bridge/contract/fixture_test.go`
- `test/contract/factory.json`
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Create `web/bridge/contract/factory_status.go` with the three types exactly
   as in Contracts. Import `time`.
2. In `web/bridge/factory_types.go`, add the three aliases to the alias block
   that holds `FactoryDecision = contract.FactoryDecision`.
3. In `web/bridge/contract/fixture_test.go`, add `"FactoryItemStatus"`,
   `"FactoryWorkerStatus"` and `"FactoryStatuses"` to `fixtureTypes`, each with
   its `reflect.TypeOf`.
4. In `test/contract/factory.json`, add one value for each:
   - `FactoryWorkerStatus`: `{"agentId":"c09b","role":"implementer","state":"parked"}`.
   - `FactoryItemStatus`: every field set, with cause `report_rejected`, next
     `publish`, unpushed 2, unpushedKnown true, mergeable `conflicting`, and
     the worker above.
   - `FactoryStatuses`: one entry keyed `item-1` holding that status.
5. Regenerate the Dart module:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify:**
- `go test ./web/bridge/contract/... -count=1` passes.
- `cd app && flutter test test/client/contract_fixture_test.dart` passes.

## Task 2: Cause, next round and rounds needed

**Goal:** three pure functions derive D2's cause and D4's rule from an item.

**Files:**
- `web/bridge/factory_status.go` (new)
- `web/bridge/factory_status_test.go` (new)

**Steps:**
1. Create `web/bridge/factory_status.go` with the constants from Contracts.
2. `factoryStopCause(i)`:
   - Return "" when `i.Decision == nil`.
   - `worker_failed`:
     - `factoryLastAttested(i)` → `worker_stopped`.
     - Otherwise, the last effect's `Outcome.Error` starts with
       `ErrFactoryInvalidResult.Error()` → `report_rejected`.
     - Otherwise → `step_failed`.
   - `invalid_result` → `report_rejected`.
   - `ci_unavailable`:
     - `Decision.Reason == "CI evidence unavailable or blocked"` →
       `checks_blocked`. That is the reason `advanceFactory` writes after
       `EvaluateFactoryCI`.
     - The reason starts with the transient marker that the forge-resilience
       PR (#249) writes, `forge evidence unavailable (transient, retrying): `
       → `forge_retrying`. Reuse that PR's constant for the prefix if it
       declares one; otherwise declare it once, beside the causes.
     - Otherwise → `forge_unreachable`.
   - Every other kind → the kind itself.
3. `factoryNextRound(i, next)` returns `len(i.Rounds)+1` when `next` is
   `implement`, else 0.
4. `factoryRetryNeedsRounds(i, next)` is true when either:
   - `i.Decision` is non-nil with kind `exhausted` or `no_progress`; or
   - `next == "implement"` and `factoryNextRound(i, next) > factoryAllowance(i)`.

   Otherwise it is false.

**Tests** (in `factory_status_test.go`, built from `loopItem()` in
`factory_controller_test.go`):
- `TestFactoryStopCauseNamesARejectedReport`: a `worker_failed` decision whose
  last implement effect's error is
  `factory worker result invalid: factory: completed implementer report requires a narration`
  gives `report_rejected`.
- `TestFactoryStopCauseNamesAnAttestedStop`: an item `factoryLastAttested`
  accepts gives `worker_stopped`.
- `TestFactoryStopCauseNamesAFailedStep`: a failed `publish` effect with error
  `git push: exit status 128` gives `step_failed`.
- `TestFactoryStopCauseSplitsCIUnavailable`: reason
  `CI evidence unavailable or blocked` gives `checks_blocked`, and
  `forge API returned 502` gives `forge_unreachable`. A reason that starts
  with the transient marker gives `forge_retrying`.
- `TestFactoryStopCauseIsEmptyWithoutADecision`.
- `TestFactoryRetryNeedsRoundsOnlyWhenSpent`:
  - `exhausted` gives true.
  - `ci_unavailable` with next `publish` gives false.
  - next `implement` with three rounds done and an allowance of 3 gives true.
  - The same with an allowance of 5 gives false.

**Verify:**
`go test ./web/bridge -run 'TestFactoryStopCause|TestFactoryRetryNeedsRounds' -count=1`
passes.

Parallel-safe with: Task 3.

## Task 3: The controller remembers its last observation

**Goal:** the controller keeps the last successful observation of each item
and when it was taken, and serves them through `LastObservation`.

**Files:**
- `web/bridge/factory_forge_errors.go` (`factoryObserveState`, added by the
  forge-resilience PR)
- `web/bridge/factory_controller.go`
- `web/bridge/factory_status_test.go`

**Steps:**
The forge-resilience PR gives the controller:
- `obsMu sync.Mutex` and `obs factoryObserveState`;
- `factoryObserveState`, holding `failing`, `observed` (when each item was
  last observed against the forge) and `pauseUntil`;
- one method, `observeFor(ctx, i) factoryObservedResult`, which makes each
  tick's single observation and classifies its failure (`observeOK`,
  `observeTransient`, `observeRateLimited`, `observePermanent`,
  `observeCancelled`).

Build on those. Do not add a second mutex. Re-read them on `main` before
starting, because names may have changed in review.

1. Add `last map[string]FactoryObservation` to `factoryObserveState`. Its
   comment says it is the last observation of each item that the forge
   answered without error.
2. In `observeFor`, inside the locked block after `Observe` returns:
   - When `r.class == observeOK` and `r.err == nil`, store `r.obs` under
     `i.ID` in `c.obs.last`, creating the map as `observed` is created.
   - A failed, skipped or cancelled observation stores nothing.
3. Add `LastObservation(id)`, holding `obsMu`. It returns:
   - `c.obs.last[id]`;
   - `c.obs.observed[id]`;
   - whether `last` holds the id.

**Tests:**
`TestFactoryControllerRemembersItsLastObservation`:
- Use `loopEffects` with an `observation` whose PR has `Mergeable: "conflicting"`.
- Run one tick on a checking item.
- Assert that `LastObservation` returns that PR's mergeable and a time equal to
  the controller's `now`.
- Then set `observeErr` and tick again. Assert that the stored observation and
  time are unchanged.

**Verify:**
`go test ./web/bridge -run TestFactoryControllerRemembersItsLastObservation -count=1`
passes.

Parallel-safe with: Task 2.

## Task 4: A retry may grant no rounds

**Goal:** `retry` accepts `additionalRounds: 0` unless the allowance is spent,
and a zero-round grant never hides `no_progress`.

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_retry_rounds_test.go` (new)

**Steps:**
1. In `factoryApplyCommandFrom`, case `"retry"`: replace the
   `c.AdditionalRounds <= 0` condition in the first refusal. The command is
   refused when either:
   - `c.AdditionalRounds < 0`; or
   - `c.AdditionalRounds == 0 && factoryRetryNeedsRounds(*i, factoryResumeTo(*i, now))`.

   The decision-id and reason checks stay as they are. The grant is still
   appended with the rounds the command named, including 0.
2. In `advanceFactory`, the `no_progress` condition reads
   `len(i.Grants) < 2 || !i.Grants[len(i.Grants)-1].At.After(prev.FinishedAt)`.
   Change it to use the newest grant with `AdditionalRounds > 0`:
   - Add a helper, `factoryLastRoundGrant(i FactoryItem) (FactoryGrant, bool)`,
     in `factory_status.go`.
   - The condition reads "there is no such grant beyond the initial one, or it
     is not after `prev.FinishedAt`".
   - The initial grant is the first one in `i.Grants`.

**Tests:**
- `TestFactoryRetryWithoutRoundsAfterAForgeStop`: an item stopped with
  `ci_unavailable` after a completed implement accepts a retry with 0 rounds.
  It appends a grant of 0 and derives `publish`.
- `TestFactoryRetryWithoutRoundsRefusedWhenExhausted`: an `exhausted` decision
  refuses 0 rounds with `ErrFactoryConflict`, and accepts 1.
- `TestFactoryZeroRoundGrantDoesNotHideNoProgress`:
  - The previous round's tree equals the one before it and has findings.
  - The newest grant has 0 rounds and comes after the round finished.
  - `no_progress` is still raised.

**Verify:**
- `go test ./web/bridge -run 'TestFactoryRetry|TestFactoryZeroRoundGrant' -count=1`
  passes.
- The existing retry tests pass: `go test ./web/bridge -run 'Retry' -count=1`.

## Task 5: Worker and checkout facts

**Goal:** the fleet reports the newest worker's state and the retained
checkout's head and unpushed commits.

**Files:**
- `web/bridge/factory_status.go`
- `web/bridge/factory_status_fleet_test.go` (new)

**Steps:**
1. Add `(*Fleet).factoryWorkerFacts(ctx, i)`. It returns `nil, "", 0, false`
   when the item has no workers. Otherwise it reads the item's last
   `FactoryWorker`:
   - **Worker state:**
     - `live` when `f.runtimeForAgent(w.AgentID)` returns no error;
     - else `parked` when `w.Parked`;
     - else `stopped`.
   - **Head:** the newest worker whose role is `implementer`, found with
     `factoryWorker(i, "implementer")`. Look its agent up with
     `f.ws.Agent(id)`. When it exists, run
     `f.git.runCtx(ctx, a.Project, Credential{}, "rev-parse", "HEAD")`. The
     trimmed output is the head.
   - **Unpushed:** when the item has a PR with a non-empty `HeadSHA`, run
     `rev-list --count <prHead>..HEAD` the same way. Parse the count and set
     `known` to true.
   - Any git error leaves `head` and `known` at their zero values.
   - It never starts a runtime and never fetches.
2. Do not call `RuntimeForSession` or anything else that starts a runtime.
   PR #237 guards that path for factory workers, and a status read must not
   depend on the guard.

**Tests:**
Build the fleet with `parkedGitFactoryWorker(t)`
(`factory_parked_tree_test.go`). It returns a fleet, an agent id, its
checkout, a store and an item.
- `TestFactoryWorkerFactsReportsAParkedWorker`: state `parked`, and the head
  equals `git rev-parse HEAD` in the checkout.
- `TestFactoryWorkerFactsCountsUnpushedCommits`:
  - Set the item's PR head to the checkout's head.
  - Commit twice in the checkout with `git commit --allow-empty`.
  - Assert unpushed is 2 and known is true.
- `TestFactoryWorkerFactsNeverStartsARuntime`:
  - Count `f.newRuntime` calls.
  - Assert zero after the call, and that the checkout still exists.

**Verify:**
`go test ./web/bridge -run TestFactoryWorkerFacts -count=1` passes.

## Task 6: `GET /api/factory/statuses`

**Goal:** the route answers one `FactoryItemStatus` per item.

**Files:**
- `web/bridge/factory_status.go`
- `web/bridge/factory_http.go`
- `web/bridge/factory_status_http_test.go` (new)

**Steps:**
1. Add `(*factoryAPI).Statuses(ctx)`. For each item in `a.store.List()`:
   - `next := factoryResumeTo(item, time.Now())`.
   - Fill `ItemID`, `Cause` (`factoryStopCause`), `Next`, `NextRound`
     (`factoryNextRound`) and `RetryNeedsRounds` (`factoryRetryNeedsRounds`).
   - When `a.fleet != nil`, fill the worker, head and unpushed fields from
     `a.fleet.factoryWorkerFacts`.
   - When `a.controller != nil` and `LastObservation(item.ID)` returns one,
     fill `Mergeable` from its `PR` (when non-nil) and `ObservedAt` from its
     time.
   - Always return a non-nil map.
2. In `factoryRoutes`, register `GET /api/factory/statuses`:
   - Type-assert `api` to an unexported interface
     `factoryStatusReader { Statuses(context.Context) FactoryStatuses }`,
     declared in `factory_status.go`.
   - When it implements it, write `writeJSON(w, 200, statuses)`.
   - When it does not, write `{"statuses":{}}`.
   - `FactoryAPI` itself is unchanged, so its test fakes need no new method.

**Tests:**
- `TestFactoryStatusesRouteAnswersEveryItem`:
  - Use a server whose factory API is a real `factoryAPI` over a store holding
    two items: one stopped with a rejected report, one queued.
  - Assert both keys are present, with cause `report_rejected` and next
    `publish` for the first.
- `TestFactoryStatusesRouteWithoutAReaderIsEmpty`: a fake `FactoryAPI` gives
  `{"statuses":{}}`.

**Verify:**
- `go test ./web/bridge -run TestFactoryStatusesRoute -count=1` passes.
- `go vet ./web/bridge` is clean.

## Task 7: The app reads statuses

**Goal:** `BridgeClient.factoryStatuses()` and `FactoryStore.statusOf` exist.
The store reads statuses on each refresh.

**Files:**
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/test/model/support.dart`
- `app/test/model/factory_store_test.dart`

**Steps:**
1. In `bridge_client.dart`, after `factoryItems()`, add `factoryStatuses()`.
   It follows the shape of `sendReceipt`:
   - send `Request(path: '/api/factory/statuses')` on `_transport`;
   - return an empty map when `response.status == 404`, which is an older
     bridge;
   - throw `bridgeFailure(response.status, response.body)` when the response
     is not `ok`;
   - otherwise decode `FactoryStatuses.fromJson(_object(response))` and return
     its `statuses` map, unmodifiable.
2. In `factory_store.dart`:
   - Add `final _statuses = <String, Map<String, FactoryItemStatus>>{};`.
   - In `_read`, after `_items[name] = …`, read
     `owner.client.factoryStatuses()` and store it under `name`. A failure of
     this read leaves the previous statuses and does not mark the host failed.
   - Add `statusOf(host, id)`, returning `_statuses[host]?[id]`.
3. In `app/test/model/support.dart`:
   - Give `FixtureHost` a `factoryStatuses` field of type
     `Map<String, FactoryItemStatus>`, default `const {}`.
   - Reply to `GET /api/factory/statuses` with it, beside the existing
     `/api/factory/items` reply.

**Tests** (in `factory_store_test.dart`):
- `statusOf returns the status the bridge served`.
- `a failed statuses read keeps the items readable`: the statuses route
  answers 500, `byId` still returns the item, and `statusOf` returns null.

**Verify:**
- `cd app && flutter test test/model/factory_store_test.dart` passes.
- `flutter analyze` is clean.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/bridge ./web/bridge/contract/...` is clean.
- `go test ./web/bridge/... -count=1` passes, apart from failures recorded as
  pre-existing in `docs/testing-ci-audit.md`.
- `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
  passes.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.
- `cd app && flutter analyze && flutter test` passes.

Integration: no route the Studio already reads changes shape. An older Studio
ignores the new route, and a newer Studio facing an older bridge reads empty
statuses (task 7, step 1).
