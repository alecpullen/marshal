# A finding nobody mentioned is not a finding left unfixed: plan

**Goal:** a repeat review is asked about every earlier finding its report must answer, a finding it did not mention is recorded as unanswered rather than not fixed, and the reviewer is asked once more before a builder is sent.
**Spec:** `docs/factory-review-unanswered/feature-spec.md`
**Factory key:** `factory-review-unanswered`
**Needs:** none
**Base commit:** `aa7b774f028fa94ee58f5bac9971bfb38ddef918`
**Non-goals:** no contract field, setting or screen; the implementer's own `findingResponses` are unchanged; items already stopped are not repaired.

**Assumptions, verified at the base:**

- `factoryRepairRequiredAnswers` (`web/bridge/factory_prompts.go`) returns every blocking or should-fix finding of any earlier review of the approval that no later review resolved. `factoryRepairReviewSection` in the same file asks only about "the review before", and lists the newest `factoryRepairFindingsMax` (40) of all earlier findings, nits included.
- `synthesizeNormalizeFindingAnswers` (`internal/agent/report_synth.go`) refuses a report that omits a required id, and the schema in `synthesizeReviewerSchema` allows the verdicts `""`, `accepted` and `rejected`. So the model must write `fixed` true or false for a finding the reviewer never mentioned.
- The bridge checks verdicts in two places: `parseFactoryReport` (`web/bridge/factory_prompts.go`) and `factorySynthFindingAnswers` (`web/bridge/factory_synthesize.go`).
- `factoryFindingAnswerResolved` (`web/bridge/factory_dispute.go`) already answers false for any verdict other than `accepted` when `fixed` is false, so an `unanswered` answer stays unresolved with no change there.
- In `deriveFactoryEffect` (`web/bridge/factory_controller.go`) the `case "review":` branch keeps the step at `review` for a failed or unfinished review and otherwise parks the reviewer. The new rule goes between the two.

Commit each task with the subject `factory-review-unanswered: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/acpwire/synthesize.go

// SynthesizeVerdictUnanswered is the verdict of an earlier finding the
// reviewer's words do not mention. Fixed is false with it.
const SynthesizeVerdictUnanswered = "unanswered"

// web/bridge/factory_dispute.go

// factoryVerdictUnanswered is the verdict of an earlier finding the review did
// not mention: neither fixed nor said to be unfixed. It mirrors
// acpwire.SynthesizeVerdictUnanswered.
const factoryVerdictUnanswered = "unanswered"

// factoryReviewOwesAnswersOnly reports whether the round's review would clear
// but for earlier findings it did not mention: it is complete, no finding of its
// own sends the item back, and every unresolved required finding is answered
// unanswered. A review with an answer of not fixed is never one.
func factoryReviewOwesAnswersOnly(i FactoryItem, r FactoryRound) bool

// factoryReviewAskedAgain reports whether the review effect at index at follows
// a completed review of the same round, head and approval revision, so an
// unanswered finding is asked about once and never in a loop.
func factoryReviewAskedAgain(i FactoryItem, at int) bool
```

## Task 1: Ask the reviewer about every finding the report must answer

**Goal:** the prompt's question and the report's requirement are the same list.
**Files:** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`

**Steps:**

1. In `factoryRepairReviewSection`, call `factoryRepairRequiredAnswers(item, effect, evidence)`. When it is not empty, write a section before `Earlier rounds of this approval reported:` that starts with exactly this line, then lists every required finding in the existing one-line format, with its `[id …]` and its `implementer:` line:

```
Answer each of these by its id: fixed true when the code at the candidate head no longer has the problem, whichever round repaired it, and fixed false when it still does. Check the code for each one; do not leave one out.
```

2. Move the code that writes one finding's lines into a helper both lists use.
3. Leave the required findings out of the second list. Apply `factoryRepairFindingsMax` to what remains, and count only what remains in the "left out" sentence.
4. Replace the first rule under `Rules for this review:` with exactly:

```
- Answer every finding listed under "Answer each of these by its id"; when the implementer disputed or deferred it, give a verdict, accepted or rejected, with your reason.
```

5. When nothing is required, write neither the section nor that rule.

**Tests** (in `factory_prompts_test.go`):

- `TestRepairReviewAsksAboutEveryRequiredFinding`: a should-fix of round 1 answered not fixed in round 2 is listed in the answer section of round 3's prompt.
- `TestRepairReviewListsARequiredFindingPastTheCap`: with 60 newer nits, the required round 1 finding is still listed, once.
- `TestRepairReviewAsksNothingWhenAllAreFixed`: no answer section and no answer rule when every earlier finding is resolved.

Update `TestFactoryRepairReviewNamesEarlierFindings`, `TestFactoryRepairReviewCapsEarlierFindings`, `TestFactoryRepairReviewChecksTheRepair` and `TestRepairReviewShowsImplementerResponses` where the wording or the lists moved; keep what each one proves.

**Verify:** `go test ./web/bridge -run 'RepairReview|FactoryPrompt'`

## Task 2: Let the report say a finding was not mentioned

**Goal:** the report step writes `unanswered` instead of inventing "not fixed".
**Files:** `internal/acpwire/synthesize.go`, `internal/agent/report_synth.go`, `internal/agent/report_synth_test.go`

**Steps:**

1. Add `SynthesizeVerdictUnanswered`, and name it in the comment of `SynthesizeFindingAnswer.Verdict`.
2. Add `"unanswered"` to the `verdict` enum of `findingAnswers` in `synthesizeReviewerSchema`, and to the verdicts `synthesizeNormalizeFindingAnswers` accepts.
3. In `synthesizeNormalizeFindingAnswers`, refuse an answer with `fixed` true and verdict `unanswered`, with the message `findingAnswers lists id %q as fixed and unanswered`. A missing required id is still refused, and that message ends: `answer each one with "fixed": true or false, or verdict "unanswered" when the reviewer did not mention it`.
4. In the reviewer instructions, after `false if it did not,` in the sentence about required finding answers, insert exactly: `and "fixed": false with "verdict": "unanswered" when the reviewer's words do not say either way: never infer that an unmentioned finding is not fixed,`.
5. In the request text, replace `whether the repair fixed it. Transcribe each answer into findingAnswers:` with `whether it is fixed. Transcribe each answer into findingAnswers, with verdict "unanswered" for one the reviewer did not mention:`.

