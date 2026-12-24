# The Overview names the round a review belongs to: implementation plan

**Goal.** The Overview and the review statistics find the right round for every review.

**Spec.** `docs/overview-review-rounds/feature-spec.md` (R1 to R4).

**Base commit.** `41d132817` on `main`.

**Non-goals.** No change to what the journal stores, to the contract or to the app.

**Assumptions.** A review effect has `Round: 0`. A finished review's `FactoryRound.Review.OperationID` is its
effect's ID. The tests in `web/bridge/factory_overview_test.go` give review effects a round number, which
real items never have; that is how the fault passed them.

## Contracts

`factoryRoundForEffect` in `web/bridge/factory_signals.go` keeps its signature and gets this meaning:

```go
// factoryRoundForEffect finds the round an effect belongs to. An effect that
// carries a number belongs to that round. One that does not, as no review's
// does, belongs to the round whose review names it, or else to the newest round
// that had started when the effect was made.
func factoryRoundForEffect(item FactoryItem, e FactoryEffect) (FactoryRound, bool)
```

## Task 1 — One answer for a review's round

**Goal.** R1 and R2, for the statistics.

**Files.** `web/bridge/factory_signals.go`, `web/bridge/factory_signals_test.go`.

**Steps.**

1. Rewrite the part of `factoryRoundForEffect` that handles round 0, as the comment says: first
   `Review.OperationID == e.ID`; then the newest round whose `StartedAt` is set and not after `e.CreatedAt`.
   Keep the approval revision check in both. Answer false when neither finds one.
2. Leave the part for a numbered effect as it is.
3. In the review loop of the same file, `seenRounds` is keyed by `e.Round`, which is 0 for every review, so only
   an item's first review is ever counted. Find the round first, then key `seenRounds` by `round.Number`.

**Tests.**

- `TestAReviewBelongsToTheRoundThatNamesIt`: two reviewed rounds, both effects at round 0; each finds its own.
- `TestARunningReviewBelongsToTheNewestStartedRound`
- `TestAnEffectWithNoRoundFindsNone`
- `TestReviewSignalsCountEachRoundOnce`: two reviews by different models are each credited with their own
  round's findings.

**Verify.** `go test ./web/bridge/ -run 'Signal|Belongs|FindsNone'`

**Commit.** `Overview rounds: Task 1 — one answer for a review's round`, ending with the line `Plan-step: 1`

## Task 2 — The Overview uses it

**Goal.** R2 and R3, for the page.

**Files.** `web/bridge/factory_overview.go`, `web/bridge/factory_overview_test.go`.

**Steps.**

1. In `factoryOverviewNow` and `factoryOverviewWorkers`, wherever a review effect's `Round` is read, use the
   number of the round `factoryRoundForEffect` answers. That covers the "Reviewing round N" titles, both
   checks for a running automated review, a worker row's `Round`, and the round given to
   `factoryReviewSentBack`.
2. When no round is found, the title is "Reviewing the change" and the row has no round. Never print round 0.
3. `factoryOverviewReadyDetail` says "1 small note was left open." for one, and `factoryOverviewRoundLine`
   says "Passed review with 1 small note." and "Sent back: 1 fault. " with the finding's title.
4. Set every review effect in the test file to `Round: 0`, as real items have, and give its rounds
   the `StartedAt` and `Review.OperationID` that real rounds have.

**Tests.**

- `TestReviewingNamesItsRound`: a round 0 review during round 2 answers "Reviewing round 2".
- `TestReviewingSaysTheAutomatedReviewIsRunning`: the title and the reviewer's row both say so.
- `TestAReviewerThatSentItBackSaysSo`: the round 1 reviewer says "Finished, sent it back" and the round 2
  reviewer "Finished, passed it", each with its round.
- `TestTheOverviewNeverSaysRoundZero`
- `TestOverviewCountsOneThing`: one note and one fault.

**Verify.** `go test ./web/bridge/ -run 'Overview|Review'`

**Commit.** `Overview rounds: Task 2 — the Overview uses it`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./web/...`, `gofmt -l web`, `go test ./web/...`, `git diff --check`

**Integration note.** Nothing depends on this. The app draws these sentences as they come.
