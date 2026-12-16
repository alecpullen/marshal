# Queue page 1: the claim order on the queue route

**Goal**: `GET /api/factory/queue` answers, beside its entries, the order in which items would take the next freed lanes and the step each would run. It is computed with the scheduler's own comparator, so the Studio can show what starts next without deriving it.

**Base**: `aa0bb312c`, after Factory queue priority 1 (`47ecb447`), which unifies `factoryLaneBefore`, `factoryScheduleOrder` and `factoryLaneWaitersAhead` on effective priority. **Design**: [The Floor's queue page](../design.md), D1 and D5.

**Scope and assumptions**:

- **Code:** `web/bridge/factory_controller.go` (`Queue()` and `factoryQueueWaiting`), `web/bridge/factory_lanes.go`, `web/bridge/contract/factory.go` (`FactoryQueueStatus`), the regenerated Dart contract, and tests.
- **Rules:** read priority 1's merged code first. The claim order must use exactly the comparator and the gates the lane gate uses (needs met, not-alongside, provider hold, disk floor, remembered wants). Write no second rule.
- **Unchanged:** the queue's existing `items` field and its order.

## Task 1: the contract

- [ ] Add `Next` to `FactoryQueueStatus`: an ordered list of entries, each with the item ID, the step the item would run in words the Studio can map (for example `spawn_implementer`, `resume_reviewer`, `repair`, `restack`; read which steps a lane effect can be and use their names), whether the item has started, and its effective priority.
- [ ] Add `Free`, the number of lanes free right now: lanes less held, never below zero.
- [ ] Regenerate the Dart contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

## Task 2: computing it

- [ ] Write the failing tests first, as a table over a small queue:
  - started items before fresh within a tier, and a higher tier before both;
  - a fresh item with an unmet need, a not-alongside partner holding a lane, a provider hold or a disk hold is absent from Next (it is in the entries with its waiting reason, as now);
  - an item holding a lane is absent;
  - an item waiting on a person is absent;
  - the order matches the order the scheduler hands out lanes. Drive the controller through a pass with one lane freed and assert that the item it started is Next's first.
- [ ] Build Next in `Queue()` from the same candidate set and comparator the lane gate uses. If that means pulling a shared helper out of the lane gate, do so and make the gate call it, so there is one definition.
- [ ] Name each candidate's step from its prepared effect or its remembered want when one exists, and as `spawn_implementer` for a fresh queued item.

## Verify

- Run `go test ./web/bridge/...` and `go vet`, and the contract currency test. `TestWebIsStdlibOnly` must pass.
- On a local daemon with two lanes and four items, show the route's Next in the pull request.
- Commit each task separately.
