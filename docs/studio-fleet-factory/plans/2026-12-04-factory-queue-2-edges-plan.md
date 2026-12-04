# Factory queue 2: rank and edges

Let the person rank the queue, and let an item name the items it needs and the
items it never runs beside. The [specification](../factory-queue-spec.md)
§2.1, §3.4, §4.1, §5 and §7.2's draft arguments are the contract; the
[design](../factory-queue-design.md), decisions 7–8 and 21–24, gives the
reasons. Building on a need (stacking) is plan 3; until then a need only
delays the start.

- **Authored against**: `main` at `5d1c29ea`.
- **Executed as**: one commit per task, `factory-queue-2: task N — <title>`.
- **Depends on**: nothing to build. Task 4 reads plan 1's
  `factoryScheduleOrder` and `Queue()`; if plan 1 has not merged, task 4 waits.

## Findings

All read from `main`; nothing was run.

1. **Queue order is `ApprovedAt`, then id** (`factoryPick`,
   `factory_controller.go:872`). The recovery spec's D8 keeps `ApprovedAt` fixed
   so a route-only retry does not reorder.
2. **One journal record holds one item** (`factoryPayload`,
   `factory_store.go:37`). `FactoryStore.Update` (line 847) holds the store's
   lock while its mutate runs, but the mutate sees only its own item.
3. **A draft's content is `FactoryCreate`** (`contract/factory.go:120`),
   normalised by `factoryNormalize` (`factory_store.go:396`), created through
   `factoryAPI.Create` / `CreateDraftAuthorized` (`factory_http.go:106`, 300)
   and replaced through `FactoryStore.ReplaceDraft` (line 944).
4. **Commands are applied by `factoryApplyCommandFrom`**
   (`factory_controller.go:1699`), keyed on `FactoryCommand.Kind`, with payload
   structs for the revision and completion kinds.
5. **MCP drafts are made by `factoryToolCreateDraft` and
   `factoryToolUpdateDraft`** (`mcp_factory_tools.go:280`, 313), whose schemas
   are built around line 1315. Approval is `factoryToolApproveAndQueue` under
   the `approveAndQueue` capability.

## Decisions

1. **Rank is a fractional-index string on the item.** `factoryRankBetween(a, b)`
   answers a string that sorts strictly between `a` and `b` (either may be
   empty, meaning an open end), over the alphabet `0-9a-z`, bytewise. A rank
   only grows when there is no room, so a move always writes one item.
2. **Edges are on the draft and the item.** `FactoryCreate` carries them so a
   create or replace sets them in the same record; `set_edges` changes them on
   an item afterwards. The item fields are authoritative.
3. **Edge rules run under the store's lock with every item visible.** The store
   gains `UpdateWithView`, whose mutate receives a read-only lookup of the other
   items, so a cycle check cannot race a second write.
4. **A need's state is derived, never stored** (spec §4.1), so nothing drifts
   when the need changes.
5. **A failed need is a decision on the dependent** of kind `need_failed`,
   raised by the controller when it observes the need failed.
6. **Programmes have no record** (spec §5.3). This plan only makes the per-item
   approvals safe to repeat; the Studio's action is plan 5's.

## Non-goals

- The base a need gives (plan 3). Here a dependent starts from the target
  branch once its needs are met.
- Any Studio surface (plan 5).

## Contracts

