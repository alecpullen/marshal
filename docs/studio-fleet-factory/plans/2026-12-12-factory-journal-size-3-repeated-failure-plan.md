# Factory journal size 3: a failure that repeats stops for a person

Factory: `key: factory-journal-size-3`, `needs: []`, `notAlongside: []`.

When the factory is about to send an item the same kind of step that just
failed three times in a row with the same error, it raises a
`repeated_failure` decision instead. A future loop like legibility 4's 707
rebases then stops at three.

- **Design:** [factory-journal-size-design.md](../factory-journal-size-design.md), J3.
- **Authored against:** `main` at `f26ea6d2c`.
- **Executed as:** one commit per task, `factory-journal-size-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The loop.** On 11 December, item `aa563967…` completed 707 `restack`
   effects between 10:36 and 12:02 UTC, each with the error "rebasing onto
   `<sha>` conflicts in …". Its history holds 711 `restack_conflict` events.
2. **Why it never asked.** `CompleteFactoryEffect`
   (`web/bridge/factory_controller.go:1627`) raises a decision for an errored
   outcome, except for a rebase git could not apply: that path records
   `restack_conflict` and returns with no decision (around lines 1657–1683),
   by design, so the implementer resolves it. The derivation then sent the
   restack again. `f363ebd75` fixed that path. Nothing general stops another.
3. **Where steps are chosen.** `AdvanceFactory` (`factory_controller.go:475`)
   returns the next effect for an item, or none.
4. **Decisions.** `factoryDecision` raises one. `contract.FactoryDecision`
   (`web/bridge/contract/factory.go:494`) carries a kind, question and
   reason. The Studio words a decision by kind in
   `app/lib/src/model/work_item_model.dart` (around lines 493 and 707).

## Decisions

1. **The rule.** In `AdvanceFactory`, before returning a new effect, the
   factory counts the item's last completed effects. It raises a
   `repeated_failure` decision instead of returning the effect when all of
   these hold:
   - the last three have the same kind as the new effect;
   - all three have an error;
   - their errors match once masked.
2. **Masking.** Hexadecimal runs of seven or more characters and decimal
   numbers are replaced with placeholders before comparing. The rebase
   errors above then match. Two failures that differ only in a commit ID
   count as the same failure.
3. **The decision.**
   - **Reason:** the step's kind, the count, and the last error as it was.
   - **Question:** "This step has failed the same way three times. Retry it,
     or stop the item?"
   - **Retry** sends the step again and resets the count, which starts from
     the retry. **Stop** stops the item.
   - No other command changes.
4. **Scope.** The rule applies to every effect kind. A path that already
   raises a decision on failure never reaches three in a row, so it is
   unchanged.
5. **The Studio and the manager.**
   - The Studio's decision words gain `repeated_failure`: title "Failing
     repeatedly", with the reason as the body.
   - `factory_get` and the manager tools show the decision as they show any
     other.

## Non-goals

- Backing off between retries. The rule stops, it does not slow down.
- Changing the rebase conflict path, which `f363ebd75` already changed.

## Contracts

- Decision kind `repeated_failure`. If `web/bridge/contract` lists decision
  kinds, add it there and regenerate the Dart contract.
- `web/bridge`: `factoryRepeatedFailure(item FactoryItem, next FactoryEffect)
  (count int, ok bool)`; `factoryMaskError(string) string`.

## Tasks

1. **Masking and the count.**
   - Tests: `TestMaskErrorMatchesRebaseErrorsWithDifferentShas`,
     `TestMaskErrorKeepsDifferentPaths`,
     `TestRepeatedFailureNeedsThreeInARow`,
     `TestASuccessBetweenFailuresResetsTheCount`,
     `TestDifferentKindsDoNotCount`.
2. **The decision in `AdvanceFactory`.**
   - Tests: `TestThirdIdenticalRestackFailureRaisesRepeatedFailure` (a scripted
     item reproducing Finding 1), `TestRetryOfRepeatedFailureSendsTheStepAgain`,
     `TestStopOfRepeatedFailureStopsTheItem`,
     `TestPathsThatAlreadyAskAreUnchanged`.
3. **The Studio.** Words for `repeated_failure`, with a widget test that the
   item's stop card shows the title and reason, and a fixture in
   `app/test/support/screens.dart`.
4. **Documentation.** Add the decision to the factory recovery spec
   (`docs/studio-fleet-factory/factory-recovery-routing-spec.md`) and mark J3
   done in `factory-journal-size-design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./web/...`, `gofmt -l web`,
`cd app && flutter test`, and the Dart contract currency test if the contract
changed.
