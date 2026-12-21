# Factory multi-host placement: defer pinning until a spawn is admitted — plan

**Factory key** `factory-sched-3-placement-defer`
**Needs** None.
**Not alongside** `e0220df12eff464a4f54f47a740a033b` (Factory queue parallelism 1), `b578bb15907db73f99dd368f1a3ede49` (Factory queue parallelism 5), `key:factory-sched-1-pool-failover`, `key:factory-sched-2-tick-throughput`.
**Spec** `03-factory-placement-defer-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-sched-3: task N — <title>`.

**Goal** Prefer hosts with an immediately claimable lane during multi-host
placement and stop permanently journaling `Placement` on unstarted items whose
first spawn was gated out by a lane waiter or `notAlongside` partner.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md`, `web/bridge/factory_placement.go`,
`web/bridge/factory_placement_test.go`, and `web/bridge/factory_controller.go`
(lines 6500–6645) before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Old journals remain byte-stable; no wire changes.
- Single-host factories are unaffected.

## Review focus

- An unpinned item picks `host-B` (immediately claimable lane) over `host-A`
  (raw free lane reserved by a higher-priority waiter).
- An unstarted item gated by a lane waiter or `notAlongside` partner stays
  unplaced (`Placement == nil`) until a spawn is admitted, so it can start on
  whichever eligible host opens first.
- Pinned host preferences (`hostId: "peer-1"`) remain strictly honored.

## Task 1 — Prefer immediately claimable hosts and defer placement until spawn admission

**Files**
- `web/bridge/factory_placement.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_placement_test.go`

- [ ] Add failing tests in `web/bridge/factory_placement_test.go`:
  - `TestPlacementPrefersHostWithoutPriorityWaiters`: two eligible hosts
    `host-a` (listed first, 1 free lane reserved by a higher-priority started
    item's want) and `host-b` (1 free lane, no waiters); assert an unpinned
    queued item places and spawns immediately on `host-b`.
  - `TestPlacementDeferredWhenGatedByPartnerOrLane`: an unpinned queued item
    whose spawn is blocked by a `notAlongside` partner or priority lane waiter
    keeps `Placement == nil` after the gated tick, and later spawns on whichever
    eligible host opens first (recording `Placement` atomically with the
    prepared `spawn` effect).
- [ ] In `web/bridge/factory_placement.go`, update `factoryPlaceHost` (or
  `factoryPlaceBefore`) using a single `q := c.newQueueContext()` so eligible
  hosts where `q.hostLaneFree(i.ID, host)` is true rank ahead of eligible hosts
  where it is false, before existing tie-breakers.
- [ ] In `web/bridge/factory_controller.go` (`scheduleItem`, lines 6564–6581),
  when `gated && placeHost != ""`, do not call `c.placeItem`; clear `hostWait`,
  record `notePartnerWait` or `noteLaneWant` on `i`, and return `nil`. Keep
  `placeItem` intact because `web/bridge/factory_host_loss.go:474` still uses
  it.
- [ ] Review existing placement tests in `web/bridge/factory_placement_test.go`
  and update any assertion that depended on premature pinning during a gated
  pass.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestPlacement|TestMultiHost|TestFactoryHost|TestWebIsStdlibOnly'`