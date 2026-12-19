# Multi-host factory 5: placement and lanes per host

Factory: `key: multi-host-factory-5`, `needs: [multi-host-factory-1, multi-host-factory-4]`, `notAlongside: []`.

The home places each item on an eligible host at its first spawn and journals
the placement. Lanes are set per host and capped by each host's capacity
report, and #356's priority rule applies within each host. An operator can
move an item between rounds.

- **Design:** [design.md](../design.md), H5 and H6.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-5: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plans 1 and 4 have merged.

## Findings

1. **Lanes.**
   - `factoryLanesNow` and `effectiveLanes` (`factory_controller.go`) cap
     one lanes setting by the slot limit.
   - `factoryLaneFree` and the want ledger (`factory_lanes.go`, #356) ration
     one pool by priority.
   - Host settings are `GET` and `PUT /api/factory/host-settings`.
2. **The local-only rule.** `config.hostId` is forced to `local`
   (`factory_store.go:660–664`, `factory_defaults.go:507`).
3. **Hosts.** The home's hosts come from `fleet.toml` (the tunnels report in
   `GET /api/daemon`'s `hosts`), with pinned instance ids. Grants (plan 4)
   say which hosts admit factory work for which project.
4. **Capacity.**
   - Plan 1 gives each host a disk floor and a report.
   - Each daemon knows its slot limit and its free slots.
   - Memory headroom is readable on Linux from `/proc/meminfo`
     (`MemAvailable`), and on macOS through the host's own probe, if one
     exists. Otherwise it is unknown.

## Decisions

1. **The capacity report.** Each host answers a read-only capacity call:
   - slot limit and free slots;
   - free disk above its floor;
   - available memory, or unknown;
   - the projects and workspaces it can run for the home.

   The home reads it on its scheduling cadence, and treats a stale report as
   a reachable host with unknown capacity: it places nothing new there.
2. **Lanes per host.**
   - Host settings gain a lanes value per host, and the factory's total is
     their sum.
   - A host's effective lanes are the smaller of its setting and its free
     slots, and zero while it is below its disk floor or under a memory
     floor (`memoryFloor`, 1 GiB by default).
   - #356's priority applies within each host, among the items placed there,
     and to queued items for any host they are eligible for.
3. **Placement (H5).** At an item's first spawn:
   - the home picks among eligible hosts, in the design's order;
   - it journals a `place` record on the item, with the host's instance id;
   - every later effect for the item goes to that host.

   An item placed on no host waits for a lane, saying why: "no eligible
   host" names what each host lacks.
4. **Approval.** `config.hostId` now means a preference or a pin:
   - `local` or a host name pins the item there;
   - `any`, the new default for drafts, lets placement choose.

   The store accepts a known host or `any`, and refuses an unknown one. An
   existing approval with `local` keeps meaning `local`.
5. **Moving (operator).** A `move` command, admitted only when the item's
   latest round is published and no worker is running:
   - records the new placement;
   - asks the old host to release;
   - the next spawn on the new host starts fresh from the published head.
6. **One host is unchanged.** With only `local` configured, placement always
   chooses `local`, and lanes behave exactly as before. The existing factory
   tests pass unchanged.

## Non-goals

- Losing a host (plan 6). An unreachable host here simply has no capacity.
- Load balancing a running item.

## Contracts

- The capacity call and its report.
- `hostLanes` in host settings.
- `FactoryItem.Placement` (host instance id, name, when).
- The `move` command.
- `config.hostId` values `any` and host names.

Regenerate the Dart contract.

## Tasks

1. **Capacity.** Implement Decision 1.
   - Tests: `TestCapacityReportsFloorsAndFreeSlots`,
     `TestStaleCapacityPlacesNothingNew`.
2. **Lanes per host.** Implement Decision 2, keeping #356's tests green.
   - Tests: `TestLanesArePerHostAndSum`,
     `TestPriorityHoldsWithinAHost`,
     `TestHostBelowItsFloorHasNoLanes`.
3. **Placement.** Implement Decisions 3 and 4.
   - Tests: `TestPlacementPrefersTheNeedsHost`,
     `TestPlacementPicksMostFreeLanes`,
     `TestNoEligibleHostSaysWhatEachLacks`,
     `TestPinnedItemWaitsForItsHost`,
     `TestLocalApprovalStaysLocal`.
4. **Moving.** Implement Decision 5.
   - Tests: `TestMoveRefusedWhileAWorkerRuns`,
     `TestMovedItemStartsFreshFromItsPublishedHead`.
5. **One host is unchanged.** Run the whole factory suite with only `local`.
6. **Documentation.** Mark H5 and H6 done in
   `docs/multi-host-factory/design.md`, and update the factory queue spec's
   lanes section.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`, and
the Dart contract currency test.
