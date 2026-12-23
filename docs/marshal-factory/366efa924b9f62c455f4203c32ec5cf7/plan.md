# A need conflict that ends restacks an item already under way

**Goal.** An item that was waiting on conflicting needs continues with a restack when it
already has a base, and its finished work is published.

**Spec.** `docs/factory-need-conflict-restack/feature-spec.md`.

**Base.** `main` at `7a522972c`.

**Non-goals.** No change to when a conflict waits or asks, to how a base is made, or to
the rebase itself. No Studio change.

## Contracts

`web/bridge/factory_stack.go`:

```go
// factoryStackMade reports whether the item ever stood on a base of its own: a
// stack of it completed without an error. Such an item is restacked when its
// needs move, never stacked as a first run is.
func factoryStackMade(i FactoryItem) bool
```

It is not the negation of `factoryStackNeverMade`, which is also true for an item with no
stack effect at all. Read that one, and leave its callers alone.

## Task 1: The retry restacks

**Goal.** D1, D2 and D5.

**Files.** `web/bridge/factory_controller.go`, `web/bridge/factory_stack.go`,
`web/bridge/factory_need_conflict_wait_test.go`.

**Steps.**

1. In `retryNeedConflictStack`, when `factoryStackMade(i)`, do not call `stackQueued`.
   Record `need_conflict_retry`, return the item to `checking`, and leave its stack in
   the state from which the derivation plans a restack. `AdvanceFactory` has that path
   already: the re-plan under `factoryRestackRePlanOwed`, which handles a pending need, a
   changed base branch and a ready pull request, and then sets `factoryStackRestacking`.
   Extend its condition to this case, so that there is one path and not two.
2. The recorded base branch must stay the one the pull request targets until a retarget
   has run. `factoryWaitNeedConflict` keeps the old stack's branch; do not lose it here.
3. An item with no made stack still goes to `stackQueued`.
4. The restack's own-commit range starts at the base the item stood on before the wait,
   which the round and the last completed `stack` or `restack` record, never at the base
   the retry plans.
5. Tests, over the fakes the file has: an item with a completed implement and an
   unpublished head waits, a need moves, and the next effect is `restack` with that head
   expected; after it the pull request stands on the restacked head and no `spawn` was
   made; the same for an item whose round was published; a ready item returns to draft
   first; one need merging, so that the base branch becomes the target, is retargeted
   first; an item that never had a base still runs `stack` then `spawn`; a second
   conflict waits again.

**Verify.** `go test ./web/bridge -run 'NeedConflict|Restack|Stack' -count=1`

## Task 2: Never a spawn over unpublished work

**Goal.** D3 and D4.

**Files.** `web/bridge/factory_controller.go`, `web/bridge/factory_unpublished_round_test.go`
if it exists, else `web/bridge/factory_need_conflict_wait_test.go`.

**Steps.**

1. In `AdvanceFactory`, where the step after a completed `stack` is derived, and where a
   failed implementer `spawn` is retried: when the item has an implementer that is not
   retired and `factoryRoundUnpublished(i)`, derive a `restack` when the round's base is
   not the item's stacked base, and a `publish` when it is.
2. A park that recorded `ResumeTo: "spawn"` is answered by the same rule, so that a retry
   of an item this fault stopped continues. Apply it where the park's `ResumeTo` is read,
   and in `factoryResumeTo`, so the step a person is told is the step that runs.
3. An implementer whose route changed is still replaced as it is today, after its round
   is published.
4. Tests: build the journal of the incident (`implement` complete, `restack` failed with
   no base, `stack` complete, `spawn` failed, `park` with `ResumeTo` `spawn`, decision
   `worker_failed`), retry it, and expect the worker's resume and then a `restack` from
   the implementer's head; a spawn that failed on a first run is retried as a spawn; a
   lost implementer with no checkout still spawns.

**Verify.** `go test ./web/bridge -run 'Unpublished|Spawn|ResumeTo|NeedConflict' -count=1`

## Final verification

- `gofmt -l web` prints nothing, and `go vet ./web/...` is clean.
- `go test ./web/... -count=1`

**Integration.** Item 1ebf7d92 is stopped by this fault. After this is deployed, a retry
of it is the live check: PR #750 must receive the commits of `d433e096f`, restacked.
