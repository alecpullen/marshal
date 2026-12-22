# Factory nothing-to-repair — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-nothing-to-repair`
**Needs** None.
**Not alongside** `factory-unpublished-round` (b87fe5de): both edit
`deriveFactoryEffect`'s round handling.
**Authored against** `main` at `598055839`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A repair round with no cause re-reads the item's evidence and takes the step
it supports. It never stops the item when the PR, checks or review already say
what comes next, and "check again" clears the decision.

## Assumptions

- In `web/bridge/factory_controller.go`:
  - `deriveFactoryEffect(view, item, observed, now, stepGate)` (around line
    1619), in its implementer-round branch (around lines 2919–2946), goes in
    order: `set_ready` when `prev` was reviewed clean with CI passed, then
    `factoryNoProgressRepair` → `no_progress`, then
    `factoryRoundRepairsNothing(i, round)` →
    `factoryDecision(&i, "nothing_to_repair", factoryNothingToRepairReason(round), now)`;
  - `factoryRoundRepairsNothing(i, round)` is around line 3272;
  - `factoryRoundAwaitsReview(i)` is around line 3286;
  - `factoryRoundCIState(i, r)` returns `passed`, `failed`, `pending` or "",
    around line 114; check the exact values;
  - `factoryRoundReviewClears(i, r)` is around line 3592;
  - `factoryNothingToRepairReason(round)` is around line 3297.
- `reconcile` goes through `FactoryController.command` (`kind == "reconcile"`)
  into `c.reconcile(ctx, saved, attest, reason)` in `factory_recovery.go`. With
  no dispatched or uncertain effect, it falls through without touching a
  non-recovery decision.
- The existing tests are in `web/bridge/factory_nothing_to_repair_test.go`:
  `TestFactoryRoundWithNothingToRepairIsNotSent`, `TestFactoryFirstRoundIsSent`,
  `TestFactoryRoundWithACauseIsSent` and the empty-resume-park tests. Reuse
  their fixtures.

## Task 1: re-read the evidence before deciding

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_nothing_to_repair_test.go`

**Steps:**
1. Add
   `func factoryRepairlessNext(i FactoryItem, prev FactoryRound) (kind, role string, wait bool, ok bool)`.
   The cases, in this order:
   - the last PR's `HeadSHA` doesn't equal `prev.HeadSHA`: return `ok=false`.
     That isn't placeable here: either the head is unpublished, which
     `factory-unpublished-round` handles, or it diverged;
   - `factoryRoundCIState(i, prev) == "failed"`: return `ok=false`, and let
     the caller treat it as a CI repair. The failed check is a cause the round
     answers, so the round proceeds; see step 3;
   - CI state `pending` or "": return `wait=true, ok=true`, so there's no
     effect and the item waits on checks;
   - `prev.Review == nil` or the review's head isn't `prev.HeadSHA`: return
     the reviewer step the post-publish rule uses. Find it in the park case's
     post-publish branch, which spawns or resumes the reviewer; call the same
     helper rather than duplicating it;
   - review `complete` and `factoryRoundReviewClears(i, prev)` with CI
     `passed`: return `set_ready`;
   - otherwise `ok=false`.
2. In `deriveFactoryEffect`, replace the `factoryRoundRepairsNothing` branch:
   - if `factoryRepairlessNext` returns `ok`: when `wait`, set the state to
     `checking` and return with no effect, the way the post-publish CI wait
     returns (copy its return shape); otherwise set `kind`/`role` and continue
     to effect creation with `round = 0` for non-implement kinds, as the
     `set_ready` branch does;
   - if the CI state is `failed`: fall through and let the implement round open
     with the failed check as its cause. Add the cause to the round with the
     same helper `factoryRoundCausesOf` reads, so the prompt names the check;
   - otherwise raise `nothing_to_repair` with
     `factoryNothingToRepairDetail(i, prev, round)`: today's sentence plus
     "PR head <x>, round head <y>, checks <state>, review <outcome or none>".
3. Keep `factoryNothingToRepairReason` as a wrapper for the timeline, or
   remove it if nothing else calls it.

**Tests** (in `factory_nothing_to_repair_test.go`):
- `TestRepairlessRoundWaitsOnPendingChecks`
- `TestRepairlessRoundSpawnsReviewerWhenUnreviewed`
- `TestRepairlessRoundSetsReadyWhenClean`
- `TestRepairlessRoundWithFailedCheckRepairs`
- `TestRepairlessRoundDivergedHeadStillAsks`: the message names both heads.
- Update `TestFactoryRoundWithNothingToRepairIsNotSent` if its fixture now
  derives a step. Keep a variant where the heads diverge, so that it still
  asks.

**Verify:** `go test ./web/bridge -run 'NothingToRepair|RepairlessRound|RoundWithACause|FirstRoundIsSent|EmptyResumePark' -count=1`
passes.

## Task 2: "check again" clears it

**Files:**
- `web/bridge/factory_recovery.go` (`reconcile`) or
  `factory_controller.go` (`command`)
- `web/bridge/factory_nothing_to_repair_test.go`

**Steps:**
1. In the reconcile path, when the item's decision kind is
   `nothing_to_repair` and no effect is dispatched or uncertain, clear the
   decision with `internalUpdate(item, "nothing_to_repair_rechecked", …)`.
   Record a history event `nothing_to_repair_rechecked`, put the state back to
   the one its last effect runs in (`factoryStateAfterRecovery`), and `Wake()`
   the scheduler, so the next pass re-derives through Task 1.

**Tests:** `TestReconcileClearsNothingToRepair`: after the reconcile and one
derivation, the item has a step or a wait, not the decision.

**Verify:** `go test ./web/bridge -run 'ReconcileClearsNothingToRepair' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
