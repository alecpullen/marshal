# A pull request merged as soon as it is ready closes its item — implementation plan

**Goal:** a merge between `set_ready` and the `ready` state closes the item without a question.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-prompt-merge`
**Needs:** none.
**Authored against:** `main` at `853bcd524`.

## Non-goals

- Items that already ask, and a merge of a draft pull request.
- When the item's state becomes `ready`.

## Assumptions (verified at the base)

- `web/bridge/factory_controller.go`: `factoryClosureModeOf(i, p)` answers `factoryClosureAsks` for a merged pull
  request when `factoryRunGoing(i)`, and `factoryClosureCloses` otherwise. `factoryBeginClosure` acts on the answer.
  An item in state `ready` is closed with a `pr_closed` event.
- `FactoryEffect` has `Kind`, `Status` and `ExpectedHead`. For `3b1be1db` the last effect was `set_ready`, `completed`,
  with the merged head as its `ExpectedHead`.
- `FactoryPR` has `State` and `HeadSHA`.

## Contracts

```go
// web/bridge/factory_controller.go

// factoryMergedWhenReady reports whether p merged the work the factory had just
// said was ready: the item's last effect is a set_ready that completed for p's
// head, and no decision is open. The item's state may still be the one before
// ready, because a later pass records it.
func factoryMergedWhenReady(i FactoryItem, p FactoryPR) bool
```

## Task 1: close it

**Goal:** the closure's mode is `factoryClosureCloses` for such a merge.

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_prompt_merge_test.go` (new).

**Steps:**

1. Add the function. An empty head on either side answers false.
2. In `factoryClosureModeOf`, after the *Complete and merge* rule and before `factoryRunGoing`, answer
   `factoryClosureCloses` when it is true. Say why in the function's comment.

**Tests:**

- `TestMergeStraightAfterReadyClosesTheItem`: through the controller, with `set_ready` completed and the state not yet
  `ready`, a merge at that head closes the item, raises no decision, and retires its worker as a `ready` item's merge
  does.
- `TestMergeAtAnotherHeadStillAsks`.
- `TestMergeAfterALaterStepStillAsks`: a completed `implement` after the `set_ready`.
- `TestMergeOfADraftStillAsks`: a review completed and no `set_ready`.
- `TestMergeWithAnOpenQuestionStillAsks`: the question is superseded, as it is today.

**Verify:** `go test ./web/bridge -run 'Merge|Closure|Delivery' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/... -count=1
```
