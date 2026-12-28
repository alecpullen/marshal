# Two automated reviews at a time: plan

**Goal:** a host runs up to two OCR reviews at once instead of one.
**Spec:** `docs/factory-ocr-two-runs/feature-spec.md`
**Factory key:** `factory-ocr-two-runs`
**Needs:** none
**Base commit:** `b0cc1b2114f1583ef85fe31c6ddade0d3a23d572`
**Non-goals:** no change to a run's limits, to the 20-minute wait, to the bridge's deadline, or to what OCR reads; no setting, contract field or screen.

**Assumptions, verified at the base:**

- `AcquireLease(ctx, dir)` in `internal/ocr/lease.go` takes an exclusive lock on one file, `ocr-host.lock`, and answers `CodeBusy` when it is held. `WaitLease(ctx, dir, wait)` calls it every two seconds.
- `WaitLease` has one caller outside its package's tests: `Review` in `internal/acp/ocr.go`, with `h.leaseDir`.
- `activeOCRRun` in `internal/ocr/runner.go` is an `atomic.Bool` that also refuses a second run in one process.
- `TestTwoReviewsRunOneAfterTheOther` (`internal/acp/ocr_test.go`) and the busy cases in `internal/ocr/lease_test.go` and `internal/ocr/runner_test.go` rely on there being one slot.
- `factoryOCRShadowDeadline` (`web/bridge/factory_ocr.go`) is the wait plus the longest run plus a minute. Neither changes, so it stays right.

Commit each task with the subject `factory-ocr-two-runs: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/ocr/limits.go, in the existing const block

// MaxHostRuns is how many OCR runs one host does at once.
MaxHostRuns = 2

// internal/ocr/lease.go

// leaseSlotName is the lock file of one slot, counted from 0. Slot 0 keeps the
// name the single slot had, so an agent still running the version before this
// one shares it.
func leaseSlotName(slot int) string // "ocr-host.lock", then "ocr-host-2.lock", …

// AcquireLease claims the first free of the host's slots in dir, without
// blocking. It answers CodeBusy when all of them are held.
func AcquireLease(ctx context.Context, dir string, slots int) (*Lease, error)

// WaitLease is AcquireLease that waits while every slot is held.
func WaitLease(ctx context.Context, dir string, slots int, wait time.Duration) (*Lease, error)

// internal/ocr/runner.go

// activeOCRRuns counts this process's OCR runs, at most MaxHostRuns.
var activeOCRRuns atomic.Int32
```

## Task 1: Give the host more than one slot

**Goal:** the lock and the runner allow `MaxHostRuns` runs.
**Files:** `internal/ocr/limits.go`, `internal/ocr/lease.go`, `internal/ocr/runner.go`, `internal/ocr/lease_test.go`, `internal/ocr/runner_test.go`, and any other file in `internal/ocr` that calls these functions

**Steps:**

1. Add `MaxHostRuns` and `leaseSlotName`.
2. In `AcquireLease`, keep every check before the file is opened. Then try the slots in order: a held slot moves on to the next, any other error is returned at once, and `CodeBusy` is returned after the last. A `slots` below 1 counts as 1. Close each file that is not kept.
3. Pass `slots` through `WaitLease`.
4. Replace `activeOCRRun` with `activeOCRRuns`: add one, and when the result is above `MaxHostRuns`, take it back and answer `CodeBusy`. Take one off when the run ends.
5. Existing lease tests pass `1` for `slots` and keep their assertions. The runner's `busy without queuing` case fills `activeOCRRuns` to `MaxHostRuns` and restores it.
6. Correct the comments that say one run per host.

**Tests** (in `lease_test.go`):

- `TestTheHostHasTwoSlots`: with two slots, two claims succeed, a third is `CodeBusy`, and after either one is released a claim succeeds again.
- `TestTheFirstSlotKeepsItsFile`: the first claim locks `ocr-host.lock`.

**Verify:** `go test ./internal/ocr/...`

## Task 2: Let reviews use both slots

**Goal:** two reviewers on one host get OCR at the same time.
**Files:** `internal/acp/ocr.go`, `internal/acp/ocr_test.go`

**Steps:**

1. Add an `int` field `leaseSlots` to `ocrHost`, set to `ocr.MaxHostRuns` where `leaseDir` is set, and pass it to `ocr.WaitLease`.
2. Correct the comment above that call.
3. `TestTwoReviewsRunOneAfterTheOther` sets `leaseSlots = 1` on both hosts, beside `leaseDir`, and keeps its assertions.

**Tests** (in `ocr_test.go`):

- `TestTwoReviewsRunTogether`: with the default slots, two hosts share a lease directory, and both runners have started before either is released.

**Verify:** `go test ./internal/acp -run 'OCR|Reviews'`

## Final verification

- `gofmt -l internal` prints nothing; `go vet ./internal/ocr ./internal/acp` is clean.
- `go test ./internal/ocr/... ./internal/acp/... ./web/bridge -run 'OCR|Lease|Runner|Reviews|Bridge'`

## Integration note

Agents started before this is live keep using the first slot only, so both versions can run side by side.
