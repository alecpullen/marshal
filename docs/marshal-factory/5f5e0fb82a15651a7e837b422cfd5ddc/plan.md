# Factory merge clears the draft — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-merge-clears-draft`
**Needs** None.
**Base commit:** `main` at `bff4a4a6192a2803f63dc7d12581b0774e758435`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

A merge a person asks for takes the item's own pull request out of draft and then merges it (spec D1–D5).

## Non-goals

*Accept*, `set_ready`, the pull request description, any wire type, any Studio change, and restoring a draft
after an uncertain merge.

## Assumptions (verified at the base)

- `(*FactoryController).runCompletionStep` in `web/bridge/factory_completion_batch.go` reads the pull request,
  checks its identity and state, checks `factoryCriteriaBlockReason`, checks CI inside
  `if factoryDeliveryStep(item, step)`, journals `prepared` and `dispatched`, and calls
  `merger.MergeFactoryPR`. It then reads the pull request into `after`, and handles
  `errors.Is(mergeErr, ErrFactoryMergeRejected)` with one branch for a conflict and one for the rest.
- `factoryDeliveryStep(i, step)` in `web/bridge/factory_merge_target.go` says whether a step is the item's own
  newest pull request, `i.PRs[len(i.PRs)-1]`.
- `FactoryForge.SetFactoryDraft(ctx, repo, pr, draft, cred) error` is in `web/bridge/factory_forge.go`, and
  every forge has it. `runCompletionStep` already holds a `FactoryForge` in `forge`.
- `set_ready` in `web/bridge/factory_effects.go` refuses a pull request that is not a draft (`!before.Draft`),
  which is why a refused merge has to restore it.
- `batchForge` in `web/bridge/factory_completion_batch_test.go` answers `SetFactoryDraft` with an error, and
  `readyBatchJournal`, `mergeReadyItem` and `TestMergeDeliveryAfterTargetMoves` in
  `web/bridge/factory_merge_target_test.go` set up a delivery merge of #12 at head `head`.
- `web/` is standard library only.

## Contracts

In `web/bridge/factory_completion_batch.go`:

```go
// readyMergeDraft takes the item's own delivery pull request out of draft for a
// merge a person authorized, and answers the pull request as it reads
// afterwards. A pull request that is not a draft is answered unchanged and
// nothing is sent. The reason is empty when the merge may go on, and otherwise
// says why it may not (spec D1, D3, D5).
func (c *FactoryController) readyMergeDraft(ctx context.Context, item FactoryItem, step FactoryMergeStep, forge FactoryForge, repo Repo, pr FactoryPR, cred Credential) (FactoryPR, string)

// restoreMergeDraft puts the item's own delivery pull request back in draft
// after the forge refused its merge, when the journal still holds it as one,
// because the ready step only accepts a draft (spec D4). It answers the text to
// add to the refusal when the draft could not be restored, and "" otherwise.
func (c *FactoryController) restoreMergeDraft(ctx context.Context, item FactoryItem, step FactoryMergeStep, forge FactoryForge, repo Repo, pr FactoryPR, cred Credential) string
```

## Task 1: clear the draft before the merge

**Goal:** a delivery pull request in draft is made ready and merged; anyone else's draft is refused clearly.

**Files:** `web/bridge/factory_completion_batch.go`, `web/bridge/factory_completion_batch_test.go`,
`web/bridge/factory_merge_target_test.go`.

**Steps:**
1. Add `readyMergeDraft`. When `pr.Draft` is false, return `pr, ""`.
2. When `factoryDeliveryStep(item, step)` is false, return
   `pull request #N is still a draft; mark it ready on the forge, then merge again`.
3. Otherwise call `forge.SetFactoryDraft(ctx, repo, pr, false, cred)`. On an error return
   `pull request #N could not be taken out of draft: ` and the error.
