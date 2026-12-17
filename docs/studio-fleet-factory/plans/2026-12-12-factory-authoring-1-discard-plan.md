# Factory authoring 1: discarding a draft (bridge, HTTP and MCP)

Factory: `key: factory-authoring-1`, `needs: []`, `notAlongside: []`.

Add a journalled `discard` command that ends an unapproved draft in a new
terminal state, `discarded`, for one draft or several in one request, and take
discarded items out of every reader. Serve it over HTTP and as the MCP tool
`factory_discard`. Count a submission's size when it is read, so a discarded
member leaves the count.

- **Spec:** [factory-authoring-1-discard-spec.md](../factory-authoring-1-discard-spec.md),
  all of it, plus [spec 4](../factory-authoring-4-sources-and-submissions-spec.md)
  D6 (the counted size), which this plan lands so that spec 1's D4 holds.
- **Authored against:** `main` at `64aeb565`.
- **Executed as:** one commit per task, `factory-authoring-1: task N — <title>`.
- **The Studio's part** (the action, the sheet and the read-only page) is
  plan 7.

## Findings

All read from `main`; nothing was run.

1. **Commands are applied in one switch.** `factoryApplyCommandFrom`
   (`web/bridge/factory_controller.go:3756`) switches on `c.Kind`:
   - `approve` (line 3758) refuses anything but a draft;
   - `stop` (line 3822) refuses `draft` and `closed`;
   - an unknown kind falls to the default at line 3962, which refuses it as a
     conflict.
2. **The valid states are listed once for journal validation.**
   `validateFactoryItem` (`factory_store.go:640`) accepts thirteen states at
   line 642, and anything else is "invalid state". A journal containing
   `discarded` would fail to load until it is added.
3. **Terminal states are enumerated in several places**, each by hand:
   - `factory_ownership.go:12`;
   - `factory_controller.go:405` and `:1799`;
   - `factory_ready_conflict.go:152`;
   - `factory_recovery.go:93`.
4. **Readers.**
   - The HTTP list is `factoryAPI.List` (`factory_http.go:96`), and MCP's
     `factoryToolList` (`mcp_factory_tools.go:267`) reads the same
     `s.factory.List()`.
   - `factoryAPI.Get` is at `factory_http.go:86`.
   - `Statuses` reads `a.store.List()` directly (`factory_status.go:259`).
   - The queue orders items in `factoryQueueOrder` (`factory_queue.go:141`).
   - A need's state is `factoryNeedStateOf` (`factory_queue.go:361`).
   - Edges are checked in `factoryCheckEdges` (`factory_queue.go:240`) and
     applied in `factoryApplySetEdges` (line 320).
   - `factoryApplyRank` refuses a closed item, and a closed neighbour, with its
     own wording (around line 489).
5. **The store already writes several items under one lock.**
   `FactoryStore.Submit` (`factory_submission.go:328`) checks a whole
   submission, then appends each draft while holding `s.mu`. A multi-item
   discard follows the same pattern. The single-item path is
   `FactoryStore.UpdateWithView` (`factory_store.go:1096`).
6. **Request ids replay.** `factoryAPI.priorRequest` (`factory_http.go:77`) and
   the store's `requests` map make a repeated create return its original item,
   whatever its state. Nothing here needs changing for D5. It needs a test.
7. **The submission size is stored on every member.**
   - `Submit` stores `Size: size` on each draft (`factory_submission.go:429`).
   - A repeat compares `ref.Size != size` (line 399).
   - Readers pass `item.Submission` through unchanged: the MCP summary, detail,
     queue item and stored views (`mcp_factory_tools.go:1721`, `:2155`,
     `:2168` and `:2276`), and the HTTP item JSON.
8. **The backlog reconciler reopens entries.** For an item that closed or
   stopped, `backlog_reconcile.go:211–214` uses the note constants at
   lines 24–25.
9. **MCP tools.**
   - Each tool is named in the const block at `mcp_factory_tools.go:23–58`.
   - It is admitted in `factoryToolCall`'s first switch (line 162).
   - Its schema is in the list the function around line 2780 returns.
   - Capabilities are the constants at `mcp_factory_auth.go:20–35`.

## Decisions

1. **`discarded` is a new terminal state.** Add it to `validateFactoryItem`'s
   list, and treat it like `closed` in each place of finding 3:
   - not owned;
   - not ticked;
   - not recovered;
   - not a ready conflict.

   Do not reuse `closed` (spec 1 D1).
2. **The single-item command is applied in `factoryApplyCommandFrom`** as a new
   case `discard`. It refuses with ErrFactoryConflict and the spec's exact
   wording:
   - a non-draft;
   - an item with any approval.

   It then:
   - sets the state;
   - clears `Rank`;
   - appends the history event: kind `discarded`, the message the reason or
     "draft discarded", and the principal's attribution when there is one.

   The dependents check needs the journal's other items, so the HTTP and MCP
   paths reach it through `UpdateWithView`, which gives the mutation the
   `factoryItemView` and `factoryItems`.
