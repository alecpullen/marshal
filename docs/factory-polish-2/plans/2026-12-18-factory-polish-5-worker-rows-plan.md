# Factory polish 5: workers observed as a set, a failed spawn settled, a stop that parks every row

Factory: `key: factory-polish-5-worker-rows`, `needs: []`, `notAlongside: []`.

Make `Observe`'s idle flags the conjunction over the item's live workers (R7),
make a tagged agent whose spawn never got a session settle the spawn as not
run (R8), and make `stop_worker` park every journal row whose runtime it
stopped (R9).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F7–F9,
  requirements R7–R9, decisions D6.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `factory-polish-5: task N — <title>`.

Re-read every anchor below on `main` before starting.

---

## Findings

1. **`web/bridge/factory_workers.go`.**
   - `factoryWorkers.Observe` is 1751–1880. The all-parked shortcut is 1777–1780
     (`obs.RuntimeKnown, obs.TurnIdle, obs.ActiveWorkKnown, obs.WorkIdle =
     true, true, true, true` when `matched > 0 && live == 0 && unaccounted ==
     0`). The per-worker loop assigns `obs.RuntimeKnown = true` (1849),
     `obs.TurnIdle = !workerRunning && pending == ""` (1863, only when
     `rt.reg.lookup` succeeds) and `obs.ActiveWorkKnown, obs.WorkIdle =
     decodeFactoryWork(raw)` (1866, only when `session/end_work` succeeds).
   - Consumers read the flags as one conjunction: `recoveryStopConfirmed`
     (`factory_recovery.go:336–348`), `parkWaiting`
     (`factory_controller.go:5610–5635`), the retry guard
     (`factory_controller.go:7247–7248`).
   - `StopFactoryWorkerRuntimes` is 2109–2131; `endFactoryRuntime` (2009–2033)
     marks each stopped agent record `FactoryParked = true`.
2. **`web/bridge/factory_recovery.go`.** `factorySpawnDidNotRun` is 324–334:
   it returns false if any `o.Workers` entry has `w.SpawnEffectID == e.ID`,
   regardless of `w.SessionID`. `recoveryOutcome`'s spawn case (360–367)
   requires `w.SessionID != ""`; `factoryAttestationRefusal` (1302–1305)
   refuses attestation for a spawn. `factoryLocalHost.Observe`
   (`factory_host.go:186–215`) lists tagged agents with their (possibly empty)
   `SessionID`.
3. **`web/bridge/factory_stop_worker.go`.**
   - `stopWorker` is 106–183; the `worker_runtime_stopped` history update is
     159–162; the settled-worker branch is 171–176 (`last :=
     saved.Workers[len-1]; !last.Parked && factoryAttestable(saved, last)` →
     `attestSettledWorker(saved, last, reason)`); otherwise
     `c.reconcile(ctx, saved, true, reason)` (179).
   - `attestSettledWorker` (`factory_recovery.go:1352–1373`) parks only
     `w.AgentID`; the reconcile attestation (`factory_recovery.go:1107–1135`)
     parks only its attested worker.
4. **Tests.** `web/bridge/factory_stop_worker_test.go` has the `stuckWorker`
   fixture, `newStuckWorker`, `stuckTurn`, `sw.stopCommand`, `sw.live()`,
   `sw.assertKept(t)`, `historyHas(item, kind)`, and
   `TestFactoryStopWorkerAttestsATurnItCannotRead` (line 194).
   `grep -rn 'Observe(' web/bridge/*_test.go` finds the observation fixtures;
   `grep -rn 'factorySpawnDidNotRun' web/bridge/*_test.go` finds the
   recovery/spawn fixtures.

## Contracts

No new exported types and no new package-level helper is required: the
conjunction lives in the locals of `Observe`'s third loop (Task 1). The one
new behaviour to write down is that a live worker whose runtime or active work
cannot be read contributes false, and parked workers contribute nothing
(D6).

---

## Task 1: `Observe` is the conjunction of its live workers

**Goal.** `obs.RuntimeKnown`, `obs.TurnIdle`, `obs.ActiveWorkKnown` and
`obs.WorkIdle` are true only when every matched, unparked worker has a readable
runtime, a known idle turn and known idle active work; single-worker values are
unchanged; parked workers still contribute nothing and the all-parked shortcut
still returns all true.

**Files.** `web/bridge/factory_workers.go`,
`web/bridge/factory_observe_test.go` (new).

**Steps.**

