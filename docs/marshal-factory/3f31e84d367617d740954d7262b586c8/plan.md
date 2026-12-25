# A repair that changes nothing does not spend the item's rounds — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `1c7fc6a6c`. Line numbers are from that commit; find each anchor by name.

## Goal

After a repair round that leaves the tree unchanged while a check still fails, the
factory gets one more CI run (by an empty commit where the forge has no other
means), and stops with `no_progress` if a check fails again.

## Non-goals

No job log for Forgejo, no change to the round allowance, no change to the GitHub
adapter, no `web/bridge/contract` or Studio change.

## Assumptions

All in `web/bridge/`, which is standard library only.

- `factoryRoundConfirmFailedCI` (`factory_controller.go`, ~385) returns
  `(wait, step)`. In its `if fresh {` block, `!observed.CheckFreshRunnable` returns
  `factoryConfirmStepUnavailable`.
- A Gitea or Forgejo check has no `RunBase`, so `factoryCheckStale` is true for it
  and that block is reached. After `factoryRoundHadFreshRun` is true for every failed
  check, the block is skipped and the function returns
  `factoryConfirmStepUnavailable` further down, which sends the item back.
- `factoryNoProgressRepair` (~3902) is called once, in `deriveFactoryEffect` (~3359).
- `CompleteFactoryEffect`'s `case "freshrun"` (~4856) adds the failed checks to
  `FactoryRound.FreshRuns` and calls `factoryRoundHeadsMoved`, which sets
  `CarriedReviewFrom` from `outcome.Report.HeadSHA`, as a restack does.
- `factoryGit.pushRefAt` (`factory_git.go`, ~965) reads the remote head, refuses
  when it is not the expected one, pushes a local ref from the mirror and reads the
  remote back.
- `factoryGit.syncAdoptedHead` already fast-forwards the implementer's checkout onto
  a head the factory pushed.

## Contracts

New field on `FactoryObservation`, in `factory_types.go` after `CheckFreshRunnable`:

```go
	// CheckFreshCommit says the forge offers no fresh run and the factory can push an
	// empty commit to the item's branch to start one. It is bridge-internal and never
	// serialized.
	CheckFreshCommit bool `json:"-"`
```

New functions in `factory_controller.go`:

```go
// factoryRepairLeftTree reports whether the newest round is a repair of the round
// before it that left the tracked tree unchanged: both rounds stand under the current
// approval revision, the earlier one called for a repair, and their trees are equal
// and not empty.
func factoryRepairLeftTree(i FactoryItem) bool

// factoryNoProgressReason says why an unchanged repair stops the item. When the newest
// round's checks failed it names them, with the first link among them; otherwise it is
// "repair did not change the tracked tree".
func factoryNoProgressReason(i FactoryItem) string
```

New method in `factory_git.go`:

```go
// FreshCommit pushes one commit with head's own tree and head as its only parent to the
// item's branch, so the forge runs the checks again, and answers the new head and its
// tree. The commit's message ends with the line "Marshal-Effect: <effectID>". When the
// branch already stands on a commit whose parent is head and whose message has that
// line, nothing is pushed and that commit is the answer. A branch that stands anywhere
// else is refused and left as it is.
func (g *factoryGit) FreshCommit(ctx context.Context, item FactoryItem, head, effectID string) (newHead, tree string, err error)
```

New seam on `factoryEffects`, in `factory_effects.go` after `freshTree`:

```go
	// freshCommit pushes the empty commit that starts a fresh run on a forge that offers
	// none. Nil uses the home's own git; a test states the pushed head through this seam.
	freshCommit func(ctx context.Context, item FactoryItem, head, effectID string) (newHead, tree string, err error)
```

`factoryNoProgressRepair` keeps its signature. Its doc comment changes to: the newest
round left the tree unchanged as a repair (`factoryRepairLeftTree`), it still carries a
review that sends the item back or a failed check on its head, and no round grant has
arrived since it finished.

## Task 1: Stop when an unchanged repair still fails its checks