3. **The dependents rule is one function,** `factoryDiscardBlockers`. It takes
   the set of ids being discarded and the journal's items, and answers the live
   items outside the set whose `Needs` or `NotAlongside` name an id inside it.
   A live item is one that is not discarded. Both the single and the
   multi-item paths call it, and the refusal names at most five blockers, then
   "and {n} more".
4. **The multi-item discard is a store method,** `FactoryStore.Discard`:
   - It holds `s.mu` across the whole request.
   - It checks every item before writing any: present, version matches,
     draft, unapproved, and no blockers outside the set.
   - It then appends one discard per item, in the request's order.
   - Its request id is the replay identity of the whole request, hashed as
     sent, the way `Submit` hashes a submission. Each item's record carries a
     per-item request id derived from it, so a repeat after a partial write
     finishes the rest.
   - It is limited to `factorySubmissionMaxPlans` items.
5. **Readers skip discarded items in one place each.**
   - `factoryAPI.List` takes an `includeDiscarded` flag. The interface's
     existing `List()` keeps its meaning (no discarded items), and a new
     `ListAll()` returns everything for the include option.
   - `Statuses` skips discarded items.
   - `factoryQueueOrder` skips them.
   - `factoryNeedStateOf` treats a discarded need as failed. That can only
     happen in a journal written by hand, because decision 3 refuses it.
   - `factoryCheckEdges` refuses a new edge to a discarded item: "item {id}
     was discarded".
   - `factoryApplyRank` refuses one, for the item and for the neighbour: "item
     {id} was discarded and is not in the queue".
   - The inbox (`inbox.go`) reads no factory items (it never mentions
     `factory` on `main` at `64aeb565`), so it needs nothing. Search it again
     before closing the task, in case that has changed.
6. **The submission size is counted on read** (spec 4 D6).
   `factorySubmissionSizes` counts the live members of each submission id over
   a list of items. `factoryAPI.Get` and `factoryAPI.List` overwrite
   `Submission.Size` on the copies they return with the counted value, and
   every MCP view reads through them (finding 7).
   - The stored field and `Submit`'s replay comparison at line 399 are left as
     they are: that comparison is about the call's own plans.
   - Get counts over the store's items while holding its lock once, not once
     per item.
7. **Backlog.** Add `backlogReconcileItemDiscarded = "Its item was discarded on "`
   and a `case item.State == "discarded"` beside the closed and stopped cases,
   which reopens the entry with that note.
8. **HTTP.**
   - The single item goes through the existing commands route with kind
     `discard`.
   - Several go through a new `POST /api/factory/discard`, which decodes
     `FactoryDiscardRequest` and calls `FactoryStore.Discard`. It answers 200
     with `{"items": [...]}`, or the route's usual conflict body with the
     blocking item's id.
   - `GET /api/factory/items` takes `?include=discarded`.
9. **MCP.**
   - `factory_discard` needs `editDraft` on every item's repository, checked
     before anything is written, through the same authorizer
     `factoryToolUpdateDraft` uses (`mcp_factory_tools.go:806`).
   - It answers each item's `itemId`, `version` and `state`.
   - `factory_list` gains `includeDiscarded`.
   - The tool's description is the spec's §4.2 sentences.

## Non-goals

- Any Studio change (plan 7).
- Undoing a discard.
- Discarding an approved item.
- Making the reason required.

## Contracts

```go
// web/bridge/contract/factory.go
// FactoryCommand.Kind gains "discard"; FactoryCommand.Reason carries its reason.
// FactoryItem.State gains "discarded".
type FactoryDiscardItem struct {
	ID              string `json:"id"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}
type FactoryDiscardRequest struct {
	RequestID string               `json:"requestId"`
	Reason    string               `json:"reason,omitempty"`
	Items     []FactoryDiscardItem `json:"items"`
}
type FactoryDiscardResult struct {
	Items []FactoryItem `json:"items"`
}

