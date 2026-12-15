# Factory queue priority 1: core model, inheritance, lane scheduler, commands and HTTP

Factory: `key: factory-queue-priority-1`, `needs: [1cec55142fd5933b6cfede59349cb15f, 4c743dd8f59496454228a413fd286990, eee4f40c82987b0e292074260a965068, 18b0db82be7a3db51fc3d943de801ded]`, `notAlongside: []`.

Add the four-tier priority model (`urgent`, `high`, `normal`, `low`) to the
factory wire contract, journal store, derived effective-priority inheritance
over `needs`, unified lane scheduler (extending PR #356's
`web/bridge/factory_lanes.go`), cross-tier `rank`, single-item `set_priority`
command, and atomic batch `POST /api/factory/priority` route. Regenerate
`app/lib/src/client/contract.g.dart` so `TestDartContractIsCurrent` stays
green.

- **Design:** [factory-queue-priority-design.md](../factory-queue-priority-design.md),
  decisions D1–D6.
- **Authored against:** `main` at `3b01a687c`, plus in-flight dependencies:
  - **PR #356** (`fix/factory-lane-priority` — `web/bridge/factory_lanes.go`);
  - B11 (`1cec55142fd5933b6cfede59349cb15f`);
  - Factory manager 4 (`4c743dd8f59496454228a413fd286990`, which brings
    `web/bridge/factory_surfaces.go` and `TestEveryCommandKindHasASurface`);
  - Factory authoring 5 (`eee4f40c82987b0e292074260a965068`);
  - Factory journal size 2 (`18b0db82be7a3db51fc3d943de801ded`).