4. Read it again with `forge.GetFactoryPR`. On a read error return
   `pull request #N could not be read after it was taken out of draft: ` and the error. When its forge id, head
   or base differ from the step's, its state is not `open`, or it is still a draft, return
   `pull request #N changed while it was taken out of draft; refresh the review`.
5. In `runCompletionStep`, call it after the checks block and before the `prepared` write. A non-empty reason
   goes to `c.stopCompletionStep(item.ID, n, "failed", reason)`.
6. Give `batchForge` two fields: `drafts []bool`, which records each `SetFactoryDraft` value, and
   `draftErr error`. Replace its `SetFactoryDraft` body: record the value, return `draftErr` when set, and
   otherwise store the flag on the table's pull request by number and return nil.

**Tests** in `web/bridge/factory_merge_target_test.go`, on the `TestMergeDeliveryAfterTargetMoves` fixture:
- `TestMergeTakesTheDeliveryPROutOfDraft`: #12 is a draft with passing checks. `drafts` is `[false]`, one merge
  is sent, and the batch is `complete`.
- `TestMergeOfAReadyPRSetsNoDraft`: #12 is not a draft. `drafts` is empty and one merge is sent.
- `TestMergeDraftKeptWhenChecksFail`: #12 is a draft and `ci` is `failedCI("head")`. `drafts` is empty and no
  merge is sent.
- `TestMergeStopsWhenTheDraftCannotBeCleared`: `draftErr` is set. No merge is sent, the batch is `stopped`, and
  the step's result contains `could not be taken out of draft`.
- `TestMergeRefusesALinkedDraft`, on `batchJournal` with a linked #13 that is not the item's own and is a draft.
  `drafts` is empty, no merge is sent, and the result contains `mark it ready on the forge`.

**Verify:** `scripts/test.sh quick ./web/bridge -run 'TestMerge|TestCompletionBatch'`

**Commit:** `factory: a merge takes the item's own pull request out of draft` with `Plan-step: 1`.

## Task 2: a refused merge restores the draft

**Goal:** after a refusal the pull request agrees with the journal, so `set_ready` can still run.

**Files:** `web/bridge/factory_completion_batch.go`, `web/bridge/factory_merge_target_test.go`.

**Steps:**
1. Add `restoreMergeDraft`. Return `""` unless all of these hold: `factoryDeliveryStep(item, step)`,
   `item.PRs[len(item.PRs)-1].Draft`, `pr.State == "open"` and `!pr.Draft`. Then call
   `forge.SetFactoryDraft(ctx, repo, pr, true, cred)`. On an error return
   `; the pull request could not be put back in draft: ` and the error.
2. In `runCompletionStep`, inside the `ErrFactoryMergeRejected` branch and before its two outcomes, call it when
   `afterErr == nil`, with `after`. Append its text to both reasons.
3. Leave the uncertain path at the end as it is: that merge may have landed.

**Tests** in `web/bridge/factory_merge_target_test.go`. Seed the journal's own #12 with `Draft: true` through
`s.Update`, as the fixture does for its other fields:
- `TestRefusedMergeRestoresTheDraft`: `mergeErr` wraps `ErrFactoryMergeRejected`. `drafts` is `[false, true]`
  and the batch is `stopped`.
- `TestRefusedMergeOfAReadyItemStaysReady`: the journal's #12 is not a draft. `drafts` is empty.
- `TestRefusedMergeRestoresADraftClearedBeforeARestart`: the journal holds a draft, and the forge's #12 is
  already out of draft. `drafts` is `[true]`.
- `TestUncertainMergeLeavesTheDraftCleared`: `mergeErr` wraps `ErrFactoryMergeUncertain`. `drafts` is `[false]`
  and the step is `uncertain`.

**Verify:** `scripts/test.sh quick ./web/bridge -run 'Merge|TestCompletionBatch'`

**Commit:** `factory: a refused merge puts the draft back` with `Plan-step: 2`.

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
scripts/test.sh quick ./web/bridge
```

## Integration note

No wire type, route or Studio change. The behaviour starts with the next daemon that carries it.