**Goal:** R3 and R5.

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_no_progress_repair_test.go`

**Steps**

1. Add `factoryRepairLeftTree` with the first five conditions of
   `factoryNoProgressRepair` (two rounds, both revisions current,
   `factoryRoundCalledForRepair(i, prior)`, tree not empty, trees equal).
2. Rewrite `factoryNoProgressRepair` as `factoryRepairLeftTree(i)`, and
   `factoryNoRoundGrantSince(i, prev.FinishedAt)`, and one of:
   - `prev.Review != nil && factoryRoundReviewSendsBack(i, prev)`;
   - `factoryRoundCIState(i, prev) == "failed" && !factoryRoundChecksStale(prev)`.
3. Add `factoryNoProgressReason`. For failed checks the text is
   `the repair changed no files and <names> still failed` followed by `: <link>` when a
   check has a URL. Use `factoryRoundFailedChecks` and `factoryRoundFailedCheckNames`.
4. Pass `factoryNoProgressReason(i)` to `factoryDecision` at the call in
   `deriveFactoryEffect`.

**Tests** (in `factory_no_progress_repair_test.go`)

- `TestFactoryUnchangedCIRepairStops`: rounds 1 and 2 share a tree and a head, both
  have the failed check, round 2's review has only a nit; the decision is
  `no_progress` and its reason contains the check's name and URL.
- `TestFactoryUnchangedCIRepairRunsAfterAGrant`: the same item with a retry that
  granted rounds after round 2 finished derives `implement` for round 3.
- `TestFactoryChangedCIRepairGoesOn`: the same item with a different tree in round 2
  derives `implement` for round 3.
- `TestFactoryUnchangedStaleCIRepairGoesOn`: round 2's failed check has a `RunBase`
  that differs from the round's `TargetHead`; no `no_progress` is raised.
- The existing `TestFactoryNoProgressOnlyWhenPriorCalledForRepair` and
  `TestFactoryNoProgressOnlyAfterABlockingReview` pass without edits to their
  assertions. Correct the second one's comment, which says only a review counts.

**Verify:** `go test ./web/bridge -run 'NoProgress|UnchangedCI|ChangedCIRepair|UnchangedStale|NothingToRepair'`

**Commit:** `factory: stop when an unchanged repair still fails its checks`, with `Plan-step: 1`

## Task 2: Push an empty commit to the item's branch

**Goal:** the git half of R1 and R4.

**Files:** `web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`

**Steps**

1. Add `FreshCommit`. Check `g`'s parts, the repository, the credential and `head`
   (`factoryCommitPattern`) as `TreeOf` does, and refresh the mirror with
   `EnsureMirrorCapped`.
2. Read the branch's remote head with `remoteHead`. If it is not `head`, fetch the
   branch into the mirror as `TreeOf` does, and compare its only parent and its
   message's `Marshal-Effect:` line. Both match: answer that commit and its tree.
   Otherwise return an error that names both short commits.
3. Make sure the mirror holds `head` (the same fetch), read `head^{tree}`, and make
   the commit with `git commit-tree <tree> -p <head> -m <message>` through
   `factoryGitArgs`, so it has the factory's identity. The message's subject is
   `Run the checks again`.
4. Push it with `pushRefAt`, giving the new commit's SHA as the ref, `head` as the
   expected remote and `lease` false.

**Tests** (in `factory_git_test.go`, on `factoryGitFixture`, whose bare repository is
the remote; push the item's branch there first)

- `TestFreshCommitMovesTheBranchWithTheSameTree`: the remote branch stands on the new
  head, whose tree equals the old head's and whose only parent is the old head.
- `TestFreshCommitIsNotPushedTwice`: a second call with the same effect ID answers the
  same head and the branch has one new commit.
- `TestFreshCommitRefusesAMovedBranch`: with someone else's commit on the branch, the
  call fails and the branch does not move.

**Verify:** `go test ./web/bridge -run FreshCommit`

**Commit:** `factory: start a CI run with an empty commit`, with `Plan-step: 2`

## Task 3: Ask for the run after an unchanged repair

**Goal:** R1, R2, R4 and R6.

**Files:** `web/bridge/factory_types.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_effects.go`, `web/bridge/factory_ci_fresh_test.go`

**Steps**

1. Add `CheckFreshCommit` to `FactoryObservation`. In `Observe`
   (`factory_effects.go`, ~537), set it when `FactoryCheckFreshRunnerFor` returns an
   error and either `f.freshCommit` or `f.git` is set.
2. In `factoryRoundConfirmFailedCI`, inside `if !observed.CheckFreshRunnable {` and
   before its return, return `false, "freshrun"` when `observed.CheckFreshCommit` and
   `factoryRepairLeftTree(*i)`. Do not call `factoryRoundChecksRunning` first: a push
   does not need the other jobs to finish, and some never do (R6).
3. In `freshRun`, when `FactoryCheckFreshRunnerFor` returns an error, keep the existing
   checks for a round, a pull request and a failed check, then call `freshCommit` (or
   `f.git.FreshCommit`) with the round's `HeadSHA` and `e.ID`. An error is
   `ErrFactoryUncertain`. With neither available, refuse as today.
4. Set the outcome's `HeadSHA` and `TreeSHA` from the answer, `BaseSHA` to the round's
   `BaseSHA`, and `Confirmed`. When `factoryRoundReviewCovers(item, r)`, set `Report` as
   the restack does (~1015), with `HeadSHA` set to `r.Review.HeadSHA`, so the review
   counts for the new head even if it had been carried once already.
5. In `CompleteFactoryEffect`'s `case "freshrun"`, compare `outcome.TreeSHA` with the
   round's tree before the call to `factoryRoundHeadsMoved`. When they are equal, the
   journal message is `the factory pushed an empty commit to run the checks again; the
   item waits on its checks`. Otherwise it stays as it is.

**Tests** (in `factory_ci_fresh_test.go`)

- `TestFactoryUnchangedRepairAsksForAFreshCommit`: a parked reviewer, two rounds with
  one tree, a failed check without `RunBase`, `CheckFreshRunnable` and
  `CheckReRunnable` false, `CheckFreshCommit` true; the pass derives `freshrun`.
- `TestFactoryFreshCommitDoesNotWaitForOtherChecks`: the same with another check
  `pending`; the pass still derives `freshrun`.
- `TestFactoryFirstCIFailureAsksForNoFreshCommit`: the same with one round; the pass
  resumes the implementer.
- `TestFactoryFreshCommitCarriesTheReview`: executing the effect with a `freshCommit`
  seam and completing it leaves the round on the new head with `FreshRuns` holding the
  check and `factoryRoundReviewed` true; with passing checks on that head the next pass
  derives `set_ready`.
- `TestFactoryFreshCommitFailingAgainStops`: after the same completion, the check fails
  on the new head; later passes derive no second `freshrun`, and the item reaches
  `no_progress` with no third round.
- `TestFactoryFreshCommitWithoutAReviewIsReviewed`: with no review on the round and
  passing checks on the new head, the next pass leads to a reviewer.
- `TestFactoryFreshRunEffectAsksForAFreshRunNotAReRun` and
  `TestFactoryStaleFailureWithoutAFreshRunGoesBack` pass unchanged.

**Verify:** `go test ./web/bridge -run 'Fresh|StaleFailure|ReRun|Rerun'`

**Commit:** `factory: run the checks once more after an unchanged repair`, with `Plan-step: 3`

## Final verification

```bash
gofmt -l web
go vet ./web/...
go test ./web/...
```

`gofmt` prints nothing, and `TestWebIsStdlibOnly` and `TestGiteaReportsReRunNotOffered`
pass unchanged: the Gitea forge still reports that it cannot re-run a check.

## Integration note

Items already stopped with "implementation round allowance exhausted" stay stopped. A
person's retry with more rounds gives them a new round, and these rules apply after it.
