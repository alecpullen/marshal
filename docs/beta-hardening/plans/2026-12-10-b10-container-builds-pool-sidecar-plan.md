# B10 — Container transport, workspace builds, warm pool, mounts & egress sidecar hardening

- **Goal:** Fix premature socket close in `containerTransport.Signal` (preserving `Stop()`-before-`RemoveTree` ordering) and `docker wait` goroutine/process leaks in `containerTransport.Wait`, fix the >1 MiB pipe deadlock and ignored `ctx` in `wsbuild.go`/`derive.go`/`wsspawn.go`, eliminate warm-pool container leaks and `deleteWorkspace`/`adopt`/`discard` races, rate-limit `EgressSidecar.reportBlocked` and drain shutdown cleanly, remove orphaned `marshal-egress` containers on setup failure, and tighten mount/file-source/netlog edge cases.
- **Non-goals:**
  - Do **not** import anything outside the Go standard library into `web/bridge/` (`TestWebIsStdlibOnly` must stay green).
  - Do **not** touch `egress_proxy.go`/`egress_inject.go`/`previewrelay.go` (owned by B8), `projectchild.go`/`recovery.go`/`schedules.go` (owned by B9), or `factory_*.go`/`coordinator*.go` (owned by B11).
- **Assumptions:** Pure Go stdlib under `web/bridge/`; `CGO_ENABLED=1` for full-repo verification.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B10

## Contracts

No new cross-package exported types are required. Internal helpers added inside `web/bridge` (`buildDerivedStream`, `ensureDerivedImage`, `buildDerived`, `runWorkspaceSetup`) accept `ctx context.Context` as their first parameter (or propagate an existing `ctx`) across all callers in `web/bridge/`.

---

## Task 1: Fix `containerTransport.Signal` ordering, `containerTransport.Wait` `docker wait` leak, and exited-container cleanup

- **Goal:** Ensure `Child.Stop()` waits for `docker stop` / container exit before returning (so `RemoveTree` never races live container I/O), cancel `docker wait` subprocesses when `Wait()` returns on `<-lost`, and detect exited leftover containers cleanly.
- **Files:**
  - `web/bridge/container.go`
  - `web/bridge/container_test.go`
  - `web/bridge/terminal.go`
- **Steps:**
  1. In `web/bridge/container.go`:
     - Add `stopping bool` (guarded by `c.mu`) on `containerTransport`.
     - In `(*containerTransport).Signal` (`L399-408`): mark `c.stopping = true` under `c.mu` and run `c.exec("stop", c.cfg.Name)` **before** closing `c.conn` (or close `c.conn` only after `stop` finishes / when `Wait()` ignores `<-lost` while `c.stopping` is true). Either way, `Wait()` must wait for `<-waitErr` (actual container termination) once `Signal`/`Kill` has been invoked so `Child.Stop()` never returns while the container is still writing to `/work`.
     - In `(*containerTransport).Wait` (`L369-392`): create `waitCtx, cancel := context.WithCancel(context.Background())` with `defer cancel()`, and run `wait` via `c.execCtx(waitCtx, "wait", c.cfg.Name)` (using `exec.CommandContext` when not using a fake `runner`) so returning on `<-lost` immediately kills and reaps the `docker wait` subprocess instead of leaking it on every idle reconnect.
     - In `listAgentContainers` (`L298-305`): include `-a` (or check exited containers before `start()`) so a leftover exited container with `c.cfg.Name` does not cause name conflicts on restart.
  2. In `web/bridge/terminal.go` (`OpenWorkspaceShell`, `L946`): call `egressAttachedAs` (matching regular container spawns) so workspace shells get their egress IP pinned when egress is active.
  3. In `web/bridge/container_test.go`, add:
     - `TestContainerSignalWaitsForStopBeforeWaitReturns`: fake `runner` blocks `"stop"`/`"wait"` on a gate, calls `Signal(SIGTERM)` + `Wait()`, and asserts `Wait()` does NOT return `errLostConn` before `"wait"` finishes.
     - `TestContainerWaitCancelsWaitCmdOnLostConn`: verifies closing `c.lost` cancels the `waitCtx` passed to `execCtx` cleanly without leaking a goroutine.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestContainer|TestRootless'` — all pass.