- **Executed as:** one commit per task,
  `factory-queue-priority-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
dependencies land.

---

## Findings

1. **Contract types and byte-stable replay.**
   - `web/bridge/contract/factory.go` declares `FactoryCreate`, `FactoryItem`,
     `FactoryCommand`, `FactoryQueueCommand`, `FactoryQueueEntry`,
     `FactoryDryRunItem`, and `FactoryDiscardRequest`/`Result`.
   - `web/bridge/contract/factory_status.go` declares `FactoryItemStatus`.
   - `web/bridge/factory_types.go` aliases contract types into package `bridge`.
   - Field order on existing journalled structs is load-bearing because
     `replay` re-marshals records and compares bytes (`factory_replay_test.go`,
     `factory_tags_test.go`). New optional fields must be appended at the end
     with `omitempty`.
   - `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`
     enforces that `app/lib/src/client/contract.g.dart` matches `contract/`.
2. **Queue order and fractional-index rank.**
   - `web/bridge/factory_queue.go` implements `factoryRankBetween`,
     `factoryRankLess`, `factoryLastRank`, `factoryQueueOrder`,
     `factoryRankedBefore`, `factoryRankedAfter`, `factoryApplyRank`, and
     `factoryNeedStateOf`.
   - `factoryApplyRank` currently refuses `closed` and `discarded`, scans
     neighbours across the entire `order` slice, and writes `i.Rank`.
   - `factory_controller.go` (`approve` case in `factoryApplyCommandFrom`)
     assigns `i.Rank = factoryRankBetween(factoryLastRank(items), "")` when
     `i.Rank == ""`.
3. **Lane allocation and scheduling (PR #356).**
   - `web/bridge/factory_lanes.go` introduces `factoryLaneStarted(i)`,
     `factoryLaneBefore(a, b)`, `noteLaneWant`, `clearLaneWant`,
     `factoryLaneWanted`, `factoryLaneFree`, and `factoryLaneWaitersAhead`.
   - `factoryScheduleOrder` (`web/bridge/factory_controller.go`) still groups
     by `len(i.Effects) > 0` and sorts each group by `factoryRankLess`.
   - `FactoryController.Queue()` sorts owned items by `factoryRankLess`.
   - `factoryAPI.Statuses(ctx)` (`web/bridge/factory_status.go`) derives one
     `FactoryItemStatus` per non-discarded item from `a.store.List()`.
4. **Draft creation, replacement, dry-run, and batch mutations.**
   - `factoryNormalize` (`web/bridge/factory_store.go:633`) normalizes
     `FactoryCreate`; `validateFactoryItem` (`factory_store.go:725`) validates
     stored items; `createResolved` (`factory_store.go:1109`) and
     `ReplaceDraft` (`factory_store.go:1313`) copy draft fields onto
     `FactoryItem`.
   - `factoryDryRunItem` (`web/bridge/factory_dryrun.go`) builds
     `FactoryDryRunItem` from resolved `FactoryCreate`.
   - `web/bridge/factory_discard.go` and `POST /api/factory/discard`
     (`web/bridge/factory_http.go:818`) establish the all-or-nothing multi-item
     batch mutation pattern under the store lock.
5. **Command surface parity (Factory manager 4).**
   - `web/bridge/factory_surfaces.go` maps every case in
     `factoryApplyCommandFrom` to an MCP tool or a written `StudioOnly` reason;
     `TestEveryCommandKindHasASurface` fails on any unmapped case.
6. **Boundary rule.**
   - `web/` is standard-library-only (`TestWebIsStdlibOnly`).

---

## Decisions

1. **Priority vocabulary and sparse storage (design D1, D6).**
   - Declare constants in `web/bridge/contract/factory.go`:
     `FactoryPriorityUrgent = "urgent"`, `FactoryPriorityHigh = "high"`,
     `FactoryPriorityNormal = "normal"`, `FactoryPriorityLow = "low"`.
   - Append `Priority string` (`json:"priority,omitempty"`) to `FactoryCreate`,
     `FactoryItem`, `FactoryQueueCommand`, and `FactoryDryRunItem`.
   - Append `Priority`, `EffectivePriority`, and `InheritedFrom` (all
     `string`, `omitempty`) to `FactoryQueueEntry` and `FactoryItemStatus`.
   - Add `FactorySetPriorityItem`, `FactorySetPriorityRequest`, and
     `FactorySetPriorityResult` to `web/bridge/contract/factory.go` and alias
     them in `web/bridge/factory_types.go`.
   - Normalize `""` and `"normal"` to stored `""` on `FactoryItem.Priority`
     and `FactoryCreate.Priority`; reject any unknown value with
     `factoryInputRefusal("priority", ...)` (and in `validateFactoryItem`, an
     error so corrupt journals are refused).
   - Never add `Priority` to `FactoryApproval` or `factoryApprovalHash`.
2. **Derived effective priority and transitive `Needs` inheritance (design D2).**
   - Create `web/bridge/factory_priority.go` with
     `factoryEffectivePriorities(items []FactoryItem) map[string]factoryEffectivePriority`.
   - Donors are owned, non-merged items:
     `factoryOwnsState(d.State) && !factoryNeedMerged(d)`.
     `draft`, `stopped`, `closed`, `discarded`, and merged items do not donate.
   - Propagate transitively along `Needs` only (not `NotAlongside`), with a
     visited-set cycle guard for hand-edited journals.
   - For owned items, `effective = min(own, min(effective of live owned
     dependents))` (`urgent=0 < high=1 < normal=2 < low=3`).
   - When `effective < own`, `InheritedFrom` names the root donor whose *own*
     priority equals `effective` (tie-break deterministically by
     `factoryRankLess`). When `effective == own`, `InheritedFrom` is `""`.
   - For non-owned items, `effective = own` and `InheritedFrom = ""`.
   - Serve canonical non-empty tier strings (`"urgent" | "high" | "normal" |
     "low"`) in `Priority` and `EffectivePriority` on `FactoryQueueEntry` and
     `FactoryItemStatus`.
3. **Unified lane rationing and scheduling (design D3).**
   - Unify `factoryLaneBefore(a, b FactoryItem, eff map[string]factoryEffectivePriority) bool`
     and `factoryScheduleOrder(items []FactoryItem) []FactoryItem` on:
     1. `eff[a.ID].weight() < eff[b.ID].weight()`
     2. `factoryLaneStarted(a)` before `!factoryLaneStarted(b)`
     3. `factoryRankLess(a, b)`
   - Update `factoryLaneWaitersAhead` (`web/bridge/factory_lanes.go`) to
     compute `eff := factoryEffectivePriorities(items)` once and compare
     `factoryLaneBefore(other, self, eff)`.
   - Also in `factoryLaneWaitersAhead`, when `other.State == "queued"` and
     `len(other.Needs) > 0`, verify `factoryNeedsMet(view, other)` using a view
     over `items` so a queued waiter that gained an unmet `need` cannot hold a
     lane back.
   - Update `FactoryController.Queue()` to compute `eff`, sort owned items by
     `(effectivePriority, factoryRankLess)`, and populate `Priority`,
     `EffectivePriority`, and `InheritedFrom` on each `FactoryQueueEntry`.
   - Update `factoryAPI.Statuses(ctx)` to compute `eff` once over the store's
     items and populate `Priority`, `EffectivePriority`, and `InheritedFrom` on
     each `FactoryItemStatus`.
4. **Tier-aware ranking and globally unique rank strings (design D4).**
   - Add `factoryRankBetweenUnique(lo, hi string, items []FactoryItem) string`
     in `web/bridge/factory_queue.go`: calls `factoryRankBetween(lo, hi)` and,
     if the result is already held by any item in `items`, bisects `(lo, cand)`
     until unused.
   - Add `factoryLastRankInTier(items []FactoryItem, eff map[string]factoryEffectivePriority, tier string) string`.
   - In `approve` (`factory_controller.go`), assign `i.Rank` via
     `factoryRankBetweenUnique(factoryLastRankInTier(all, eff, effTier), "", all)`
     so newly approved items land at the bottom of their own tier.
   - In `factoryApplyRank`:
     - Order `factoryQueueOrder` by `(effectivePriority, factoryRankLess)`.
     - Neighbour's tier is `targetTier := eff[neighbour.ID].tier`.
     - If `targetTier` has higher weight (lower priority) than `i`'s inherited
       floor (highest priority of `i`'s owned live dependents), refuse with
       `ErrFactoryConflict` naming the root donor (`"item <id> inherits <tier>
       priority from <donorId> (<title>); lower <donorId>'s priority or drop
       its need first"`).
     - Scan `lo` / `hi` neighbours only within `targetTier` (defensively
       scanning outward if a legacy journal has equal ranks so `lo < hi` always
       holds before calling `factoryRankBetweenUnique`).
     - If `targetTier != ownTier(i)`, update `i.Priority` (storing `""` for
       `normal`), sync `i.Draft.Priority` if `i.State == "draft"`, and append a
       `priority_changed` history event.
     - Naming neither `before` nor `after` moves `i` to the bottom of its
       current effective tier (never demoting its priority).
