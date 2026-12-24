# B9 — Daemon lifecycle, recovery, project child, terminal, scheduler & tunnels hardening

- **Goal:** Fix the `agentRuntime.spawnErr` data race, stop `RuntimeForSession` from waking paused/recovering agents without lifecycle locking, eliminate the `drainRecovery` missed-wakeup race, serialize `projectChildFor` failure cleanup, propagate `Instance` changes in `tunnels.runner.reconcile`, clear cancelled `requestRestart` state, fix `terminal.go` use-after-close/nil-`Stdin` bugs, close `Child.readLoop` cancel leaks, make `runSchedule` async, and harden `operatorStateStore`, `SocketHandler`, and `internal/daemon`.
- **Non-goals:**
  - Do **not** import anything outside the Go standard library into `web/bridge/` (`TestWebIsStdlibOnly` must stay green).
  - Do **not** touch `egress_*`, `preview*`, `working_draft_*`, or `backlog_*` (owned by B8), `container.go`/`wsbuild.go`/`wspool.go` (owned by B10), or `factory_*.go`/`coordinator*.go` (owned by B11).
- **Assumptions:** Pure Go stdlib under `web/bridge/`; `CGO_ENABLED=1` for full-repo verification.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B9

## Contracts

No new cross-package exported interfaces are required. All fixes preserve existing method signatures in `web/bridge`, `internal/tunnels`, `internal/daemon`, and `internal/fleetprofile`.

---

## Task 1: Fix `spawnErr` data race, `RuntimeForSession` paused-agent wakeup, and `drainRecovery` missed wakeup

- **Goal:** Eliminate the Go data race on `agentRuntime.spawnErr`, prevent read routes from waking `DesiredPaused`/recovering agents or racing lifecycle transitions, and ensure `drainRecovery` never strands agents in `RecoveryWaiting`.
- **Files:**
  - `web/bridge/fleet.go`
  - `web/bridge/sessions.go`
  - `web/bridge/sessions_test.go`
  - `web/bridge/recovery.go`
  - `web/bridge/recovery_control_test.go`
  - `web/bridge/fleet_test.go`