- **Commit:** `bh-10: task 1 — fix containerTransport Signal stop ordering and Wait subprocess leak`

---

## Task 2: Fix `buildDerivedStream` >1 MiB pipe deadlock, propagate `ctx` to build/setup commands, and tighten mount/file-source validation

- **Goal:** Prevent `buildDerivedStream` from deadlocking on >1 MiB build output lines, make workspace builds and `[setup].run` containers cancellable via `ctx` (cleaning up `marshal-setup-<id>`), and block `src = "."` and parent directories of reserved mount targets.
- **Files:**
  - `web/bridge/wsbuild.go`
  - `web/bridge/wsbuild_test.go`
  - `web/bridge/derive.go`
  - `web/bridge/derive_test.go`
  - `web/bridge/wsspawn.go`
  - `web/bridge/wsspawn_test.go`
  - `web/bridge/mounts_test.go`
- **Steps:**
  1. **Pipe deadlock & `ctx` propagation (`wsbuild.go:209-243, 353-378`, `derive.go:43-131`, `wsspawn.go:290-300`):**
     - In `buildDerivedStream` (`wsbuild.go:225-242`): accept `ctx context.Context`, run `exec.CommandContext(ctx, runtime, "build", ...)`, add `defer pr.Close()` inside the scanner goroutine (closing the read end even if `sc.Scan()` stops on `bufio.ErrTooLong` so `pw` unblocks instead of deadlocking `cmd.Wait()`), and capture/drain or use `bufio.Reader` so long lines never stall `buildLimiter`.
     - Propagate `ctx` into `ensureDerivedImage`, `buildDerived`, `runRuntimeCtx` (adding a context-aware helper alongside `runRuntime` for existing callers), and `runWorkspaceSetup`.
     - In `runWorkspaceSetup` (`wsspawn.go:290-300`): pass `--name marshal-setup-<id>` (already named or generate unique name) and when `ctx.Err() != nil`, run a short background `rm -f` on that setup container so cancelled spawns never leave orphaned setup containers behind.
  2. **Mount & `doc.Files` validation (`wsspawn.go:43-81, 151`):**
     - In `doc.Files` validation (`wsspawn.go:151`): reject `src == "."`, `strings.HasPrefix(src, "./")`, and `path.Clean(src) == "."` so a template cannot mount the entire `files/` directory.
     - In `validateMountTarget` (`wsspawn.go:43-81`): in addition to blocking reserved paths and their subpaths, block mounting directly onto an ancestor directory of a reserved target (`/`, `/run`, `/var`, `/var/run`, `/usr`, `/usr/local`, `/usr/local/bin`) and block `/usr/local/bin/marshal`.
  3. Add tests:
     - `wsbuild_test.go`: `TestBuildDerivedStreamLongLineDoesNotDeadlock`, `TestBuildDerivedStreamRespectsContextCancel`.
     - `wsspawn_test.go`: `TestWorkspaceFilesRejectsDotSource`, `TestValidateMountTargetRejectsReservedAncestors`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestBuildDerived|TestDerive|TestWorkspace|TestValidateMount|TestMounts'` — all pass.
- **Commit:** `bh-10: task 2 — fix buildDerivedStream pipe deadlock, ctx cancellation, and mount/file validation`

---

## Task 3: Fix warm-pool container leaks & races (`wspool.go`) and egress sidecar / `NetLog` hygiene

- **Goal:** Prevent orphaned warm-pool containers during concurrent `deleteWorkspace`/`adopt`/`discard`, clean up `marshal-egress` if `network connect` fails, rate-limit `EgressSidecar.reportBlocked`, drain `ServeEgress` cleanly on shutdown, and synchronize `NetLog.Append`.
- **Files:**
  - `web/bridge/wspool.go`
  - `web/bridge/wspool_test.go`
  - `web/bridge/wshttp.go`
  - `web/bridge/egress_control.go`
  - `web/bridge/egress_fleet.go`
  - `web/bridge/egresshost_test.go`
  - `web/bridge/netlog.go`
  - `web/bridge/netlog_test.go`
