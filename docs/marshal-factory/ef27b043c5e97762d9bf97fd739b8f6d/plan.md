# A review is not repeated for patches it already read: plan

**Goal:** an item whose own patches did not change keeps its review through every move of its branch, and a review that sent it back goes to the implementer instead of being bought again.
**Spec:** `docs/factory-carried-reviews/feature-spec.md`
**Factory key:** `factory-carried-reviews`
**Needs:** none
**Base commit:** `8dba4d0a2b0251ce290d77b58585ef1332dce16a`
**Non-goals:** a move that changes the item's patches is still reviewed again; no contract field, setting or screen.

**Assumptions, verified at the base:**

- `FactoryRound.CarriedReviewFrom` names the head a carried review read. `factoryRoundReviewCovers` accepts a carried review only when `r.Review.HeadSHA == r.CarriedReviewFrom`. Both places that set it (`factoryRoundHeadsMoved` and the `"restack"` case of `completeFactoryEffectWithView`, both in `web/bridge/factory_controller.go`) write `outcome.Report.HeadSHA`, which is the head just before the move. After a second move that is no longer the head the review read.
- `freshRun` in `web/bridge/factory_effects.go` returns a report only for the empty commit it pushes on a forge that offers no fresh run. For a forge that merges the target (`FreshFactoryCheck`), it returns the new head with no report.
- When the merge appears after the 20-second wait, the outcome is `FreshRunPending`, and the head arrives through `factoryPRHeadAdvanced` and `factoryAdoptForwardHead` in `deriveFactoryEffect`. `factoryRoundAdoptsHead` clears `CarriedReviewFrom` there.
- After a `freshrun` effect the derivation takes the same branch as after a reviewer's park, so a carried review is enough there: a clean one goes to `set_ready`, one with faults goes to the implementer. After a restack the last effect is the implementer's park, and that branch starts a reviewer whenever the review does not clear.
- The code in Task 1 was applied to the base as written, and every existing `web/bridge` test that passes at the base passed with it.

Commit each task with the subject `factory-carried-reviews: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_controller.go

// factoryRoundCarryReview carries the review before described onto r, the same
// round standing on a new head whose own patches are unchanged. The review keeps
// naming the head it read, however many moves carried it, and an acceptance that
// applied before the move is carried with it. A review that did not describe the
// round's old head is not carried.
func factoryRoundCarryReview(i FactoryItem, r *FactoryRound, before FactoryRound)

// factoryRoundRepairOwed reports whether the round's review describes the head
// the round stands on and sends it back: the next step is the implementer's
// repair, and another review of the same patches would only find it again.
func factoryRoundRepairOwed(i FactoryItem, r FactoryRound) bool

// web/bridge/factory_git.go

// MergedTarget reports whether newHead is nothing but a clean merge of branch
// into oldHead: two parents, oldHead first, the second on branch, and the tree
// git makes by merging the two without conflicts. A git failure answers false.
func (g *factoryGit) MergedTarget(ctx context.Context, item FactoryItem, oldHead, newHead, branch string) bool

// web/bridge/factory_effects.go, a field of factoryEffects beside freshTree

	// mergedTarget answers whether a new head is only a clean merge of the
	// item's target into the old one. Nil uses git's MergedTarget.
	mergedTarget func(ctx context.Context, item FactoryItem, oldHead, newHead string) bool

// web/bridge/factory_types.go, a field of FactoryObservation after HeadAdvance

	// HeadMergedTarget is set with HeadAdvance when git also proved the new head
	// is only a clean merge of the target branch into the recorded one, so the
	// review of the recorded head describes it. It is bridge-internal and never
	// serialized.
	HeadMergedTarget bool `json:"-"`
```

## Task 1: Carry a review through every unchanged move, and repair its faults

