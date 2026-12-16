# Queue page 3: a readable order graph

**Goal**: the order graph stays readable with 45 items and 25 roots. Isolated items leave the graph. Columns are ordered to cross fewer lines, and the gaps between columns grow with their lines, each line on its own track. A tap highlights an item's chain. Status reads in words. On a phone the graph shows one item's chain.

**Base**: `aa0bb312c`, after [plan 2](2026-12-15-02-queue-sections-plan.md). **Design**: [The Floor's queue page](../design.md), D3.

**Scope and assumptions**:

- **Code:** the kit's `DagCanvas` (`app/lib/src/ui/kit/dag_canvas.dart`) and its test; `docs/studio-flutter/design-system.md` (§5 for `DagCanvas`, and §10 for the change); the gallery; the queue projection's layering (`FloorModel`'s queue nodes and `_queueLayers` in `app/lib/src/model/floor_model.dart`); the queue view; the screen registry; and goldens.
- **Today:** `DagCanvas` fits columns evenly within the width, never scrolls horizontally, and stacks in topological order below `Layout.narrow`.
- **Status colours** keep their Ember meaning. Words are added, not colours.

## Task 1: the layout model

**Files**: the queue projection in `floor_model.dart`, or a new pure layout file in `app/lib/src/model/`, and tests.

- [ ] Write the failing tests first, as pure functions with no Flutter:
  - an item with no needs and no dependents in the queue is classed isolated and is not a node;
  - ordering within columns is deterministic for a given input, and reduces crossings on a fixture against the current order (assert a lower count);
  - each gap's width is the base gap plus a fixed track width per edge crossing it, capped;
  - each edge is given a distinct track in each gap it crosses;
  - a chain query answers an item's transitive needs and dependents.
- [ ] Implement the ordering as a few alternating sweeps of barycentre ordering, the usual layered-graph method. It is pure Dart in `model/`.
- [ ] Build a fixture of 45 items with about 25 roots, shaped like strix's queue on 14 December, and keep it in the tests.

## Task 2: the canvas

**Files**: `dag_canvas.dart`, `design-system.md`, `gallery.dart`, `app/test/kit/dag_canvas_test.dart`, and goldens.

- [ ] Change the design system first (§10), then the component, the gallery and its test together:
  - per-gap widths and per-edge tracks;
  - horizontal panning inside the canvas's own frame when the columns do not fit at their minimum width, with the edges of the frame showing that there is more;
  - focus: highlight the chain and fade the rest, toggled by a tap or a keyboard activation, with a tooltip saying so;
  - a status icon and word on each node.
- [ ] Draw edges in their tracks: out of the source, along the track, into the target, with rounded corners. They are never drawn on top of one another.
- [ ] Below `Layout.narrow`, the canvas draws one chain for a selected item: its needs, the item, then its dependents. With nothing selected, it says to pick an item.

## Task 3: the queue view

**Files**: `floor_queue.dart`, the screen registry, and goldens.

- [ ] Draw the isolated items as a compact strip of chips above the graph, each opening its item, titled "Not linked to anything".
- [ ] Picking an item in Up next, Blocked or the list on a phone selects it for the chain view.
- [ ] Register fixtures: the 45-item queue wide, focused on one chain, and on a phone with a chain selected. Check them at 390, 800 and 1440 wide.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`. Regenerate the Linux goldens in CI's environment.
- Include before and after shots of the 45-item fixture from `scripts/ui-shots.sh` in the pull request.
- Commit each task separately.
