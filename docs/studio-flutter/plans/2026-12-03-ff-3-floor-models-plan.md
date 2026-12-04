# FF-3 — Pure Factory Floor projection models & TUI handoff formatter

- **Goal:** Build pure, immutable Dart view models under `app/lib/src/model/` that project real `FactoryStore`, `FleetStore`, and `PullsStore` data into the Factory Floor's four stations, truthful PR/stage dependency DAG, live worker rack, and `marshal attach` TUI command strings — with zero Flutter UI imports and 100% unit-test coverage.
- **Non-goals:**
  - Do NOT import `app/lib/src/ui/` or any Flutter widget (`boundary_test.dart` enforces `model/` imports only `package:flutter/foundation.dart` from Flutter).
  - Do NOT invent fake slot caps, fake percentages, or synthetic PR numbers that are not present in `contract.g.dart`.
  - Do NOT touch Go bridge code or `contract.g.dart`.
- **Depends on:** FF-1 (none of FF-2's widgets are needed).
- **Parallel-safe with:** FF-2 (`2026-12-03-ff-2-floor-kit-plan.md`) — shares zero files.
- **Base commit:** `1a99dc76`
- **Spec:** [`../factory-floor.md`](../factory-floor.md) §4

## Contracts

All types exported by the four new model files (consumed by FF-4 and FF-5):

```dart
// app/lib/src/model/tui_command.dart
/// Formats the exact CLI command to attach a terminal TUI to a worker or fleet.
/// Uses single-quoted shell escaping only when host or id needs it.
String tuiAttachCommand({
  required String agentId,
  required String host,
});

/// Formats `marshal fleet [--host <host>]` for the rail footer shortcut.
String tuiFleetCommand({String? host});

// app/lib/src/model/dag_model.dart
enum FloorNodeKind { stage, pullRequest }

@immutable
class FloorDagNode {
  const FloorDagNode({
    required this.id,
    required this.kind,
    required this.badge,
    required this.title,
    required this.status,
    required this.layer,
    required this.index,
    required this.workerLabel,
    required this.metricLabel,
    required this.detail,
    this.agentId,
    this.sessionId,
    this.pullNumber,
    this.pullUrl,
    this.hasPendingDecision = false,
  });
  final String id;
  final FloorNodeKind kind;
  final String badge;
  final String title;
  final ThreadStatus status;
  final int layer;
  final int index;
  final String workerLabel;
  final String metricLabel;
  final String detail;
  final String? agentId;
  final String? sessionId;
  final int? pullNumber;
  final String? pullUrl;
  final bool hasPendingDecision;
}

@immutable
class FloorDagEdge {
  const FloorDagEdge({
    required this.from,
    required this.to,
    required this.status,
  });
  final String from;
  final String to;
  final ThreadStatus status;
}

@immutable
class FloorDag {
  const FloorDag({
    required this.nodes,
    required this.edges,
    required this.defaultSelectedId,
  });
  final List<FloorDagNode> nodes;
  final List<FloorDagEdge> edges;
  final String? defaultSelectedId;
}

FloorDag buildItemDag(FactoryItem item);

// app/lib/src/model/rack_model.dart
@immutable
class RackSlot {
  const RackSlot({
    required this.slotCode,
    required this.host,
    required this.role,
    required this.detail,
    required this.status,
    required this.agentId,
    this.itemId,
    this.projectRoot,
  });
  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;
}

List<RackSlot> buildWorkerRack({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
});

// app/lib/src/model/floor_model.dart
@immutable
class FloorOrderSummary {
  const FloorOrderSummary({
    required this.host,
    required this.item,
    required this.code,
    required this.projectName,
    required this.stage,
    required this.status,
    required this.doneSteps,
    required this.totalSteps,
    required this.progressLabel,
    required this.summaryLabel,
    required this.dag,
  });
  final String host;
  final FactoryItem item;
  final String code;
  final String projectName;
  final Stage stage;
  final ThreadStatus status;
  final int doneSteps;
  final int totalSteps;
  final String progressLabel;
  final String summaryLabel;
  final FloorDag dag;
}

@immutable
class FloorModel {
  const FloorModel({
    required this.byStage,
    required this.allOrders,
    required this.selectedOrder,
    required this.selectedNode,
    required this.rack,
    required this.hosts,
    required this.projects,
    required this.projectFilter,
    required this.needsYouCount,
    required this.readyPullCount,
    this.spend,
  });
  final Map<Stage, List<FloorOrderSummary>> byStage;
  final List<FloorOrderSummary> allOrders;
  final FloorOrderSummary? selectedOrder;
  final FloorDagNode? selectedNode;
  final List<RackSlot> rack;
  final List<HostCapacity> hosts;
  final List<String> projects;
  final String? projectFilter;
  final int needsYouCount;
  final int readyPullCount;
  final SpendSummary? spend;
}

FloorModel buildFloorModel({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
  required List<HostCapacity> hosts,
  required int needsYouCount,
  required int readyPullCount,
  SpendSummary? spend,
  String? projectFilter,
  String? selectedItemId,
  String? selectedNodeId,
});
```

---

## Task 1: `tui_command.dart`

- **Goal:** Create deterministic, shell-safe `marshal attach` and `marshal fleet` CLI command builders.
- **Files:**
  - Create `app/lib/src/model/tui_command.dart`
  - Create `app/test/model/tui_command_test.dart`
- **Steps:**
  1. Implement `tuiAttachCommand({required String agentId, required String host})`:
     - Trim `agentId` and `host`.
     - If `host.isEmpty || host == 'local'`, return `'marshal attach ${_shellArg(agentId)}'`.
     - Otherwise return `'marshal attach ${_shellArg(agentId)} --host ${_shellArg(host)}'`.
  2. Implement `tuiFleetCommand({String? host})`:
     - If `host == null || host.trim().isEmpty || host.trim() == 'local'`, return `'marshal fleet'`.
     - Otherwise return `'marshal fleet --host ${_shellArg(host.trim())}'`.
  3. Implement `_shellArg(String value)`: return `value` bare if it matches `RegExp(r'^[A-Za-z0-9._:/@-]+$')`, else single-quote it replacing `'` with `'\''`.
  4. Write `tui_command_test.dart` asserting: local host omits `--host`; remote host appends `--host studio-box`; whitespace/special characters are single-quoted safely; `tuiFleetCommand` handles null, `'local'`, and remote host.
- **Verify:**
  - `cd app && flutter test test/model/tui_command_test.dart test/boundary_test.dart`
- **Commit:** `ff-3: task 1 — add TUI attach and fleet command formatter`

---

## Task 2: `dag_model.dart`

- **Goal:** Project any `FactoryItem` into a truthful `FloorDag` (stacked PR DAG when `item.pRs.length >= 2`, or 4-stage lifecycle pipeline when `item.pRs.length <= 1`).
- **Files:**
  - Create `app/lib/src/model/dag_model.dart`
  - Create `app/test/model/dag_model_test.dart`
- **Steps:**
  1. Implement `buildItemDag(FactoryItem item)` in `app/lib/src/model/dag_model.dart`:
     - **Case A (`item.pRs.length >= 2` — stacked/multi-PR DAG):**
       - Build one `FloorDagNode` per `FactoryPR` (`kind: FloorNodeKind.pullRequest`, `id: 'pr-${pr.number}'`, `badge: '#${pr.number}'`, `title: pr.headRef`, `pullNumber: pr.number`, `pullUrl: pr.url`).
       - Determine edges: for each `prB`, find `prA` where `prA.headRef == prB.baseRef` (ignoring self-loops). If no `prB` matches any `headRef`, chain PRs in bridge order (`pRs[i] -> pRs[i+1]`).
       - Compute `layer` via longest-path topological depth from roots (guarding against cycles with a visited set) and `index` as the node's vertical position within its layer.
       - Derive node status truthfully from `pr.state` (`merged` => `ready`), `pr.draft`, latest `FactoryRound` CI checks matching `pr.headSHA`, and `item.decision != null` on the active head PR.
       - Attach matching active worker (`item.workers.lastWhere((w) => !w.parked, ...)`).
     - **Case B (`item.pRs.length <= 1` — lifecycle pipeline DAG):**
       - Emit 4 chained nodes in layers `0..3` (`index: 0`): `plan` ("Plan & contract"), `implement` ("Implement"), `review` ("Verify & review"), `ready` ("Ready to ship").
       - Use `stageOf(item)` and `statusOfItem(item)` (`work_item_model.dart`) so stages strictly behind `stageOf(item)` are `ThreadStatus.ready`, the current stage takes `statusOfItem(item)`, and stages strictly ahead are `ThreadStatus.idle`.
       - Bind real `FactoryWorker` matching each role (`planner`, `implementer`, `reviewer`) to `agentId`/`sessionId`/`workerLabel`; bind `item.pRs.first` (when present) to `pullNumber`/`pullUrl`/`metricLabel` (`'#${pr.number}'` + short `headSHA`); mark `hasPendingDecision: true` on the node at `stageOf(item)` when `item.decision != null`.
     - Choose `defaultSelectedId`: prefer the node with `hasPendingDecision == true`, else first `failed`, else first `running`, else last node.
  2. Write `dag_model_test.dart` using fixture helper `factoryItem(...)` from `app/test/model/support.dart` asserting:
     - Single-PR item in `implementing` maps Plan=ready, Implement=running, Review=idle, Ready=idle, and selects `implement`.
     - Item with pending `FactoryDecision` sets `hasPendingDecision == true` and selects that node by default.
     - Multi-PR stacked item (`pr2.baseRef == pr1.headRef`, `pr3.baseRef == pr1.headRef`) lays out `pr1` at layer 0 and `pr2`/`pr3` in parallel at layer 1 (`index` 0 and 1).
     - Cycle in `baseRef`/`headRef` terminates cleanly without infinite recursion.
- **Verify:**
  - `cd app && flutter test test/model/dag_model_test.dart test/boundary_test.dart`
- **Commit:** `ff-3: task 2 — add truthful PR and stage DAG projection model`

---

## Task 3: `rack_model.dart` and `floor_model.dart`

- **Goal:** Project active factory workers + independent agents into `List<RackSlot>`, and project the full floor state (`FloorModel`) including stage grouping, project filter, and selection stability.
- **Files:**
  - Create `app/lib/src/model/rack_model.dart`
  - Create `app/lib/src/model/floor_model.dart`
  - Create `app/test/model/rack_model_test.dart`
  - Create `app/test/model/floor_model_test.dart`
- **Steps:**
  1. Implement `buildWorkerRack` in `app/lib/src/model/rack_model.dart`:
     - Collect every non-parked `FactoryWorker` across non-historical items (`!isHistoricalItem(item)`), recording their `agentID` in a seen set.
     - Append running/needsYou `independentAgents` whose `id` is not in the seen set (never duplicating a factory worker as an independent agent, matching F6 decision 13).
     - Sort deterministically: `needsYou` -> `failed` -> `running` -> `ready` -> `idle`, then `host`, then `agentId`.
     - Assign zero-padded `slotCode` (`S01`, `S02`, ...).
  2. Implement `buildFloorModel` in `app/lib/src/model/floor_model.dart`:
     - Filter out historical items (`isHistoricalItem(item)`).
     - Compute sorted distinct project names from all active items (`projectName(item.projectRoot)` from `nav_model.dart`).
     - Apply `projectFilter` when non-null and non-empty.
     - For each kept item, build `FloorOrderSummary` with `code` (short uppercase prefix from `item.id`, e.g., first 6 chars), `stageOf(item)`, `statusOfItem(item)`, `dag: buildItemDag(item)`, `doneSteps: dag.nodes.where((n) => n.status == ThreadStatus.ready).length`, `totalSteps: dag.nodes.length`, `progressLabel` (`'${item.pRs.length} PRs'` when `pRs.isNotEmpty`, else `'Round ${item.rounds.length}'`), and `summaryLabel` (decision prompt, repair round ratio `'Repair ${used}/${max}'` when repairing/failed, or stage word).
     - Group into `Map<Stage, List<FloorOrderSummary>>` containing all four `Stage.values` keys (sorted within each stage: `needsYou` -> `failed` -> `running` -> `ready` -> newest).
     - Resolve `selectedOrder`: match `selectedItemId` if still present in `allOrders`, else pick first `needsYou`, else first `failed`, else first order, else `null`.
     - Resolve `selectedNode`: match `selectedNodeId` in `selectedOrder.dag.nodes`, else `selectedOrder.dag.defaultSelectedId`.
  3. Write `rack_model_test.dart` asserting: parked workers are excluded; factory workers are not duplicated by `independentAgents`; ordering puts `needsYou`/`failed` before `running`.
  4. Write `floor_model_test.dart` asserting: historical items are excluded; all 4 `Stage` keys always exist; project filtering narrows both `byStage` and `allOrders`; selection falls back gracefully when `selectedItemId` disappears.
- **Verify:**
  - `cd app && flutter test test/model/rack_model_test.dart test/model/floor_model_test.dart test/boundary_test.dart`
- **Commit:** `ff-3: task 3 — add WorkerRack and FloorModel pure projections`

---

## Final verification (FF-3)

Run:
```bash
cd app && flutter test test/model/tui_command_test.dart test/model/dag_model_test.dart test/model/rack_model_test.dart test/model/floor_model_test.dart test/boundary_test.dart
```