// web/bridge
const factoryDiscardReasonLimit = 500
const backlogReconcileItemDiscarded = "Its item was discarded on "
const factoryToolDiscard = "factory_discard"
func factoryDiscardBlockers(discarding map[string]bool, items []FactoryItem) []FactoryItem
func factorySubmissionSizes(items []FactoryItem) map[string]int
func (s *FactoryStore) Discard(req FactoryDiscardRequest, p *factoryPrincipal, now time.Time) ([]FactoryItem, error)
func (a *factoryAPI) ListAll() []FactoryItem
```

## Task 1: The state and the command

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_store.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_ownership.go`
- `web/bridge/factory_ready_conflict.go`
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_queue.go`
- a new `web/bridge/factory_discard.go`
- `web/bridge/factory_discard_test.go`

**Steps:**
1. Add `discarded` to `validateFactoryItem` and to every list of finding 3.
2. Write `factoryDiscardBlockers` in `factory_discard.go`.
3. Add the `discard` case to `factoryApplyCommandFrom`, with decision 2's
   refusals, and the reason limit. A longer reason is refused as input.
4. Make the queue changes in decision 5: `factoryQueueOrder`,
   `factoryNeedStateOf`, `factoryCheckEdges` and `factoryApplyRank`.

**Tests:**
- `TestDiscardEndsADraft`.
- `TestDiscardRefusesEveryStateButDraft`: queued, implementing, ready,
  stopped, closed, each with its reason.
- `TestDiscardRefusesAnApprovedItem`: build the item by hand with an approval
  and state draft.
- `TestDiscardRefusesADraftAnotherItemNeeds`: names the dependent.
- `TestDiscardedJournalReplays`: close and reopen the store.
- `TestRankRefusesADiscardedItem`.
- `TestEdgeToADiscardedItemIsRefused`.
- `TestQueueLeavesOutDiscardedItems`.

**Verify:** `go test ./web/bridge -run 'Discard|Rank|Edge|Queue'` passes.

## Task 2: Many drafts in one request

**Files:**
- `web/bridge/factory_discard.go`
- `web/bridge/factory_discard_test.go`

**Steps:**
1. Write `FactoryStore.Discard` per decision 4.
2. A refusal names the first item that blocked the request, and nothing is
   appended.
3. A replay of the same request returns the same items. A different request
   under the same request id is a conflict.

**Tests:**
- `TestDiscardManyIsAllOrNothing`.
- `TestDiscardManyTakesAChainTogether`: three drafts, each needing the one
  before.
- `TestDiscardManyReplays`.
- `TestDiscardManyFinishesAPartialWrite`: fail the second append once with
  the store's test hook, then repeat.
- `TestDiscardManyRefusesAStaleVersion`.
- `TestDiscardManyRefusesMoreThan32`.

**Verify:** `go test ./web/bridge -run Discard` passes.

## Task 3: Readers, counted size and backlog

**Files:**
- `web/bridge/factory_http.go`
- `web/bridge/factory_status.go`
- `web/bridge/factory_submission.go` (`factorySubmissionSizes` only)
- `web/bridge/backlog_reconcile.go`
- their tests

**Steps:**
1. Add `ListAll`. Make `List` and `Get` count sizes, and make `List` skip
   discarded items (decisions 5 and 6).
2. Make `Statuses` skip discarded items.
3. Add the reconciler case.

**Tests:**
- `TestListLeavesOutDiscardedItems`.
- `TestGetReturnsADiscardedItem`.
- `TestStatusesLeaveOutDiscardedItems`.
- `TestSubmissionSizeIsCountedOnRead`: a submission of three with one
  discarded reads size 2 on each live member.
- `TestRepeatedSubmissionStillMatchesAfterADiscard`.
- `TestCreateReplayReturnsTheDiscardedItem` (spec 1 D5).
- `TestBacklogEntryReopensWhenItsItemIsDiscarded`.

**Verify:** `go test ./web/bridge -run 'List|Get|Statuses|Submission|Backlog'`
passes.

## Task 4: HTTP

**Files:**
- `web/bridge/factory_http.go`
- `web/bridge/factory_http_test.go`

**Steps:**
1. Add `POST /api/factory/discard` and `?include=discarded`, per decision 8.
2. Confirm the route is behind the web listener's guard, as the other factory
   POST routes are (`webguard.go`). Add it to whichever list the guard's test
   enumerates, if it enumerates one.

**Tests:**
- `TestDiscardRouteDiscardsSeveral`.
- `TestDiscardRouteRefusalWritesNothing`.
- `TestDiscardCommandThroughTheCommandsRoute`.
- `TestItemsRouteIncludesDiscardedOnRequest`.

**Verify:** `go test ./web/bridge -run 'Discard|ItemsRoute'` passes.

## Task 5: MCP

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_tools_test.go`

**Steps:**
1. Add the constant and admit it in `factoryToolCall`.
2. Add the schema: `projectId`, `requestId`, `items` (`itemId`,
   `expectedVersion`) and `reason`. All are required except `reason`.
3. Write `factoryToolDiscard` per decision 9. It maps items to the project's
   root through `factoryToolProjectItem` (line 1678), so an item in another
   project is "not found".
4. Add `includeDiscarded` to `factory_list`.

**Tests:**
- `TestFactoryDiscardNeedsEditDraft`.
- `TestFactoryDiscardManyItems`.
- `TestFactoryDiscardAnotherProjectsItemIsNotFound`.
- `TestFactoryListIncludesDiscardedOnRequest`.
- The tool-list golden or count test, if one exists, is updated.

**Verify:** `go test ./web/bridge -run 'FactoryDiscard|FactoryList|Tools'`
passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes, `TestWebIsStdlibOnly` included.
- Regenerate the Dart contract with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`,
  then run it again without `-update`.
- `cd app && flutter analyze` stays clean with the regenerated contract.

**Needs a Mac:** nothing.