1. In `Observe`'s third per-worker loop (1836–1870), replace the four
   assignments with accumulated locals:
   - before the loop:
     `runtimeKnown, turnIdle, activeKnown, workIdle := true, true, true, true;
      liveWorkers := 0` (when the all-parked shortcut did not fire; if it did,
     the loop visits only parked workers and skips them, leaving the shortcut's
     values). Simplest: leave the shortcut's assignment to `obs`, and start
     locals as true only when live workers exist — track `liveWorkers`.
   - for each matched, unparked worker:
     - `liveWorkers++`;
     - `rt, err := w.fleet.runtimeForAgent(worker.AgentID)`; on error: keep the
       `AbsentWorkers` append, and set
       `runtimeKnown, turnIdle, activeKnown, workIdle = false, false, false, false`;
       then `continue`;
     - `runtimeKnown = runtimeKnown && true` (it stays true);
     - if `_, ok := rt.reg.lookup(worker.SessionID); ok`:
       `turnIdle = turnIdle && !w.fleet.workerRunning(...) && rt.reg.Pending(...) == ""`
       else `turnIdle = false`;
     - if `raw, err := rt.child.Request(... "session/end_work" ...); err == nil`:
       `known, idle := decodeFactoryWork(raw); activeKnown = activeKnown &&
       known; workIdle = workIdle && known && idle`
       else `activeKnown, workIdle = false, false`.
   - after the loop, when `liveWorkers > 0`, assign the four locals onto `obs`
     (do not overwrite the shortcut's true values when no live worker ran).
   Keep `obs.Children` appends, `StaleWorkers`, `AbsentWorkers`, git evidence
   and `LiveRuntimes` untouched.
2. Add `TestFactoryObserveIsTheConjunctionOfItsLiveWorkers` to
   `factory_observe_test.go`: with two live workers where one's turn is running
   and the other is idle, `Observe` returns `TurnIdle == false`; with active
   work failing to read on one worker, `ActiveWorkKnown == false`; with a
   single live worker the existing expectations still hold; an all-parked item
   still returns all four true. Reuse the fixture that builds a factory with
   fake runtimes (the one the existing `Observe` tests use).

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryObserveIsTheConjunctionOfItsLiveWorkers|TestFactoryObserve|TestFactoryStopWorker|TestFactoryRecovery' -count=1
```

Passes. Before the change the two-worker case returns true when the idle
worker was visited last.

---

## Task 2: A tagged agent with no session is a spawn that did not run

**Goal.** `factorySpawnDidNotRun` returns true when the only matching tagged
workers have an empty `SessionID`, so recovery settles the spawn as a definite
failure and `retry` is admitted.

**Files.** `web/bridge/factory_recovery.go`,
`web/bridge/factory_spawn_recovery_test.go` (new).

**Steps.**

1. In `factorySpawnDidNotRun` (324–334), change the loop to:

   ```go
   for _, w := range o.Workers {
       if w.SpawnEffectID == e.ID && w.SessionID != "" {
           return false
       }
   }
   ```

   Update the doc comment: a tagged agent the spawn never gave a session to
   proves nothing was started.
2. Add `TestFactorySpawnWithATagAndNoSessionSettlesAsNotRun`: build an item
   with an uncertain `spawn` effect whose ownership tag exists as an agent
   record with `SessionID == ""` (as `fleet.go` leaves it on a failed
   `startRuntime`/`session/new`), drive `reconcile` (or `AdvanceFactory` with
   the observation the local host returns) and assert the effect completes
   with a definite error (no `recovery` decision stuck on it) and a `retry` is
   then admitted by `factoryAdmittedActions` / `factoryApplyCommandFrom`.
   Use the existing recovery/spawn fixture (search with
   `grep -rn 'factorySpawnDidNotRun\|recoveryOutcome' web/bridge/*_test.go`).

**Verify.**

```bash
go test ./web/bridge -run 'TestFactorySpawnWithATagAndNoSessionSettlesAsNotRun|TestFactorySpawn|TestFactoryRecovery' -count=1
```

Passes. Before the change the spawn stays uncertain and `retry` is refused.

---

## Task 3: `stop_worker` parks every row whose runtime it stopped

**Goal.** After `stop_worker`, every journal worker row whose runtime
`StopFactoryWorkerRuntimes` stopped is `Parked: true` (in addition to the
worker the attestation/reconcile path parks).

**Files.** `web/bridge/factory_stop_worker.go`,
`web/bridge/factory_stop_worker_test.go`.

**Steps.**

1. In `stopWorker`, after the `worker_runtime_stopped` update (159–162) and
   after the settlement call (`attestSettledWorker` at 172 or `reconcile` at
   179) has produced `result`, run one follow-up update on `result` (when
   `err == nil`) that walks `dst.Workers` and sets `Parked = true` on every
   row whose `AgentID` is in `stopped`. Do this **after** the settlement so the
   `!last.Parked` branch at 171 still selects `attestSettledWorker` exactly as
   today; keep `c.Wake()` after it. Factor the loop into a small local/helper
   if convenient.
2. In `factory_stop_worker_test.go`, add
   `TestFactoryStopWorkerParksEveryWorkerItStopped`: a `stuckWorker` item with
   two live workers (the fixture's own worker plus a second live one), a
   `recovery` decision and the stopped list covering both; run
   `stop_worker`, assert every `got.Workers` row whose `AgentID` was stopped has
   `Parked == true`, and `factoryHoldsLane(got) == false`. Follow the existing
   two-worker setup in `TestFactoryStopWorkerAttestsATurnItCannotRead` /
   the recovery tests.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryStopWorkerParksEveryWorkerItStopped|TestFactoryStopWorker|TestFactoryRecovery' -count=1
```

Passes. Before the change the non-attested stopped row stays unparked and
`factoryHoldsLane` is true.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- No contract or Dart change; journals replay unchanged.
- If factory-polish 2 has landed (attestation names the effect's worker), the
  settlement path parks that worker and this task's follow-up update parks the
  remaining stopped rows; both changes coexist because the follow-up is after
  the settlement.
- An item mid-flight with an uncertain spawn from before this change settles on
  its next recovery pass (no re-tag needed).
