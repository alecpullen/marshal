# Factory multi-host placement: defer pinning until a spawn is admitted

**Factory key** `factory-sched-3-placement-defer`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

In multi-host factories (`web/bridge/factory_placement.go` and
`web/bridge/factory_controller.go`), placement currently has two related flaws:

1. **`factoryPlaceHost` ignores priority lane waiters when choosing a host.**
   `factoryHostLacks` (`web/bridge/factory_placement.go:198-201`) only checks
   raw `c.factoryHostFreeLanes(host, i.ID) <= 0`. It does not check
   `hostLaneFree(i.ID, host)` (which accounts for higher-priority claimants
   ahead on that host). When `host-A` has 1 raw free lane reserved by a
   higher-priority waiter and `host-B` has 1 free lane with zero waiters ahead,
   `factoryPlaceHost` can pick `host-A` over `host-B`, causing `stepGate` to
   block even though `host-B` could start the item immediately.
2. **`stepGate` permanently journals `Placement` even when the spawn is gated out.**
   In `scheduleItem` (`web/bridge/factory_controller.go:6564-6581`):
   ```go
   if placeHost != "" {
       placed, err := c.placeItem(i, placeHost, placeInstance, c.now())
       ...
   }
   ```
   When `factoryPlaceHost` returns a host but `stepGate` refuses the spawn due
   to a higher-priority lane waiter (`!free`) or a `notAlongside` partner
   (`partnerBlocked`), the controller still durably commits `placeItem`. Because
   `Placement` is permanent, an item that has never spawned and has no checkout
   on `placeHost` is trapped waiting on `placeHost` even if another eligible
   host opens up first.

## Decisions

### D1 — Prefer hosts that can admit the item right now in `factoryPlaceHost`

In `factoryPlaceHost` (`web/bridge/factory_placement.go`):
- Compute eligibility via `factoryHostLacks` as today (so `lacks` reporting when
  no host is eligible is unchanged).
- When comparing two eligible hosts in `factoryPlaceBefore` (or partitioning
  `eligible`), prefer a host where `c.factoryHostLaneFree(i.ID, host)` is true
  over one where it is false (because higher-priority waiters reserve its free
  lanes), before applying the existing tie-breakers (existing checkout, most
  free lanes, operator host order).
- Do not break pinned approvals (`factoryPinnedHost(i) != ""`), which still
  consider only the pinned host.

### D2 — Do not journal `Placement` when the first spawn is gated

In `scheduleItem` (`web/bridge/factory_controller.go:6564-6581`):
- Remove the premature `c.placeItem(i, placeHost, placeInstance, c.now())` call
  on the `if gated` branch.
- Leave the unstarted item unplaced (`i.Placement == nil`), record
  `notePartnerWait` or `noteLaneWant` (clearing `hostWait` since at least one
  host was eligible), and re-evaluate placement on the next pass.
- Placement is still journalled atomically with the prepared `spawn` effect at
  lines `6629-6636` once the spawn actually passes `stepGate` and the
  `notAlongside` re-check.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes; old journals stay byte-stable.
- Single-host factories (`!c.factoryMultiHost()`) keep identical behavior.
- Existing multi-host placement tests that assert placement happens on the
  first admitted spawn continue to pass; any test specifically asserting
  premature placement on a gated spawn is updated to match D2.