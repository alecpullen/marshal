# Factory merge supersedes a question — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-merge-supersedes-question`
**Needs** None.
**Authored against** `main` at `549a90c91`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

A merged item stops asking about its review and asks what the run does next.

## Non-goals

Closing the item without asking, and any change to *Complete and merge*.

## Assumptions (verified at the base)

- `factoryBeginClosure(i *FactoryItem, p FactoryPR, now time.Time)` is in
  `web/bridge/factory_controller.go`. In its `factoryClosureAsks` case, it returns while an effect is
  dispatched or uncertain, and then raises `delivery_decision` when
  `i.Decision == nil && (i.Delivery == nil || …)`.
- `factoryClosureRecorded(i, p)` just below decides whether a later pass runs the closure again. After its
  in-flight check, it treats an open decision as the closure having been dealt with. That is what keeps a stuck
  item stuck.
- `factoryDecision(i, kind, reason, now)` replaces `i.Decision` and sets `needs_input`.
- The tests for this path are in `web/bridge/factory_delivery_choice_test.go` (the merge while waiting is at
  about line 536) and `factory_completion_run_test.go`. Reuse their fixtures.

## Task 1: replace the question

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_delivery_choice_test.go`.

**Steps:**
1. In `factoryBeginClosure`, after the in-flight loop, compute
   `asks := i.Delivery == nil || i.Delivery.Branch != "" && p.HeadRef == i.Delivery.Branch`, which is today's
   condition without the decision part.
2. When `asks` holds and `i.Decision` is set with a kind other than `delivery_decision`, append a
   `question_superseded` event before raising the new one. Its message is
   `pull request #N merged, so this no longer needs an answer: ` and then the decision's question, or its reason
   when it has none.
3. Raise `delivery_decision` when `asks` holds and the decision is nil or was just superseded.
4. In `factoryClosureRecorded`, for a `merged` pull request with nothing in flight, an open decision counts as
   the closure dealt with only when its kind is `delivery_decision`. The other cases stay as they are, so an
   answered delivery choice is not asked again.

**Tests:**
- `TestMergeSupersedesReviewQuestion`: a parked reviewer's `question`, then a merge. The item holds
  `delivery_decision`, and the history has the old question's words.
- `TestMergeSupersedesRecoveryDecision`, with no uncertain effect left.
- `TestMergeDuringStepAsksAfterItSettles`
- `TestStuckMergedItemIsAskedOnNextPass`: a journalled item with a merged pull request and a `question`.
- `TestAnsweredDeliveryChoiceIsNotAskedAgain`
- `TestDeliveryDecisionIsNotSuperseded`: a second pass changes nothing.

**Verify:** `go test ./web/bridge -run 'MergeSupersedes|MergeDuringStep|StuckMerged|DeliveryChoice|DeliveryDecision' -count=1`

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
