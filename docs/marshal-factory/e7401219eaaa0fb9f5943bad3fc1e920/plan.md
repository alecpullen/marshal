# Factory scheduler: provider-pool failover, hold reporting, and cooldown wakeups — plan

**Factory key** `factory-sched-1-pool-failover`
**Needs** None.
**Not alongside** `e0220df12eff464a4f54f47a740a033b` (Factory queue parallelism 1), `b578bb15907db73f99dd368f1a3ede49` (Factory queue parallelism 5).
**Spec** `01-factory-pool-failover-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-sched-1: task N — <title>`.

**Goal** Make provider pools fail over cleanly when a primary provider hits a
timed rate/usage pause or a subscription plan-usage hold, align
`factoryProviderHold` with `scheduleItem` on prepared `spawn`/`resume` effects,
and wake `pollDelay()` promptly when provider cooldowns or pauses lift.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md`, `web/bridge/factory_provider_pool_schedule.go`,
`web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_usage.go`,
and `web/bridge/factory_controller.go` before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Old journals remain byte-stable (`TestFactoryJournalBytesStable`).
- Tests use injected clocks and test doubles; no live network, daemon, or
  provider calls.
- Never select a route outside the item's frozen `ImplementerPoolRoutes`.

## Review focus

- A pooled item fails over to route 2 when route 1 is timed-paused or at its
  plan-usage threshold, and waits only when every route in its pool is
  unavailable.
- A non-pooled item keeps its exact existing pause and plan-hold semantics.
- A prepared `spawn` or `resume` held by `providerWait` is reported as waiting
  on `provider` by both `Queue()` and `waitingOn()`.
- `pollDelay()` clamps to the earliest upcoming provider pause or capacity
  cooldown lift (with a 1s floor) even while a forge rate limit is active.

## Task 1 — Respect timed pauses and plan-usage holds in provider-pool selection and failover

**Files**
- `web/bridge/factory_provider_pool_schedule.go`
- `web/bridge/factory_provider_limits.go`
- `web/bridge/factory_provider_usage.go`
- `web/bridge/factory_provider_pool_failover_test.go` (new)

- [ ] Add failing tests in `web/bridge/factory_provider_pool_failover_test.go`:
  - `TestPoolRouteSkipsTimedPausedProvider`: approved pool `[primary, fallback]`,
    `primary` paused via `pauseProvider`; assert `factoryPoolCapacityFor` +
    `factorySelectPoolRoute` selects `fallback`.
  - `TestPoolRouteSkipsPlanUsageHeldProvider`: `primary` has a fresh plan-usage
    reading at 98% (above 95% threshold, both with and without `ResetAt`); assert
    `factorySelectPoolRoute` selects `fallback`, and returns `ok == false` when
    both routes are held.
  - `TestPooledItemFailsOverAfterPrimaryTimedLimit`: an `implement` turn on
    `primary` hits a 429 usage limit; assert `providerWait` does not block the
    item while `fallback` is available, the next admission dispatches on
    `fallback` without waiting 5 minutes, and when `fallback` is also paused
    `providerWait` holds the item until the earlier pause lifts.
  - `TestProviderHeldAllowsPoolOverflow`: a pooled item whose `primary` is at
    98% plan usage but whose `fallback` is at 10% is not held by `providerHeld`;
    when both are at 98%, `providerHeld` returns `true`.
- [ ] Add `Held bool` to `factoryPoolCapacity` in
  `web/bridge/factory_provider_pool_schedule.go` and update
  `factorySelectPoolRoute` to skip routes where `c.Held || now.Before(c.Until) || (c.Turns > 0 && c.Reserved >= c.Turns)`.
- [ ] Update `factoryPoolCapacityFor` to incorporate:
  - active `c.obs.providers[profile].until` (taking the later `Until` when both
    capacity cooldown and timed pause are set), and
  - fresh plan-usage holds via `c.planUsageSeam()` + `factoryProviderWindow`
    (setting `Held = true` and merging `hold.until` when non-zero).
- [ ] Update `providerWait` (`web/bridge/factory_provider_limits.go`),
  `factorySettleProviderLimited` (clearing `last.PoolRoute = nil` on the
  re-prepared fallback path so `dispatch()` re-selects from the pool when the
  turn cannot park; on the parked path `factoryPoolReserves` already releases
  the completed effect's reservation and the resumed `implement` derives with
  `PoolRoute == nil`), and `providerHeld` (`web/bridge/factory_provider_usage.go`)
  so pooled implementer items only wait when every route in
  `factoryApprovedPoolRoutes(i)` is unavailable.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestPool|TestProvider|TestPausedProvider|TestWebIsStdlibOnly'`

## Task 2 — Align `factoryProviderHold` with `factoryProviderTurnSteps` and wake `pollDelay` on cooldown lifts

**Files**
- `web/bridge/factory_provider_limits.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_provider_pool_failover_test.go`

- [ ] Add failing tests:
  - `TestFactoryProviderHoldCoversPreparedSpawnAndResume`: an item with a
    prepared `spawn` or `resume` whose provider is paused returns `ok == true`
    from `factoryProviderHold(i)` and reports `waiting == "provider"` in
    `Queue()` and `waitingOn()`.
  - `TestPollDelayClampsToProviderCooldownAndPause`: with `CIPollSeconds == 60`
    (or an active forge `pauseUntil` 50s ahead) and a provider capacity cooldown
    lifting in 5s or a provider pause lifting in 8s, `pollDelay()` returns the
    earlier lift duration; a lift 100ms away is clamped to a 1s floor.
- [ ] In `factoryProviderHold` (`web/bridge/factory_provider_limits.go:324-332`),
  replace the hardcoded `(e.Kind == "implement" || e.Kind == "describe" || e.Kind == "review")`
  check with `factoryProviderTurnSteps[e.Kind]`.
- [ ] Add `nextProviderWake(now time.Time) (time.Time, bool)` on
  `FactoryController` scanning `c.obs.providers` and `c.obs.routeCapacityUntil`
  under `c.obsMu`, and clamp `pollDelay()` in `web/bridge/factory_controller.go`
  to `max(next.Sub(now), time.Second)` when earlier than `delay`.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestFactoryProviderHold|TestPollDelay|TestProvider|TestPool|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`