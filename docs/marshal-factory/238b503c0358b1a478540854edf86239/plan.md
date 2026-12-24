# A repair is shown the failure: implementation plan

**Goal.** A repair prompt, a pull request description and the CI fixer show the part of a failed check's log that says what failed.

**Spec.** `docs/factory-check-log-excerpt/feature-spec.md` (L1 to L6).

**Base commit.** `cea7c3196b8bef8d16146477b7b661db6fd7b632` (`main`).

**Non-goals.** No change to `checkLogLimit`, to blobs or their collection, to the journal format, to `pulls_http.go`, to
`factoryParseGoTestLog`, or to the app. No new wire field.

**Assumptions.** `tailString(s, n)` answers the last `n` bytes of `s`. `factoryLogExcerpt` is 4 KB. `externalizeLogs` runs on append
and on replay, and skips a check that already has a `LogRef`.

## Contracts

New file `web/bridge/factory_check_log.go`, package `bridge`, standard library only:

```go
const (
	// factoryCheckLogPrompt is how much of one failed check's log a prompt shows.
	factoryCheckLogPrompt = 24 << 10
	// factoryCheckLogBefore and factoryCheckLogAfter are how many lines around a
	// failure line the excerpt keeps.
	factoryCheckLogBefore = 3
	factoryCheckLogAfter  = 15
	// factoryCheckLogLine is the most of one line the excerpt keeps, in bytes.
	factoryCheckLogLine = 400
	// factoryCheckLogGap stands where lines were left out.
	factoryCheckLogGap = "[...]"
)

// factoryCheckLogFailure matches a line that reports a failure: a Go or Dart
// test, a compile error, a panic, or the runner's own error annotation.
var factoryCheckLogFailure = regexp.MustCompile(`--- FAIL: |\bpanic: |^(?:\S+Z )?FAIL[\t ]\S|##\[error\]|\[E\]\s*$|\.(?:go|dart):\d+:\d+: |\bfatal: |Traceback \(most recent call last\)|\bAssertionError\b`)

// factoryCheckLogExit matches the runner's line that ends a failed step. It
// says that a step failed, never why, so it is not a failure line.
var factoryCheckLogExit = regexp.MustCompile(`##\[error\]Process completed with exit code`)

// factoryCheckLogExcerpt answers at most limit bytes of log, chosen to show
// what failed: the failure lines with the lines around them, first to last, and
// then the lines that lead up to the step's exit, or up to the log's end when
// there is no exit line. Lines keep their order, and factoryCheckLogGap marks
// each place where lines were left out. A log no longer than limit is answered
// unchanged. When not one line fits, it answers tailString(log, limit).
func factoryCheckLogExcerpt(log string, limit int) string
```

Changed, `web/bridge/factory_store.go` (same signature, new meaning):

```go
// HydrateCheckLogs answers the caller's copy of the item with full check logs
// for the newest round that has check results, and their LogRef cleared, so a
// prompt is built from the whole log. That is the round before the one a repair
// has just opened, or the newest round when it has results of its own. Older
// rounds stay as stored. It takes no store lock, because blobs are immutable.
func (s *FactoryStore) HydrateCheckLogs(i FactoryItem) FactoryItem
```

## Task 1 — The excerpt

**Goal.** `factoryCheckLogExcerpt` chooses the failing part of a log.

**Files.** `web/bridge/factory_check_log.go`, `web/bridge/factory_check_log_test.go` (both new).

**Steps.**
1. Add the constants, the two expressions and the function from Contracts.
2. The function works on the log split at `"\n"`. A line counts as its own length, cut at `factoryCheckLogLine`, plus one for the
   newline. Cut a line on a rune boundary. Every gap marker and its newline count too, so the answer is never longer than `limit`.
3. The order of choosing matters, because the first failure must survive a log with many:
   1. Take the failure lines (`factoryCheckLogFailure` and not `factoryCheckLogExit`) from the first to the last, each with
      `factoryCheckLogBefore` lines before it and `factoryCheckLogAfter` after it. A line already taken is not counted twice. Stop at
      the first whose lines would bring the total above three quarters of `limit`.
   2. If the very first one does not fit whole, take its failure line and as many of the lines after it as fit in that share.
   3. Fill what is left with the lines that end at the first `factoryCheckLogExit` line, or at the last line of the log when there
      is none, going backwards and skipping lines already taken, until the next would not fit.
4. Write the taken lines in log order, with one `factoryCheckLogGap` line wherever the next taken line is not the one after the last,
   and one at the start when the first line of the log was not taken.

**Tests.** In `factory_check_log_test.go`:
- `TestCheckLogExcerptKeepsAShortLogWhole`: a log of exactly `limit` bytes is answered unchanged.
- `TestCheckLogExcerptNamesATestFollowedByPassingPackages`: a GitHub-style log with timestamps, 1,000 passing lines, one
  `--- FAIL: TestX` with its `x_test.go:8:` message, 200 more passing lines, the exit line and 60 clean-up lines. At 4 KB the answer
  holds the failure, its message and the exit line, and no clean-up line.
- `TestCheckLogExcerptKeepsTheFirstOfManyFailures`: 500 failures at 4 KB; the first is there and the answer is within the limit.
- `TestCheckLogExcerptWithoutAFailureLineEndsAtTheExit`: lines `failed tests: 1` and a test's path just before the exit line, then
  clean-up; the answer holds both and no clean-up line.
- `TestCheckLogExcerptWithoutAnExitLineGivesTheEnd`: neither kind of line; the answer ends with the log's last line.
- `TestCheckLogExcerptMarksWhatItLeftOut`: a gap marker stands between two failures far apart, and none between lines that follow
  each other.
- `TestCheckLogExcerptStaysWithinItsLimit`: for limits 64, 1,024, 4,096 and 24,576, over a log with 10 KB lines and multi-byte
  characters, the answer is within the limit and is valid UTF-8.

**Verify.** `CGO_ENABLED=1 go test ./web/bridge -run TestCheckLogExcerpt -count=1` passes.

**Commit.** `factory: choose a check log's excerpt by what failed`, ending with the line `Plan-step: 1`.

