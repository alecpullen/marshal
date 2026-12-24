# One fresh run, then a repair: implementation plan

**Goal.** A check that fails again after its fresh run is repaired, also when the target branch moved in the meantime.

**Spec.** `docs/factory-fresh-run-once/feature-spec.md` (N1 to N5).

**Base commit.** `eccc04bc9` on `main`.

**Non-goals.** Changing how a fresh run is made, the in-place re-run, the wait on a failure the target shares, or any
Studio screen.

**Assumptions.**

- `factoryRoundConfirmFailedCI` in `web/bridge/factory_controller.go` answers `freshrun` whenever `factoryCheckStale` says
  the failed run merged another target than the newest one read.
- A fresh run that pushed a head completes through `factoryRoundHeadsMoved`, which clears the round's `Reruns`. Nothing
  then remembers that the check had failed before.
- `factoryRoundChecksStale` decides whether the repair is worded as a merge and is free, and whether a round without
  progress stops the item.
- `FactoryRound` is a contract type and is stored in the journal, so a new field needs the generated Dart and the pinned
  map, and an older record without it must read as before.

## Contracts

```go
// web/bridge/contract/factory.go, in FactoryRound

	// FreshRuns are the checks this round already asked a fresh run for. The
	// same check failing again is the work's own failure, however far the
	// target branch has moved since.
	FreshRuns []FactoryCheckKey `json:"freshRuns,omitempty"`
```

```go
// web/bridge/factory_controller.go

// factoryRoundHadFreshRun reports whether the round already asked for a fresh
// run for the check, so a failure of it is never put down to an older target
// again.
func factoryRoundHadFreshRun(r FactoryRound, key FactoryCheckKey) bool
```

## Task 1 — The round remembers its fresh runs

**Goal.** N1 to N5.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart`, `web/bridge/factory_controller.go`, `web/bridge/factory_ci_fresh_test.go`.

**Steps.**

1. Add the field. Regenerate the Dart with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and add the field to the pinned map in
   `factory_tags_test.go`. The app needs no other change: nothing shows this field.
2. When a `freshrun` effect completes with a new head, add the key of every check that was failing on the old head to
   `FreshRuns`, each once. Read them before `factoryRoundHeadsMoved` clears the checks. Every failed check is added, not
   only the stale ones, because one fresh run tests them all.
3. In `factoryRoundConfirmFailedCI`, leave a check with `factoryRoundHadFreshRun` out of the test that makes `fresh` true.
   Such a check still goes through the comparison with the target's failures above it and the in-place re-run below it.
   When another failed check still needs a fresh run, that one is asked for and serves them all.
4. In `factoryRoundChecksStale`, a failed check that had its fresh run makes the answer false, so the repair is a `ci`
   repair, spends the allowance, and is worded as one by `factory_prompts.go`.
5. Keep the field when the factory itself moves the head within the round, by an update, a restack or a fresh run. Clear it
   where the round takes a head the factory did not make. A new round has none.
6. Add one history entry when a fresh run did not help, of kind `ci_fresh_failed`, once for each head: `the check <name>
   failed again after a fresh run on <short target>; it is repaired`. Check that whatever words the timeline and the
   overview give to history kinds take an unknown kind without failing, and give it words where they list them.

**Tests.** In `factory_ci_fresh_test.go`, driving `AdvanceFactory` and `CompleteFactoryEffect` as the tests there do:

- `TestFactoryFreshRunIsAskedOncePerCheck`: the check fails on an older target, gets its fresh run, and fails again while
  the target has moved once more. The next step is a re-run in place, and after that fails too, a repair. No second
  `freshrun` is derived.
- `TestFactoryFreshRunFailureWithoutAReRunIsRepaired`: the same on a forge with no in-place re-run.
- `TestFactoryRepairAfterAFreshRunIsACIRepair`: the round's causes hold `ci` and not `conflict`, and it spends the allowance.
- `TestFactoryFreshRunFailureTheTargetSharesStillWaits`.
- `TestFactoryAnotherCheckMayAskForItsOwnFreshRun`.
- `TestFactoryNewRoundMayAskForAFreshRunAgain`, and `TestFactoryForeignHeadForgetsFreshRuns`.
- `TestFactoryFreshRunsSurviveAnUpdateAndAReopenedStore`.
- `TestFactoryTargetMovingEveryRunStillReachesARepair`: move the target before each of five passes, and expect one
  `freshrun` in all.
- The existing tests in the file pass unchanged.

**Verify.** `go test ./web/bridge/...`, and the Dart contract currency test. Then the app's analyzer.

**Commit.** `Factory: a check that fails again after a fresh run is repaired`, ending with the line `Plan-step: 1`.

## Final verification

- `gofmt -l web` prints nothing, and `go vet ./web/...` passes.
- `scripts/test.sh` passes for the changed packages.

**Integration note.** Stands alone.
