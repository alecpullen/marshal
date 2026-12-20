# Factory scheduler: non-blocking dispatch for slow checkout and forge effects — plan

**Factory key** `factory-sched-4-async-dispatch`
**Needs** `key:factory-sched-2-tick-throughput`.
**Not alongside** `e0220df12eff464a4f54f47a740a033b` (Factory queue parallelism 1), `b578bb15907db73f99dd368f1a3ede49` (Factory queue parallelism 5), `key:factory-sched-1-pool-failover`, `key:factory-sched-3-placement-defer`.
**Spec** `04-factory-async-dispatch-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-sched-4: task N — <title>`.

**Goal** Stop slow non-turn effects (`spawn`, `resume`, `seed`, `restack`,
`update`, `publish`, `park`, `create_pr`, `set_ready`, `set_draft`) from
blocking `FactoryController.tick()`, while guarding agent-slot admission against
concurrent async `spawn`/`resume` oversubscription.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md`, `web/bridge/factory_controller.go` (lines 6665–6875 and
7230–7360), `web/bridge/factory_effects.go` (lines 1350–1360), and
`web/bridge/factory_slot_wait_test.go` before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes (`TestFactoryJournalBytesStable`).
- Every test in `./web/bridge` passes under `go test -race`.

## Review focus

- A slow `spawn`, `restack`, or `park` on item A never blocks item B in the same
  `tick()`.
- Two items cannot both admit an async `spawn`/`resume` when only one agent slot
  is free; once one settles (or fails), the pending slot reservation is released
  and `c.Wake()` runs.
- `Quiesce()` waits cleanly for all async non-turn effects and journals
  unresolved ones as `uncertain` on shutdown just as before.
- No existing unit tests become flaky or racy.

## Task 1 — Add in-flight slot reservation accounting for async `spawn`/`resume`

**Files**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_effects.go`
- `web/bridge/factory_async_dispatch_test.go` (new)

- [ ] Add failing test `TestAsyncSpawnDoesNotOversubscribeSingleAgentSlot`:
  configure a 2-lane factory with a 1-slot `slotsAvailable()` pool and a `spawn`
  effect that blocks until released; approve two queued items, run `c.tick(ctx)`,
  and assert only one `spawn` is dispatched while the second records a slot wait
  and does not call `Execute` until the first releases its slot.
- [ ] Add optional interface `factorySlotCounter { slotsAvailable() int }` in
  `web/bridge/factory_controller.go` and implement `slotsAvailable() int` on
  `factoryEffects` in `web/bridge/factory_effects.go` (returning
  `f.fleet.slots.available()`, or `math.MaxInt` when `f.fleet == nil`).
- [ ] Track `pendingSlots map[string]struct{}` on `FactoryController` under
  `c.mu`, checked atomically inside `dispatch()` right before journaling
  `Status = "dispatched"` for `factoryLaneEffects[e.Kind]`, added before
  unlocking `c.mu`, and deleted (with `c.Wake()`) in a `defer` inside the
  dispatch goroutine once `finishDispatch` completes (or on early error/closing).
- [ ] Update `factorySlotFree()` to account for `len(c.pendingSlots)` so
  `Queue()` and `stepGate` stay consistent with `dispatch()`.
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestAsyncSpawn|TestFactorySlot|TestSlotWait|TestWebIsStdlibOnly'`

## Task 2 — Make non-turn effect dispatch asynchronous and keep tests deterministic

**Files**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_async_dispatch_test.go`
- `web/bridge/factory_*_test.go` (any direct-tick unit tests requiring synchronization)

- [ ] Add failing tests in `web/bridge/factory_async_dispatch_test.go`:
  - `TestSlowSpawnDoesNotBlockOtherItemsInTick`: item A's `spawn` blocks on a
    channel while item B is ready to advance (`create_pr` or `spawn` on lane 2);
    assert `c.tick(ctx)` returns while item A's `spawn` is still blocked AND
    item B has already dispatched its effect.
  - `TestSlowParkDoesNotBlockOtherItemsInTick`: item A's `park` blocks on a
    channel while item B advances in the same tick.
  - `TestQuiesceWaitsForAsyncNonTurnEffects`: an in-flight async `restack` or
    `spawn` is cancelled and settled cleanly by `Quiesce()`.
- [ ] In `dispatch()` (`web/bridge/factory_controller.go:6854-6870`), return
  `nil` immediately after spawning the execution goroutine for all effect kinds
  (removing the `return <-done` bottleneck), and verify `finishEffect` calls
  `c.Wake()` on every settlement path (including `uncertain`/error paths as well
  as `CompleteFactoryEffect` completion) so settled async effects wake the next
  pass immediately.
- [ ] Run the full `./web/bridge` test suite under `-race`. For unit tests that
  intentionally drive a single `c.tick(ctx)` synchronously and immediately read
  settled state (e.g. `laneRig.tick()` in `factory_lanes_test.go`), wait for
  in-flight dispatches via a small `c.waitDispatched()` test helper (calling
  `c.active.Wait()` when no test deliberately blocks an effect) rather than
  re-introducing synchronous dispatch in production.
- **Verify** `scripts/test.sh quick ./web/bridge -race`