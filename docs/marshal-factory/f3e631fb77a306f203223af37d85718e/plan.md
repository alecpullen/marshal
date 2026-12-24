# Undo keeps working while many agents run: implementation plan

**Goal.** Snapshots hold the machine-wide store lock for much less time, obey the configured limits, and a wait for the
lock no longer turns undo off for five minutes.

**Spec.** `docs/undo-under-load/feature-spec.md` (U1 to U6).

**Base commit.** `5b4cc0be3` on `main`.

**Non-goals.** A lock per workspace, sharing objects between clones, the warning's wording, the capture deadlines in
`internal/agent/snapshot_warning.go`, any wire type.

**Assumptions.**

- `(*Rooted).newService` in `internal/snapshot/rooted.go` passes only `WithServiceGitBinary` to `New`, so the managers that
  capture never get `r.limits` or `r.globalLimits`. `(*Rooted).managerOptions` already builds the full set.
- `(*objectWriter).flushWhenFull` calls `flushPending`, which ends in one `w.barrier` call.
- `flushPending` verifies in batches bounded by `verifyBatchMaxObjects` and `verifyBatchMaxBytes`, so a larger window needs
  no change there.
- `workspaceUsageCache` in `internal/snapshot/usage_cache.go` is in memory, and its fingerprints hold `os.FileInfo`.
- `reclaimUntil` in `internal/snapshot/retention.go` calls `m.UsageContext` once per iteration, which reuses nothing.
- Every capture, reclaim and usage pass that writes the cache runs while the manager owns the store lock, except a plain
  `UsageContext` from a status command.

## Contracts

```go
// internal/snapshot/service.go

// WithServiceManagerOptions sets the options of the manager this service
// captures with. Rooted passes the options its maintenance sweep uses, so a
// capture and a sweep enforce the same limits.
func WithServiceManagerOptions(opts ...ManagerOption) ServiceOption

// internal/snapshot/manager.go

// lockWaitBackoff is how long a workspace is skipped after a capture that
// failed only because another process held the store lock. Nothing is wrong with
// the workspace, so it is short: long enough that a run of edits does not wait
// the full deadline each time, and no longer.
const lockWaitBackoff = 15 * time.Second

// internal/snapshot/usage_shared.go (new)

// sharedUsageFileName is the file, in the data directory beside the snapshots
// root, that shares measured workspace store sizes between processes. It is
// outside the root so that it is neither counted nor reported as unknown.
const sharedUsageFileName = "snapshot-usage.json"

// sharedUsageVersion is the file's format. A file with another version is
// ignored and replaced.
const sharedUsageVersion = 1

// sharedIdentity is what the file keeps of one os.FileInfo. A path that did not
// exist has Present false.
type sharedIdentity struct {
	Present bool        `json:"present"`
	Size    int64       `json:"size"`
	ModTime int64       `json:"modTime"` // Unix nanoseconds
	Mode    os.FileMode `json:"mode"`
}

// sharedUsageEntry is one workspace store's measurement.
type sharedUsageEntry struct {
	Unit        int64                `json:"unit"`
	Root        sharedIdentity       `json:"root"`
	Manifest    sharedIdentity       `json:"manifest"`
	Generations sharedIdentity       `json:"generations"`
	Staging     sharedIdentity       `json:"staging"`
	Usage       Usage                `json:"usage"`
	Gens        *WorkspaceGenerations `json:"gens"`
	MeasuredAt  time.Time            `json:"measuredAt"`
}

// loadSharedUsage reads the file. Any fault gives an empty map: the file only
// saves work, so a caller without it measures.
func (m *Manager) loadSharedUsage() map[string]sharedUsageEntry

// saveSharedUsage replaces the file through a temporary file and a rename, with
// mode 0600. A fault is logged at debug level and is not returned.
func (m *Manager) saveSharedUsage(entries map[string]sharedUsageEntry)
```

The map's keys are workspace store paths, as in `workspaceUsageCache`.

## Task 1 — Captures obey the configured limits

**Goal.** U1.

**Files.** `internal/snapshot/service.go`, `internal/snapshot/rooted.go`, `internal/snapshot/rooted_limits_test.go` (new).

**Steps.**

