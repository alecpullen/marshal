# FF-4 — Factory Floor screen, station inspector & enforcement registration

- **Goal:** Build the pure, data-driven `FloorScreen` and `FloorInspector` under `app/lib/src/ui/floor/` composed strictly from FF-2's kit widgets and FF-3's models, reusing `ItemAsks`, `PrCard`, `GateList`, `Rows`, and `StateMessage`, and register it in `app/test/support/screens.dart` so `states_test`, `tooltips_test`, `overflow_test`, `design_rules_test`, and `ui_shots_test` verify every pixel and breakpoint automatically.
- **Non-goals:**
  - Do NOT touch `shell.dart`, `place.dart`, `nav_model.dart`, or `main.dart` (that is FF-5).
  - Do NOT import `client/`, `material_ui`, `cupertino_ui`, or construct any raw colour/style/decoration (`kit.dart` hides `Container`/`BoxDecoration`/`TextStyle` and `design_rules_test.dart` fails on violations).
  - Do NOT write a second ask card or PR card — reuse `ItemAsks` (`ui/factory/item_asks.dart`) and `PrCard` (`ui/kit/pr_card.dart`).
- **Depends on:** FF-2 (`2026-12-03-ff-2-floor-kit-plan.md`) and FF-3 (`2026-12-03-ff-3-floor-models-plan.md`).
- **Base commit:** `1a99dc76` (+ FF-1, FF-2, FF-3)
- **Spec:** [`../factory-floor.md`](../factory-floor.md) §3–§4

## Cold-executor guardrails

1. Every screen file under `app/lib/src/ui/floor/` imports `../kit/kit.dart` and ONLY `model/` types + existing `ui/factory/item_asks.dart` / `ui/pulls/` controls — never `client/`, never Material/Cupertino.
2. Every §7 state (`loading`, `empty`, `stale`, `error`, `unavailable`, `unauthorized`) must render through `StateMessage` (`states_test.dart` asserts exact `StateMessage.kind`).
3. At `390px`, `800px`, and `1440px` — AND at `textScaleFactor: 2.0` — zero RenderFlex overflows and zero horizontal `Scrollable`s (`overflow_test.dart` enforces this strictly).
4. Run `scripts/ui-shots.sh "factory floor"` in both `UI_SHOTS_BRIGHTNESS=dark` and `light` at the end of Task 3 and inspect the generated PNGs.

## Contracts

Exported widgets under `app/lib/src/ui/floor/` (consumed by FF-5 `shell.dart`):

```dart
// app/lib/src/ui/floor/floor_inspector.dart
class FloorInspector extends StatelessWidget {
  const FloorInspector({
    super.key,
    required this.order,
    required this.node,
    required this.now,
    this.itemView,
    this.profiles = const [],
    this.conflict,
    this.onAttachTui,
    this.onOpenTranscript,
    this.onApprove,
    this.onAnswer,
    this.onRetryWork,
    this.onReconcile,
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onProposeChange,
    this.onSteerPlanner,
  });
  final FloorOrderSummary order;
  final FloorDagNode node;
  final DateTime now;
  final WorkItemView? itemView;
  final List<String> profiles;
  final String? conflict;
  final void Function(String command)? onAttachTui;
  final VoidCallback? onOpenTranscript;
  final Future<void> Function()? onApprove;
  final Future<void> Function(String answer)? onAnswer;
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;
  final Future<void> Function({bool stopped})? onReconcile;
  final Future<void> Function()? onComplete;
  final Future<void> Function()? onMergeAndComplete;
  final Future<void> Function()? onReopen;
  final VoidCallback? onProposeChange;
  final Future<void> Function(String text)? onSteerPlanner;
}

// app/lib/src/ui/floor/floor_screen.dart
class FloorScreen extends StatefulWidget {
  const FloorScreen({
    super.key,
    required this.model,
    required this.now,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onNewWorkOrder,
    this.onSelectOrder,
    this.onSelectNode,
    this.onSelectProject,
    this.onSelectHost,
    this.onAttachTui,
    this.onOpenTranscript,
    this.inspectorBuilder,
  });
  final FloorModel model;
  final DateTime now;
  final StateKind? state;
  final String? stateDetail;
  final String? staleAge;
  final VoidCallback? onRetry;
  final VoidCallback? onNewWorkOrder;
  final void Function(String host, String itemId)? onSelectOrder;
  final void Function(String nodeId)? onSelectNode;
  final void Function(String? project)? onSelectProject;
  final void Function(String host)? onSelectHost;
  final void Function(String command)? onAttachTui;
  final void Function(String host, String id)? onOpenTranscript;
  final Widget Function(FloorOrderSummary order, FloorDagNode node)?
      inspectorBuilder;
}
```

---

## Task 1: Build `FloorInspector` (`app/lib/src/ui/floor/floor_inspector.dart`)

