# A factory worker's temporary folder has a short path: implementation plan

**Goal.** Tests that open unix sockets pass inside a factory worker, because its temporary folder has a short path.

**Spec.** `docs/factory-worker-short-tmp/feature-spec.md` (S1 to S4).

**Base commit.** `293a469cc` on `main`.

**Non-goals.** No change to container agents, to agents a person starts, to the shared build cache, or to how long
anything is kept.

**Assumptions.**

- `web/bridge/worker_tmp.go` owns the folder: `workerTmpDir(stateDir, agentID)` names it, `removeWorkerTmp` removes it,
  and `workerTmpSweep` reclaims what is left. `newRuntime` in `web/bridge/fleet.go` makes it with mode 0700.
- `web/` uses the standard library only.
- Tests build fleets of their own and must not write to `/var/tmp`.

## Contracts

In `web/bridge/worker_tmp.go`:

```go
// workerTmpRootFor names the folder that holds the temp roots of the workers of
// the daemon whose state is in stateDir: <base>/marshal-<uid>-<8 hex of stateDir>.
// It is short, so a unix socket opened under a worker's temp root fits the
// system's limit, and it differs between daemons, so neither sweeps the other's.
func workerTmpRootFor(base string, uid int, stateDir string) string

// openWorkerTmpRoot makes root, or takes the one that is there, and answers it
// only when it is a real directory, owned by uid, that nobody else may enter.
func openWorkerTmpRoot(root string, uid int) error

// UseShortWorkerTmp puts the workers' temp roots under base, "/var/tmp" in the
// daemon. When the folder cannot be made private the roots stay under the state
// directory, and the reason is logged once. Call it before the fleet starts.
func (f *Fleet) UseShortWorkerTmp(base string)

// workerTmpDir is the temp root a factory worker's host process builds in.
func (f *Fleet) workerTmpDir(agentID string) string
```

`Fleet` gains `workerTmpRoot string`: "" means `<stateDir>/tmp`, as today.

## Task 1 — The short folder

**Goal.** S1, S2, S3.

**Files.** `web/bridge/worker_tmp.go`, `web/bridge/worker_tmp_test.go`, `web/bridge/fleet.go`, `cmd/webbridge/main.go`.

**Steps.**

1. Add the declarations above. The 8 hex characters are the start of the SHA-256 of the cleaned, absolute state
   directory.
2. In `openWorkerTmpRoot`, make the folder with `os.Mkdir` and mode 0700, accept one that already exists, then
   check it with `os.Lstat`: a directory and not a link, owned by `uid`, with no permission for group or others.
   Tighten the permissions when only they are wrong. Read the owner in a file with a build tag for the systems
   that have one; on any other system answer an error, so the old place is used.
3. Replace each call of the function `workerTmpDir(f.stateDir, …)` with the method, and remove the function. The
   method uses `workerTmpRoot` when it is set, else `<stateDir>/tmp`.
4. In `cmd/webbridge/main.go`, call `UseShortWorkerTmp("/var/tmp")` straight after `bridge.NewFleet`.

**Tests.** Use `t.TempDir()` as the base in all of them.

- `TestWorkerTmpRootIsShort`: with base `/var/tmp`, a four digit uid and a 16 character agent id, the path has at most
  50 characters. It creates nothing.
- `TestTwoDaemonsHaveTheirOwnTmpRoot`
- `TestAWorkerBuildsInTheShortRoot`: the child's `TMPDIR` and `GOTMPDIR` are the new folder, with mode 0700.
- `TestALinkedTmpRootIsRefused`: the workers use the state directory instead.
- `TestAnOpenTmpRootIsTightened`
- `TestAFleetKeepsTheOldRootUnlessTold`

**Verify.** `go test ./web/bridge/ -run 'Tmp'` and `go build ./cmd/webbridge`

**Commit.** `Short worker temp paths: Task 1 — the short folder`, ending with the line `Plan-step: 1`

## Task 2 — Clean-up covers both places

**Goal.** S4.

**Files.** `web/bridge/worker_tmp.go`, `web/bridge/worker_tmp_test.go`, and the paragraph on worker temp space in
`docs/factory-worker-tmp/feature-spec.md` if that file is on `main`.

**Steps.**

1. Give `workerTmpSweep` the list of folders that hold workers' roots: the short one when it is set, and always
   `<stateDir>/tmp`. Run the same loop over each. Keep the rules for a live worker as they are.
2. `removeWorkerTmp` removes the worker's root in both places.
3. The start-up sweep must never remove the root of a worker that is still running in the old place after an update.

**Tests.**

- `TestTheSweepClearsAnOrphanInEitherPlace`
- `TestTheSweepKeepsALiveWorkerInTheOldPlace`
- `TestParkingRemovesTheRootInBothPlaces`

**Verify.** `go test ./web/bridge/ -run 'Tmp|Sweep|Park'`

**Commit.** `Short worker temp paths: Task 2 — clean-up covers both places`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./web/... ./cmd/...`, `gofmt -l web cmd`, `go test ./web/...`, `git diff --check`

**Integration note.** Nothing depends on this. The change takes effect for workers started after the next deploy.
