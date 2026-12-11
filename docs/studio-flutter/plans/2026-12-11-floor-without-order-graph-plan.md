# The Floor without the order graph

**Spec:** [factory-floor.md](../factory-floor.md) §7, decisions A1–A5.
**Authored against:** `main` at `27a1fe5d`.
**Executed as:** one commit per task, `floor-without-order-graph: task N — <title>`.
**Depends on:** nothing unmerged. If factory-legibility plan 5 (draft PR #250)
lands first, it has renamed "work order" to "work item" in strings these tasks
touch. Keep its words, and re-run the searches below rather than trusting
line numbers.

## Goal

The Factory Floor's assembly line fills the height between the telemetry bar
and the worker rack. The `DagCanvas` that drew the selected order's graph
underneath it is gone. The inspector names the order and shows its stage, and
on medium and narrow widths a click on an order card opens the inspector the
way a click on a graph node used to.

## Non-goals

- The queue view. Its `DagCanvas` of orders (`floor_queue.dart`) stays as it
  is, and so do the `DagCanvas` kit component, its gallery entry, its goldens
  and the `canvasDot` token.
- The Floor with no orders (`floor_screen.dart`, the `emptyBayLayout` branch).
  Its half-height bays above a centred state message stay as they are.
- A stage picker in the inspector. `StageStrip` stays read-only (spec A2).
- Renaming `FloorDag`, `FloorDagNode`, `buildItemDag` or `FloorOrderSummary.dag`
  (spec A5).
- The worker rack's slots and tooltips (factory-subagents plan 3 owns those).

## Assumptions

Verified on `27a1fe5d`:

- `app/lib/src/ui/floor/floor_screen.dart`:
  - `_dagSection` (line 878) builds the graph section. `build` places it
    under the bays twice:
    - wide (around line 270): a `LayoutBuilder` caps the header and bays at
      `area.maxHeight / 2`, then a `Hairline` and `Expanded(child: dagSection)`;
    - medium and narrow (around line 320): a `Hairline` and `dagSection` inside
      the scroll column.
  - The no-orders branch also has a `maxHeight: area.maxHeight / 2` (line
    175). It is not touched.
  - `_bayFor` (line 852) gives each `OrderCard` an `onTap` that only calls
    `widget.onSelectOrder`.
  - `_workerRack` (line 1010 or so) gives a filled lane slot an `onTap` that
    calls `widget.onSelectOrder`.
  - `_openInspectorSheet(context, order, node)` (line 1110) shows the
    inspector in a `Sheet` titled with the order's title. Today only a graph
    node's tap calls it.
  - `FloorScreen.onSelectNode` (line 49) is called only from `_dagSection`.
- `app/lib/src/ui/shell/shell.dart`: `_floorNodeId` (line 1045) is passed as
  `selectedNodeId:` to `buildFloorModel` (line 2688), reset in `onSelectOrder`
  (line 2716) and set by `onSelectNode` (line 2720).
- `app/test/support/screens.dart` passes `onSelectNode: (_) {}` in
  `_floorScreen` and `_floorQueue` (around line 4305 and 4329).
- `app/lib/src/model/floor_model.dart`:
  - `buildFloorModel` takes `String? selectedNodeId`;
  - `_resolveSelectedNode(order, selectedNodeId)` (line 599) returns the node
    with that id, else the node whose id is `order.dag.defaultSelectedId`,
    else the first node.
- `app/lib/src/model/dag_model.dart`:
  - `buildItemDag` returns `_buildMultiPrDag(item)` when `item.pRs.length >= 2`,
    else `_buildStageDag(item)`;
  - `_buildStageDag` makes five nodes: plan, implement, checks, review,
    ready;
  - `_selectDefaultNodeId` picks the pending-decision node, else a failed one,
    else a running one, else the last.
- The bridge appends a PR to an item only from the `create_pr` effect, which
  it schedules only when `len(i.PRs) == 0`
  (`web/bridge/factory_controller.go`, around lines 575 and 1378).
- `FloorInspector` (`app/lib/src/ui/floor/floor_inspector.dart`):
  - `_header` draws `'${order.code} · ${node.badge}'` over `node.title`, with
    the compact `TuiAttachBtn` beside them;
  - the body's first card starts with a row of the node's status `Dot`, the
    status word and `node.metricLabel`.
- `StageStrip` (`app/lib/src/ui/kit/stage_strip.dart`) takes `labels`,
  `current`, `status` and `endWord`. `work_item_screen.dart` (around line 241)
  draws it with the labels `Plan`, `Implement`, `Checks`, `Review`, `Ready`,
  `current: item.stage.index` and `endWord: item.endWord`.
- `WorkItemView` (`work_item_model.dart`) has `stage` and `endWord`.

## Contracts

In `app/lib/src/model/floor_model.dart`, added by Task 1:

```dart
/// The stage the inspector describes for [order]: the node whose id is
/// `order.dag.defaultSelectedId`, else the first node, or null when the
/// order has no nodes.
FloorDagNode? currentStageNode(FloorOrderSummary order);
```

In `app/lib/src/ui/floor/floor_screen.dart`, after Task 1, `FloorScreen` no
longer has an `onSelectNode` parameter. Every other parameter is unchanged.

In `app/lib/src/model/dag_model.dart`, after Task 3:

```dart
@immutable
class FloorDagNode {
  const FloorDagNode({
    required this.id,
    required this.badge,
    required this.title,
    required this.status,
    required this.workerLabel,
    required this.metricLabel,
    required this.detail,
    this.agentId,
    this.sessionId,
    this.pullNumber,
    this.pullUrl,
    this.hasPendingDecision = false,
  });
  // fields as today, without kind, layer and index
}

@immutable
class FloorDag {
  const FloorDag({required this.nodes, required this.defaultSelectedId});
  final List<FloorDagNode> nodes;
  final String? defaultSelectedId;
}
```

`FloorNodeKind` and `FloorDagEdge` no longer exist after Task 3.

## Before you start

Read `docs/studio-flutter/design-system.md`. It is normative under
`app/lib/src/ui/`. This plan adds no kit piece, token or number: it uses
`StageStrip`, `Sheet`, `Label` and the existing `Space` values. If a step
seems to need anything else, stop: that is a design-system change (§10), not
part of this plan.

Run the tests listed under each task's **Verify** once before starting, so a
failure that was already there is not taken for one of yours.

## Task 1: The assembly line takes the Floor

**Goal:** the populated assembly-line view has no graph section, the bays
scroll in the full height above the rack, and on medium and narrow widths a
click on an order card or a filled lane opens the inspector sheet.

**Parallel-safe with:** Task 2.

**Files:**
- `app/lib/src/model/floor_model.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/support/screens.dart`
- `app/test/model/floor_model_test.dart`
- `app/test/ui/floor/floor_screen_test.dart`

**Steps:**
1. **`currentStageNode`.** In `floor_model.dart`, add the public function from
   Contracts. Its body is `_resolveSelectedNode`'s lookup without the
   `selectedNodeId` step. Leave `_resolveSelectedNode` and `selectedNodeId` in
   place: Task 3 removes them.
2. **Remove the graph section.** In `floor_screen.dart`, delete `_dagSection`
   and the `dagSection` local in `build`.
   - Wide, assembly-line branch: the body becomes the same shape as the wide
     queue branch above it: an `Expanded` `SingleChildScrollView` holding the
     padded column of `...header`, a `Space.s12` gap and `bayLayout`, followed
     by `rack`. No `LayoutBuilder`, no half-height `ConstrainedBox`, no
     `Hairline`.
   - Medium and narrow, assembly-line branch: delete the `Hairline` and
     `dagSection` from the scroll column, so it holds the padded header and
     bays, then `rack`.
3. **Remove `onSelectNode`.** Delete the field, the constructor parameter and
   its doc from `FloorScreen`.
4. **Cards open the sheet when the inspector is not docked.**
   - Give `_pipelineBays` and `_bayFor` a named `bool openSheet` parameter,
     default `false`. `build` passes `openSheet: !isWide` for the populated
     bays. The `emptyOnly` call stays without it.
   - The card's `onTap` calls `widget.onSelectOrder`, as now. Then, when
     `openSheet` is true, it calls `_openInspectorSheet(context, order, node)`
     with `node = currentStageNode(order)`, and does nothing more when that
     is null.
   - Give `_workerRack` the same `openSheet` parameter. A filled lane's tap
     does the same as a card's for the order the lane holds: find it in
     `model.allOrders` by host and item id, and open the sheet only when it
     is found.
5. **The sheet's title.** In `_openInspectorSheet`, title the `Sheet` with
   `order.code`. Task 2 puts the order's title in the inspector's header, and
   the sheet would otherwise say it twice.
6. **The shell.** In `shell.dart`:
   - delete `_floorNodeId`;
   - delete the `selectedNodeId:` argument to `buildFloorModel`;
   - delete `_floorNodeId = null` from `onSelectOrder`, which now only sets
     `_floorItemId`;
   - delete the `onSelectNode:` argument.
7. **The fixtures.** In `screens.dart`, delete `onSelectNode: (_) {}` from
   `_floorScreen` and `_floorQueue`.

**Tests:**
- `floor_model_test.dart`: add `currentStageNode picks the decision stage, then
  the last stage`. An item in `implementing` with a pending decision gives the
  `implement` node. A `ready` item with no decision gives the `ready` node.
- `floor_screen_test.dart`:
  - In `renders all 5 pipeline bays, DAG canvas, worker rack and inspector`:
    rename it `renders all 5 pipeline bays, worker rack and inspector`, and
    expect `find.byType(DagCanvas)` to find nothing.
  - Replace `tapping DAG node fires onSelectNode and opens Sheet at 800px` with
    `tapping an order card at 800px selects it and opens the inspector Sheet`.
    Tap the first `OrderCard`, expect `onSelectOrder` to receive its host and
    item id, and expect one `Sheet`.
  - Add `tapping an order card at 1440px selects it without a Sheet`.
  - Add `the assembly line is not capped at half the floor at 1440x900`. Put
    three orders in Plan and no workers. Expect the bottom of the last
    `OrderCard` in Plan to be above the top of the `WorkerRack` (compare
    `tester.getRect`). Check that the test fails on the old layout: restore
    the half-height cap, run it and watch it fail, then put the change back.

**Verify:**
- `cd app && flutter analyze lib/src/ui/floor lib/src/ui/shell lib/src/model test/support`
  reports no issues.
- `cd app && flutter test test/model/floor_model_test.dart test/ui/floor/floor_screen_test.dart test/states_test.dart test/overflow_test.dart test/tooltips_test.dart test/design_rules_test.dart`
  passes.

## Task 2: The inspector names the order and its stage

**Goal:** the inspector's header names the order, a read-only `StageStrip`
says where it is, and the stage card says which stage it describes.

**Parallel-safe with:** Task 1.

**Files:**
- `app/lib/src/ui/floor/floor_inspector.dart`
- `app/test/ui/floor/floor_inspector_test.dart`

**Steps:**
1. **The header.** In `_header`:
   - the first line becomes `'${order.code} · ${order.projectName}'`, in the
     same `monoSmall` muted style;
   - the second line becomes the order's title: `order.item.title` trimmed,
     or `order.code` when that is empty. It keeps `e.strong`, two lines at
     most, ellipsised.
   - The compact `TuiAttachBtn` stays where it is. It attaches to the node's
     worker, as now.
2. **The strip.** Make a `StageStrip` the first child of the body column,
   before `ItemAsks`, with a `Space.s16` gap after it:
   - `labels`: `Plan`, `Implement`, `Checks`, `Review`, `Ready`, as
     `work_item_screen.dart` has them;
   - `current: order.stage.index`;
   - `status`: the file's `_status(order.status)`;
   - `endWord: widget.itemView?.endWord`.
3. **The stage card.** In the first row of the card that follows the asks,
   the text beside the `Dot` becomes `'${node.title} · ${nodeStatus.word}'`,
   for example "Implement · Needs you". The `Dot`, its tooltip and the
   metric label are unchanged.
4. Update the class doc to say the inspector describes a work order and its
   current stage, not a selected graph node.

**Tests** in `floor_inspector_test.dart`:
- Rename `renders header node badge/title and emits attach command` to
  `the header names the order and the attach command copies`. Expect
  `'${order.code} · ${order.projectName}'` and the order's title, and expect
  `'${order.code} · ${node.badge}'` to find nothing. Keep its attach
  assertion.
- Add `a stage strip marks the order's stage`. For the fixture order in
  `implementing`, expect one `StageStrip` whose `current` is
  `Stage.implement.index`.
- Add `the stage card names its stage`. Expect the text
  `'${node.title} · ${status word}'` for the fixture's node.

**Verify:**
- `cd app && flutter test test/ui/floor/floor_inspector_test.dart test/overflow_test.dart test/tooltips_test.dart test/design_rules_test.dart`
  passes.

## Task 3: The stage model without the graph

**Goal:** `buildItemDag` always projects the five stages, the graph-only parts
are gone, and the Floor model has no node selection.

**Runs after:** Task 1, which stops the screen and the shell from reading what
this task removes.

**Files:**
- `app/lib/src/model/dag_model.dart`
- `app/lib/src/model/floor_model.dart`
- `app/lib/src/ui/floor/floor_screen.dart`, only if `flutter analyze` names it
- `app/test/model/dag_model_test.dart`
- `app/test/model/floor_model_test.dart`
- `app/test/ui/floor/floor_inspector_test.dart`

**Steps:**
1. **One projection.** `buildItemDag` returns `_buildStageDag(item)` for
   every item. Delete `_buildMultiPrDag`. Then delete every private helper
   that nothing calls any more; on `27a1fe5d` these are `_activeHeadPrIndex`,
   `_lastActiveWorker`, `_matchingChecks`, `_prNodeStatus`, `_isCheckFailed`,
   `_prChecksMetric` and `_edgeStatus`. Let `flutter analyze` confirm each,
   and keep any it reports as used.
2. **The stage binds the latest PR.** In `_buildStageDag`, `pr` is
   `item.pRs.last` when the list is not empty, rather than `first`. With at
   most one PR this changes nothing; if the bridge ever records a second, the
   stages describe the newest.
3. **Graph-only fields.** Remove `FloorNodeKind`, `FloorDagEdge`,
   `FloorDag.edges` and `FloorDagNode`'s `kind`, `layer` and `index`, as
   Contracts declares. Update the doc on `buildItemDag` and `FloorDag` to say
   they project an item's five stages.
4. **No node selection in the model.** In `floor_model.dart`:
   - remove `selectedNodeId` from `buildFloorModel`;
   - delete `_resolveSelectedNode`;
   - set `FloorModel.selectedNode` to `currentStageNode(selectedOrder)` when an
     order is selected, else null.
5. **Fix the callers.** `flutter analyze lib test` names every remaining use
   of a removed name. Remove each use: these are test fixtures and the
   `selectedNodeId:` argument in `floor_inspector_test.dart` (line 42). Do
   not add a field back.

**Tests:**
- `dag_model_test.dart`:
  - delete `multi-PR stacked item lays out parent at layer 0 and parallel
    children at layer 1`, `multi-PR item without matching refs chains in
    bridge order` and `cycle in baseRef/headRef terminates cleanly without
    infinite recursion`;
  - in `single-PR item in implementing maps stages, binds worker/PR, and
    selects implement`, delete the edge assertions and keep the rest;
  - add `an item with two PRs still projects five stages bound to the newer
    PR`. Expect five nodes, `plan` to `ready`, and the implement node's
    `pullNumber` to be the second PR's.
- `floor_model_test.dart`: rewrite `selection keeps matching item/node and
  falls back gracefully when absent` as `selection keeps the matching item
  and describes its current stage`. The selected item's `selectedNode` is the
  decision stage, and an unknown item id falls back as it does today.

**Verify:**
- `cd app && flutter analyze` reports no issues.
- `cd app && flutter test test/model test/ui/floor test/states_test.dart test/overflow_test.dart`
  passes.

## Final verification

- `cd app && dart format --set-exit-if-changed lib test`
- `cd app && flutter analyze`
- `cd app && flutter test`: the whole app suite. The gallery golden tests skip
  off Linux and must pass on Linux unchanged, because no kit component or
  gallery entry changed. A golden diff means a kit file was touched by
  mistake.
- `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
- `scripts/ui-shots.sh`, then look at the Floor's shots at 1440, 800 and 390
  in light and dark: no graph under the bays, the bays running down to the
  rack, and at 1440 the inspector's header naming the order above its stage
  strip.

## Needs a Mac

Nothing. The goldens are unchanged, and everything above runs on Linux.
