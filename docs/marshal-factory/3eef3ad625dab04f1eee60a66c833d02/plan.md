# Factory OCR continues: implementation plan

**Goal.** A long plan no longer makes OCR fail, missing OCR never becomes a
question, and a review continues after a question on a round that has OCR.

**Spec.** `docs/factory-ocr-continues/feature-spec.md`, decisions D1 to D5.

**Base.** `main` at `545a7adb9`.

**Non-goals.** No change to `ocr.MaxBackgroundBytes`, the profile digest, the wire
types, the token budget or the Studio.

## Contracts

```go
// internal/ocr/result.go

// EngineBackgroundBytes is the most background text one run is given. The engine
// aborts above 8,000 characters, and bytes are never fewer than characters.
// It is apart from MaxBackgroundBytes, which bounds a request and is part of
// every frozen profile digest, so that one must not change.
const EngineBackgroundBytes = 8000
```

```go
// web/bridge/factory_ocr.go

// factoryOCRMaxBackgroundBytes changes from 32 << 10 to 8000: the engine aborts
// above 8,000 characters.

// Bounds of the parts that go ahead of the spec and the plan.
const (
	factoryOCRBackgroundInstructionsBytes = 1000
	factoryOCRBackgroundFindingsBytes     = 2500
)

// factoryOCRBackgroundPart answers heading, a line break, text and a line break,
// in at most max bytes with the heading included. Text that does not fit is cut
// on a rune boundary and followed by "\n(shortened)", which is counted in max.
// Blank text, or a max too small for the heading and the mark, answers "".
func factoryOCRBackgroundPart(heading, text string, max int) string

// factoryOCRRunSameRange reports whether two runs describe the same approved
// range, OCR range and frozen selection, whichever review effect each belongs to.
func factoryOCRRunSameRange(a, b FactoryOCRRun) bool

// factoryOCRRunAdopt moves the round's settled run to a later review effect of
// the same round, so a continued review reads the evidence already there. It
// answers false, and changes nothing, when the round has no run, the run already
// belongs to want's effect, it is still running, or its range differs. Its
// journal mutation re-checks all of that against the latest item.
func (c *FactoryController) factoryOCRRunAdopt(itemID, effectID string, want FactoryOCRRun) (bool, error)
```

## Task 1: The host never gives the engine more than it accepts

**Files.** `internal/ocr/result.go`, `internal/ocr/invocation.go`,
`internal/ocr/invocation_test.go`.

**Steps.**

1. Add `EngineBackgroundBytes`.
2. In `boundBackground`, truncate to `EngineBackgroundBytes` instead of
   `MaxBackgroundBytes`.
3. In the `bounded multibyte background` subtest, compare the file's length with
   `EngineBackgroundBytes`. The request in it stays as long as it is.
4. Add `TestBackgroundLimitLeavesTheDigest`: `MaxBackgroundBytes` is still
   `32 << 10`. Its failure message says that frozen profile digests include it.

**Verify.** `go test ./internal/ocr/`

## Task 2: The background's parts share the limit

**Files.** `web/bridge/factory_ocr.go`, `web/bridge/factory_ocr_test.go`.

**Steps.**

1. Set `factoryOCRMaxBackgroundBytes` to 8000, and add the two bounds and
   `factoryOCRBackgroundPart`.
2. Rewrite the body of `factoryOCRBackground` to build, in this order: the
   `Review base SHA` and `Candidate head SHA` lines; `Reviewer instructions:`
   within its bound; `Earlier findings on this approval:` within its bound, with
   the newest round's findings first; `Approved spec:`; `Approved plan:`. How the
   earlier findings are chosen and worded stays the same.
3. The spec gets at most half of what is left after the first three parts, and
   the plan gets everything left after the spec. When the plan is shorter than
   its half, the spec gets what the plan leaves.
4. Keep the closing `factoryOCRClipString` call as the last guard.
5. Tests: `TestFactoryOCRBackgroundFits` (a 20,000-byte plan and a 10,000-byte
   spec, in multibyte text: the result is at most 8000 bytes, valid UTF-8, and has
   both commits, the instructions, an earlier finding, the start of the spec, the
   start of the plan and the shortened mark);
   `TestFactoryOCRBackgroundShortIsWhole` (a short plan and spec appear whole,
   with no shortened mark).

