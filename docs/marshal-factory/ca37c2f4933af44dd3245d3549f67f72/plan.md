# Plan: compare a stacked item's failed checks with the branch it builds on

**Goal:** a failed check of an item that builds on another item is confirmed against that item's branch, not against main.

**Spec:** `docs/factory-stacked-check-base/feature-spec.md`

**Base commit:** `752a65a60` (main)

**Non-goals:** the conflict-merge cap; `FreshFactoryCheck`; the names or JSON of `TargetHead` and `TargetWait`; rounds
already in a journal.

**Assumptions:** `factoryPRBase(i)` (`web/bridge/factory_stack.go`) is the stack's base branch, or the target branch for
an item with no stack. `(*Fleet).targetHead(ctx, repo, branch, cred)` answers an empty string and no error for a branch
the remote does not have.

## Contracts

In `web/bridge/factory_effects.go`:

```go
// checkBaseHead reads the head of the branch the item's delivery pull request
// merges into, which is the commit a current run of its checks merged the
// item's head with. For a stacked item that is its stack's base branch. It is
// the target branch's head for an item with no stack, and also when the remote
// has no such base branch. An error is the read's own.
func (f *factoryEffects) checkBaseHead(ctx context.Context, item FactoryItem, repo Repo, cred Credential) (string, error)
```

No type, field or signature changes. The comments on `FactoryObservation.TargetFailed`, `TargetChecked` and
`TargetCheckHead` in `web/bridge/factory_types.go` change to say "the branch the item's pull request merges into".

## Task 1: Read the right branch

**Goal:** the observation carries the head of the branch the pull request merges into.

**Files:** `web/bridge/factory_effects.go`, `web/bridge/factory_types.go`, `web/bridge/factory_integration_test.go`

**Steps**

1. Add `checkBaseHead` directly after `(*factoryEffects).targetHead`. With no approvals it returns `f.targetHead(...)`.
   Otherwise it takes `branch := factoryPRBase(item)`. When that equals `factoryTargetBranch(item)` it returns
   `f.targetHead(...)`. When it does not, it fills in `repo.ID` as `targetHead` does and calls
   `f.fleet.targetHead(ctx, repo, branch, cred)`. An error is returned; an empty head falls back to `f.targetHead(...)`.
2. In `Observe`, in the block that sets `o.TargetChecked = true`, replace the one call `f.targetHead(ctx, item, repo,
   cred)` with `f.checkBaseHead(ctx, item, repo, cred)`. The `ReadFactoryCheck` loop under it then asks the same head.
   Leave the other two calls of `f.targetHead` in `Observe` alone: they are about the recorded base and a real conflict.
3. Reword the comment above that block, and the three field comments named in Contracts.

**Tests**, beside `TestFactoryObserveReadsTheTargetCheckForAFailedRound`, reusing its harness:

- `TestFactoryObserveReadsTheStackBaseForAStackedItem`: the same failed round, with `Stack.BaseBranch` set to a branch
  pushed to the harness's bare repository at a commit of its own. `TargetCheckHead` is that commit and not main's head.
- `TestFactoryObserveFallsBackToTheTargetForAMissingStackBase`: `Stack.BaseBranch` names a branch the remote does not
  have. `TargetCheckHead` is main's head.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryObserve' -count=1
```

## Task 2: Say the right branch, and pin the outcome

**Goal:** the prompt names the branch to merge, and the whole path is covered for a stacked item.

**Files:** `web/bridge/factory_prompts.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_ci_fresh_test.go`

**Steps**

1. In `factoryRoundCausesSection`, in the loop over `c.Checks`, replace both uses of `factoryTargetBranch(item)` with
   `factoryPRBase(item)`: the `mergeTarget` default and the `git fetch origin %s` argument. Leave the `c.Conflict`
   paragraph above it alone.
2. In the same loop, when `factoryPRBase(item)` differs from `factoryTargetBranch(item)`, the last sentence says "the
   branch this work builds on" where it says "the target branch". An item with no stack gets today's text byte for byte.
3. In `factoryRoundConfirmFailedCI`, the `ci_target_wait` message says "the branch it builds on" in place of "the target
   branch" for the same items. Correct the function's comment, and the one on `factoryCheckStale`, to say which branch is
   compared.

**Tests**, in `factory_ci_fresh_test.go`, reusing `parkedDeliveryItem`, `reviewParked`, `staleFailureObservation` and
`stalePromptItem`:

- `TestFactoryStackedFailureIsRerunInPlace`: an item with `Stack.BaseBranch`, whose failed check's `RunBase` equals the
  observed `TargetCheckHead`, derives `rerun` and not `freshrun`.
- `TestFactoryStackedRepairIsNotAConflict`: a round of a stacked item whose `TargetHead` equals its failed check's
  `RunBase` opens a next round with the cause `ci` and without the cause `conflict`.
- `TestFactoryRepairPromptNamesTheStackBase`: a stacked item with a run on an older base is told to fetch the stack's
  base branch, and its prompt does not contain `git fetch origin main`.

**Verify**

```bash
go test ./web/bridge -run 'TestFactory(Stacked|Stale|Current|Repair|FreshRun|Observe)' -count=1
```

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
scripts/test.sh
```

`gofmt` prints nothing, and the others pass.

## Integration note

No wire, journal or configuration change. An item that has already stopped on its merge cap for this reason continues
with an ordinary retry that grants one merge.