- **Steps:**
  1. **`agentRuntime.spawnErr` race (`web/bridge/fleet.go:1019-1078, 1253-1265`):**
     - In `runtimeForAgent` (`L1020-1029`), `attachTargetFor` (`L1041-1055`), `runtimeForRoot` (`L1062-1077`), and `liveRuntimeForSession` (`L1253-1265`): read `spawnErr := rt.spawnErr` **inside** the `f.mu.Lock()` critical section alongside the map lookup before calling `f.mu.Unlock()`.
  2. **`RuntimeForSession` lifecycle safety (`web/bridge/fleet.go:1281-1332`, `web/bridge/sessions.go:54-55`):**
     - In `RuntimeForSession(id)` (`fleet.go:1293-1331`):
       - Refuse lazy start when `a.DesiredLifecycle == DesiredPaused` or when `rec, ok := f.Recovery(a.ID); ok && (rec.State == RecoveryWaiting || rec.State == RecoveryUncertain || rec.State == RecoveryFailed)` (return an appropriate error instead of silently spawning behind the operator's back).
       - Guard lazy start with `f.beginLifecycle(ctx, a.ID)` (using a bounded timeout context, e.g., `30 * time.Second`, never unbounded `context.Background()` on `f.slots.acquire`) and `defer f.endLifecycle(a.ID)`. Re-check `f.runtimeForAgent(a.ID)` after acquiring the lifecycle lock so concurrent callers do not spawn duplicate runtimes.
     - Verify `sessions.go:54-55` (`ResolveSession`) does not wake paused agents on pure read endpoints (such as `/stack` or `/roster` when no runtime is live).
  3. **`drainRecovery` missed wakeup (`web/bridge/recovery.go:667-672`):**
     - After `f.requeueRecovery(id)` on `errRecoveryNoSlot` (`L670`), check `if f.slots.available() > 0 { f.wakeRecovery() }` so a slot released between `tryAcquire()` failing and `requeueRecovery(id)` cannot strand `id` in `RecoveryWaiting`.
  4. Add tests under `-race`:
     - `fleet_test.go`: `TestRuntimeLookupSpawnErrNoRace` (concurrent `retainFailedRecovery` + `runtimeForAgent`/`attachTargetFor`/`runtimeForRoot`/`liveRuntimeForSession`).
     - `sessions_test.go`: `TestRuntimeForSessionDoesNotWakePausedAgent`.
     - `recovery_control_test.go`: `TestDrainRecoveryRequeueWakesWhenSlotBecomesAvailable`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestRuntimeLookupSpawnErr|TestRuntimeForSession|TestDrainRecovery|TestRecovery'` — all pass.
- **Commit:** `bh-9: task 1 — fix spawnErr race, RuntimeForSession lifecycle guard, and drainRecovery wakeup`

---

## Task 2: Fix `projectChildFor` concurrent startup race, linger/recycle bugs, `selfrestart` cancel cleanup, and `Child` lifecycle leaks

- **Goal:** Serialize failed `projectChild` cleanup before concurrent attaches retry, fix linger/recycle/shutdown hangs on project children, clear cancelled `requestRestart` status, and close `Child.readLoop` cancel leaks and `stopConfirmed` `os.ErrProcessDone` early returns.
- **Files:**
  - `web/bridge/projectchild.go`
  - `web/bridge/projectchild_test.go`
  - `web/bridge/restart.go`
  - `web/bridge/restart_test.go`
  - `web/bridge/selfrestart.go`
  - `web/bridge/selfrestart_test.go`
  - `web/bridge/child.go`
  - `web/bridge/child_test.go`
- **Steps:**
  1. **`projectChildFor` race & linger timer (`projectchild.go:182-191, 231-260, 279-369`):**
     - Ensure a failed child in `startProjectChild` is fully stopped *before* another concurrent `startProjectChildLocked` can bind the same viewer socket (e.g., hold a dedicated `startMu` across `startProjectChildLocked` + `stopChild(failed)` — never inverting `stopMu`/`mu` — or mark `pc.stopping` before releasing `pc.mu`).
     - In `projectChildFor` (`L184-190`): only call `f.forgetProjectChild(pc)` when `pc` has no live/ready child (and under check that another concurrent caller did not succeed in starting `pc`).
     - Do not arm the 30s `projectLinger` timer (`L346`) before `projectHandshake` finishes (or disarm linger on `startProjectChild` success) so a slow handshake cannot reap a freshly attached child.
  2. **`recycleProjectChild` readiness & shutdown (`restart.go:254-288`, `projectchild.go:422-433`):**
     - In `recycleProjectChild`, include `case <-f.done:` alongside `case <-ctx.Done():` so `fleet.Close()` does not stall up to 60s holding `f.sweepMu`.
     - After `<-marker`, check `pc.ready` under `pc.mu`; if `!pc.ready` (failed `reinitProjectChild` handshake), drop the unusable project child (`f.dropProjectChild(pc)`) instead of clearing `pc.restart` as if healthy.
  3. **`selfrestart` cancel cleanup (`selfrestart.go:308-341`):**
     - In `case <-ctx.Done():` and `case <-f.done:` (`L334-339`), lock `f.sweepMu` and clear `ownRestartState` (`f.setOwnRestart(nil)`) if `!f.selfFired` and `ownRestartState` currently holds `selfRestartRequested`.
  4. **`Child.readLoop` cancel leak & `stopConfirmed` (`child.go:682-694, 754-779, 339-342`):**
     - Pass `cancel` into `c.answerRequest(ctx, cancel, key, idRaw, method, params)` and call `defer cancel()` inside `answerRequest`. If `c.inbound[key]` already held a prior cancel func for a duplicate ID, invoke the old cancel before overwriting.
     - In `stopConfirmed` (`child.go:339-342`): if `signalCurrentResult(syscall.SIGTERM)` returns `os.ErrProcessDone`, do not return early as an error — continue waiting on `<-c.done` (bounded by the kill timer) so `abandonRecovery` observes the real exit.
  5. Add tests:
     - `projectchild_test.go`: `TestProjectChildConcurrentAttachAfterFailedHandshake`, `TestProjectChildLingerDoesNotReapDuringHandshake`.
     - `restart_test.go`: `TestRecycleProjectChildUnblocksOnFleetClose`, `TestRecycleProjectChildDropsUnreadyOnFailedReinit`.
     - `selfrestart_test.go`: `TestRequestRestartClearsOwnRestartStateOnCancel`.
     - `child_test.go`: `TestAnswerRequestCancelsContextOnReturn`, `TestStopConfirmedWaitsOnErrProcessDone`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestProjectChild|TestRecycleProjectChild|TestRequestRestart|TestAnswerRequest|TestStopConfirmed|TestChild'` — all pass.
- **Commit:** `bh-9: task 2 — fix projectChild race/recycle, selfrestart cancel state, and Child cancel/stopConfirmed`

---

## Task 3: Fix `terminal.go` timeout/Stdin bugs, async `runSchedule`, `operatorStateStore` temp file, and HTTP/nil-fleet guards

- **Goal:** Eliminate `terminal.go` use-after-close / `TerminalLog` leak / nil-`Stdin` panic, run cron schedules asynchronously so slow spawns cannot stall the ticker, use `os.CreateTemp` in `operatorStateStore.persist`, and fix `SocketHandler` `trustOwnerPath` + nil-fleet route guards.
- **Files:**
  - `web/bridge/terminal.go`
  - `web/bridge/terminal_test.go`
  - `web/bridge/schedules.go`
  - `web/bridge/schedules_test.go`
  - `web/bridge/operator_state.go`
  - `web/bridge/operator_state_test.go`
  - `web/bridge/http.go`
  - `web/bridge/recipes_http.go`
  - `web/bridge/runs.go`
  - `web/bridge/review.go`
  - `web/bridge/events.go`
  - `web/bridge/trustproject_test.go`
- **Steps:**
  1. **`terminal.go` (`L399-425, 457-506, 693-702`):**
     - In `finishTerminal` (`L467-472`): set `t.log = nil` under `t.mu` after `t.log.Close()` (and record `t.closed = true`).
     - In `pumpTerminal` (`L405-424`): check `t.closed` / `t.log != nil` under `t.mu` before writing to `t.log` or appending to `st.log` (or tombstone `t.key` in `TerminalLog.Forget` / skip `Append` after `t.closed`), preventing orphaned `TerminalLog` entries after `killTerminal`'s 3s timeout.
     - In `TerminalInput` (`L693`): nil-check `in := t.proc.Stdin(); if in == nil { return errors.New("bridge: terminal stdin unavailable") }`.
  2. **Async `runSchedule` (`schedules.go:146-185`):**
     - In `schedulerTick` (`L181`): spawn `go f.runSchedule(context.Background(), s.ID, now)` (with a `WaitGroup` or shutdown context if tracked on `f.sched`) so one slow schedule cannot block other due schedules or drop minute ticks (`f.sched.inflight[id]` already prevents double runs of the same schedule; set `inflight` before launching the goroutine).
  3. **`operatorStateStore.persist` atomic temp file (`operator_state.go:455-494`):**
     - Replace static `s.path + ".tmp"` with `os.CreateTemp(filepath.Dir(s.path), ".operator-state-*.tmp")`, `Chmod(0o600)`, `Write`, `Sync`, `Close`, `Rename`, and cleanup-on-error `os.Remove`.
  4. **Route & lock hygiene (`http.go`, `recipes_http.go`, `runs.go`, `review.go`, `events.go`):**
     - In `SocketHandler` (`http.go:306-355`): dispatch `trustOwnerPath` to `s.trustOwnerRoute(w, r)` so local-socket trust calls work as intended.
     - Guard `recipes_http.go`, `runs.go` (`listRuns`), and `review.go` handlers with `if !s.requireFleet(w) { return }` so bare-server mode never panics on `s.fleet == nil`.
     - In `EventLog.unsub` (`events.go:207-227`): capture `cb := l.OnUnsubscribe` under `l.mu` and invoke `cb(sessionID)` **after** `l.mu.Unlock()` to prevent lock-inversion deadlocks.
  5. Add tests:
     - `terminal_test.go`: `TestKillTerminalTimeoutDoesNotWriteClosedLogOrLeakKey`, `TestTerminalInputNilStdinReturnsError`.
     - `schedules_test.go`: `TestSchedulerTickDoesNotBlockOnSlowSchedule`.
     - `operator_state_test.go`: `TestOperatorStatePersistUsesUniqueTempFile`.
     - `trustproject_test.go`: `TestSocketHandlerRoutesTrustOwner`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestTerminal|TestKillTerminal|TestSchedul|TestOperatorState|TestSocketHandlerRoutesTrustOwner|TestEvents'` — all pass.
- **Commit:** `bh-9: task 3 — harden terminal close/stdin, async scheduler, operatorState temp file, and route guards`

---

## Task 4: Fix `tunnels` `Instance` reconcile and `internal/daemon` / `fleetprofile` / `cmd/webbridge` lifecycle edge cases

- **Goal:** Restart tunnels when `fleet.toml` edits `instance`, reject control characters in systemd unit specs, avoid false `:0` port collision errors, remove the `fleetprofile.Load` stat-then-read TOCTOU, and close `previewSrv` on `serveErr` shutdown.
- **Files:**
  - `internal/tunnels/tunnels.go`
  - `internal/tunnels/tunnels_test.go`
  - `internal/daemon/units.go`
  - `internal/daemon/units_test.go`
  - `internal/daemon/conflicts.go`
  - `internal/daemon/conflicts_test.go`
  - `internal/fleetprofile/profile.go`
  - `internal/fleetprofile/profile_test.go`
  - `cmd/webbridge/main.go`
- **Steps:**
  1. In `internal/tunnels/tunnels.go` (`reconcile`, `L189`): change `if kept && h.SSH == t.host.SSH && h.Marshal == t.host.Marshal` to `if kept && h.SSH == t.host.SSH && h.Marshal == t.host.Marshal && h.Instance == t.host.Instance`.
  2. In `internal/daemon/units.go` (`L96-124`): reject `\r` and `\n` in `UnitSpec` paths/env values (or return an error when rendering a spec containing newline control characters).
  3. In `internal/daemon/conflicts.go` (`loopbackPort`, `L404-419`): return `""` when port is `"0"` so two instances using ephemeral port `:0` are not flagged as colliding.
  4. In `internal/fleetprofile/profile.go` (`Load`, `L98-117`): open the file once (`os.Open`), call `f.Stat()` for ownership/mode verification, then `io.ReadAll(f)` instead of `os.Stat` followed by `os.ReadFile`.
  5. In `cmd/webbridge/main.go` (`L980-988`): close `previewSrv` (when non-nil) alongside `socketSrv` and `webSrv` on the `serveErr` shutdown path.
  6. Add tests:
     - `internal/tunnels/tunnels_test.go`: `TestReconcileRestartsTunnelWhenInstanceChanges`.
     - `internal/daemon/units_test.go`: `TestRenderSystemdRejectsNewlines`.
     - `internal/daemon/conflicts_test.go`: `TestCheckCollisionsIgnoresEphemeralZeroPort`.
- **Verify:** `go test -race -count=1 ./internal/tunnels/... ./internal/daemon/... ./internal/fleetprofile/... ./cmd/webbridge/...` — all pass.
- **Commit:** `bh-9: task 4 — reconcile tunnel instance edits and harden daemon units, port collisions, and shutdown`

---

## Final verification

```bash
go test -race -count=1 ./web/bridge -run 'TestWebIsStdlibOnly|TestRuntimeLookupSpawnErr|TestRuntimeForSession|TestDrainRecovery|TestProjectChild|TestRecycleProjectChild|TestRequestRestart|TestChild|TestTerminal|TestSchedul|TestOperatorState'
go test -race -count=1 ./internal/tunnels/... ./internal/daemon/... ./internal/fleetprofile/... ./cmd/webbridge/...
go build ./cmd/webbridge
go vet ./web/bridge/... ./internal/tunnels/... ./internal/daemon/... ./internal/fleetprofile/... ./cmd/webbridge/...
gofmt -l web/bridge internal/tunnels internal/daemon internal/fleetprofile cmd/webbridge
```

Expected: `TestWebIsStdlibOnly` and all tests pass with `-race`, `cmd/webbridge` builds cleanly, `go vet` and `gofmt -l` produce no output.