- **Goal:** Create the contextual right-hand Station Inspector drawer widget that displays the selected DAG node, its TUI attach button, pending factory asks (`ItemAsks`), contract settings (`Rows`), *Open transcript* fallback link, and one-line planner steering bar.
- **Files:**
  - Create `app/lib/src/ui/floor/floor_inspector.dart`
  - Create `app/test/ui/floor/floor_inspector_test.dart`
- **Steps:**
  1. Create `FloorInspector` matching the Contract using only `../kit/kit.dart`, `../../model/floor_model.dart`, `../../model/dag_model.dart`, `../../model/tui_command.dart`, `../../model/work_item_model.dart`, and `../factory/item_asks.dart`.
  2. Header block inside `Surface.flush(level: SurfaceLevel.surface, bordered: false)`:
     - Left: `Text('${order.code} · ${node.badge}', style: e.monoSmall.tint(e.muted))` above `Text(node.title, style: e.strong, maxLines: 2, overflow: TextOverflow.ellipsis)`.
     - Right: when `node.agentId != null && node.agentId!.isNotEmpty && onAttachTui != null`, render `TuiAttachBtn(command: tuiAttachCommand(agentId: node.agentId!, host: order.host), compact: true, onTap: () => onAttachTui!(...))`.
  3. Scrollable body (`SingleChildScrollView` with `Space.s16` padding and `Space.s16` vertical gaps):
     - **Asks section:** When `itemView != null`, render `ItemAsks(item: itemView!, now: now, conflict: conflict, profiles: profiles, onApprove: onApprove, onAnswer: onAnswer, onRetryWork: onRetryWork, onReconcile: onReconcile, onComplete: onComplete, onMergeAndComplete: onMergeAndComplete, onReopen: onReopen, onProposeChange: onProposeChange)`.
     - **Node summary card:** `Surface(level: SurfaceLevel.card)` showing `Dot(statusOf(node.status))`, `node.detail`, `node.workerLabel`, and `node.metricLabel`.
     - **Contract summary:** `Label('Contract')` + `Rows` showing host (`order.host`), branch (`order.item.branch`), repository (`order.item.repoID`), and active worker count (`'${order.item.workers.where((w) => !w.parked).length}'`).
     - **Transcript fallback row:** When `onOpenTranscript != null`, render `Btn(label: 'Open transcript', onTap: onOpenTranscript)` beside `TuiAttachBtn` (non-compact) when an `agentId` exists.
     - **One-line planner steer bar:** When `onSteerPlanner != null`, render a single-line `Field` (`label: 'Steer planner'`, placeholder `'Send one-off directive'`) + `Btn(label: 'Send', onTap: ...)` that clears on send and shows an inline error via `describeFailure` if the future rejects.
  4. Write `floor_inspector_test.dart` verifying: header renders node badge/title; `TuiAttachBtn` emits exact `marshal attach` command; `ItemAsks` renders when `itemView` has a pending decision; `Open transcript` invokes `onOpenTranscript`; `Send` invokes `onSteerPlanner`.
- **Verify:**
  - `cd app && flutter test test/ui/floor/floor_inspector_test.dart test/design_rules_test.dart test/boundary_test.dart`
- **Commit:** `ff-4: task 1 — build FloorInspector station drawer widget`

---

## Task 2: Build `FloorScreen` (`app/lib/src/ui/floor/floor_screen.dart`)

- **Goal:** Assemble the responsive Factory Floor screen (`TelemetryBar`, 4 `PipelineBay` columns, `DagCanvas`, `WorkerRack`, and docked/sheet `FloorInspector`) with full §7 state handling.
- **Files:**
  - Create `app/lib/src/ui/floor/floor_screen.dart`
  - Create `app/test/ui/floor/floor_screen_test.dart`
