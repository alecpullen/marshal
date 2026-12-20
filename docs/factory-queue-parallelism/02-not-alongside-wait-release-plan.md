# Release `notAlongside` during wait-only states — implementation plan

**Factory key** `factory-queue-parallelism-2-not-alongside-wait`
**Needs** None.
**Spec** [02-not-alongside-wait-release-spec.md](02-not-alongside-wait-release-spec.md).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-qp-2: task N — <title>`.

**Goal** Allow `notAlongside` peers to start and run while the holder is parked
in wait-only states (`checking`, `ready`, `needs_input`) with no mutating effect
in flight.

## Task 1 — Narrow `notAlongsideLaneHeld` to active-work states

**Files**
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_queue_not_alongside_wait_test.go` (new)

- [ ] Add failing tests:
  - `TestNotAlongsideReleasedDuringChecking`
  - `TestNotAlongsideReleasedDuringReady`
  - `TestNotAlongsideReleasedDuringNeedsInput`
  - `TestNotAlongsideHeldWhileImplementingOrRepairing`
  - `TestNotAlongsideHeldWhileMutatingEffectInFlight`
  - `TestNotAlongsideSymmetricWhenPeerReentersRepairing`
- [ ] Add `factoryHoldsNotAlongsideLane(i FactoryItem) bool` in
  `web/bridge/factory_queue_context.go` returning `true` for active states
  (`preparing`, `implementing`, `repairing`, `reviewing`) or any in-flight
  mutating effect (`prepared` / `dispatched` / `uncertain`).
- [ ] Use `factoryHoldsNotAlongsideLane` in `notAlongsideLaneHeld` and
  `notAlongsideLaneHolders` (`factory_queue_context.go:617-650`).
- [ ] Verify existing queue tests still pass and update any test that relied on
  a `checking` / `ready` item holding the lane.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestNotAlongside|TestFactoryQueue|TestWebIsStdlibOnly'`