5. **`set_priority` command and batch HTTP route (design D5).**
   - Single-item command kind `"set_priority"` in `factoryApplyCommandFrom`:
     - Validates `c.Queue != nil`, valid `c.Queue.Priority`, optional `c.Reason`
       (at most 500 runes).
     - Refuses terminal/ending states: `stopping`, `stopped`, `closed`,
       `discarded` with `ErrFactoryConflict`.
     - If own priority changes: updates `i.Priority` (and `i.Draft.Priority`
       while `i.State == "draft"`), appends `priority_changed` event
       (`"<old> -> <new>"` plus `": <reason>"` when provided, with provenance
       `p`), and—when `i.State != "draft"` or `i.Rank != ""`—assigns `i.Rank`
       to the bottom of the target tier via `factoryRankBetweenUnique`.
     - If own priority is unchanged: succeeds idempotently without modifying
       `i.Rank`.
   - Add temporary entry in `web/bridge/factory_surfaces.go`:
     `"set_priority": {StudioOnly: "served by factory_set_priority in factory-queue-priority-2"}`
     so `TestEveryCommandKindHasASurface` passes until Plan 2 replaces it with
     `{Tool: factoryToolSetPriority}`.
   - Add `FactoryStore.SetPriorityBatch(req FactorySetPriorityRequest, p *factoryPrincipal, now time.Time) ([]FactoryItem, error)`
     and `POST /api/factory/priority` in `web/bridge/factory_http.go` mirroring
     `POST /api/factory/discard` (using an optional `factoryPrioritySetter`
     interface assertion on `api`, never expanding `FactoryAPI` so narrow test
     doubles keep compiling unchanged):
     - 1..32 items, duplicate IDs refused, valid `priority`, reason <= 500
       runes.
     - All-or-nothing pre-check under `s.mu` (existence, `expectedVersion`,
       non-terminal state).
     - Applies items in their current queue order (`(effectivePriority,
       factoryRankLess)`) and updates the working `all` snapshot after each
       prepared item in the batch so each item's rank is strictly after the
       previous batch member's rank (preserving relative order in the target
       tier), using derived request IDs `<scopedRequestID>:<itemID>` and
       whole-request hash `priority:` for replay.
     - Returns `FactorySetPriorityResult{Items: ...}` in request order.

