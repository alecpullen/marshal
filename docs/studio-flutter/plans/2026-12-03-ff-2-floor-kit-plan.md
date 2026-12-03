# FF-2 — Factory Floor kit primitives, gallery & widget tests

- **Goal:** Build the eight pure, store-free kit components that compose the Factory Floor (`Surface`, `Rail`, `TelemetryBar`, `PipelineBay`, `OrderCard`, `DagCanvas`, `WorkerRack`, `TuiAttachBtn`), export them from `kit.dart`, document them in `design-system.md` §5, add every one to `gallery.dart`, and test each in `app/test/kit/`.
- **Non-goals:**
  - Do NOT import `model/` or `client/` anywhere under `app/lib/src/ui/kit/` (`design_rules_test.dart` enforces this).
  - Do NOT build the Factory Floor screen or touch `shell.dart` (those are FF-4 and FF-5).
  - Do NOT add colours, font sizes, weights, or spacing numbers outside `Ember`, `Space`, `Radii`, `Sizes`, and `Layout`.
- **Depends on:** FF-1 (`2026-12-03-ff-1-tokens-and-rules-plan.md`).
- **Parallel-safe with:** FF-3 (`2026-12-03-ff-3-floor-models-plan.md`) — shares zero files.
- **Base commit:** `1a99dc76` (+ FF-1)
- **Spec:** [`../factory-floor.md`](../factory-floor.md) §5

## Cold-executor guardrails

1. Every kit widget takes **data and callbacks only**. No `ChangeNotifier`, no `Store`, no `BridgeClient`, no `Place`.
2. Every icon-only button, `Dot`, `Pill.icon`, and status badge **must** wrap or supply a non-empty `Tip` tooltip (`tooltips_test.dart` enforces this).
3. Every interactive widget uses `Press` (`kit/press.dart`) so pointer cursor, hover fill, keyboard focus ring (`accent`), Enter/Space activation, and 44px narrow touch target work uniformly.
4. Respect `MediaQuery.maybeDisableAnimationsOf(context) ?? false`: when true, stop any animation immediately.
5. Never construct `Color(...)`, `TextStyle(...)`, `Colors.*`, or off-scale numeric literals (`design_rules_test.dart` fails immediately).

## Contracts

All new kit components exported by `app/lib/src/ui/kit/kit.dart` (consumed by FF-4 and FF-5):

