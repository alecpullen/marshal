# Factory merge stack 1: one press merges a stack

**Goal:** the daemon merges an item and everything it builds on, in order, from one approval.
**Spec:** `docs/factory-merge-stack/feature-spec.md`, M1 to M10
**Factory key:** `factory-merge-stack-1`
**Needs:** nothing
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** any screen; a press by an agent; a way to merge that does not go through a merge batch; any change to how a stack is made or rebased.

**Assumptions, verified at the base:**

- `factoryApplyMergeCommand` (`web/bridge/factory_completion_batch.go`) authorizes one item's merge as a `FactoryMergeBatch`, and `advanceCompletionBatches` drives it. `factoryMergeOrderRefusal` refuses an item whose pull request still merges into a need's branch.
- After a need merges, `retargetMergedNeeds` moves the dependent's pull request onto the target branch, and the scheduler rebases it. The item goes back to draft and returns to `ready` by itself through the steps `set_draft`, `resume`, `restack`, `park` and `set_ready`.
- A completed `restack` or `update` step carries `Outcome.Report` only when git replayed the reviewed patches unchanged. Without it, the work is reviewed again.
- `factoryMergeCarry` (`web/bridge/factory_merge_target.go`) already carries one merge through an `update`, for older journals. Its rules are the model for this plan. It stays as it is.
- `FactoryStore.Update` changes one item. No write covers several.
- `factoryMergeCarryKeeps` names the commands that leave a person's merge decision standing, and `factoryCancelCarriedMerge` runs inside every command's own write.
- `threadReadyRefusesAgent` (`web/bridge/thread_ready.go`) refuses a request with an agent's credential.

Commit each task with the subject `factory-merge-stack-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/factory.go

// FactoryCompletion gains:
	// Stack is the stack merge this item is part of, the newest one.
	Stack *FactoryStackMerge `json:"stack,omitempty"`

// FactoryStackMerge is one person's approval to merge several items in order.
// Every item it covers holds its own copy: ID, By, At, Strategy and Items are
// the same in all of them, and the rest is about the item that holds it.
type FactoryStackMerge struct {
	ID       string                  `json:"id"`
	By       string                  `json:"by"`
	At       time.Time               `json:"at"`
	Strategy string                  `json:"strategy"`
	Items    []FactoryStackMergeItem `json:"items"` // the first merges first
	// Revision is the approved revision the person saw.
	Revision int `json:"revision"`
	// AfterEffect is the item's newest step when the person pressed. Only
	// mechanical steps may follow it.
	AfterEffect string               `json:"afterEffect,omitempty"`
	State       FactoryStackMergeState `json:"state"`
	// Reason says why a stopped one stopped, in one sentence.
	Reason string `json:"reason,omitempty"`
}

// FactoryStackMergeItem names one item of the stack and its pull request.
type FactoryStackMergeItem struct {
	ItemID string `json:"itemId"`
	Title  string `json:"title"`
	Number int    `json:"number"`
}

// FactoryStackMergeState is where the approval stands for one item.
type FactoryStackMergeState string

const (
	FactoryStackMergeWaiting FactoryStackMergeState = "waiting" // for the items before it, or its own rebase and checks
	FactoryStackMergeMerging FactoryStackMergeState = "merging" // its merge batch was authorized
	FactoryStackMergeMerged  FactoryStackMergeState = "merged"
	FactoryStackMergeStopped FactoryStackMergeState = "stopped"
)

// FactoryStackPreview is GET /api/factory/items/{id}/merge-stack: what a press
// on this item covers, in merge order.
type FactoryStackPreview struct {
	// Rows are the unmerged items it builds on, the item itself, and the ready
	// items built on it.
	Rows []FactoryStackPreviewRow `json:"rows"`
	// Blocked says why nothing can be pressed, "" when it can. A stack of one
	// item is blocked.
	Blocked string `json:"blocked,omitempty"`
}

// FactoryStackPreviewRow is one item of the preview.
type FactoryStackPreviewRow struct {
	ItemID  string   `json:"itemId"`
	Title   string   `json:"title"`
	Version uint64   `json:"version"`
	Number  int      `json:"number"`
	URL     string   `json:"url,omitempty"`
	HeadSHA string   `json:"headSha"`
	Needs   []string `json:"needs,omitempty"` // rows that have to merge before it
	Checks  string   `json:"checks"`          // passed, pending, failed or none
	Findings int     `json:"findings"`        // open findings the review left
	// Blocked says why this row cannot be part of the press, "" when it can.
	Blocked string `json:"blocked,omitempty"`
}

// FactoryStackMergeRequest is POST /api/factory/merge-stack. Items are in merge
// order and complete: an item whose need has not merged comes after that need.
type FactoryStackMergeRequest struct {
	RequestID string                   `json:"requestId"`
	Strategy  string                   `json:"strategy"`
	Items     []FactoryStackMergeEntry `json:"items"`
}

// FactoryStackMergeEntry is one item as the person saw it.
type FactoryStackMergeEntry struct {
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	HeadSHA         string `json:"headSha"`
}

// FactoryStackMergeAnswer answers both routes that write: the items as they
// are now, in merge order.
type FactoryStackMergeAnswer struct {
	ID    string        `json:"id"`
	Items []FactoryItem `json:"items"`
}

// web/bridge/factory_stack_merge.go (new)

// factoryStackPreview answers what a press on item id covers.
func (c *FactoryController) factoryStackPreview(id string) (FactoryStackPreview, error)

// AuthorizeStackMerge writes one approval to every item it covers. The items
// that wait are written first, the last to merge before the others, and the
// first item's merge is authorized last, so nothing merges unless every write
// succeeded. A write that fails stops the ones already made and is answered.
func (c *FactoryController) AuthorizeStackMerge(req FactoryStackMergeRequest, p *factoryPrincipal) (FactoryStackMergeAnswer, error)

// StopStackMerge ends the approval for every item whose merge was not sent.
func (c *FactoryController) StopStackMerge(id string, p *factoryPrincipal) (FactoryStackMergeAnswer, error)

// factoryStackMergeStep is what an item that waits does now: go on waiting (ok
// false, reason ""), be merged at head (ok true), or stop with a reason.
func factoryStackMergeStep(view factoryItemView, i FactoryItem) (head string, ok bool, reason string)

// advanceStackMerges moves every open approval one step.
func (c *FactoryController) advanceStackMerges(ctx context.Context) error

// factoryStopStackMerge ends the item's waiting approval inside a command's own
// write. It does nothing for a kind factoryMergeCarryKeeps names.
func factoryStopStackMerge(i *FactoryItem, kind string, now time.Time)

// The journal's records.
const (
	factoryEventStackApproved = "stack_merge_approved"
	factoryEventStackGoesOn   = "stack_merge_goes_on" // merged on its rebased head, no new press
	factoryEventStackStopped  = "stack_merge_stopped"
)
```