**Tests** (in `report_synth_test.go`):

- `TestSynthesizeReviewKeepsAnUnansweredFinding`: an answer with verdict `unanswered` is accepted and returned with `fixed` false.
- `TestSynthesizeReviewRefusesFixedAndUnanswered`: an answer that is both is refused and the second attempt is made.

`TestSynthesizeRepeatReviewRequiresFindingAnswers` keeps passing: a missing id is still refused.

**Verify:** `go test ./internal/agent ./internal/acpwire ./internal/acp -run 'Synthesize'`

## Task 3: Ask the reviewer once more before sending a builder

**Goal:** a review that is clean but for unmentioned findings is asked again on the same head, once.
**Files:** `web/bridge/factory_dispute.go`, `web/bridge/factory_prompts.go`, `web/bridge/factory_synthesize.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_dispute_test.go`, `web/bridge/factory_synthesize_test.go`, `web/bridge/factory_controller_test.go`, and the comment on `FindingAnswer.Verdict` in `web/bridge/contract/factory.go`

**Steps:**

1. Add the constant and both functions from Contracts to `factory_dispute.go`. `factoryReviewOwesAnswersOnly` uses `factoryFindingSendsBack`, `factoryRoundRequiredAnswers`, `factoryFindingAnswerResolved` and `factoryNewestFindingAnswer`; it answers false when no required finding is unanswered.
2. Accept the verdict `unanswered` in `parseFactoryReport` and `factorySynthFindingAnswers`. Refuse it with `fixed` true in both.
3. In `deriveFactoryEffect`, in `case "review":`, after the branch for a failed or unfinished review and before the park, add this branch. `last` is the newest effect, so its index is `len(i.Effects)-1`:

```go
			if n := len(i.Rounds); n > 0 && factoryReviewOwesAnswersOnly(i, i.Rounds[n-1]) && !factoryReviewAskedAgain(i, len(i.Effects)-1) {
				// The review says nothing about an earlier finding it was asked
				// about. Silence is neither a fix nor a fault, so the reviewer is
				// asked again on the same head before a builder is sent.
				kind = "review"
				role = "reviewer"
				break
			}
```

4. The second review replaces the round's review as any later review of the same round does. Do not open a round, and do not count it against the allowance.
5. Update the comment of `FindingAnswer` in the contract to name the third verdict. If the Dart module carries that comment, regenerate it with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**

- `factory_dispute_test.go`, `TestReviewOwesAnswersOnly`: a table with an unanswered finding alone (true), one also answered not fixed (false), one with a new should-fix (false), and all fixed (false).
- `factory_synthesize_test.go`, `TestFactoryReportKeepsAnUnansweredFinding`: the synthesized verdict reaches `FindingAnswers`.
- `factory_controller_test.go`, `TestAnUnansweredFindingIsAskedAgain`: after such a review the next effect is `review` with the same expected head, and the number of rounds is unchanged.
- `TestAFindingUnansweredTwiceGoesBack`: after a second review that leaves it unanswered, the reviewer is parked and the item goes to the implementer, never to `set_ready`.
- `TestAnUnansweredFindingAnsweredFixedIsReady`: when the second review answers it fixed and the checks pass, the item goes to `set_ready` with its rounds all spent.

**Verify:** `go test ./web/bridge -run 'Unanswered|OwesAnswers|FindingAnswer|RepeatReview|FactoryRepair' && go test ./web/bridge/contract/...`

## Final verification

- `gofmt -l internal web` prints nothing; `go vet ./...` is clean.
- `go test ./web/bridge/... ./internal/agent ./internal/acp ./internal/acpwire`

## Integration note

`marshal` and `webbridge` are built and restarted together, so the bridge knows the new verdict when a child first sends it. A child from before this change never sends it.