```dart
// app/lib/src/ui/kit/surface.dart
enum SurfaceLevel { bg, surface, card }
enum SurfaceTone { plain, selected, active, ok, attention, failing }

class Surface extends StatelessWidget {
  const Surface({
    super.key,
    required this.child,
    this.level = SurfaceLevel.card,
    this.tone = SurfaceTone.plain,
    this.bordered = true,
    this.radius = Radii.panel,
    this.padding = const EdgeInsets.all(Space.s12),
    this.onTap,
  });
  const Surface.flush({
    super.key,
    required this.child,
    this.level = SurfaceLevel.surface,
    this.tone = SurfaceTone.plain,
    this.bordered = true,
    this.radius = Radii.panel,
    this.onTap,
  });
}

// app/lib/src/ui/kit/rail.dart
@immutable
class RailItem {
  const RailItem({
    required this.icon,
    required this.tooltip,
    required this.onTap,
    this.active = false,
    this.count,
    this.countTone = Status.needsYou,
  });
  final IconData icon;
  final String tooltip;
  final VoidCallback onTap;
  final bool active;
  final int? count;
  final Status countTone;
}

class Rail extends StatelessWidget {
  const Rail({
    super.key,
    required this.items,
    this.footer = const [],
  });
  final List<RailItem> items;
  final List<RailItem> footer;
}

// app/lib/src/ui/kit/telemetry_bar.dart
@immutable
class HostChip {
  const HostChip({
    required this.label,
    required this.status,
    required this.tooltip,
    this.onTap,
  });
  final String label;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;
}

class TelemetryBar extends StatelessWidget {
  const TelemetryBar({
    super.key,
    required this.title,
    this.subtitle,
    this.hosts = const [],
    this.spendLabel,
    this.spendFraction,
    this.spendTooltip,
    this.filter,
    this.primaryAction,
  });
  final String title;
  final String? subtitle;
  final List<HostChip> hosts;
  final String? spendLabel;
  final double? spendFraction;
  final String? spendTooltip;
  final Widget? filter;
  final Widget? primaryAction;
}

// app/lib/src/ui/kit/pipeline_bay.dart
class PipelineBay extends StatelessWidget {
  const PipelineBay({
    super.key,
    required this.ordinal,
    required this.label,
    required this.count,
    required this.children,
    this.empty = 'Nothing in this station',
  });
  final String ordinal;
  final String label;
  final int count;
  final List<Widget> children;
  final String empty;
}

// app/lib/src/ui/kit/order_card.dart
class OrderCard extends StatelessWidget {
  const OrderCard({
    super.key,
    required this.code,
    required this.project,
    required this.title,
    required this.status,
    required this.doneSteps,
    required this.totalSteps,
    required this.progressLabel,
    required this.summaryLabel,
    required this.onTap,
    this.selected = false,
    this.summaryStatus,
  });
  final String code;
  final String project;
  final String title;
  final Status status;
  final int doneSteps;
  final int totalSteps;
  final String progressLabel;
  final String summaryLabel;
  final VoidCallback onTap;
  final bool selected;
  final Status? summaryStatus;
}

// app/lib/src/ui/kit/dag_canvas.dart
@immutable
class DagNodeData {
  const DagNodeData({
    required this.id,
    required this.badge,
    required this.title,
    required this.status,
    required this.layer,
    required this.index,
    required this.workerLabel,
    required this.metricLabel,
    this.selected = false,
    this.onTap,
  });
  final String id;
  final String badge;
  final String title;
  final Status status;
  final int layer;
  final int index;
  final String workerLabel;
  final String metricLabel;
  final bool selected;
  final VoidCallback? onTap;
}

@immutable
class DagEdgeData {
  const DagEdgeData({
    required this.from,
    required this.to,
    required this.status,
  });
  final String from;
  final String to;
  final Status status;
}

class DagCanvas extends StatelessWidget {
  const DagCanvas({
    super.key,
    required this.nodes,
    required this.edges,
    this.empty = 'Select a work order to inspect its pipeline',
  });
  final List<DagNodeData> nodes;
  final List<DagEdgeData> edges;
  final String empty;
}

// app/lib/src/ui/kit/worker_rack.dart
@immutable
class RackSlotData {
  const RackSlotData({
    required this.slotCode,
    required this.host,
    required this.role,
    required this.detail,
    required this.status,
    required this.tooltip,
    this.onTap,
  });
  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;
}

class WorkerRack extends StatelessWidget {
  const WorkerRack({
    super.key,
    required this.label,
    required this.slots,
    this.hint,
    this.empty = 'No active workers',
  });
  final String label;
  final List<RackSlotData> slots;
  final String? hint;
  final String empty;
}

// app/lib/src/ui/kit/tui_attach_btn.dart
class TuiAttachBtn extends StatelessWidget {
  const TuiAttachBtn({
    super.key,
    required this.command,
    required this.onTap,
    this.label = 'Open in TUI',
    this.compact = false,
  });
  final String command;
  final VoidCallback onTap;
  final String label;
  final bool compact;
}
```

---

## Task 1: `Surface` and `TuiAttachBtn`

- **Goal:** Add the foundational elevated surface container (`Surface`) and the standardized TUI handoff control (`TuiAttachBtn`).
- **Files:**
  - Create `app/lib/src/ui/kit/surface.dart`
  - Create `app/lib/src/ui/kit/tui_attach_btn.dart`
  - Create `app/test/kit/surface_test.dart`
  - Create `app/test/kit/tui_attach_btn_test.dart`
- **Steps:**
  1. Implement `Surface` in `app/lib/src/ui/kit/surface.dart` matching the Contract:
     - Background colour maps `SurfaceLevel.bg => e.bg`, `SurfaceLevel.surface => e.surface`, `SurfaceLevel.card => e.card`.
     - Border colour maps `plain => e.border`, `selected => e.accent`, `active => e.activeBorder`, `ok => e.okBorder`, `attention => e.attention`, `failing => e.failing`.
     - When `onTap != null`, wrap in `Press(onTap: onTap, selected: tone == SurfaceTone.selected, radius: radius, ...)` so hover, focus ring, and keyboard Enter/Space match `Box`.
     - Clip inner child with `ClipRRect(borderRadius: BorderRadius.circular(radius - Sizes.border))` when `bordered` is true.
  2. Implement `TuiAttachBtn` in `app/lib/src/ui/kit/tui_attach_btn.dart` matching the Contract:
     - Always wrapped in `Tip(message: 'Copy and attach in terminal: $command', ...)`.
     - Renders inside `Press(onTap: onTap, radius: Radii.control, ...)` with a `Surface(level: SurfaceLevel.card, tone: SurfaceTone.plain, radius: Radii.control, padding: ...)` containing `Glyphs.chevron_right` (size `Sizes.iconInline`, colour `e.accent`) + `Text(compact ? 'TUI' : label, style: e.monoSmall.tint(e.accent))` inside a `Sizes.control` minimum height.
  3. Write `surface_test.dart` asserting: each `SurfaceLevel` resolves its exact `Ember` colour in light and dark; each `SurfaceTone` resolves its exact border colour; tapping fires `onTap`.
  4. Write `tui_attach_btn_test.dart` asserting: tooltip contains `command`; compact mode shows `TUI` and default mode shows `Open in TUI`; tapping fires `onTap`.
