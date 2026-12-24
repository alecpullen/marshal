# The automated review reads the whole change: implementation plan

**Goal.** An automated review gives up only when it has to, and what it did not read is known.

**Spec.** `docs/factory-ocr-coverage/feature-spec.md` (C1 to C6).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to the review tool, to its default limits, or to how many run at once.

**Assumptions.**

- A profile's limits are part of its digest, so a person who changes theirs changes what new
  approvals freeze. Items already approved report that the profile changed, as today.
- `FactoryOCRRun.Coverage.FailedItems` names each unread file with the classification `budget`.

## Contracts

In `internal/ocr/lease.go`:

```go
// WaitLease is AcquireLease that waits while another run holds the slot, trying
// again every two seconds until ctx is done or wait has passed. It answers
// CodeBusy after wait, and CodeCancelled when ctx ends first.
func WaitLease(ctx context.Context, dir string, wait time.Duration) (*Lease, error)
```

In `internal/ocr/limits.go`: `MaxMaxTokens = 40_000_000`, `MaxTimeout = 60 * time.Minute`, and

```go
	// MaxLeaseWait is how long a run waits for the one before it (C1).
	MaxLeaseWait = 20 * time.Minute
```

In `web/bridge/factory_ocr.go`, `factoryOCRShadowDeadline` becomes 81 minutes: the longest wait, the
longest run and one minute. Its comment names the values it repeats.

```go
// factoryOCRUnread names the files the item's latest automated review under
// this approval selected and did not finish for want of budget.
func factoryOCRUnread(item FactoryItem, effect FactoryEffect) []string
```

## Task 1 — Wait, and read more

**Goal.** C1 and C3.

**Files.** `internal/ocr/lease.go`, `internal/ocr/limits.go`, `internal/ocr/profile.go`, their tests,
`internal/acp/ocr.go` and its test, `web/bridge/factory_ocr.go`.

**Steps.**

1. Add `WaitLease`. The host's `ocr_review` handler uses it with `MaxLeaseWait`, under the request's own
   context so that a cancel is prompt. The run's timeout starts once the slot is held.
2. Raise the bounds. Check everywhere the old ones are repeated: the grant's validation, the result
   parser's size limits, the config's messages and the deadline above.
3. After the wait, confirm the checkout still stands at the head, before any paid work.

**Tests.**

- `TestWaitLeaseTakesTheSlotWhenItIsFree`, `TestWaitLeaseGivesUpAfterItsWait`,
  `TestWaitLeaseStopsWhenCancelled`
- `TestTwoReviewsRunOneAfterTheOther`
- `TestALimitAboveTheBoundIsRefused`, updated to the new bounds
- `TestTheBridgeOutwaitsTheAgent`: the deadline is more than the wait and the longest run together.

**Verify.** `go test ./internal/ocr/ ./internal/acp/ -run 'OCR|Lease|Limit'`

**Commit.** `Automated review: Task 1 — wait, and read more`

## Task 2 — Nothing is lost between rounds

**Goal.** C2 and C4.

**Files.** `web/bridge/factory_ocr.go`, `web/bridge/factory_ocr_test.go`.

**Steps.** Where the run's base is chosen, after `repair` is worked out:

1. When `repair` is not an ancestor of the head and the context is not done, use `own` and clear
   `repair`. Only a failure to read `own` itself still records the run as unavailable.
2. When `factoryOCRUnread` names any file, use `own` for this run as well, and also when `repair` equals
   the head. Do this once for each head: a second run on the same range is the reused record, as today.
3. Do both before the run's record is made, so that its recorded range is the one read.

**Tests.**

- `TestALostStartingPointReadsTheWholeChange`
- `TestACancelledAncestryCheckIsNotALostStartingPoint`
- `TestUnreadFilesWidenTheNextReview`
- `TestACompleteReviewIsStillFollowedByTheRepairOnly`
- `TestAnUnreadReviewIsNotRepeatedOnTheSameHead`

**Verify.** `go test ./web/bridge/ -run OCR`

**Commit.** `Automated review: Task 2 — nothing is lost between rounds`

## Task 3 — Say what happened

**Goal.** C5 and C6.

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`,
`web/bridge/factory_ocr.go`, `app/lib/src/model/work_item_model.dart`, `app/test/model/work_item_model_test.dart`,
`app/test/support/ocr_fixtures.dart`.

**Steps.**

1. In `factoryOCREvidenceSection`, after a partial run, list the unread paths, at most 40 and then a count,
   under "Not read by the automated review; look at these first:". Quote each path as the section quotes
   other data.
2. Put the wait on the item: the run's `running` state already shows, so record that it is waiting in the
   same journal write that starts the run, and that it began in the one that follows. Use the run's
   existing reason code, with the value `waiting`, so no contract type changes.
3. In the Studio, give each reason code a sentence: "Read 5 of 14 files before its token budget ran out",
   "Waiting for another automated review", "Took longer than its time limit", "The branch's history
   changed", "The review tool failed". A code it does not know keeps today's words.

**Tests.**

- `TestTheReviewerIsToldWhatWasNotRead`, `TestACompleteRunListsNothing`
- `TestAWaitingRunSaysSo`: also that a restart during the wait recovers as a restart during a run does.
- `each reason has its sentence`

**Verify.** `go test ./web/bridge/ -run 'OCR|Prompt'`, and the model's tests.

**Commit.** `Automated review: Task 3 — say what happened`

## Final verification

- `go vet ./...`, `gofmt -l .`, `scripts/test.sh`, `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole suite
- `git diff --check`

**Integration note.** Once this is live, the person raises `max_tokens` and `timeout_minutes` in their
own profile. The external-agent reviewer item also edits the reviewer's prompt; both changes stay.
