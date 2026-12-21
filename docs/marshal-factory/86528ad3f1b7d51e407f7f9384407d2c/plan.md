# Factory scheduler: eliminate tick head-of-line blocking and ready-monitor drift — plan

**Factory key** `factory-sched-2-tick-throughput`
**Needs** None.
**Not alongside** `e0220df12eff464a4f54f47a740a033b` (Factory queue parallelism 1), `b578bb15907db73f99dd368f1a3ede49` (Factory queue parallelism 5), `key:factory-sched-1-pool-failover`.
**Spec** `02-factory-tick-throughput-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-sched-2: task N — <title>`.

**Goal** Stop `advanceDelegated` from skipping the rest of `tick()`, prefetch
forge/git observations with bounded concurrency while preserving deterministic
state transitions, and pass `c.factoryNeedView()` in `monitorReadyOnce`.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md` and `web/bridge/factory_controller.go` (lines 5010–5665 and
6870–7130) before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- All tests run cleanly under `-race` (`go test -race ./web/bridge -run ...`).
- Old journals remain byte-stable; no wire changes.

## Review focus

- A tick that dispatches a delegated continuation still schedules unrelated
  items and retires finished checkouts in the same pass.
- Observation prefetch is strictly bounded (max 4 concurrent calls), deduplicated
  by item ID, stops dispatching new calls as soon as a forge rate limit is
  recorded, and never mutates journal state concurrently.
- `monitorReadyOnce` passes `c.factoryNeedView()` so stacked ready items see
  moved needs the same way `tick()` does.

## Task 1 — Do not short-circuit `tick()` when `advanceDelegated` dispatches a continuation

**Files**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_tick_throughput_test.go` (new)

- [ ] Add failing test `TestTickSchedulesOtherItemsAfterDelegatedContinuation`:
  set up one item with a delegated turn whose children have settled (so
  `advanceDelegated` dispatches its continuation) alongside a second queued item
  ready to start on a free lane; run a single `c.tick(ctx)` and assert BOTH the
  continuation dispatched AND the queued item started in that same tick.
- [ ] In `tick()` (`web/bridge/factory_controller.go:5621-5623`), change the
  `advanceDelegated` branch so that on `err != nil` it returns `err`, and on
  `dispatched == true` it refreshes `items = c.store.List()` and continues into
  the `factoryScheduleOrder(items)` loop and `retireFinishedCheckouts`.
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestTickSchedulesOtherItemsAfterDelegatedContinuation|TestFactorySubagent|TestDelegated'`

## Task 2 — Bounded-concurrent observation prefetch in `tick()` and need-view in `monitorReadyOnce`

**Files**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_tick_throughput_test.go`

- [ ] Add failing tests:
  - `TestTickPrefetchesObservationsConcurrently`: configure 6 items whose
    `Observe` double blocks on a barrier until at least 2 observations are in
    flight simultaneously (proving concurrency) and tracks max in-flight (assert
    `<= 4`); assert `c.tick(ctx)` completes cleanly and calls `Observe` at most
    once per item.
  - `TestTickPrefetchStopsOnForgeRateLimit`: configure 8 items where the first
    observation returns a forge rate-limit error; assert remaining unstarted
    items are skipped once `pauseUntil` is recorded.
  - `TestMonitorReadyUsesNeedView`: a stacked `ready` item whose `need` moved to
    a new head is demoted/observed with `c.factoryNeedView()` in
    `monitorReadyOnce`.
- [ ] Add `prefetchTickObservations(ctx context.Context, items []FactoryItem)`
  in `web/bridge/factory_controller.go` with `const factoryObserveConcurrency = 4`:
  - select distinct owned items not in `stopping` where `factoryUsesForge(item)`
    is true AND either `len(item.PRs) > 0` (the closure pass will observe them)
    OR the item will reach `observeFor` in `scheduleItem` (not in-flight, not
    revision-paused, not on an unreachable host, no prepared effect, no unmet
    queued needs, and not held by `providerWait`/`providerLimitWait`) — never
    issuing spurious `Observe` calls on items that return early before
    `observeFor`,
  - skip goroutine spawning when `len(targets) <= 1`,
  - otherwise fan out across at most `min(factoryObserveConcurrency, len(targets))`
    workers, checking `ctx.Err()` and `c.obs.pauseUntil` before each
    `c.observeFor(ctx, item)` call.
- [ ] Call `c.prefetchTickObservations(ctx, items)` right after initializing
  `c.tickObs` in `tick()`.
- [ ] In `monitorReadyOnce` (`web/bridge/factory_controller.go:5041`), replace
  `AdvanceFactory(i, o, c.now())` with
  `advanceFactory(c.factoryNeedView(), i, o, c.now())`.
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestTickPrefetch|TestMonitorReady|TestFactoryRestack|TestFactoryLanes|TestWebIsStdlibOnly'`