- **Verify:**
  - `cd app && flutter test test/kit/surface_test.dart test/kit/tui_attach_btn_test.dart test/design_rules_test.dart`
- **Commit:** `ff-2: task 1 — add Surface and TuiAttachBtn kit primitives`

---

## Task 2: `Rail` and `TelemetryBar`

- **Goal:** Add the 52px desktop vertical icon rail (`Rail`) and 48px Factory Floor telemetry header (`TelemetryBar`).
- **Files:**
  - Create `app/lib/src/ui/kit/rail.dart`
  - Create `app/lib/src/ui/kit/telemetry_bar.dart`
  - Create `app/test/kit/rail_test.dart`
  - Create `app/test/kit/telemetry_bar_test.dart`
- **Steps:**
  1. Implement `Rail` in `app/lib/src/ui/kit/rail.dart`:
     - Fixed width `Layout.rail` (52), `Surface.flush(level: SurfaceLevel.surface, bordered: false, radius: Radii.bar, ...)` placed inside a `Row` beside `const Hairline.vertical()`.
     - Vertical `Column`: top `items` list (`Space.s8` gap), `Spacer()`, bottom `footer` list.
     - Each `RailItem` renders a `Sizes.control` (or `Space.s32`) square button inside `Tip(message: item.tooltip)` and `Press(onTap: item.onTap, selected: item.active, radius: Radii.control, ...)`, drawing `Icon(item.icon, size: Sizes.iconNav, color: item.active ? e.accent : e.muted)`.
     - When `item.count != null && item.count! > 0`, draw a compact numeric badge in the top-right corner using `e.monoSmall` tinted `e.onAccent` on `item.countTone.color(e)` (or `e.warn` for `needsYou` / `e.ok` for `ready`). Keep badge text `>= 11` (`e.monoSmall`).
  2. Implement `TelemetryBar` in `app/lib/src/ui/kit/telemetry_bar.dart`:
     - Fixed height `Layout.telemetryBar` (48) on `SurfaceLevel.surface` with bottom `Hairline`.
     - Single horizontal `Row` with `Space.s16` horizontal padding:
       - Left: `Text(title, style: e.strong)` + optional `subtitle` in `e.monoSmall.tint(e.muted)` (wrapped in `Flexible` with `TextOverflow.ellipsis`).
       - Middle (only shown when width allows via `LayoutBuilder`, hiding gracefully below `Layout.narrow` so it never overflows): `hosts` rendered as compact `HostChip`s (each wrapped in `Tip(message: chip.tooltip)` showing `Dot(chip.status)` + `chip.label` in `e.monoSmall`).
       - Right: optional `filter`, optional spend indicator (`spendLabel` in `e.monoSmall` + `Meter` wrapped in `Tip` when `spendFraction != null`, hidden below `Layout.narrow`), and optional `primaryAction`.
  3. Write `rail_test.dart` asserting: active item uses `e.accent`, count badge renders when `count > 0` and hides when `0` or `null`, every item has a `Tip`, tapping invokes `onTap`.
  4. Write `telemetry_bar_test.dart` asserting: renders title, host chips with tooltips, spend label, and primary action without overflow at 390px, 800px, and 1440px.
- **Verify:**
  - `cd app && flutter test test/kit/rail_test.dart test/kit/telemetry_bar_test.dart test/design_rules_test.dart`
- **Commit:** `ff-2: task 2 — add Rail and TelemetryBar kit primitives`

---

## Task 3: `PipelineBay` and `OrderCard`

- **Goal:** Add the assembly-line station column (`PipelineBay`) and selectable work-order card (`OrderCard`).
- **Files:**
  - Create `app/lib/src/ui/kit/pipeline_bay.dart`
  - Create `app/lib/src/ui/kit/order_card.dart`
  - Create `app/test/kit/pipeline_bay_test.dart`
  - Create `app/test/kit/order_card_test.dart`