## Task 2 — The item, the pull request and the CI fixer use it

**Goal.** The 4 KB on an item, and the CI fixer's 32 KB, show the failure.

**Files.** `web/bridge/factory_store.go`, `web/bridge/factory_prbody.go`, `web/bridge/cifixer.go`, `web/bridge/contract/factory.go`,
`web/bridge/factory_blobs_test.go`, and other tests in `web/bridge` that pin the old tail.

**Steps.**
1. In `externalizeLogs`, set `c.LogTail` to `factoryCheckLogExcerpt(c.LogTail, factoryLogExcerpt)` in place of the `tailString` call.
   Keep `blobs.put` before it, so that the blob holds the whole log. Update the comment above the function.
2. Leave `factoryBoundCheckLogs` as it is. It bounds the whole log, not an excerpt.
3. In `factory_prbody.go`, the note under an excerpt becomes exactly
   `(the failing part of the log; the full log is at the check's link)`.
4. In `startCIFixWith`, set `tail` with `factoryCheckLogExcerpt(log, ciLogTailBytes)`. The person's note is still added after it.
5. In `contract/factory.go`, reword the comments on `LogTail` and `LogRef` that call the stored text a tail. Change no field and no
   tag. If the generated Dart carries the comment, regenerate it with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
6. In `TestPRBodyNotesExcerpt`, expect the new note, in both places that quote the old one.

**Tests.**
- `TestStoredCheckNamesItsFailure` in `factory_blobs_test.go`: an item updated with `failedCheckRound(log)`, where the log has a
  `--- FAIL:` line followed by 20 KB of other lines, holds that line in `LogTail`, has a `LogRef`, and `CheckLog` answers the whole log.
- `TestCIFixerLogNamesTheFailure` beside the existing CI fixer tests: the recipe's `log` input holds a `--- FAIL:` line that is
  followed by 64 KB of other lines. Use those tests' existing forge fixture.

**Verify.** `CGO_ENABLED=1 go test ./web/bridge/... -run 'Blob|CheckLog|StoredCheck|PRBody|CIFix|DartContract' -count=1` passes.

**Commit.** `factory: the stored excerpt and the CI fixer show the failure`, ending with the line `Plan-step: 2`.

## Task 3 — The repair prompt reads the whole log

**Goal.** A repair's prompt holds up to 24 KB of each failed check, chosen from the whole log.

**Files.** `web/bridge/factory_store.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_prompts.go`,
`web/bridge/factory_blobs_test.go`.

**Steps.**
1. In `HydrateCheckLogs`, walk the rounds from the last to the first, hydrate the first one whose `CI` is not nil, and stop there.
   Before writing to its checks, copy that round's `CI` and its `Checks` slice, so that a caller's item is never changed through a
   shared pointer.
2. In `factory_workers.go`, move the block that calls `HydrateCheckLogs`, with its comment, to just after the
   `if effect.Kind == "implement" && worker.Role == "implementer"` block that calls `syncAdoptedHead`. That block reads the item again
   from the store when it moves the checkout, and would lose the full logs. The order is the fix: hydration comes after the last
   `store.Get` and before the prompt is built. Say so in the comment.
3. In `factoryRoundCausesSection`, print `factoryCheckLogExcerpt(check.LogTail, factoryCheckLogPrompt)` in the line that starts
   `CI failure`. Nothing else in that section changes.

**Tests.** In `factory_blobs_test.go`:
- Replace `TestPromptAfterCIFailureHasFullLog` with `TestRepairPromptNamesTheFailureOfTheRoundBefore`. The item has a failed round
  from `failedCheckRound`, with a 100 KB log whose `--- FAIL:` line is in the middle, and then a second, open round with no `CI`, as a
  dispatched repair has. Build the round-two implement prompt from the hydrated item. It holds the failure and its message, and the
  log's part of the prompt is within `factoryCheckLogPrompt`.
- `TestHydrateReadsTheRoundThatHasChecks`: with two rounds that have checks and one open round, only the second round's log is whole.
- `TestHydrateDoesNotChangeTheCallersItem`: after hydrating, the item passed in still has its excerpt and its `LogRef`.
- `TestRepairPromptKeepsTheLogWhenTheCheckoutMoves`: the implement turn is dispatched for an item whose checkout is behind its adopted
  head, so that `syncAdoptedHead` moves it, and the prompt that is sent holds the failure. Start from `adoptedAheadFixture` in
  `factory_adopt_sync_test.go` and send the turn the way the worker tests that record a sent prompt do.

**Verify.** `CGO_ENABLED=1 go test ./web/bridge -run 'Hydrate|RepairPrompt|RoundCauses|AdoptedHead|Prompt' -count=1` passes.

**Commit.** `factory: a repair prompt names what failed`, ending with the line `Plan-step: 3`.

## Final verification

Run these; all pass:
- `gofmt -l web` prints nothing.
- `CGO_ENABLED=1 go vet ./web/... ./cmd/webbridge`
- `CGO_ENABLED=1 go test ./web/... -count=1`

**Integration note.** Nothing to migrate. A stored item keeps the excerpt it has, and its next repair prompt reads the blob. If a
blob is gone, the prompt shows the stored excerpt, as it does today.
