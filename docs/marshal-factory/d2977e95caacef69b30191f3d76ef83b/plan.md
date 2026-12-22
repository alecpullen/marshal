# Factory worker temp space — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-worker-tmp`
**Needs** None. **Not alongside** `factory-self-resolving-stops` (both edit
`factoryStreamStalled`).
**Authored against** `main` at `816af761b` (after #668). Re-find the anchors on
your base.
**Skill:** `marshal-writing-plans`

## Goal

Factory worker host processes build in a temp root of their own, which the
daemon removes when the runtime ends. A sweeper reclaims orphans and leaked
`go-build*` directories. A run that fails because the disk is full is cleaned
up and retried within the stall budget, instead of parking for a person.

## Non-goals

- Containerized agents: they have their own `/tmp`.
- Project children and ordinary agents: their environment is unchanged.
- Cleaning any path outside `<stateDir>/tmp/` other than old, unreferenced
  `go-build*` directories under `os.TempDir()`.

## Assumptions

- Host agents are built in `Fleet.newRuntime` (`web/bridge/fleet.go`, the
  `if a.Workspace == nil {` branch, `child := &Child{MarshalBin: marshalBin}`).
  `Child.Env []string` (`child.go`) is nil there, so the child inherits
  `os.Environ()`. `os/exec` keeps the last value of a duplicated key, so
  appending overrides it.
- A factory worker is an `Agent` with `FactoryItemID != ""` (`workspace.go`).
- There are two runtime ends:
  - `Fleet.releaseAgent(id, destroy)` (`fleet.go`): stop, discard, and
    ownership releases (`factory_ownership.go`);
  - `Fleet.endFactoryRuntime` (`factory_workers.go`): park, after
    `rt.child.stopConfirmed()`.

  A re-exec reattach calls neither.
- `Fleet.StartRecovery(ctx)` (`fleet.go`) runs once at daemon start.
- Stall retry is classified by `factoryStreamStalled(runErr)` in
  `FactoryController.finishEffect` (`factory_controller.go`), and settled with
  `settleStreamStalled` within `factoryStallRetryLimit`
  (`factory_workers.go`).

## Contracts

```go
// web/bridge/worker_tmp.go (new)

// workerTmpDir is the temp root a factory worker's host process builds in.
func workerTmpDir(stateDir, agentID string) string {
	return filepath.Join(stateDir, "tmp", agentID)
}

// workerTmpEnv returns os.Environ() with TMPDIR and GOTMPDIR pointing at dir.
func workerTmpEnv(dir string) []string

// removeWorkerTmp removes the agent's temp root; a missing root is not an error.
func (f *Fleet) removeWorkerTmp(agentID string)

// workerTmpSweep removes orphaned roots and stale, unreferenced go-build dirs.
// referenced reports whether any process has the path as its cwd or holds a
// file under it open; nil means the go-build part is skipped.
type workerTmpSweep struct {
	stateDir   string
	sysTmp     string
	maxAge     time.Duration // 6h for go-build dirs
	now        func() time.Time
	live       func(agentID string) bool
	referenced func(path string) bool
}
func (s workerTmpSweep) run() (removed int, bytes int64)

// web/bridge/worker_tmp_linux.go / worker_tmp_other.go
func procReferencedPaths() func(path string) bool // Linux: /proc/*/cwd and /proc/*/fd; other: nil

// web/bridge/factory_workers.go
// factoryDiskFull reports whether a worker result failed because a filesystem
// was full.
func factoryDiskFull(err error) (string, bool)

const workerTmpSweepInterval = time.Hour
```

## Task 1: per-worker temp root

**Goal:** a factory worker's host child gets its own `TMPDIR` and `GOTMPDIR`.

**Files:**
- `web/bridge/worker_tmp.go` (new)
- `web/bridge/fleet.go`
- `web/bridge/worker_tmp_test.go` (new)

**Steps:**
1. Create `worker_tmp.go` with `workerTmpDir` and `workerTmpEnv`. The env
   function copies `os.Environ()` and appends `"TMPDIR="+dir` and
   `"GOTMPDIR="+dir`.
2. In `newRuntime`'s host branch, after `child := &Child{MarshalBin: marshalBin}`,
   add the following when `a.FactoryItemID != "" && f.stateDir != ""`:
   - `dir := workerTmpDir(f.stateDir, a.ID)`;
   - `os.MkdirAll(dir, 0o700)`, returning
     `fmt.Errorf("bridge: create worker temp dir: %w", err)` on failure;
   - `child.Env = workerTmpEnv(dir)`.

**Tests:**
- `TestFactoryWorkerChildGetsTempRoot`: a fleet with a temp `stateDir`, and
  `newRuntime` for an agent with `FactoryItemID` set. `child.Env` has `TMPDIR`
  and `GOTMPDIR` equal to `<stateDir>/tmp/<id>`, and the directory exists with
  mode 0700.
- `TestOrdinaryAgentChildKeepsEnv`: without `FactoryItemID`, `child.Env` is nil.

**Verify:** `go test ./web/bridge -run 'TempRoot|KeepsEnv' -count=1` passes.

## Task 2: remove the root when the runtime ends

**Goal:** park, stop and discard remove the root; a reattach keeps it.

**Files:**
- `web/bridge/worker_tmp.go`
- `web/bridge/fleet.go`
- `web/bridge/factory_workers.go`
- `web/bridge/worker_tmp_test.go`

**Steps:**
1. Implement `removeWorkerTmp`: return if `f.stateDir == ""`; otherwise
   `os.RemoveAll(workerTmpDir(f.stateDir, agentID))`, logging a failure with
   `slog.Default().Warn("webbridge: remove worker temp dir failed", "agent", agentID, "err", err)`.
2. In `releaseAgent`, after the runtime is removed from `f.runtimes` and its
   child stopped, call `f.removeWorkerTmp(id)` when the agent is a factory
   worker. Read the agent with `f.ws.Agent(id)`; if the record is gone, remove
   anyway.
3. In `endFactoryRuntime`, after `rt.child.stopConfirmed()` succeeds, call
   `f.removeWorkerTmp(<the worker's agent id>)`. Use the agent id variable the
   function already holds.

**Tests:**
- `TestParkRemovesWorkerTempRoot`: use the existing park test fakes in
  `factory_workers_test.go`. Create the dir, park, and the dir is gone.
- `TestStopAgentRemovesWorkerTempRoot`.
- `TestReattachKeepsWorkerTempRoot`: the re-exec reattach path (find the socket
  reattach test in `fleet_test.go` that covers `Socket` options) leaves the dir
  in place.

**Verify:** `go test ./web/bridge -run 'WorkerTempRoot' -count=1` passes.

## Task 3: sweeper

**Goal:** orphan roots and leaked `go-build*` dirs are reclaimed at start and
hourly.

**Files:**
- `web/bridge/worker_tmp.go`
- `web/bridge/worker_tmp_linux.go` (new, `//go:build linux`)
- `web/bridge/worker_tmp_other.go` (new, `//go:build !linux`)
- `web/bridge/fleet.go`
- `web/bridge/worker_tmp_test.go`

**Steps:**
1. `workerTmpSweep.run`:
   - For each entry of `<stateDir>/tmp`, if `!s.live(name)`, `RemoveAll` it and
     count its bytes (`filepath.WalkDir` sum before removal).
   - If `s.referenced != nil`, then for each `go-build*` directory directly
     under `s.sysTmp` whose mtime is older than `now-maxAge` and which
     `!referenced(path)`, `RemoveAll` it and count it.
2. `procReferencedPaths` (Linux): read `/proc/[0-9]*/cwd` and
   `/proc/[0-9]*/fd/*` with `os.Readlink`, skipping permission errors. Return a
   closure that answers `strings.HasPrefix(link, path+"/") || link == path` for
   any link. On other platforms, return nil.
3. In `StartRecovery`, start the sweeper once (a `sync.Once` on `Fleet`):
   - `live` is "the agent exists in `f.ws.Agents()` and has a runtime in
     `f.runtimes`" (read under `f.mu`);
   - run it immediately, then every `workerTmpSweepInterval`;
   - log `slog.Default().Info("webbridge: swept worker temp space", "removed", n, "bytes", b)`
     when `n > 0`;
   - stop when `ctx` is done.

**Tests:**
- `TestSweepRemovesOrphanRoots`: two roots, one live. Only the other is removed.
- `TestSweepRemovesStaleUnreferencedGoBuild`: three `go-build*` dirs under a
  fake `sysTmp`:
  - old and unreferenced: removed;
  - fresh: kept;
  - old and referenced: kept.

  Use an injected `now` and `referenced`.
- `TestSweepSkipsGoBuildWhenReferencedNil`.

**Verify:** `go test ./web/bridge -run 'Sweep' -count=1` passes.

## Task 4: disk-full results retry after cleanup

**Goal:** a worker result that names a full disk is cleaned up and retried
within the stall budget.

**Files:**
- `web/bridge/factory_workers.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_workers_test.go`

**Steps:**
1. `factoryDiskFull(err)`: match, case-insensitively, `no space left on device`,
   `enospc`, `disk exhaustion` and `disk full` in `err.Error()`. Return the text
   and true.
2. In `finishEffect`, beside `stallCause, stalled := factoryStreamStalled(runErr)`:
   - if `!stalled`, call `factoryDiskFull(runErr)`;
   - if that matches, run the sweep synchronously (expose
     `func (f *Fleet) SweepWorkerTmp()` and reach it through the same
     `c.effects` type assertion pattern as `factoryWorktreeCheckpointer`);
   - then set `stalled = true` and `stallCause = "disk full: " + cause`.

   The existing stall path then re-dispatches within `factoryStallRetryLimit`.
3. When the budget is spent, the existing `worker_failed` reason already
   carries `stallCause`. Append the free space of the filesystem holding
   `os.TempDir()`, using `syscall.Statfs` in the Linux file and nothing
   elsewhere, as ", <N> GiB free on <path>".

**Tests:**
- `TestDiskFullResultIsRetriedAfterSweep`: an executor returns an error
  containing "no space left on device". The item gets a `stall_retry` event, and
  the sweep is called once.
- `TestDiskFullExhaustsToWorkerFailed`: after `factoryStallRetryLimit` disk-full
  results, the decision is `worker_failed` and names disk full.

**Verify:** `go test ./web/bridge -run 'DiskFull' -count=1` passes.

## Task 5: docs

**Files:** `docs/dev-loop.md`.

**Steps:** add a short "Factory worker temp space" section covering the root
path, when it is removed, the hourly sweep, and the disk-full retry.

**Verify:** none beyond review.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge -count=1
go test ./web/bridge -run TestWebIsStdlibOnly -count=1
scripts/test.sh
```
