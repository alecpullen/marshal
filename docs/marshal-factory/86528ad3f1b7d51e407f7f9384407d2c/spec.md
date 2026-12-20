# Factory scheduler: eliminate tick head-of-line blocking and ready-monitor drift

**Factory key** `factory-sched-2-tick-throughput`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

Three issues in `web/bridge/factory_controller.go` cause unnecessary scheduler
latency and inconsistent ready-state evaluation:

1. **`advanceDelegated` short-circuits the entire `tick()` pass.**
   In `tick()` (`web/bridge/factory_controller.go:5621-5623`):
   ```go
   if dispatched, err := c.advanceDelegated(ctx, items); err != nil || dispatched {
       return err
   }
   ```
   `dispatchContinuation` spawns the continuation asynchronously and returns
   `(true, nil)` without calling `c.Wake()`. Whenever any delegated item
   dispatches a continuation, `tick()` immediately returns `nil`, skipping
   `scheduleItem` for every other item in the factory and skipping
   `retireFinishedCheckouts` until the next poll interval (15–60s).
2. **Serial forge + git observation across every owned item.**
   The closure pass (`web/bridge/factory_controller.go:5523-5598`) calls
   `c.observeFor(ctx, item)` one item at a time. Each call performs up to two
   forge API requests and a `git ls-remote` subprocess. On a busy host with
   15–20 active/checking/ready items, a single tick stalls behind 30–40 serial
   network round-trips before `scheduleItem` even runs.
3. **`monitorReadyOnce` evaluates ready items without the journal's need view.**
   `monitorReadyOnce` (`web/bridge/factory_controller.go:5041`) calls
   `AdvanceFactory(i, o, c.now())` (which passes a `nil` `factoryItemView`)
   instead of `advanceFactory(c.factoryNeedView(), i, o, c.now())`, so stacked
   ready items cannot evaluate moved-need rules on the ready-monitor path.

## Decisions

### D1 — Continue the tick after `advanceDelegated` dispatches continuations

When `advanceDelegated(ctx, items)` returns `err != nil`, return `err` as before.
When `dispatched == true` and `err == nil`, refresh `items = c.store.List()` and
proceed to the `factoryScheduleOrder(items)` scheduling loop and
`retireFinishedCheckouts`. Any item whose continuation was just dispatched has
`factoryEffectInFlight(item) == true` and is already excluded by
`factoryScheduleOrder`.

### D2 — Bounded-concurrent observation prefetch into `c.tickObs`

Before the closure loop in `tick()`, collect the items eligible for forge
observation in this pass (owned, not `stopping`, `factoryUsesForge(item)` is
true, not already held by `observationHeldLocked`, and either `len(item.PRs) > 0`
for the closure pass or non-in-flight items that will reach `observeFor` in
`scheduleItem` — excluding revision-paused, unreachable-host, prepared-effect,
unmet-need queued, and provider-held items so no spurious `Observe` calls are
issued). Run `c.observeFor(ctx, item)` across those items with a bounded worker
pool (`factoryObserveConcurrency = 4` goroutines):
- Each worker checks `ctx.Err() != nil` and whether a rate limit (`c.obs.pauseUntil`)
  has just been triggered before calling `observeFor`, so a forge 429 halts
  remaining prefetches immediately rather than hammering the forge.
- Results populate `c.tickObs` (already guarded by `c.obsMu` inside `observeFor`),
  so the closure loop and `scheduleItem` loop still execute in their exact
  deterministic order using the prefetched results without extra forge calls.
- When `len(candidates) <= 1`, run inline with zero goroutine overhead.
- Protect `c.observeFor` against duplicate concurrent calls for the same item ID
  (candidates are deduplicated by `item.ID`).

### D3 — Pass `c.factoryNeedView()` in `monitorReadyOnce`

Replace `AdvanceFactory(i, o, c.now())` at `factory_controller.go:5041` with
`advanceFactory(c.factoryNeedView(), i, o, c.now())` so ready monitoring and
`tick()` evaluate stacked items identically.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes.
- Preserve deterministic state transition ordering in the closure pass and
  `factoryScheduleOrder` loop; never mutate journal items concurrently across
  prefetch goroutines.
- Respect `ctx` cancellation and forge rate-limit pausing immediately.