---

## Non-goals

- MCP tools (`factory_set_priority`, authoring tool arguments, read tool
  projections). That is Plan 2.
- Studio UI, kit extensions, or Dart model logic beyond regenerating
  `contract.g.dart`. Those are Plans 3 and 4.
- Preempting live workers, project-level default priorities, or backlog entry
  priorities.

---

## Contracts

In `web/bridge/contract/factory.go`:

```go
const (
	FactoryPriorityUrgent = "urgent"
	FactoryPriorityHigh   = "high"
	FactoryPriorityNormal = "normal"
	FactoryPriorityLow    = "low"
)

type FactorySetPriorityItem struct {
	ID              string `json:"id"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

type FactorySetPriorityRequest struct {
	RequestID string                   `json:"requestId"`
	Priority  string                   `json:"priority"`
	Reason    string                   `json:"reason,omitempty"`
	Items     []FactorySetPriorityItem `json:"items"`
}

type FactorySetPriorityResult struct {
	Items []FactoryItem `json:"items"`
}
```

Appended optional fields (preserving existing field order):
- `FactoryCreate.Priority string` (`json:"priority,omitempty"`)
- `FactoryItem.Priority string` (`json:"priority,omitempty"`)
- `FactoryQueueCommand.Priority string` (`json:"priority,omitempty"`)
- `FactoryDryRunItem.Priority string` (`json:"priority,omitempty"`)
- `FactoryQueueEntry`: `Priority`, `EffectivePriority`, `InheritedFrom`
- `FactoryItemStatus`: `Priority`, `EffectivePriority`, `InheritedFrom`

In `web/bridge/factory_priority.go` (new):

```go
type factoryEffectivePriority struct {
	Own           string // urgent | high | normal | low
	Effective     string // urgent | high | normal | low
	InheritedFrom string // root donor item id, or ""
}

func factoryNormalizePriority(raw string) (stored string, canonical string, err error)
func factoryPriorityWeight(p string) int
func factoryEffectivePriorities(items []FactoryItem) map[string]factoryEffectivePriority
func factoryInheritedFloor(items []FactoryItem, selfID string) (tier string, donor FactoryItem, ok bool)
func factoryApplySetPriority(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, items factoryItems, now time.Time) error
```

---

## Tasks

### Task 1: Wire contract fields, aliases, and Dart codegen

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_types.go`
- `web/bridge/contract/factory_tags_test.go`
- `web/bridge/contract/factory_replay_test.go`
- `app/lib/src/client/contract.g.dart`

**Steps:**
1. Add priority constants, `FactorySetPriority*` types, and the appended
   `omitempty` fields in `contract/factory.go` and `contract/factory_status.go`.