1. Add a `managerOpts []ManagerOption` field to `Service` and `WithServiceManagerOptions`, which appends to it.
2. `(*Service).managerOptions` returns those options, followed by `WithGitBinary` when `gitBinary` is set. Return a new
   slice each time.
3. `(*Rooted).newService` passes `WithServiceManagerOptions(r.managerOptions()...)` as well as the Git binary.
4. Correct the comments that say the limits are for maintenance: on `Rooted.limits`, `WithRootedLimits`,
   `WithRootedGlobalLimits` and `newService`. They cover captures too.

**Tests.** Each through `NewRooted`, with a real temporary workspace:

- `TestRootedCaptureUsesConfiguredGlobalLimit`: with `WithRootedLimits` whose global limit is too small for the workspace,
  `Track` fails with `ErrBudgetExhausted`.
- `TestRootedCaptureReadsGlobalLimitFresh`: with `WithRootedGlobalLimits`, a reader whose answer changes from too small to
  large enough makes the second `Track` succeed on the same `Rooted`.
- `TestBoundRootedCaptureKeepsLimits`: the same small limit applies through `Bound`.

**Verify.** `go test ./internal/snapshot -run 'Rooted' -count=1`

**Commit.** `snapshot: captures obey the configured storage limits`, ending with the line `Plan-step: 1`.

## Task 2 — Fewer waits for the disk

**Goal.** U2, U6.

**Files.** `internal/snapshot/object_writer.go`, `internal/snapshot/capture_test.go`.

**Steps.**

1. Set `incrementalFlushObjects` to 512 and `incrementalFlushBytes` to `64 << 20`.
2. Rewrite the constants' comment. The cost of a window is one Git process and one flush of the whole filesystem, and that
   flush waits for other programs' writes too, so on a busy disk it is most of a first capture. A capture cut short loses
   at most one window. Remove the sentence that says the limits are far below the verification limits.
3. Change nothing in `flushPending`: the order of verify, rename, flush and report stays.

**Tests.**

- `TestInterruptedCaptureKeepsPublishedBlobsForTheRetry` uses the constant, so it keeps its meaning. Run it, and keep its
  assertions.
- `TestFirstCaptureFlushesOncePerWindow`: write `2*incrementalFlushObjects + 1` small files through an `objectWriter` whose
  `barrier` counts its calls, then call `flushPending`. The count is 3.

**Verify.** `go test ./internal/snapshot -run 'Capture|Writer|Sync' -count=1`

**Commit.** `snapshot: flush a first capture in larger windows`, ending with the line `Plan-step: 2`.

## Task 3 — Share measured sizes between processes

**Goal.** U3.

**Files.** `internal/snapshot/usage_shared.go` (new), `internal/snapshot/usage_shared_test.go` (new),
`internal/snapshot/usage_cache.go`, `internal/snapshot/usage.go`, `internal/snapshot/usage_cache_test.go`.

**Steps.**

1. Write `usage_shared.go` with the contracts above, a function that turns a `workspaceUsageFingerprint` into its four
   identities, and one that reports whether an entry matches a fingerprint, a unit and a time. An entry measured in the
   future does not match.
2. Set `workspaceUsageTTL` to one hour. The fingerprint already detects every change the store makes. Update the comment.
3. In `usageWith`, when `reuseWorkspaceUsage` is set, load the file once for the pass and carry the map in `usageOptions`.
   In `measureWorkspaceUsageForPass`, look in memory first, then in that map. A match from the map is copied into memory
   with its original `MeasuredAt`, so passing between processes never extends its life.
4. When the pass ends without an error, a reusing pass that measured at least one store other than the active one saves the
   file: what it loaded, plus what this process knows, without expired entries and without stores that are gone. A pass
   that measured only the active store does not write.
5. The active workspace is still always measured fresh, and a plain `UsageContext` neither reads nor writes the file.
6. `(*Manager).forgetWorkspaceUsage` also removes the file. A missing file is not an error.
7. Update the file comment in `usage_cache.go`: the memory cache is per process, and the file shares it.

**Tests.** Clear the memory cache with the package function `forgetWorkspaceUsage()` to stand for a new process.

- `TestSharedUsageServesANewProcess`: after a reusing pass and a cleared memory cache, a second pass measures only the
  active store, and both report the same `GlobalAllocated`.