- **Steps:**
  1. Implement `PipelineBay` in `app/lib/src/ui/kit/pipeline_bay.dart`:
     - Wrapped in `Surface(level: SurfaceLevel.surface, padding: const EdgeInsets.all(Space.s12), ...)`.
     - Header row: `Text(ordinal, style: e.monoSmall.tint(e.accent))` + `SizedBox(width: Space.s6)` + `Expanded(child: Text(label.toUpperCase(), style: e.label.tint(e.muted), overflow: TextOverflow.ellipsis))` + `Text('$count', style: e.monoSmall.tint(e.faint))`.
     - Below header (`Space.s8` gap): when `children.isEmpty`, render `Text(empty, style: e.small.tint(e.faint))`; otherwise render `Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: ...)` with `Space.s8` gaps.
  2. Implement `OrderCard` in `app/lib/src/ui/kit/order_card.dart`:
     - Wrapped in `Surface(level: SurfaceLevel.card, tone: selected ? SurfaceTone.selected : SurfaceTone.plain, padding: const EdgeInsets.all(Space.s12), onTap: onTap, ...)`.
     - Row 1: `Expanded(child: Text('$code · $project', style: e.monoSmall.tint(e.muted), overflow: TextOverflow.ellipsis))` + `Dot(status, tooltip: status.word)`.
     - Row 2 (`Space.s4` gap): `Text(title, style: e.bodyStrong, maxLines: 2, overflow: TextOverflow.ellipsis)`.
     - Row 3 (`Space.s8` gap): `Segments(done: doneSteps, total: totalSteps, status: status)`.
     - Row 4 (`Space.s8` gap): `Row` with `Text(progressLabel, style: e.monoSmall.tint(e.muted))` at left and `Flexible(child: Text(summaryLabel, style: e.monoSmall.tint(summaryStatus?.color(e) ?? e.muted), overflow: TextOverflow.ellipsis, textAlign: TextAlign.end))` at right.
  3. Write `pipeline_bay_test.dart` and `order_card_test.dart` covering empty bay, populated bay, selected vs unselected `OrderCard`, `onTap`, and 2× text-scale non-overflow.
- **Verify:**
  - `cd app && flutter test test/kit/pipeline_bay_test.dart test/kit/order_card_test.dart test/design_rules_test.dart`
- **Commit:** `ff-2: task 3 — add PipelineBay and OrderCard kit primitives`

---

## Task 4: `DagCanvas` and `WorkerRack`

- **Goal:** Add the interactive layered DAG canvas (`DagCanvas`) with cubic Bezier status conduits on the `canvasDot` grid and the bottom live worker rack (`WorkerRack`).
- **Files:**
  - Create `app/lib/src/ui/kit/dag_canvas.dart`
  - Create `app/lib/src/ui/kit/worker_rack.dart`
  - Create `app/test/kit/dag_canvas_test.dart`
  - Create `app/test/kit/worker_rack_test.dart`