```go
// web/bridge/contract/factory.go
// FactoryItem gains:
//	Rank           string   `json:"rank,omitempty"`
//	Needs          []string `json:"needs,omitempty"`
//	NotAlongside   []string `json:"notAlongside,omitempty"`
//	BacklogEntryID string   `json:"backlogEntryId,omitempty"` // set by plan 4
// FactoryCreate gains the same three edge and entry fields, omitempty.
// FactoryCommand gains:
//	Queue *FactoryQueueCommand `json:"queue,omitempty"`
type FactoryQueueCommand struct {
	Before       string   `json:"before,omitempty"`
	After        string   `json:"after,omitempty"`
	Needs        []string `json:"needs,omitempty"`
	NotAlongside []string `json:"notAlongside,omitempty"`
	ItemID       string   `json:"itemId,omitempty"`
}

// web/bridge/factory_queue.go (new)
type factoryItemView func(id string) (FactoryItem, bool)
type factoryNeedState int // factoryNeedWaiting, factoryNeedMet, factoryNeedFailed
func factoryRankBetween(before, after string) string
func factoryRankLess(a, b FactoryItem) bool
func factoryCheckEdges(view factoryItemView, self FactoryItem, needs, notAlongside []string) error
func factoryNeedStateOf(need FactoryItem, ok bool) factoryNeedState
func factoryNeedsMet(view factoryItemView, i FactoryItem) (met bool, failed []string, waiting []string)

// web/bridge/factory_store.go
func (s *FactoryStore) UpdateWithView(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView) error, now time.Time) (FactoryItem, error)
```

## Task 1: Ranks

**Goal.** Items carry a rank, approval puts an item at the bottom, and `rank`
moves one item.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_queue.go`
(new), `web/bridge/factory_queue_test.go` (new),
`web/bridge/factory_controller.go`, `web/bridge/factory_store.go`,
`web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart` (regenerated)

**Steps.**
1. Write `factoryRankBetween` and its tests first:
   `TestFactoryRankBetweenSortsBetween` (random pairs, ten thousand
   insertions at one spot, both open ends),
   `TestFactoryRankBetweenNeverEqualsANeighbour`.
2. `factoryRankLess`: ranked before unranked; ranks bytewise; unranked by
   `ApprovedAt`, then id, as today.
3. Add `UpdateWithView` beside `Update`, sharing its body: the view reads
   `s.items` under the lock already held and returns copies.
4. `approve` sets `Rank` to `factoryRankBetween(<last rank among owned items>,
   "")` when the item has none; it goes through `UpdateWithView` to see the
   other items.
5. The `rank` command: `Before` or `After` names a neighbour, which must exist
   and not be closed; the item's new rank sits between that neighbour and the
   neighbour on its other side. Neither means the bottom. A closed item is
   refused.
6. Add the fields and `FactoryQueueCommand` to the contract and the tag test;
   regenerate.
7. Tests: `TestFactoryApprovalRanksAtTheBottom`,
   `TestFactoryRankCommandMovesOneItem` (only the moved item's version
   changes), `TestFactoryLegacyItemsKeepApprovalOrder`.

**Verify.** `go test ./web/bridge -run 'TestFactoryRank|TestFactoryApprovalRanks|TestFactoryLegacyItems' -count=1 && go test ./web/bridge/contract/... -count=1`

## Task 2: Edges are made and checked

**Goal.** Drafts and items carry needs and not-alongside edges, and a bad edge
is refused.

**Files.** `web/bridge/factory_queue.go`, `web/bridge/factory_queue_test.go`,
`web/bridge/factory_store.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_http.go`, `web/bridge/factory_http_test.go`

**Steps.**
1. `factoryCheckEdges` refuses, with `ErrFactoryConflict` wrapped in a reason
   naming the edge: an unknown id; the item itself; an item in another
   repository (`RepoID` differs); a duplicate; a need that makes a cycle among
   needs (depth-first over the view); more than 16 edges of either kind.
2. `factoryNormalize` sorts and de-duplicates both lists.
3. Create and `ReplaceDraft` check the draft's edges with the view and copy
   them to the item; the item fields are what the scheduler reads.
4. The `set_edges` command replaces both lists. Needs may change only while the
   item has no effects; not-alongside at any time.
5. Tests: `TestFactoryEdgeRefusesACycle` (A needs B needs A, and a three-cycle),
   `TestFactoryEdgeRefusesAnotherRepository`, `TestFactoryEdgeRefusesItself`,
   `TestFactoryEdgeRefusesAnUnknownItem`,
   `TestFactoryNeedsCannotChangeOnceStarted`,
   `TestFactoryNotAlongsideMayChangeWhileRunning`,
   `TestFactoryConcurrentEdgesCannotMakeACycle` (two goroutines add the two
   halves of a cycle; exactly one succeeds).

**Verify.** `go test ./web/bridge -run 'TestFactoryEdge|TestFactoryNeeds|TestFactoryNotAlongside|TestFactoryConcurrentEdges' -count=1`

## Task 3: Needs gate the start

**Goal.** A queued item starts only when its needs are met, and a failed need
asks the person.

**Files.** `web/bridge/factory_queue.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_controller_test.go`

**Steps.**
1. `factoryNeedStateOf` (spec §4.1): met when `ready` or the delivery PR is
   merged (the last PR's state); failed when `stopped`, `closed` without a
   merged PR, or missing; waiting otherwise.
2. In the scheduler's queued pass, skip an item whose needs are not all met.
   When any need has failed and the item has no decision, raise `need_failed`
   naming the first failed need, by `internalUpdate`.
3. The `drop_need` command removes `Queue.ItemID` from `Needs` and clears a
   `need_failed` decision that names it. `stop` already resolves any decision.
4. Tests: `TestFactoryNeedWaitsForReady`, `TestFactoryNeedMetByMerge`,
   `TestFactoryNeedFailedAsksThePerson`, `TestFactoryDropNeedStarts`,
   `TestFactoryUnapprovedNeedWaits` (a programme approved part way).

**Verify.** `go test ./web/bridge -run 'TestFactoryNeed|TestFactoryDropNeed|TestFactoryUnapprovedNeed' -count=1`

## Task 4: Rank and not-alongside order the scheduler

**Goal.** The scheduler starts by rank, and not-alongside items never hold
lanes together.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_controller_test.go`, `web/bridge/factory_http_test.go`