**Verify.** `go test ./web/bridge/ -run TestFactoryOCR`

## Task 3: A continued review uses the round's OCR run

**Files.** `web/bridge/factory_ocr.go`, `web/bridge/factory_ocr_test.go`,
`web/bridge/factory_ocr_integration_test.go`.

**Steps.**

1. Add `factoryOCRRunSameRange`: `factoryOCRRunSameKey` without `EffectID`, and
   with `OCRBaseSHA` and `OCRHeadSHA`. `factoryOCRRunSameKey` and
   `factoryOCRRunReusable` do not change.
2. Add `factoryOCRRunAdopt` through `factoryOCRRunMutate` with the tag `adopt`. In
   the mutation, find the round with `factoryOCRPendingReviewRound`, re-check the
   conditions in the contract, copy the run, set the copy's `EffectID` and store
   it. Nothing else in the run changes. When the conditions do not hold, do not
   write to the journal.
3. In the function that launches the review's OCR, directly after the
   `factoryOCRRunReusable` check that returns nil, call `factoryOCRRunAdopt`.
   Return nil when it adopted, and its error when it failed.
4. In `factoryOCRStartGuard` and in `factoryOCRSetAsideGuard`, the block that
   starts `if r.OCRRun != nil` applies only when
   `r.OCRRun.EffectID == effectID`. A run of an earlier effect is replaced.
   `factoryOCRPendingReviewRound` has already checked that `effectID` is the
   newest effect and pending, so an old effect can never replace a newer run.
   `factoryOCRFinishGuard` does not change.
5. Tests in `factory_ocr_test.go`: `TestFactoryOCRRunAdopt` (a complete run and an
   unavailable run move to the second review effect with their findings and reason
   unchanged; a running run, a run with another head and one with another digest do
   not move); `TestFactoryOCRStartReplacesAnEarlierEffect` (a start for the second
   effect replaces the first effect's run for another digest, and a second start
   for the same effect still answers `ErrFactoryOCRAlreadyRecorded`).
6. Test in `factory_ocr_integration_test.go`, with `newOCRShadowFixture` and
   `ocrAttribAssistedConfig`: `TestFactoryOCRReviewContinuesAfterAnAnswer`. The
   round has an unavailable run of an earlier review effect. The second review
   effect runs to a report, `session/ocr_review` is called no times, and the prompt
   it sent names the recorded reason rather than "no matching run was recorded".

**Verify.** `go test ./web/bridge/ -run TestFactoryOCR -race`

## Task 4: Missing OCR evidence is not an unreadable input

**Files.** `web/bridge/factory_prompts.go`, `internal/agent/report_synth.go` and
their tests.

**Steps.**

1. Add this sentence to the end of `factoryOCREvidenceRules`, before its final line
   break:

   ```text
   OCR evidence is not an input your review needs: when it is missing, partial or failed, say so in the summary, finish your review, and report that every input you needed was readable, unless another input was not.
   ```

2. In `internal/agent/report_synth.go`, directly after the reviewer rule that
   starts "When the review says it could not read something it needed", add this
   rule:

   ```text
   - OCR evidence is never something the review needed. When OCR evidence is the only thing that was missing, partial or unavailable, set inputsAccessible to true and keep the outcome "complete".
   ```

3. Tests: `TestFactoryOCRMissingEvidenceIsNotAnInput` in `web/bridge` (an assisted
   review with an unavailable run gets the sentence in its prompt, and a review
   with OCR off does not); in `internal/agent`, `TestReviewSynthOCRIsNotAnInput`
   (the reviewer's synthesis prompt has the rule, and the implementer's does not).

**Verify.** `go test ./web/bridge/ ./internal/agent/ -run 'OCR|Synth'`

## Task 5: Final verification

`go test ./web/... ./internal/ocr/ ./internal/agent/ ./internal/acp/ && go vet ./web/... ./internal/ocr/ ./internal/agent/ && gofmt -l web internal/ocr internal/agent`.
`gofmt -l` prints nothing. Add both files under `docs/factory-ocr-continues/` to
the pull request.
