# Rounds that count 5: a CI failure is confirmed first

**Goal**: before an item is sent back for a failed check, the factory re-runs that check once, where the forge allows it. A pass costs nothing, and the flake is recorded. A failure the target branch's own head shares is the target's: the item waits on the target and costs no round.

**Base**: current `origin/main`, after [plan 2](2026-12-15-02-round-causes-plan.md). **Design**: [Rounds that count](../design.md), D6.

**Scope and assumptions**:

- **Code:**
  - the factory forge interface and its GitHub adapter: a re-run of a check's failed jobs, and a read of a check's conclusion on a commit that is not the item's;
  - the Gitea and Forgejo adapters: they report that re-runs are not offered, if their APIs have none;
  - `web/bridge/factory_controller.go`: where a round's CI result decides the next step (`factoryRoundCIState`);
  - the waiting-on rules (`factoryWaitingOn`, `factoryQueueWaiting`): an item waiting on its target;
  - the forge behaviour suite (`web/bridge/factoryforgetest`);
  - tests.
- **Why this matters:** some of the 64 CI-failure rounds on strix were unrelated flakes. *Factory reliability 6* asked the person about `TestWatcherCoalescesBurst`, which its branch does not touch and which did not fail in 162 local runs.

## Task 1: re-run once

- [ ] Write the failing tests first:
  - a failed check on a round's head is re-run once before the item is sent back;
  - a pass on the re-run clears it, and the round records the check as flaky, with the failed run's link;
  - a second failure sends the item back as today;
  - a forge without re-runs skips the step;
  - a check that was itself a re-run is not re-run again.
- [ ] Add the re-run to the forge interface and the GitHub adapter, and cover it in the behaviour suite.

## Task 2: the target's own failure

- [ ] Write the failing tests first:
  - when the same check fails on the target branch's current head, the item does not start a round. It waits on the target, the queue and the status say so, and it continues when the target's check passes;
  - when the target's head passes that check, or the forge cannot say, the item is sent back as today.
- [ ] Read the check on the target's head, and add the target as a waiting-on reason.

## Verify

- Run `go test ./web/bridge/...` (the forge behaviour suite included), `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Commit each task separately.
