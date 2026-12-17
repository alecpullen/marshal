# Rounds that count 3: conflict merges ride with repairs

**Goal**: a conflict with the target spends no allowance, has a cap of its own, and does not start a second round when a repair round is about to run anyway.

**Base**: current `origin/main`, after [plan 2](2026-12-15-02-round-causes-plan.md). **Design**: [Rounds that count](../design.md), D3.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_controller.go`: the `pr_conflicting` handling that resumes the implementer to merge (`factoryConflictResume`, `factoryUpdateConflict`, `factoryConflictBudgetReason`);
  - `web/bridge/factory_ready_conflict.go`;
  - the factory's settings, which gain the merge cap: in the factory defaults and the approval, beside `maxRounds`;
  - tests.
- **Why this matters:** on strix, 68 of 281 rounds on long-running items went on merging main.
- **The forge's constraint:** GitHub runs no checks on a conflicting pull request. So a conflict on an item that is otherwise waiting for checks must still be merged promptly. Waiting is only for a review or CI result already in flight.

## Task 1: conflict rounds are free and capped

- [ ] Write the failing tests first:
  - a conflict merge opens a round with the `conflict` cause, and spends no allowance;
  - past the cap (six per approval by default), the item stops with a decision saying how many merges the approval has used, and a grant for merges continues it;
  - a factory or approval can set the cap.
- [ ] Add the cap setting and the decision. The decision's grant adds to the merge cap, not to the repair allowance.

## Task 2: a conflict waits for a result in flight

- [ ] Write the failing tests first:
  - a conflict seen while the review is running is recorded and waits. If the review sends the item back, the repair round carries the findings and the merge together, in one round;
  - if that review is clean, a merge-only round follows, and its review is the delta review the prompt already gives after a clean review;
  - a conflict seen while CI is pending on a head that is not conflicting waits for that CI result, in the same way;
  - a conflict on an item with nothing in flight is merged at once, as today.
- [ ] Hold the conflict resume while a review or CI result for the current head is in flight. Let the next round carry it.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- In the pull request, say for one strix item, such as *CI speed 2* (6e82b0c1) or *Agent control* (aff6741a), how many rounds its history would have used under these rules.
- Commit each task separately.
