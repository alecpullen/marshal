# Queue page 2: Lanes, Up next and Blocked

**Goal**: the Floor's queue page opens with three sections: who holds each lane, what starts next in order, and what is blocked and what would unblock it. Priority's ranked list follows them, with *Move to top* and *Move to bottom* added. The order graph moves into a collapsible section.

**Base**: `aa0bb312c`, after [plan 1](2026-12-15-01-claim-order-plan.md) and Factory queue priority 4 (`03ddd0bc`), which redraws the queue list with tier headers and a priority menu on each row. **Design**: [The Floor's queue page](../design.md), D2.

**Scope and assumptions**:

- **Code:** `app/lib/src/ui/floor/floor_queue.dart`, the queue's model (`QueueModel` and `FloorModel`'s queue projection in `app/lib/src/model/`), the client's queue read, the screen registry, and goldens.
- **Do not touch:** `floor_screen.dart`, `floor_list.dart` and the worker rack, beyond what wiring needs.
- **What to reuse:** read priority 4's merged queue view first and build on it. Use its `PriorityPill`, its row menu and `RankedList` as priority 3 extended them.

## Task 1: the model

**Files**: the queue model and its tests under `app/test/model/`.

- [ ] Write the failing tests first:
  - lanes rows come from entries holding a lane, with their step in words from the item's status and the time held;
  - free lanes are listed as free;
  - Up next is the bridge's Next in its order, with the first *Free* rows marked "next pass";
  - Blocked holds every owned entry waiting on something other than a lane or a person, worded as what unblocks it;
  - an old daemon without Next leaves Up next out rather than guessing it.
- [ ] Word each step and each blocking reason in one table in the model, as the Floor's other waiting reasons are (`_queueReason` in `floor_model.dart`), and name items by title.
- [ ] *Move to top* and *Move to bottom* within the item's effective tier send `rank` with the first or last item of that tier as the neighbour.

## Task 2: the sections

**Files**: `floor_queue.dart`, the kit if a piece is missing, `app/test/support/screens.dart`, and goldens.

- [ ] Read `docs/studio-flutter/design-system.md` first. Build from the kit, and extend it as §10 says if something is missing.
- [ ] The order is Lanes, Up next, Blocked, All queued (priority's list), then Order graph.
- [ ] Each row opens its item. Blocked rows link to the item they wait on.
- [ ] Order graph is a collapsible section. It is closed by default when the graph has more than about twenty nodes, and the person's choice is remembered as other Floor choices are.
- [ ] Add *Move to top* and *Move to bottom* to each list row's menu beside priority's choices.
- [ ] Register fixtures: lanes all busy with a long Up next; free lanes; a Blocked list with every reason; an old daemon without Next; the graph collapsed and open. Check them at 390, 800 and 1440 wide.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`. The goldens are Linux-only: regenerate them in CI's environment and say how.
- Render the fixtures with `scripts/ui-shots.sh` and include the shots in the pull request.
- Commit each task separately.