- **Steps:**
  1. Handle §7 states at the top of `build`:
     - If `state == StateKind.loading || state == StateKind.error || state == StateKind.unavailable || state == StateKind.unauthorized`, return a `Column` with `TelemetryBar` and `Expanded(child: Center(child: StateMessage(kind: state!, detail: stateDetail, onAction: onRetry)))` so no other `StateMessage` appears (`states_test.dart` requirement).
     - If `state == StateKind.empty` or `(state == null && model.allOrders.isEmpty)`, show `TelemetryBar` + `Expanded(child: Center(child: StateMessage(kind: StateKind.empty, detail: stateDetail ?? 'No active work orders on the factory floor.', actionLabel: onNewWorkOrder != null ? 'New work order' : null, onAction: onNewWorkOrder)))`.
     - If `state == StateKind.stale`, render a compact `StateMessage(kind: StateKind.stale, detail: staleAge ?? stateDetail, onAction: onRetry)` banner directly beneath `TelemetryBar` while keeping the last known floor data visible underneath (`states_test.dart` requirement).
  2. Map `ThreadStatus` to kit `Status` via one helper `_status(ThreadStatus s)`.
  3. Build `TelemetryBar`:
     - Title: `'Factory floor'`, subtitle: `'${model.allOrders.length} active orders'`.
     - Hosts: `[for (final h in model.hosts) HostChip(label: '${h.host} ${h.threads}', status: _hostStatus(h), tooltip: ..., onTap: onSelectHost != null ? () => onSelectHost!(h.host) : null)]`.
     - Spend: when `model.spend != null`, pass `spendLabel: '\$${model.spend!.spentUSD.toStringAsFixed(2)}'`, `spendFraction: model.spend!.fraction`, `spendTooltip: ...`.
     - Filter: when `model.projects.length > 1 && onSelectProject != null`, render a `Menu` chip (`All projects` or active project name) to filter by project.
     - Primary action: `Btn.primary(label: 'New work order', onTap: onNewWorkOrder)` when `onNewWorkOrder != null`.
  4. Responsive body using `LayoutBuilder`:
     - **Wide (`constraints.maxWidth >= Layout.medium` — 1080px):** `Row` with `Expanded` main floor column + `const Hairline.vertical()` + `SizedBox(width: Layout.inspectorFloor, child: inspector)` (when `model.selectedOrder != null && model.selectedNode != null`). Inside the main floor column: scrollable region containing the 4 `PipelineBay` stations in a 4-column `Row` (`01 Plan`, `02 Implement`, `03 Review`, `04 Ready`), `const Hairline()`, `DagCanvas` header + `DagCanvas`, and anchored bottom `WorkerRack`.
     - **Medium (`Layout.narrow <= width < Layout.medium`):** 2×2 grid of `PipelineBay` stations (`Column` of two 2-column `Row`s), `DagCanvas`, `WorkerRack`; tapping a DAG node opens `FloorInspector` inside `Sheet`.
     - **Narrow (`width < Layout.narrow` — 760px):** 1-column vertical stack of `PipelineBay` stations, vertical `DagCanvas`, wrapped `WorkerRack`; tapping a DAG node opens `FloorInspector` inside `Sheet`.
  5. Every `OrderCard` tap calls `onSelectOrder?.call(order.host, order.item.id)`; every `DagNodeData` tap calls `onSelectNode?.call(node.id)` (and opens the inspector `Sheet` on medium/narrow); every `RackSlotData` tap calls `onAttachTui?.call(tuiAttachCommand(agentId: slot.agentId, host: slot.host))`.
  6. Write `floor_screen_test.dart` testing: all 4 bays render items; tapping an `OrderCard` fires `onSelectOrder`; tapping a DAG node fires `onSelectNode` (and opens `Sheet` at 800px); tapping a rack slot fires `onAttachTui` with exact `marshal attach` string; all 6 §7 states render the matching `StateMessage`.
- **Verify:**
  - `cd app && flutter test test/ui/floor/floor_screen_test.dart test/design_rules_test.dart test/boundary_test.dart`
- **Commit:** `ff-4: task 2 — build responsive FloorScreen with full state handling`

---

## Task 3: Register `factory floor` in `app/test/support/screens.dart` & capture pixel shots

- **Goal:** Put `FloorScreen` under all automated Studio quality gates (`states_test`, `tooltips_test`, `overflow_test`) and capture light + dark screenshots for visual review.
- **Files:**
  - `app/test/support/screens.dart`
- **Steps:**
  1. In `app/test/support/screens.dart`, import `floor_model.dart`, `dag_model.dart`, `rack_model.dart`, and `floor_screen.dart`.
  2. Add a `ScreenCase(name: 'factory floor', ...)` with realistic fixture data built via `buildFloorModel(...)` (including one multi-PR work item in `implementing` with a pending decision, one item in `reviewing`, one item in `ready`, 3 hosts including one unreachable, and 4 rack slots) and all 6 required §7 state cases (`loading`, `empty`, `stale`, `error`, `unavailable`, `unauthorized`).
  3. Run every enforcement suite and fix any overflow, missing tooltip, or design-rule issue inside `floor_screen.dart` / `floor_inspector.dart` (NEVER modify the test rules).
  4. Capture visual verification PNGs in both dark and light modes at 390px and 1440px:
     - `UI_SHOTS_BRIGHTNESS=dark UI_SHOTS_WIDTHS=390,1440 scripts/ui-shots.sh "factory floor"`
     - `UI_SHOTS_BRIGHTNESS=light UI_SHOTS_WIDTHS=390,1440 scripts/ui-shots.sh "factory floor"`
- **Verify:**
  - `cd app && flutter test test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart` — 0 failures.
  - Both `scripts/ui-shots.sh` runs exit 0 and print paths to 4 PNGs under `.marshal/ui-shots/`.
- **Commit:** `ff-4: task 3 — register Factory Floor in screen enforcement suite`

---

## Final verification (FF-4)

Run:
```bash
cd app && flutter test test/ui/floor/ test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart
```