2. Add aliases in `web/bridge/factory_types.go`.
3. Update `factory_tags_test.go` and verify `factory_replay_test.go` proves
   pre-priority journal records replay byte-for-byte unchanged.
4. Regenerate `app/lib/src/client/contract.g.dart` via
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`
   and verify `cd app && dart format --output=none --set-exit-if-changed lib/src/client/contract.g.dart`.

**Verify:**
`go test ./web/bridge/contract/...` passes (including `TestDartContractIsCurrent`).

### Task 2: Normalization, transitive `needs` inheritance, store propagation, dry-run, and statuses

**Files:**
- `web/bridge/factory_priority.go` (new)
- `web/bridge/factory_priority_test.go` (new)
- `web/bridge/factory_store.go`
- `web/bridge/factory_dryrun.go`
- `web/bridge/factory_status.go`

**Steps:**
1. Implement `factoryNormalizePriority`, `factoryPriorityWeight`,
   `factoryEffectivePriorities`, and `factoryInheritedFloor` in
   `web/bridge/factory_priority.go`.
2. Validate and normalize `r.Priority` in `factoryNormalize` (structured
   `factoryInputRefusal("priority", ...)` on unknown tier) and validate
   `i.Priority` in `validateFactoryItem`.
3. Propagate `resolved.Priority` onto `i.Priority` in `createResolved` and
   update both `i.Draft.Priority` and `i.Priority` in `ReplaceDraft`.
4. Populate `FactoryDryRunItem.Priority` in `factoryDryRunItem` (canonical
   tier) and populate `Priority`, `EffectivePriority`, `InheritedFrom` in
   `factoryAPI.Statuses(ctx)`.
5. Add unit tests in `web/bridge/factory_priority_test.go`:
   - `TestFactoryPriorityNormalizationAndRefusal`
   - `TestFactoryEffectivePriorityTransitiveNeedsAndRootDonor`
   - `TestFactoryEffectivePriorityIgnoresDraftStoppedClosedMergedAndNotAlongside`
   - `TestFactoryEffectivePriorityTieBreakDeterministicByRank`
   - `TestFactoryEffectivePriorityCycleGuardOnHandEditedJournal`
   - `TestFactoryStatusesServeEffectivePriorityAndInheritedFrom`

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge -run 'TestFactoryPriority|TestFactoryEffectivePriority|TestFactoryStatuses|TestFactoryDryRun'` passes.

### Task 3: Unified lane rationing, scheduler order, and tier-aware ranking

**Files:**
- `web/bridge/factory_lanes.go`
- `web/bridge/factory_lanes_test.go`
- `web/bridge/factory_queue.go`
- `web/bridge/factory_queue_test.go`
- `web/bridge/factory_controller.go`

**Steps:**
1. Update `factoryLaneBefore(a, b, eff)` in `web/bridge/factory_lanes.go` to
   order `(effectivePriority, factoryLaneStarted, factoryRankLess)`.
2. Update `factoryLaneWaitersAhead` to compute `eff` once, compare via
   `factoryLaneBefore(other, self, eff)`, and skip `queued` waiters whose
   `Needs` are currently unmet (`!factoryNeedsMet`).
3. Update `factoryScheduleOrder` in `web/bridge/factory_controller.go` to use
   `factoryLaneBefore(a, b, eff)` (replacing `len(i.Effects) > 0`), and update
   `FactoryController.Queue()` to sort by `(effectivePriority, factoryRankLess)`
   and populate `Priority`, `EffectivePriority`, `InheritedFrom`.
4. Implement `factoryRankBetweenUnique` and `factoryLastRankInTier` in
   `web/bridge/factory_queue.go`.
5. Update `approve` in `factoryApplyCommandFrom` to place newly approved items
   at the bottom of their own priority tier via `factoryRankBetweenUnique`.
