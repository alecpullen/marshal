# Factory scheduler: provider-pool failover, hold reporting, and cooldown wakeups

**Factory key** `factory-sched-1-pool-failover`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

Three scheduling gaps currently degrade provider-pool reliability and queue
visibility in `web/bridge`:

1. **Provider pools ignore timed pauses and subscription plan holds.**
   `factoryPoolCapacityFor` (`web/bridge/factory_provider_pool_schedule.go:244-264`)
   only populates `factoryPoolCapacity.Until` from `c.obs.routeCapacityUntil[profile]`
   (typed capacity error codes). It never consults timed provider pauses
   (`c.obs.providers[profile].until` in `factory_provider_limits.go`) or fresh
   subscription plan-usage holds (`c.planUsage` in `factory_provider_usage.go`).
   As a result, when a pool's primary provider hits a 429 usage/rate limit or
   reaches the host's plan-usage threshold, `factorySelectPoolRoute` still picks
   the paused/full primary route instead of overflowing to the next healthy route
   in the approved pool.
2. **A pooled item hitting a timed provider limit pauses the whole item instead
   of failing over.**
   `settleProviderLimited` records `c.obs.providerItems[i.ID] = limited.Provider`,
   and `providerWait` (`web/bridge/factory_provider_limits.go:291-312`) treats that
   entry as holding the entire item until the paused provider recovers — even
   when the item's approved implementer pool (`factoryApprovedPoolRoutes(i)`) has
   another route whose profile is neither paused, plan-held, capacity-cooled, nor
   at its turn cap. Similarly, `providerHeld` (`factory_provider_usage.go:149-187`)
   only checks `factoryRouteProvider(i, role)`, ignoring pooled items whose
   approved pool can overflow.
3. **`factoryProviderHold` disagrees with `scheduleItem` on prepared `spawn` and
   `resume`.**
   `scheduleItem` (`web/bridge/factory_controller.go:6271-6285`) gates prepared
   effects using `factoryProviderTurnSteps[e.Kind]` (which includes `spawn` and
   `resume`). `factoryProviderHold` (`web/bridge/factory_provider_limits.go:320-334`)
   only matches `implement`, `describe`, and `review` and returns `false` for
   prepared `spawn` and `resume`, causing `Queue()` and `waitingOn()` to report
   those held items as waiting on `worker` instead of `provider`.
4. **`pollDelay()` does not wake when provider pauses or capacity cooldowns lift.**
   `pollDelay()` (`web/bridge/factory_controller.go:5072-5097`) only inspects
   `CIPollSeconds` and the forge rate-limit `c.obs.pauseUntil`. When a provider
   capacity cooldown (`5s`–`5m`) or timed provider pause lifts before `pollDelay()`
   (especially when a forge rate limit pushes `pollDelay` up to 60s), held items
   sit idle until the next poll tick.

## Decisions

### D1 — Include timed pauses and plan-usage holds in `factoryPoolCapacityFor`

Extend `factoryPoolCapacityFor` (`web/bridge/factory_provider_pool_schedule.go`)
so each profile's `Until` reflects the latest active unavailability across:
- `c.obs.routeCapacityUntil[profile]` (typed capacity cooldown),
- `c.obs.providers[profile].until` (timed provider pause, when `now.Before(p.until)`),
- fresh subscription plan-usage hold via `factoryProviderWindow` when
  `percent < factoryProviderLimitMaxPercent` and `seam.reading != nil` (if a
  window is at or above threshold: use the window's `until`, or treat the profile
  as unavailable at `now` when the window reports no reset timestamp by adding an
  explicit `Held bool` field on `factoryPoolCapacity`).

`factorySelectPoolRoute` skips any route where `c.Held || now.Before(c.Until) || (c.Turns > 0 && c.Reserved >= c.Turns)`.

### D2 — Let pooled items fail over instead of parking on one limited route

- In `settleProviderLimited` / `factorySettleProviderLimited`
  (`web/bridge/factory_provider_limits.go`), when an `implement` turn belongs to
  an item with `factoryApprovedPoolRoutes(item)` of length > 1 and
  `e.PoolRoute != nil`:
  - pause the failing provider as before (`c.pauseProvider`),
  - clear `last.PoolRoute = nil` on the re-prepared fallback path (when
    `factorySettleParkedTurn` returns false) so the next admission selects a
    healthy overflow route; when `factorySettleParkedTurn` succeeds, the
    completed effect already releases its reservation and the resumed `implement`
    derives with `PoolRoute == nil`,
  - in `providerWait(i)`: if `len(factoryApprovedPoolRoutes(i)) > 0`,
    do not hold `i` while any route in its approved pool is eligible (not paused,
    not plan-held). Only hold `i` when every route in its approved pool is paused
    (returning the earliest lifting pause among the pool's routes).
  - For non-pooled items (including all existing tests in
    `factory_provider_limits_test.go`), `providerWait` behavior is unchanged.
- In `providerHeld` (`web/bridge/factory_provider_usage.go`), when `role == "implementer"`
  and `len(factoryApprovedPoolRoutes(i)) > 0`, hold the step only when **every**
  route in the approved pool is held by a full plan window (or paused), never
  when an overflow route in the pool is open.

### D3 — Align `factoryProviderHold` with `factoryProviderTurnSteps`

Update `factoryProviderHold` (`web/bridge/factory_provider_limits.go:320-334`) so
the prepared-effect case checks `factoryProviderTurnSteps[e.Kind]` (covering
`implement`, `describe`, `review`, `spawn`, and `resume`), matching
`scheduleItem` (`factory_controller.go:6271`).

### D4 — Clamp `pollDelay()` to upcoming provider pause / capacity cooldown lifts

Add a helper `c.nextProviderWake(now time.Time) (time.Time, bool)` reading
`c.obs.providers` and `c.obs.routeCapacityUntil` under `c.obsMu` to find the
earliest `until` strictly after `now`. In `pollDelay()`, when `next` is earlier
than `now.Add(delay)`, clamp `delay = max(next.Sub(now), time.Second)` so the
controller wakes promptly when a cooldown or pause lifts without tight-looping.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes are required; existing journals
  remain byte-stable (`TestFactoryJournalBytesStable`).
- Never auto-add providers outside the item's frozen `ImplementerPoolRoutes` on
  its latest approval.
- Keep all existing tests in `factory_provider_limits_test.go`,
  `factory_provider_pool_schedule_test.go`, and `factory_provider_usage_test.go`
  passing.