- `TestSharedUsageMeasuresAChangedStore`: a store changed by a capture in between is measured again.
- `TestSharedUsageExpires`: an entry `workspaceUsageTTL` old is measured again, also after it passed through memory.
- `TestSharedUsageIgnoresADamagedFile`: with invalid JSON, and with another version, the pass succeeds and replaces the
  file.
- `TestSharedUsageDropsStoresThatAreGone`: a removed store's entry is not in the next file that is written.
- `TestSharedUsageFileIsPrivateAndOutsideTheRoot`: its mode is 0600 (skip on Windows), and a pass reports no unknown entry.
- `TestForgetWorkspaceUsageRemovesTheSharedFile`.

**Verify.** `go test ./internal/snapshot -run 'Usage' -count=1`

**Commit.** `snapshot: share measured store sizes between processes`, ending with the line `Plan-step: 3`.

## Task 4 — Making room counts only what changed

**Goal.** U4.

**Files.** `internal/snapshot/retention.go`, `internal/snapshot/retention_test.go`.

**Steps.**

1. In `reclaimUntil`, replace `m.UsageContext(ctx)` with `m.UsageContextForActive`, passing `scope.workspace`, or
   `scope.currentWorkspace` when that is empty. A generation this loop removed or sealed changed its store's manifest, so
   that store is measured again and the loop sees the space it freed.
2. Leave the other two `UsageContext` calls in this file as they are: they belong to the maintenance sweep.

**Tests.**

- `TestReclaimForAdmissionMeasuresOnlyChangedStores`: with four other stores already measured and pressure that one
  deletion relieves, `workspaceUsageMeasureCount` grows by less than it would if every pass measured all of them. Assert
  the exact number and explain it in a comment.
- `TestReclaimForAdmissionSeesFreedSpace`: the same case deletes exactly one generation, the oldest.

**Verify.** `go test ./internal/snapshot -run 'Reclaim|Admission|Pressure' -count=1`

**Commit.** `snapshot: reclaim without measuring unchanged stores again`, ending with the line `Plan-step: 4`.

## Task 5 — A wait for the lock is not a failed snapshot

**Goal.** U5.

**Files.** `internal/snapshot/manager.go`, `internal/snapshot/admission.go`, `internal/snapshot/backoff_test.go`.

**Steps.**

1. Add `lockWaitBackoff` and a function `backoffFor(reason StoreReason) time.Duration` that returns it for
   `ReasonLockTimeout` and `captureBackoff` for every other reason. `noteCaptureFailure` uses it.
2. A lock wait never shortens a pause that is already running: when an entry exists that ends later, keep it.
3. The message in `AdmitAndCaptureWithCleanup` that says how long capture is suppressed uses `backoffFor` with the recorded
   reason.
4. `recordsCaptureSuppression` does not change.

**Tests.**

- `TestLockWaitBacksOffBriefly`: suppressed at once, and free again after `lockWaitBackoff`.
- `TestLockWaitKeepsALongerPause`: a lock wait recorded after a command timeout leaves the five minutes in place.
- `TestSuppressionMessageNamesTheActualPause`: after a lock wait the message says `15s`.

**Verify.** `go test ./internal/snapshot ./internal/agent -run 'Backoff|BacksOff|Suppress|Pause|LockWait|Snapshot' -count=1`

**Commit.** `snapshot: retry soon after waiting for the store lock`, ending with the line `Plan-step: 5`.

## Final verification

```bash
gofmt -l internal/snapshot
go vet ./internal/snapshot ./internal/agent ./internal/app
go test ./internal/snapshot ./internal/agent ./internal/app -count=1
GOOS=windows CGO_ENABLED=0 go vet ./internal/snapshot
GOOS=darwin CGO_ENABLED=0 go vet ./internal/snapshot
```

`gofmt -l` prints nothing. If a cross-platform vet already fails at the base commit, say so in the report and name the
error.

**Integration note.** Task 1 lets a store grow to the person's own limit, so tasks 3 and 4 must ship with it: a larger store
takes longer to count. Processes started before the release keep the old behaviour until they restart, and the two can use
one store together, because neither the lock nor the store's format changes.
