# A pull request answers for the defects it introduces: implementation plan

**Goal.** A repeat review sends an item back for a defect its own change introduced,
and the Studio can show a hold the factory owns.

**Spec.** `docs/factory-own-defects/feature-spec.md`, decisions D1 to D6.

**Base.** `main` at `4adc64078`.

**Non-goals.** No change to `factoryFindingSendsBack`'s behaviour, to the report's
shape, to the range a review reads, or to the first review of an approval.

**Assumption.** The item "Factory review reads the item's own change" also edits
`web/bridge/factory_prompts.go`. It adds a section of its own and does not touch
`factoryRepairReviewSection`, so either may merge first.

## Contracts

No function, type or signature is added. The changed texts are given in full in the
tasks, because the text is the contract.

## Task 1: The reviewer's rule

**Goal.** A repeat review's prompt says which should-fix findings are outside the
repair, and which are not.

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`.

**Steps.**

1. In `factoryRepairReviewSection`, replace the `WriteString` that starts "A finding
   in code the repair did not touch is outside the repair" with these three:

   ```go
   b.WriteString("A defect the item's change introduced is never outside the repair, even when this repair did not touch it: report it without outsideRepair, and say in its body that this change introduced it. A defect is wrong behaviour: a crash, a wrong result, lost data, or a broken promise of the plan or the spec.\n")
   b.WriteString("Any other finding in code the repair did not touch is outside the repair: report it with outsideRepair, and say in its body that it is outside the repair. That covers a problem that was there before the item's change, and a remark on structure, naming, wording or test coverage.\n")
   b.WriteString("A should-fix finding outside the repair goes to the project backlog and does not send the change back; a blocking finding always sends it back.\n")
   ```

   The sentence before it, which limits the review to the repair's own range, stays.
2. In the doc comments of `factoryFindingSendsBack`, `factoryRoundReviewSendsBack`
   (`web/bridge/factory_controller.go`) and the `review` branch of
   `CompleteFactoryEffect` that mentions the label, say that a defect the item's
   change introduced is not outside the repair. No code changes there.
3. Tests: add the first new sentence, up to "even when this repair did not touch it",
   to the wanted strings of the test that already wants "report it with
   outsideRepair" for a third review, and to both severities in
   `TestFactoryRepairReviewChecksTheRepair`. The strings already wanted stay true.
   Add `TestFactoryFirstReviewHasNoOutsideRepairRule`: a first review's prompt
   contains neither "outsideRepair, and say" nor "is never outside the repair".

**Verify.** `go test ./web/bridge/ -run 'RepairReview|FirstReview|RepeatReview|Prompt'`

## Task 2: The report copies the reviewer's answer

**Goal.** Turning a review into a report keeps the reviewer's own label.

**Files.** `internal/agent/report_synth.go`, `internal/agent/report_synth_test.go`.

**Steps.**

1. In `synthesizeSystemPrompt`, replace the reviewer rule that starts "- A finding the
   reviewer reports in code the repair did not touch" with this line:

   ```text
   - Set outsideRepair true only for a finding the reviewer says is outside the repair or was there before this change. Leave it false for a finding the reviewer says this change introduced, for one inside the repair's changes, on a first review, and when the reviewer does not say.
   ```

2. Test: `TestReviewerReportRuleCopiesTheOutsideRepairLabel` checks that
   `synthesizeSystemPrompt(acpwire.SynthesizeRoleReviewer)` contains "Set
   outsideRepair true only for a finding the reviewer says is outside the repair" and
   "when the reviewer does not say", and no longer contains "in code the repair did
   not touch is marked".

**Verify.** `go test ./internal/agent/ -run 'Synth|ReviewerReport'`

## Task 3: The contract's comment

**Goal.** The field's description matches the rule.

**Files.** `web/bridge/contract/factory.go`, `app/lib/src/client/contract.g.dart`.

**Steps.**

1. Replace the first sentence of the comment on `ReviewFinding.OutsideRepair` with:
   "OutsideRepair marks a finding in code the repair did not touch, on a review after
   the first (design D5), unless it is a defect the item's own change introduced." The
   rest of the comment stays.
2. Regenerate the Dart types with the command below. Do not edit them by hand.

**Verify.**
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, then
`go test ./web/bridge/contract/...`

## Task 4: The Studio names the factory

**Goal.** A hold the factory owns can be shown.

**Files.** `app/lib/src/model/factory_hold.dart`,
`app/test/model/factory_hold_test.dart`.

**Steps.**

1. In `holderWords`, directly after the line for `'owner'`, return `'the factory'`
   when `owner.kind` is `'factory'`. It must come before the line that reads
   `owner.name!`.
2. Test: "a hold the factory owns names the factory", using the file's `_hold` with
   `kind: 'factory', name: null`: `holderWords` of the item's hold is `the factory`,
   `_view(...)` has `holder` `the factory` and `unnamed` false for an unidentified
   caller, and the work row made with `_order` has the line "Held by the factory:
   finishing by hand".

**Verify.** `cd app && flutter test test/model/factory_hold_test.dart`

## Task 5: The convergence design says so

**Goal.** The design the rule came from is current.

**Files.** `docs/studio-fleet-factory/factory-convergence-design.md`.

**Steps.** In the bullet that starts "A new finding outside the repair's changes is at
most a nit", add: "A defect the item's own change introduced is not outside the repair,
whichever round finds it (`docs/factory-own-defects/feature-spec.md`)."

**Verify.** `git diff --check`

## Final verification

- `gofmt -l internal web` prints nothing, and `go vet ./...` is clean.
- `CGO_ENABLED=1 go build ./cmd/marshal && go build ./cmd/webbridge`
- `scripts/test.sh`
- `cd app && flutter analyze && flutter test`

**Integration.** Only prompts, comments and one Studio string change. A review already
running keeps the prompt it was given.