In Dart, `BridgeClient` gains `factoryStackPreview(String id)`, `mergeFactoryStack(FactoryStackMergeRequest request)` and `stopFactoryStack(String id)`.

## Task 1: The contract and the client

**Goal:** the wire types and the three client methods exist.
**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`, `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `web/bridge/testdata/studio_requests.json`, `docs/studio-flutter/route-parity.md`.

**Steps:**

1. Add the types. Pin the new tags.
2. Regenerate: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
3. Add the client methods, their entries in `client_calls.dart` and their rows in `route-parity.md`. Write the requests file with the command `requests_test.dart` prints. The routes are `GET /api/factory/items/{id}/merge-stack`, `POST /api/factory/merge-stack` and `POST /api/factory/merge-stack/{id}/stop`.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter test test/client && flutter analyze`

## Task 2: The preview and the approval

**Goal:** a press is checked as a whole and written to every item, or to none.
**Files:** `web/bridge/factory_stack_merge.go`, `web/bridge/factory_stack_merge_test.go`.

**Steps:**

1. The preview follows the unmerged needs of the item down, and the ready items that need it up. An item above is left out when one of its other unmerged needs is not in the rows. Order the rows so that each stands after its needs, and by queue rank where that leaves a choice.
2. A row is blocked when the item is not `ready`, is held, has a decision, has an active merge batch or an open approval, has a failed check, links a pull request that is not its own, or is of another project than the first row. Word each in one short sentence that says what it waits for.
3. The approval requires at least two items, in an order that puts each after its unmerged needs, with no unmerged need left out. Each item must be free of the faults of step 2, and be at the version and head the request names. A changed one answers a conflict that names its title.
4. Write from the last item to the second with `State` waiting, and `stack_merge_approved` in the history. Each write has the request id `<requestId>-<n>`, so a repeated request finds its own writes.
5. Write the first item last. The same write sets its state to merging and applies `factoryApplyMergeCommand` with `merge_and_complete`, the strategy, the pull request from `factoryMergeProbePRs`, and the request id. This gives one place where a merge is authorized.
6. When a write fails, stop the items already written with the reason `The stack was not started: <title> changed.`

**Tests**, using the fakes of `factory_completion_batch_test.go` and `factory_stack_test.go`:

- `TestStackPreviewOrdersNeedsFirst`: three items in a chain, asked from the top, the middle and the bottom.
- `TestStackPreviewNamesWhatBlocks`, with a table of step 2.
- `TestStackPreviewLeavesOutAnotherNeed`.
- `TestStackApprovalWritesEveryItem`: one batch, on the first item only.
- `TestStackApprovalRefusals`, with a table: one item, a need left out, a wrong order, an old version, another head.
- `TestStackApprovalThatFailsStartsNothing`: the last write conflicts, no batch exists, and the others are stopped.
- `TestStackApprovalRepeated`: the same request answers the same items and writes nothing.

**Verify:** `go test ./web/bridge/ -run 'TestStackPreview|TestStackApproval'`

## Task 3: Going on, and stopping

**Goal:** the next item merges by itself when its work is unchanged, and the approval ends for everything else.
**Files:** `web/bridge/factory_stack_merge.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_stack_merge_test.go`.

**Steps:**

1. `factoryStackMergeStep` answers for an item that waits, in this order:
   1. The item before it in `Items` does not hold this approval, or holds it stopped: stop. The reason names that item.
   2. The item is held, has a decision, is stopped or closed, or its approved revision is not `Revision`: stop, and say which.
   3. A step after `AfterEffect` is not one of `set_draft`, `resume`, `park`, `set_ready`, `restack` and `update`, or ended with an error, or is a finished `restack` or `update` without a report: stop with `The rebase changed what was reviewed` for the last, and `It needed more work` for the others. When `AfterEffect` is no longer in the item, stop too.
   4. The item before it has not merged, the item is not `ready`, a step is still open, or `factoryMergeOrderRefusal` refuses it: go on waiting.
   5. Otherwise merge it at the head of its own pull request.
2. `advanceStackMerges` writes the answer. To merge, it applies `factoryApplyMergeCommand` at that head in the item's own write, sets the state to merging, and adds `stack_merge_goes_on` with the approval's time and the new head. It stops the approval if the command is refused.
3. For an item that is merging, set the state to merged when its batch is complete, and to stopped with the failed step's result when its batch stopped. A person who merged the pull request on the forge counts as merged.
4. Call it from the pass right before `advanceCompletionBatches`, with a `passStep` of its own.
5. Call `factoryStopStackMerge` beside `factoryCancelCarriedMerge`. Its reason is `<what the person did>, so the stack will not merge it by itself.` A person's own merge command on an item that waits is refused by the merge order, as before.
6. `StopStackMerge` stops the items that wait. An item whose batch is active finishes.

The batch reads the checks of the exact head again before it sends a merge. No second rule for checks is needed here.

**Tests:**

- `TestStackMergeGoesOnAfterACleanRebase`: two items, one press, both merged, each merged once.
- `TestStackMergeOfThree`: the third is rebased twice and merges last.
- `TestStackMergeWaitsForChecks`.
- `TestStackMergeStops`, with a table: a changed rebase, a conflict, a failed check, a question, a hold, a new revision, a repair round, a forge that refuses.
- `TestStackMergeStopEndsTheRest`: when the second of three stops, the third stops too and names it.
- `TestStackMergeSurvivesARestart`: a new controller over the same store goes on, before and after the first merge, and no pull request is merged twice.
- `TestStackMergeUnfinishedApproval`: the items that wait are written and the first is not. They stop.
- `TestStackMergeCommandEndsIt`: `retry` ends it, and `rank` does not.

**Verify:** `go test ./web/bridge/ -run 'TestStackMerge|TestFactory.*Merge|TestFactory.*Restack|TestFactory.*Batch'`

## Task 4: The routes

**Goal:** a person can ask, press and stop over HTTP, and an agent cannot.
**Files:** `web/bridge/factory_http.go`, `web/bridge/factory_surfaces.go`, `web/bridge/audit_fragments.go`, `web/bridge/factory_explain.go`, `web/bridge/factory_stack_merge_test.go`.

**Steps:**

1. Add the three routes beside the item routes. The two that write refuse an agent's credential with `threadReadyRefusesAgent`, and use the same principal as the item command route.
2. Answer input faults with 400 and conflicts with 409, with the sentence as `error`, as the item command route does.
3. Add the audit fragments `merged a stack of work items` and `stopped a stack merge`.
4. List the preview in `factory_surfaces.go` as reachable by a person, and the writes as a person's alone, in the form the file's own test asks for.
5. Word the three history events in `factory_explain.go`.

**Tests:** `TestStackMergeRoutes`: preview, press and stop. `TestStackMergeRoutesRefuseAnAgent`. `TestStackMergeRouteErrors`, with a table.

**Verify:** `go test ./web/bridge/ -run 'TestStackMergeRoute|TestFactorySurfaces|TestAudit|TestEveryRecordedRoute|StudioRequests|TestFactoryExplain'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
cd app && flutter analyze && flutter test test/client test/model
```

**Integration note:** nothing changes until somebody posts to `/api/factory/merge-stack`. Items approved before this change have no `stack`, and merge as before.
