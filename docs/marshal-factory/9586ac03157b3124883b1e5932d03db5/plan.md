# The forge catches up — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-forge-catches-up`
**Needs** None.
**Base commit:** `main` at `bff4a4a6192a2803f63dc7d12581b0774e758435`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

A read that has not caught up with the factory's own push is waited out, not reported as someone else's change
(spec D1–D6).

## Non-goals

*Adopt*, *Reconcile*, *Retry*, forward-head adoption, moved-base rules, and any wire or Studio change.

## Assumptions (verified at the base)

- `(*factoryEffects).Observe` in `web/bridge/factory_effects.go` sets `o.RemoteHead` from `ls-remote` and then
  `o.PR` from `forge.GetFactoryPR`.
- `advanceFactory` in `web/bridge/factory_controller.go` compares them inside
  `if len(i.PRs) > 0 && observed.PR != nil`. In order, it handles `observed.Error`, `factoryRepairBaseUnrecorded`,
  `factoryPRBaseAdvanced`, `observed.BaseUnproven` and `factoryPRHeadAdvanced`, and then computes `moved` and
  runs the ownership check with `factoryPRMatches`.
- That check raises `factoryDecision(&i, "conflict", "PR identity, branch, base, or remote head changed outside
  factory ownership", now)`. For a ready item it calls `factoryDeriveOwnershipDraft` instead.
- `factoryBaseUnprovenSince` and `factoryBaseProofPatience` in the same file are the pattern to follow: one
  journalled event, a bounded wait, and `return i, nil, nil` meanwhile.
- A completed step journals `FactoryEvent{Kind: "effect_completed", Message: <effect kind>}`.
- Tests in `web/bridge/factory_head_adopt_test.go` match on `changed outside factory ownership`.
- `web/` is standard library only.

## Contracts

In `web/bridge/factory_controller.go`:

```go
// factoryForgeLagPatience is how long the item waits for the forge's two reads
// of its delivery branch to agree before the difference stops it (spec D3).
const factoryForgeLagPatience = 10 * time.Minute

// factoryOwnPushSettle is how long after the item's own publish or restack two
// agreeing reads of another head may still be the forge catching up (spec D2).
const factoryOwnPushSettle = 2 * time.Minute

// factoryForgeBehind reports whether the heads the forge reports can be its own
// record catching up with the factory's push: the pull request is otherwise the
// item's own and open, and either exactly one of the two reads shows the
// recorded head, or both show the same other head within factoryOwnPushSettle
// of the item's own push (spec D1, D2, D4). An unread remote head answers false.
func factoryForgeBehind(i FactoryItem, o FactoryObservation, now time.Time) bool

// factoryForgeBehindSince answers when the present wait began, and whether the
// item is waiting at all. A later completed publish or restack, a conflict or an
// adopted head ends a wait, so an older one never counts against a newer.
func factoryForgeBehindSince(i FactoryItem) (time.Time, bool)

// factoryOwnershipDifference says what differs between the pull request the
// journal recorded and the one observed, for the conflict's reason (spec D6).
func factoryOwnershipDifference(i FactoryItem, o FactoryObservation) string
```

The new history event is `pr_head_unsettled`.

## Task 1: wait for the forge to agree

**Goal:** a stale read of either kind waits, within its limits.

**Files:** `web/bridge/factory_controller.go`, new `web/bridge/factory_forge_behind_test.go`.

**Steps:**
1. Add the constants, `factoryForgeBehind` and `factoryForgeBehindSince`. Use `factoryPRMatches` and
   `State == "open"` for D4. For D2, find the newest `effect_completed` event whose message is `publish` or
   `restack`.
2. In `advanceFactory`, straight after the `factoryPRHeadAdvanced` block and before `moved`, call it. When it
   holds and no wait is open, append `pr_head_unsettled` with the message
   `delivery PR #N reports head A and its branch stands on B, while the factory recorded C; waiting for the forge
   to agree`, using `factorySeedShortSHA`, and return `i, nil, nil`. When a wait is open and
   `now.Sub(since) <= factoryForgeLagPatience`, return `i, nil, nil` with nothing appended.
3. Past the patience, fall through to the ownership check as it stands.
4. Run the package. Where an existing test expects an immediate conflict from a split head, keep the test and
   move its clock past the patience, or make both reads show the foreign head, whichever its name describes.
   Do not weaken a test about a retarget, another pull request or a closed one.

**Tests** in `web/bridge/factory_forge_behind_test.go`, on `newRepairDriver` as `factory_head_adopt_test.go` uses:
- `TestStalePullRequestReadWaits`: the branch shows the recorded head and the pull request an older one. No
  decision, no effect, one `pr_head_unsettled` event.
- `TestStaleBranchReadWaits`: the reverse, with the same result.
- `TestForgeWaitIsJournalledOnce`: three passes leave one event.
- `TestForgeWaitEndsWhenTheReadsAgree`: the next pass shows the recorded head in both. The item carries on, with
  no decision and no new round.
- `TestForgeWaitStopsAfterItsPatience`: eleven minutes later the split remains, and the decision is `conflict`.
- `TestBothReadsBehindAfterOwnPushWait`: both show the previous head thirty seconds after a completed `publish`.
  No decision.
- `TestBothReadsChangedLongAfterAPushStop`: the same three minutes after it. The decision is `conflict`.
- `TestRetargetStopsAtOnceDuringASplitRead`: a split head and another `BaseRef`. The decision is `conflict`.
- `TestReadyItemStaysReadyDuringASplitRead`: a ready item derives no `set_draft`.

**Verify:** `scripts/test.sh quick ./web/bridge -run 'Forge|Stale|BothReads|Retarget|ReadyItem|Adopt|Ownership'`

**Commit:** `factory: wait for the forge to show the factory's own push` with `Plan-step: 1`.

## Task 2: say what differed

**Goal:** a real ownership stop names the difference.

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_forge_behind_test.go`.

**Steps:**
1. Add `factoryOwnershipDifference`. List only what differs, joined with `; `: `the pull request is #N, not #M`,
   `its branch is X, not Y`, `it merges into X, not Y`, `it is closed`, `its base is A, recorded B`,
   `its head is A, recorded B`, `the branch stands on A`. Shorten commits with `factorySeedShortSHA`.
2. In the ownership check in `advanceFactory`, append `: ` and that text to the existing sentence when it is not
   empty. Keep the sentence itself unchanged. The other place that raises the same sentence, after a ready item's
   draft, has no observation to compare and stays as it is.

**Tests** in `web/bridge/factory_forge_behind_test.go`:
- `TestOwnershipStopNamesTheHead`: a foreign head in both reads. The reason contains
  `changed outside factory ownership` and `its head is`.
- `TestOwnershipStopNamesTheTarget`: another `BaseRef`. The reason contains `it merges into`.

**Verify:** `scripts/test.sh quick ./web/bridge`

**Commit:** `factory: an ownership stop names what changed` with `Plan-step: 2`.

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
scripts/test.sh quick ./web/bridge
```

## Integration note

No wire type, route or Studio change. Items already stopped this way are cleared with *Retry*, as today.
