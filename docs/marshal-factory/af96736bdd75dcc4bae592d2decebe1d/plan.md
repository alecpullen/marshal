# Factory review reads the item's own change: implementation plan

**Goal.** After the target branch is merged into an item's branch, OCR, the
reviewer and the repair's changed paths cover the item's own change only.

**Spec.** `docs/factory-review-own-change/feature-spec.md`, decisions D1 to D7.

**Base.** `main` at `545a7adb9`, plus the pull request of item
`3eef3ad625dab04f1eee60a66c833d02` ("Factory OCR continues"), which this item
needs. That one adds a call to `factoryOCRRunAdopt` in `factoryOCRShadowPass`;
keep it directly after the reuse check.

**Non-goals.** No change to `FactoryRound.BaseSHA`, `FactoryEffect.ExpectedBase`,
the report's range, the wire types or the Studio.

## Contracts

```go
// web/bridge/factory_workers.go

// factoryReviewOwnBase is the commit the item's own change is read from in dir
// (D1): base, moved past any target work the branch has merged. It answers base
// when nothing was merged or git cannot say.
func (w *factoryWorkers) factoryReviewOwnBase(ctx context.Context, dir string, item FactoryItem, base, head string) string

// factoryMergedSince reports whether own, an own base, is newer than the
// previously reviewed head: the target was merged after that review. It answers
// false when own is previous or its ancestor, when either is empty, or when git
// cannot say.
func (w *factoryWorkers) factoryMergedSince(ctx context.Context, dir, own, previous string) bool
```

```go
// web/bridge/factory_prompts.go

// factoryReviewOwnChangeSection tells a reviewer where the item's own change
// starts (D5). It answers "" when own is empty or is base, so every other review
// prompt is byte for byte what it was.
func factoryReviewOwnChangeSection(base, own, head string) string

// buildFactoryPromptWithCheckout gains a last parameter, reviewOwnBase string,
// read for a review only.
func buildFactoryPromptWithCheckout(item FactoryItem, effect FactoryEffect, unintegrated []FactoryRepairChild, builtOn []factoryBuiltOn, resumedFromYield bool, describeDiff, checkoutBehind, reviewOwnBase string) (string, error)
```

## Task 1: The own base, and a repair's own paths

**Files.** `web/bridge/factory_workers.go`,
`web/bridge/factory_workers_changed_paths_test.go`.

**Steps.**

1. Add `factoryReviewOwnBase` beside `factoryDescribeBase`. It takes the newest
   pull request's `BaseSHA`, as `factoryDescribeDiff` does, and answers
   `factoryDescribeBase`. Make `factoryDescribeDiff` call it in place of its own
   copy of those lines; its comment moves to the new function.
2. Add `factoryMergedSince`. Run `merge-base own previous`, bounded by
   `factoryProgressTimeout`; it answers true only when git answers and the merge
   base is not `own`.
3. In `reviewChangedPaths`, after the paths are read: take the round's base as
   `effect.ExpectedBase`, compute the own base in `a.Project`, and only when
   `factoryMergedSince(own, previous)` is true, read `diff --name-only own..head`
   with the same `core.quotePath=false` and keep the paths that are in both lists.
   If that second read fails, log it as the first one does and keep the first
   list.
4. Tests, extending `newReviewPathsFixture`'s repository:
   `TestReviewPathsLeaveOutTheMergedTarget` (after the previous review, `main`
   changes `target.txt` and is merged, and the repair changes `head.txt`: only
   `head.txt` is listed); `TestReviewPathsWithoutAMergeAreUnchanged` (the same
   repair with no merge, and a pull request base equal to the round's base).

**Verify.** `go test ./web/bridge/ -run 'Review.*Paths|Describe'`

## Task 2: OCR reads the own change

**Files.** `web/bridge/factory_ocr.go`,
`web/bridge/factory_ocr_integration_test.go`.

**Steps.** In `factoryOCRShadowPass`:

1. Move the `factoryOCRWorkerCheck` call that answers `project`, with its error
   return, up to directly after the check that returns when `base` or `head` is
   empty. The range now needs the checkout, and the range is part of the reuse key.
   The second `factoryOCRWorkerCheck`, after the run, stays.
2. Replace the lines that choose `ocrBase` with this. The order matters: the merge
   test applies only to a repair, and it wins over the repair's range.

   ```go
   own := w.factoryReviewOwnBase(ctx, project, item, base, head)
   ocrBase, ocrHead := own, head
   repair := factoryPreviousReviewHead(item, effect)
   if repair != "" && (repair == head || !w.factoryMergedSince(ctx, project, own, repair)) {
   	ocrBase = repair
   }
   ```

3. Record `OCRBaseSHA` and `OCRHeadSHA` whenever `ocrBase` is neither `base` nor
   `head`, for a first review too. Update the comment there: the range differs for
   a repair or after a merge of the target.
4. The `empty_delta` set-aside and the ancestor check keep testing `repair`, as
   today, and run whichever range was chosen.
5. Tests, with `newOCRShadowFixture` and the `base` and `head` parameters of the
   `session/ocr_review` call: `TestFactoryOCRReadsTheOwnChangeAfterAMerge` (a first
   review whose branch merged `main`: OCR's base is the merged `main` commit, and
   the run records the round's base as `BaseSHA` and the other as `OCRBaseSHA`);
   `TestFactoryOCRRepairAfterAMergeReadsTheOwnChange` (a repair round with a merge
   after the previous review: the same base); `TestFactoryOCRRepairKeepsItsRange`
   (the merge came before the previous review: OCR's base is the previously
   reviewed head).

**Verify.** `go test ./web/bridge/ -run TestFactoryOCR -race`

## Task 3: The reviewer is told the own base

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_workers.go`,
`web/bridge/factory_prompts_test.go`.

**Steps.**

1. Add `factoryReviewOwnChangeSection` with exactly this text, where the first
   commit is `own`, then `own` and `head`, then `base`:

   ```text
   This item's own change starts at %s, because its branch has merged the target branch since the review base.
   Read it with git diff %s..%s. Commits from %s up to that point were reviewed in other pull requests and are already on the target branch: do not review them and do not report findings in them, unless this item's change breaks them.
   ```

2. In `buildFactoryPromptWithCheckout`, write the section for a review directly
   after `factoryRepairReviewSection`, so that it follows the repair range it
   limits. `buildFactoryPrompt` passes an empty string.
3. In the worker's prompt step, for a review, compute the own base from the
   worker's checkout and `effect.ExpectedBase` and `effect.ExpectedHead`, and pass
   it to `buildFactoryPromptWithCheckout`.
4. Tests: `TestReviewPromptNamesTheOwnChange` (the section appears after the repair
   section, with all three commits); `TestReviewPromptWithoutAMergeIsUnchanged` (an
   own base equal to the review base gives the same prompt as an empty one). The
   existing golden prompts must pass unedited.

**Verify.** `go test ./web/bridge/ -run 'Prompt|Review'`

## Task 4: Final verification

`go test ./web/... && go vet ./web/... && gofmt -l web`. `gofmt -l` prints nothing.
Add both files under `docs/factory-review-own-change/` to the pull request.