**Steps.**
1. `factoryScheduleOrder` (plan 1) sorts each group with `factoryRankLess`.
2. Before a `spawn` or `resume`, also refuse when an item joined to this one by
   not-alongside, read from either side, holds a lane. Leave the effect
   prepared, as for a full lane.
3. `Queue()` reports `not_alongside` with the item id, and `need` with the
   waiting needs, before `lane`.
4. Tests: `TestFactoryRankOrdersStarts`,
   `TestFactoryNotAlongsideFromEitherSide`,
   `TestFactoryQueueReportsNeedsAndNotAlongside`.

**Verify.** `go test ./web/bridge -run 'Factory' -count=1`

## Task 5: MCP drafts carry edges

**Goal.** An MCP client that may create and edit drafts can give them edges.

**Files.** `web/bridge/mcp_factory_tools.go`,
`web/bridge/mcp_factory_tools_test.go`

**Steps.**
1. `factory_create_draft` and `factory_update_draft` accept `needs` and
   `notAlongside` (arrays of item ids from `factory_list`), passed into
   `FactoryCreate`. The schema says what each means in one sentence.
2. An edge the store refuses answers `invalid_input` with no item detail, as
   other refusals do.
3. `factory_get` shows the item's edges and, for each need, its id and state.
4. Tests: `TestMCPFactoryDraftCarriesEdges`,
   `TestMCPFactoryDraftRefusesACycle`, `TestMCPFactoryGetShowsNeeds`.

**Verify.** `go test ./web/bridge -run 'TestMCPFactory' -count=1`

## Final verification

1. `gofmt -l web/` prints nothing; `go vet ./...`;
   `CGO_ENABLED=1 go build ./...`.
2. `scripts/test.sh` from the repository root.
3. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.
4. Mutation: remove the cycle check and watch
   `TestFactoryEdgeRefusesACycle` fail; drop the need gate and watch
   `TestFactoryNeedWaitsForReady` fail.

## Integration notes

- Plan 3 gives a met need its meaning as a base; until then a dependent of a
  ready, unmerged need starts from the target branch, which may conflict.
  Merge plans 2 and 3 in one release, or leave needs unused until plan 3.
- `BacklogEntryID` is declared here and filled by plan 4.
