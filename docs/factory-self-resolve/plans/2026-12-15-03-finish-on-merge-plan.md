# Self-resolving stops 3: Complete and merge finishes the run

**Goal**: when the person's Complete and merge merges the delivery pull request while the item's run is still going, the run is finished. No `delivery_decision` is raised. A merge the factory did not make still asks.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D3.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_controller.go`: where `delivery_decision` is raised ("the completion merged delivery pull request #N");
  - `web/bridge/factory_delivery.go` (`factoryApplyDeliveryChoice`, finish);
  - the completion batch's record, which names the person and the action they took;
  - tests.
- **From strix:** *Floor attention 5* (69b48b13) asked on 15 December, after the person's Complete and merge of #474, and the person answered Finish.

## Task 1: finish without asking

- [ ] Write the failing tests first:
  - a delivery pull request merged by a completion the person started with Complete and merge, on an item whose run is still going, ends the run as Finish does. No decision is raised, and the history says the person's Complete and merge finished it;
  - a merge the forge reports that no completion of the factory made raises `delivery_decision` as today;
  - a completion started by Merge only, not Complete and merge, raises it as today.
- [ ] Apply the finish choice in the same journal update that records the merge, when the completion's record shows Complete and merge.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Commit the task.