- **Steps:**
  1. **Warm pool races & leaks (`wspool.go:134-165, 247-274, 351-365`):**
     - Add a per-template generation counter `gen map[string]uint64` (guarded by `p.mu`) incremented in `drop(name)` and `dropExcept(name, version)`. Capture `g := p.gen[name]` before unlocking `p.mu` for `p.start(...)` (`L152-154`); after re-locking `p.mu`, if `p.gen[name] != g` (template deleted or updated while starting), unlock and immediately `p.discard(entry)` instead of appending to `p.idle`.
     - In `adopt()` (`L357-365`): remove the `if !pooled { return }` early return so surviving `marshal-pool-*` containers from a template deleted or scaled to `0` before restart are still discovered and killed.
     - In `discard()` (`L250-254`): use `rm -f` (instead of `kill`) so the container is gone before `os.RemoveAll` removes its directory.
  2. **Egress sidecar & `ensureSidecar` (`egress_control.go:145-151, 244-282`, `egress_fleet.go:147-161`):**
     - In `ensureSidecar` (`egress_fleet.go:147-161`): if `f.runRuntime(rt, "network", "connect", outside, egressContainer)` or any post-start step fails, run `f.runRuntime(rt, "rm", "-f", egressContainer)` before returning the error.
     - In `EgressSidecar.reportBlocked` (`egress_control.go:145-151`): deduplicate/rate-limit `(agentID, host)` (e.g. a map of last-reported timestamps under a mutex with a bounded window / semaphore) instead of spawning an unbounded goroutine on every blocked request.
     - In `ServeEgress` (`egress_control.go:244-282`): derive a cancellable `runCtx, cancelRun := context.WithCancel(ctx)`, run `sc.Run(runCtx)` tracked by a `sync.WaitGroup`, and on either `<-ctx.Done()` or `<-errc`, cancel `runCtx`, shut down both `psrv` and `csrv` with a bounded timeout, and `wg.Wait()` so final `shipRecords` flushes complete before returning.
  3. **`NetLog` synchronization & retention (`web/bridge/netlog.go:134-198, 279-296`):**
     - Guard `.jsonl` file writes in `Append` (or use a dedicated `fileMu`) so concurrent `Append` and `Requests` reads do not race on partial lines, and prune expired day keys from `byWS` / `byAgnt` periodically (not only at startup).
  4. Add tests:
     - `wspool_test.go`: `TestPoolFillDiscardsContainerIfDroppedConcurrently`, `TestPoolAdoptCleansContainersWhenPoolScaledToZero`.
     - `egresshost_test.go`: `TestEnsureSidecarRemovesContainerOnNetworkConnectFailure`, `TestEgressSidecarDeduplicatesBlockedReports`.
     - `netlog_test.go`: `TestNetLogConcurrentAppendAndReadNoRace`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestPool|TestEnsureSidecar|TestEgressSidecar|TestNetLog'` — all pass.
- **Commit:** `bh-10: task 3 — fix warm-pool leaks, egress sidecar cleanup/drain, and netlog concurrency`

---

## Final verification

```bash
go test -race -count=1 ./web/bridge -run 'TestWebIsStdlibOnly|TestContainer|TestBuildDerived|TestDerive|TestPool|TestEnsureSidecar|TestEgressSidecar|TestNetLog|TestValidateMount|TestMounts'
go build ./cmd/webbridge
go vet ./web/bridge/... ./cmd/webbridge/...
gofmt -l web/bridge cmd/webbridge
```

Expected: `TestWebIsStdlibOnly` and all tests pass with `-race`, `cmd/webbridge` builds cleanly, `go vet` and `gofmt -l` produce no output.
