# A fresh run whose head arrives late: implementation plan

**Goal.** One fresh run for each failed check also holds on GitHub, where the new head appears after the request was
answered.

**Spec.** `docs/factory-fresh-run-once/feature-spec.md` (N6 and N7, with N1 to N5).

**Needs.** The item "Factory: one fresh run, then a repair", which adds `FreshRuns` to `FactoryRound`.

**Base commit.** `caf1a5493`, that item's branch.

**Non-goals.** Changing what an adopted head means for the review, the checks or the acceptance. The Studio.

**Assumptions.** Each was read in the code and in the journal of pull request 796.

- `FreshFactoryCheck` in `web/bridge/forge_github_factory.go` sends `update-branch` and reads the pull request once, straight
  after. GitHub answers 202 and pushes the merge later. A branch that already holds its target is answered with 422, which
  the function already reports as `ErrFactoryCheckFreshUnsupported`.
- An unchanged head therefore comes back as an empty `HeadSHA`, and `freshRun` in `web/bridge/factory_effects.go` records
  every failed check as skipped.
- Seconds later `factoryAdoptForwardHead` adopts the merge. It reaches `factoryRoundMovesTo`, which clears `Reruns` and
  `FreshRuns`, so the next failure asks for another fresh run.
- The journal of 796 shows it five times: `effect_completed freshrun` with an empty `headSha`, then `pr_head_adopted` 6 to
  18 seconds later.

## Contracts

```go
// web/bridge/factory_forge.go, in FactoryFreshRun

	// Pending says the forge accepted the request and has not shown the new
	// head yet. HeadSHA is empty then.
	Pending bool
```

```go
// web/bridge/contract/factory.go

// in FactoryOutcome, beside Reruns, which is not on the wire either:

	// FreshRunPending says a fresh run was accepted and its head has not
	// appeared yet.
	FreshRunPending bool `json:"-"`

// in FactoryRound:

	// FreshRunFrom is the head a fresh run was asked for while the head it
	// makes has not appeared. The head adopted in its place keeps FreshRuns.
	FreshRunFrom string `json:"freshRunFrom,omitempty"`
```

Check how `Reruns` survives in the journal with the tag `json:"-"`, and store `FreshRunPending` the same way. If the outcome
is written to the journal before it is applied, the flag must survive a restart between the two.

## Task 1 — A late head is a fresh run

**Files.** `web/bridge/factory_forge.go`, `web/bridge/forge_github_factory.go`, `web/bridge/factory_effects.go`,
`web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`,
`web/bridge/factory_controller.go`, `web/bridge/factory_adopt_head.go`, `web/bridge/factory_ci_fresh_test.go`.

**Steps.**

1. In `FreshFactoryCheck`, after an accepted request, read the pull request until its head moves: at once, then every two
   seconds, for at most 20 seconds, and stop when the context ends. Make the wait injectable, so tests take no time. Return
   the new head when it appears, and `Pending` when it does not. A failed read during the wait is not an error: the request
   was accepted, so answer `Pending`. Correct the comment that says an unchanged head means nothing was asked for.
2. In `freshRun`, a pending answer confirms the effect with `FreshRunPending` and no skipped re-runs. An answer with neither a
   head nor `Pending` stays skipped, for other forges.
3. When a `freshrun` effect completes, record the failed checks in `FreshRuns` in both cases. When it is pending, also set
   `FreshRunFrom` to the round's head. The item waits, and derives no second `freshrun`, re-run or repair for that head
   while `FreshRunFrom` equals it.
4. The wait must end. When the head has not moved for the item's checks-wait time after the effect completed, clear
   `FreshRunFrom` and go on as a failure that had its fresh run.
5. In `factoryRoundAdoptsHead`, when `FreshRunFrom` is the head being replaced, keep `FreshRuns` over
   `factoryRoundMovesTo`, and clear `FreshRunFrom`. In every other case both are cleared. This covers the adoption the
   factory makes itself and the one a person makes.
6. Clear `FreshRunFrom` in `factoryRoundHeadsMoved` too, and keep `FreshRuns` there.
7. Regenerate the Dart with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and update the
   pinned map. The app needs no other change.

**Tests.**

- `TestFactoryGitHubFreshRunWaitsForTheNewHead`: the pull request shows the old head twice and then the merge.
- `TestFactoryGitHubFreshRunAnswersPendingWhenTheHeadIsLate`. The existing test's case of an unchanged head after an
  accepted request changes to this answer.
- `TestFactoryPendingFreshRunIsNotSkipped`.
- `TestFactoryLateFreshHeadKeepsItsMemory`: the effect completes pending, the head is adopted, the check fails again on a
  target that moved once more, and no second `freshrun` is derived.
- `TestFactoryLateFreshHeadFiveTargets`: pull request 796 replayed through the real adoption, with the target moving before
  each pass. Expect one `freshrun`, then a repair.
- `TestFactoryPushAfterAFreshHeadStartsAgain`: the second adopted head has no memory.
- `TestFactoryPendingFreshRunSurvivesARestart`, with the store reopened between the effect and the adoption.
- `TestFactoryPendingFreshRunThatNeverComesIsRepaired`.

**Verify.** `go test ./web/bridge/...`, the Dart contract currency test, and the app's analyzer.

**Commit.** `Factory: a fresh run whose head arrives late is remembered`, ending with the line `Plan-step: 1`.

## Final verification

- `gofmt -l web` prints nothing, and `go vet ./web/...` passes.
- `scripts/test.sh` passes for the changed packages.

**Integration note.** Built on the item it needs, and merges after it.