- **Steps:**
  1. Implement `DagCanvas` in `app/lib/src/ui/kit/dag_canvas.dart`:
     - When `nodes.isEmpty`, render centered `Text(empty, style: e.body.tint(e.muted))` on `Surface(level: SurfaceLevel.bg, ...)`.
     - Background painter `_DotGridPainter(color: e.canvasDot, step: Space.s20)` paints 1px dots on a `Space.s20` grid over `e.bg`.
     - Layer layout (**critical for `overflow_test.dart`**, which fails on any horizontal `Scrollable` with `maxScrollExtent > 0`):
       - Below `Layout.narrow` (760px): lay out nodes in topological layer/index order as a clean vertical `Column` of full-width node cards separated by `Space.s8` vertical gaps and short centered `Space.s12` vertical connectors drawn with `CustomPaint`.
       - At `>= Layout.narrow`: compute `columns = max(node.layer) + 1`, `rows = max(node.index) + 1`, horizontal gap `Space.s24`, vertical gap `Space.s16`, outer padding `Space.s16`. Fit columns evenly within `constraints.maxWidth - Space.s32` (`columnWidth = ((constraints.maxWidth - Space.s32 - gap * (columns - 1)) / columns).clamp(0, Layout.dagNodeWidth)`), never creating a horizontal `Scrollable`. Node box height is `Layout.dagNodeHeight` (84) at text scale 1.0, or use `IntrinsicHeight` / `ConstrainedBox(minHeight: Layout.dagNodeHeight)` on narrow so text scale `2.0` never clips!
     - Edge painter `_ConduitPainter`: draws smooth cubic Bezier curves (`Path.cubicTo`) from right-center of `from` node to left-center of `to` node, coloured by `edge.status`: `Status.running => e.active`, `Status.ready => e.ok`, `Status.needsYou => e.warn`, `Status.failed => e.err`, `Status.idle => e.border`, with a small `Space.s2` radius terminal dot at the target port.
     - Each node renders a `Surface(level: SurfaceLevel.card, tone: node.selected ? SurfaceTone.selected : _toneOf(node.status), padding: const EdgeInsets.all(Space.s8), onTap: node.onTap)` containing:
       - Row 1: `Text(node.badge, style: e.monoSmall.tint(e.muted))` + `Spacer()` + `Dot(node.status, tooltip: '${node.badge} · ${node.status.word}')`.
       - Row 2: `Text(node.title, style: e.bodyStrong, maxLines: 1, overflow: TextOverflow.ellipsis)`.
       - Row 3: `Expanded(child: Text(node.workerLabel, style: e.monoSmall.tint(e.muted), overflow: TextOverflow.ellipsis))` + `Text(node.metricLabel, style: e.monoSmall.tint(e.muted))`.
  2. Implement `WorkerRack` in `app/lib/src/ui/kit/worker_rack.dart`:
     - Wrapped in `Surface.flush(level: SurfaceLevel.surface, bordered: false, ...)` with a top `Hairline` and `Space.s12` horizontal / `Space.s8` vertical padding.
     - Top micro-header row: `Label(label)` + optional trailing `hint` in `e.monoSmall.tint(e.faint)` (hidden below `Layout.narrow`).
     - Below: `Wrap(spacing: Space.s8, runSpacing: Space.s8)` of slot cards (so it naturally wraps cleanly at 390px, 800px, and 1440px with zero horizontal scrolling!). Each slot is wrapped in `Tip(message: slot.tooltip)` and `Surface(level: SurfaceLevel.card, padding: const EdgeInsets.all(Space.s8), onTap: slot.onTap)` showing `slotCode` + `Dot(slot.status)`, `role` in `e.bodyStrong`, and `detail` in `e.monoSmall.tint(e.muted)`.
  3. Write `dag_canvas_test.dart` and `worker_rack_test.dart` testing empty state, multi-layer DAG tap selection, conduit rendering, and zero overflow at 390px, 800px, and 1440px (including 2× text scale).
- **Verify:**
  - `cd app && flutter test test/kit/dag_canvas_test.dart test/kit/worker_rack_test.dart test/design_rules_test.dart`
- **Commit:** `ff-2: task 4 — add DagCanvas and WorkerRack kit primitives`

---

## Task 5: Export in `kit.dart`, document in `design-system.md` §5, and register in `gallery.dart`

- **Goal:** Wire all eight new kit primitives into `kit.dart`, `design-system.md` §5, and `app/lib/src/ui/gallery/gallery.dart` so `gallery_test.dart` and `design_rules_test.dart` pass cleanly.
- **Files:**
  - `app/lib/src/ui/kit/kit.dart`
  - `app/lib/src/ui/gallery/gallery.dart`
  - `docs/studio-flutter/design-system.md`
- **Steps:**
  1. Export all eight files alphabetically in `app/lib/src/ui/kit/kit.dart`: `dag_canvas.dart`, `order_card.dart`, `pipeline_bay.dart`, `rail.dart`, `surface.dart`, `telemetry_bar.dart`, `tui_attach_btn.dart`, `worker_rack.dart`.
  2. Add a "Factory Floor" specimen section to `app/lib/src/ui/gallery/gallery.dart` that draws every one of the eight new public widgets (`Surface`, `Rail`, `TelemetryBar`, `PipelineBay`, `OrderCard`, `DagCanvas`, `WorkerRack`, `TuiAttachBtn`) with realistic fixture data.
  3. Add all eight components to the §5 Kit table in `docs/studio-flutter/design-system.md`, matching `docs/studio-flutter/factory-floor.md` §5.
- **Verify:**
  - `cd app && flutter test test/gallery_test.dart test/design_rules_test.dart test/boundary_test.dart test/tooltips_test.dart`
- **Commit:** `ff-2: task 5 — export Factory Floor kit primitives and add gallery specimens`

---

## Final verification (FF-2)

Run:
```bash
cd app && flutter test test/kit/ test/gallery_test.dart test/design_rules_test.dart test/boundary_test.dart
```

**Needs Linux:** `flutter test --update-goldens test/gallery_test.dart` to update `app/test/goldens/gallery_*.png` with the new Factory Floor specimens.