**Goal:** R1, R2 and R3.
**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_carried_review_test.go` (new).

**Steps:**

1. Add both functions before the comment of `factoryRoundReviewOfAnOlderHead`:

```go
func factoryRoundCarryReview(i FactoryItem, r *FactoryRound, before FactoryRound) {
	rev := before.Review
	if rev == nil || rev.HeadSHA == "" || rev.HeadSHA != before.HeadSHA && rev.HeadSHA != before.CarriedReviewFrom {
		return
	}
	r.CarriedReviewFrom = rev.HeadSHA
	if factoryRoundAcceptanceApplies(i, before) {
		a := *before.Acceptance
		a.HeadSHA = rev.HeadSHA
		r.Acceptance = &a
	}
}

func factoryRoundRepairOwed(i FactoryItem, r FactoryRound) bool {
	return factoryRoundReviewCovers(i, r) && !factoryRoundReviewClears(i, r)
}
```

2. In `factoryRoundHeadsMoved` and in the `"restack"` case of `completeFactoryEffectWithView`, copy the round into `before := *r` on the line after `r` is taken, before any field changes. Replace the assignment of `outcome.Report.HeadSHA` to `CarriedReviewFrom` with a call to `factoryRoundCarryReview`, under the condition `outcome.Report != nil && outcome.Report.HeadSHA != ""`. Leave the acceptance check that follows each of them where it is.
3. In `deriveFactoryEffect`, in the branch for a parked implementer, case `"passed", "failed"`: directly before `if ciState == "failed" {` that starts the target wait, add:

```go
					if conflictTarget == "" && factoryRoundRepairOwed(i, *r) {
						// The review carried onto this head sends it back: one
						// repair answers its findings and any failed check, and
						// no reviewer reads the same patches again.
						kind = "resume"
						role = "implementer"
						break
					}
```

4. In the same branch's `"waiting"` case, and in the `"waiting"` case of the branch that reads the checks after an adopted head's draft, change `if factoryReviewCarried(i) {` to `if factoryReviewCarried(i) || factoryRoundRepairOwed(i, *r) {`.
5. In that adopted-head branch's `"passed", "failed"` case, before `kind, role = "spawn", "reviewer"`, set `kind, role = "resume", "implementer"` and break when `factoryRoundRepairOwed(i, *r)`.

**Tests** in `factory_carried_review_test.go`, built on `parkedDeliveryItem`, `reviewParked` and `ciObservation`:

- `TestReviewSurvivesTwoUnchangedMoves`: two calls of `factoryRoundHeadsMoved`, each with a report naming the head before it, leave `factoryRoundReviewed` true and `CarriedReviewFrom` equal to the review's head.
- `TestReviewIsLostWhenOneMoveChangedThePatches`: an unchanged move after a move with no report leaves `factoryRoundReviewCovers` false.
- `TestAcceptanceSurvivesTwoUnchangedMoves`: a `should-fix` finding accepted after the first move still applies after the second.
- `TestCarriedReviewWithFaultsGoesToTheImplementer`: an item whose last effect is the implementer's park, with a carried review that has a `should-fix` finding, derives `resume` for the implementer when the checks pass, and also when they fail.
- `TestCarriedReviewWithFaultsWaitsForChecks`: the same item with its check still running derives no effect and stays in `checking`.

**Verify:** `go test ./web/bridge -run 'Carried|Carries|Acceptance|OlderHead|Restack|FreshCommit|UnchangedMove|ChangedThePatches'`

## Task 2: Prove that a head is only a clean merge

**Goal:** the git answer R4, R5 and R6 rest on.
**Files:** `web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`.

**Steps:**

1. Add `MergedTarget` after `HeadDescent`. Take the repository, credential and mirror the way `BaseDescent` does, and refuse both heads that do not match `factoryCommitPattern` and an empty branch.
2. When either commit is missing from the mirror, fetch the item's branch once by name, as `TreeOf` does. Fetch `branch` the same way before reading it, so the target commit the forge just merged is on it.
3. Read the parents with `rev-list --parents -n 1`. Require exactly two, with `oldHead` first.
4. Require `merge-base --is-ancestor` of the second parent and `refs/heads/<branch>` to succeed.
5. Run `merge-tree --write-tree` on `oldHead` and the second parent. It exits 1 on a conflict, which answers false. Compare the first line of its output with the tree of `newHead`.

**Tests** in `factory_git_test.go`, on `freshCommitFixture`, each making its commit in the work clone and pushing it:

- `TestMergedTargetAcceptsACleanMerge`: the target gains a commit and is merged into the item's branch with `--no-ff`; the answer is true.
- `TestMergedTargetRefusesAnEditedMerge`: the same merge amended with one more changed line answers false.
- `TestMergedTargetRefusesAPushedCommit`: an ordinary commit on top of the old head answers false.
- `TestMergedTargetRefusesAnotherBranch`: a merge of a branch that is not on the target answers false.

**Verify:** `go test ./web/bridge -run 'MergedTarget|FreshCommit'`

## Task 3: Carry the review across the factory's fresh run

**Goal:** R4.
**Files:** `web/bridge/factory_effects.go`, `web/bridge/factory_ci_fresh_test.go`.

**Steps:**

1. Add the `mergedTarget` field, and a method `headMergedTarget(ctx, item, oldHead, newHead)` that calls the field when it is set, answers false when `f.git` is nil, and otherwise calls `f.git.MergedTarget` with `factoryPRBase(item)`.
2. In `freshRun`, after `out.TreeSHA = tree`, when `factoryRoundReviewCovers(item, r)`, `r.Review != nil` and `headMergedTarget(ctx, item, r.HeadSHA, run.HeadSHA)` are all true, set `out.Report` to the same shape the empty commit's branch above it returns, with the summary `the fresh run merged the target branch without changing the item's own patches`.

**Tests** in `factory_ci_fresh_test.go`, with `freshForge` and the `freshTree` and `mergedTarget` fields:

- `TestFactoryFreshRunCarriesTheReview`: with `mergedTarget` true, completing the effect leaves the round reviewed, and passing checks derive `set_ready`.
- `TestFactoryFreshRunWithFaultsGoesToTheImplementer`: the same with a `should-fix` finding derives `resume` for the implementer.
- `TestFactoryFreshRunNotProvenIsReviewed`: with `mergedTarget` false the outcome has no report, and passing checks derive a reviewer.

**Verify:** `go test ./web/bridge -run 'Fresh'`

## Task 4: Carry the review when the merge arrives late

**Goal:** R5 and R6.
**Files:** `web/bridge/factory_types.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_head_adopt_ready_test.go`.

**Steps:**

1. Add `HeadMergedTarget` to `FactoryObservation`.
2. In `Observe`, directly after `o.HeadAdvance` is set and when it is not nil, set `o.HeadMergedTarget` from `headMergedTarget` with the advance's `From` and `To`.
3. In `deriveFactoryEffect`, where `factoryPRHeadAdvanced(i, observed)` leads to `factoryAdoptForwardHead`: when the item has a round, copy the newest round before the call. After the call, when `observed.HeadMergedTarget` is true, call `factoryRoundCarryReview(i, &i.Rounds[len(i.Rounds)-1], before)`. Leave `factoryAdoptForwardHead`, a person's `adopt_head` and the release of a hold as they are: they carry nothing.

**Tests** in `factory_head_adopt_ready_test.go`, with `adoptReadyDriver` and `forwardHead`:

- `TestFactoryAdoptedTargetMergeKeepsItsReview`: with `HeadMergedTarget` true and passing checks, no reviewer is started and the item reaches `set_ready`.
- `TestFactoryAdoptedTargetMergeAfterACarriedReviewKeepsIt`: the same when the round already stood on a carried review.
- `TestFactoryAdoptedPushIsStillReviewed`: with `HeadMergedTarget` false, a reviewer is started on the adopted head.

`TestFactoryAdoptedHeadWithACarriedReviewIsReviewedAgain` and `TestReviewOfAnOlderHeadDoesNotClearTheNewHead` must pass unchanged.

**Verify:** `go test ./web/bridge -run 'Adopt|OlderHead|LateFreshHead'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/bridge/...
```

**Integration note:** the change is confined to the bridge. It applies to items already running: a round that lost its review before this lands is reviewed once more, and keeps that review afterwards.