6. Update `factoryApplyRank` (extending its signature to accept
   `p *factoryPrincipal, now time.Time` from `factoryApplyCommandFrom`) so
   `factoryQueueOrder` sorts by `(effectivePriority, factoryRankLess)`,
   cross-tier `before`/`after` moves update `i.Priority` (recording
   `priority_changed` via `p.event`), dragging below an inherited floor refuses
   with `ErrFactoryConflict` naming the root donor, neighbour rank scans stay
   within `targetTier`, and empty `before`/`after` moves to the bottom of `i`'s
   current effective tier.
7. Add tests in `factory_lanes_test.go` and `factory_queue_test.go`:
   - `TestFactoryHigherPriorityQueuedTakesLaneAheadOfLowerPriorityStarted`
   - `TestFactoryHigherPriorityStartedHoldsLaneFromLowerPriorityQueued`
   - `TestFactoryInheritedUrgentNeedTakesLaneAheadOfNormalStarted`
   - `TestFactoryQueuedWaiterWithNewUnmetNeedDoesNotHoldLane`
   - `TestFactoryLiveLowerPriorityWorkerIsNotPreempted`
   - `TestFactoryCrossTierRankUpdatesPriorityAndAvoidsRankCollision`
   - `TestFactoryRankBelowInheritedFloorIsRefusedNamingDonor`
   - `TestFactoryApprovePlacesItemAtBottomOfItsOwnTier`

**Mutation check:**
Temporarily invert `pa < pb` vs `factoryLaneStarted` in `factoryLaneBefore`,
and confirm `TestFactoryHigherPriorityQueuedTakesLaneAheadOfLowerPriorityStarted`
fails; restore.

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge -run 'TestFactoryLane|TestFactoryQueue|TestFactoryRank|TestFactorySchedule|TestFactoryHigherPriority|TestFactoryInherited|TestFactoryCrossTier|TestFactoryApprove'` passes.

### Task 4: `set_priority` command, batch `POST /api/factory/priority`, parity entry, and compaction survival

**Files:**
- `web/bridge/factory_priority.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_http.go`
- `web/bridge/factory_surfaces.go`
- `web/bridge/factory_priority_test.go`
- `web/bridge/factory_priority_http_test.go` (new)

**Steps:**
1. Implement `factoryApplySetPriority` in `web/bridge/factory_priority.go` and
   wire `case "set_priority":` in `factoryApplyCommandFrom`
   (`web/bridge/factory_controller.go`).
2. Register temporary `"set_priority": {StudioOnly: "served by factory_set_priority in factory-queue-priority-2"}`
   in `web/bridge/factory_surfaces.go`.
3. Implement `FactoryStore.SetPriorityBatch`, `factoryAPI.SetPriorityAuthorized`,
   and HTTP handler `POST /api/factory/priority` in `web/bridge/factory_http.go`
   (matching `POST /api/factory/discard` error mapping, stale-version naming,
   all-or-nothing pre-check, relative-order preservation, and replay).
4. Add tests in `factory_priority_test.go` and `factory_priority_http_test.go`:
   - single-item `set_priority` on draft, queued, checking, ready; refusal on
     stopped, stopping, closed, discarded; idempotent same-tier no-op on rank;
     own priority change while inherited succeeds and reports both;
   - batch `POST /api/factory/priority`: all-or-nothing stale version refusal,
     relative rank preservation when moving a multi-item group, duplicate ID
     refusal, replay with same `requestId`, unknown tier refusal;
   - journal replay and format-2 compaction survival test verifying `Priority`
     survives compaction and reopen.

**Verify:**
`CGO_ENABLED=1 go test -race -count=1 ./web/bridge/...` passes.

---

## Final verification

```bash
CGO_ENABLED=1 go test -race -count=1 ./web/bridge/...
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
go vet ./web/...
gofmt -l web
cd app && dart format --output=none --set-exit-if-changed lib/src/client/contract.g.dart && flutter analyze
```

Expected: all tests including `TestWebIsStdlibOnly`,
`TestEveryCommandKindHasASurface`, and `TestDartContractIsCurrent` pass with
`-race`; `go vet`, `gofmt -l`, and `flutter analyze` produce no errors.
