# Marshal Studio — Factory Floor redesign

Status: **approved direction**, 2026-12-03. Authored against `main` at `1a99dc76`.
Amended 2026-12-11 ([§7](#7-amendment-2026-12-11-no-order-graph-on-the-floor)):
the Floor no longer draws the selected order's graph; §1, §3, §4 and §5 read
as amended.

This specification defines the **Factory Floor** redesign of Marshal Studio
(`app/`). It replaces the thread-first chat shell with a software-factory
control plane designed to pair with Marshal's TUI (`marshal attach`) rather
than compete with it.

## 1. Product thesis & TUI boundary

- **The TUI owns single-agent interactive work.** Users who prefer working
  with an individual agent in a terminal should stay there. Studio does not
  force multi-PR software-factory runs into a Slack-like thread sidebar.
- **Studio owns the software factory.** Studio's home screen is the **Factory
  Floor** (`/floor`, and `/` parses to it): assembly-line stations across
  projects, the queue's dependency graph of orders, a contextual
  station inspector for decisions, CI evidence, recovery routing and merges,
  and a live worker rack across hosts.
- **First-class TUI handoff.** Every active worker node and worker-rack slot
  carries a one-click **`Open in TUI`** action that copies (and on desktop
  offers) the exact `marshal attach <agentId> [--host <host>]` command.
- **Zero broken deep links.** Existing routes (`/overview`, `/inbox`,
  `/pulls`, `/project/<id>`, `/conversation/...`, `/thread/...`, `/marshal/...`,
  `/automations`, `/library`, `/settings`) continue to resolve. Clicking
  *Open transcript* inside a node inspector opens the existing thread view
  without putting a chat sidebar on the Factory Floor.

## 2. Design-system amendments (Ember v2)

Per [`design-system.md`](design-system.md) §10, these token, scale, and kit
changes land **first** (Plan FF-1 and Plan FF-2) before any screen work begins.

### 2.1 Surface elevation & active-work tokens (§2)

Flat `#151414` everywhere hid visual hierarchy between the floor canvas,
pipeline bays, and selectable cards. Ember gains three disciplined surface
levels (`bg`, `surface`, `card`) and one `active` token for running conduits
and live worker indicators.

Every foreground token (`fg`, `muted`, `accent`, `active`, `ok`, `warn`, `err`,
`termBlue`, `termMagenta`, `termCyan`) is mathematically verified at **>= 4.5:1
WCAG 2 contrast** against **all three surfaces** (`bg`, `surface`, `card`) in
both dark and light themes; `faint` is verified at **>= 3.0:1** on all three
surfaces; `onAccent` on `accent` is **>= 4.5:1** (`7.39:1` dark, `6.08:1` light).

| Token | Dark | Light | Use |
|---|---|---|---|
| `bg` | `#0C0D10` | `#F7F4EE` | Ground canvas (the queue's DAG, app root) |
| `surface` | `#12141A` | `#EFEBE3` | Structural chrome: navigation panel, telemetry bar, pipeline bays, inspector drawer, worker rack |
| `card` | `#181B23` | `#FFFFFF` | Selectable objects: work-order cards, DAG nodes, rack slots |
| `border` | `#262B36` | `#DDD6CA` | Every 1px border and hairline |
| `fg` | `#ECE9E4` | `#1E1B18` | Primary text and neutral data marks |
| `muted` | `#9EA4B0` | `#5C544C` | Secondary text, labels, metadata |
| `faint` | `#757C8C` | `#756C63` | Decoration only: chevrons, placeholders, pending marks, idle dots |
| `accent` | `#F0865E` | `#AD3D17` | Primary action, selection border/ring, active navigation item, TUI handoff affordance |
| `onAccent` | `#1B0F0A` | `#FFFFFF` | Text and icons on `accent` |
| `active` | `#4CC3F7` | `#036399` | Running conduits, active worker pulse, live progress bar |
| `ok` | `#63C794` | `#1E6B45` | Verified, passed, ready to ship |
| `warn` | `#E8B64F` | `#805200` | Needs decision, egress gate, paused on human |
| `err` | `#EB6B7A` | `#AD2840` | Failed check, stalled repair, unreachable host |
| `termBlue` | `#7AA6DA` | `#2A5A8A` | Terminal ANSI blue only (`terminal_view.dart`) |
| `termMagenta` | `#C49ADB` | `#764496` | Terminal ANSI magenta only (`terminal_view.dart`) |
| `termCyan` | `#6FBFC4` | `#1C666B` | Terminal ANSI cyan only (`terminal_view.dart`) |

New derived tokens (defined once in `tokens.dart` and nowhere else):

| Token | Definition | Use |
|---|---|---|
| `activeBorder` | `active` at 45% | Border of a running DAG node or active conduit |
| `okBorder` | `ok` at 45% | Border of a verified DAG node or ready-to-ship banner |
| `canvasDot` | `fg` at 7% dark, 10% light | Subtle dot-grid background inside `DagCanvas` only |

Existing derived tokens remain unchanged in formula (`selected`, `hover`,
`codeBg`, `diffRemoved`, `diffAdded`, `attention`, `failing`, `scrim`, `none`).

`Status.running.color(e)` updates from `e.fg` to `e.active` so running dots,
segments, and conduits share one unambiguous live-work signal (still paired
with the pulse animation and the word `Running`, never colour alone).

### 2.2 Layout scale additions (§4)

Add these exact named constants to `Layout` in `tokens.dart` and to `onScale`
in `app/test/design_rules_test.dart`:

| Constant | Value | Use |
|---|---|---|
| `Layout.rail` | `52` | Desktop slim navigation panel width |
| `Layout.telemetryBar` | `48` | Top Factory Floor telemetry bar height |
| `Layout.dagNodeWidth` | `200` | Fixed width of one DAG node card in `DagCanvas` |
| `Layout.dagNodeHeight` | `84` | Fixed height of one DAG node card in `DagCanvas` |
| `Layout.rackHeight` | `96` | Bottom live worker rack strip height |
| `Layout.inspectorFloor` | `360` | Factory Floor right-hand station inspector drawer width |

No screen or kit file may invent any other numeric width, height, padding, or
radius; `design_rules_test.dart` continues to fail on off-scale literals.

## 3. Spatial architecture

### 3.1 Shell frame (desktop >= 1080px)

```
┌────┬──────────────────────────────────────────────────────────────────────┐
│Nav │ TelemetryBar (48px): Floor title · Host pills · Spend · + Work order │
│52px├───────────────────────────────────────────────┬──────────────────────┤
│    │ Assembly line | Queue (tabs)                  │ Station Inspector    │
│[FL]│                                               │ Drawer (360px):      │
│[NY]│ Assembly line: five PipelineBay columns,      │  Order header        │
│[PR]│  01 Plan · 02 Implement · 03 Checks ·         │  + [>_ TUI] button   │
│[AU]│  04 Review · 05 Ready, taking the full        │  StageStrip          │
│[LB]│  height down to the rack                      │  Decision / Recovery │
│[ST]│                                               │  / Ready PR card     │
│    │                                               │  Current stage card  │
│    ├───────────────────────────────────────────────┤  Contract summary    │
│    │ WorkerRack: lanes and live worker slots;      │  One-line planner    │
│[>_]│ click slot → Open in TUI / inspect            │  steer bar           │
└────┴───────────────────────────────────────────────┴──────────────────────┘
```

### 3.2 Responsive breakpoints (§4)

- **Wide (`>= 1080px`):** Slim navigation panel (52px, or expanded at 252px) + Floor center + docked Station
  Inspector (`360px`). Five `PipelineBay` columns in one row. Clicking an order
  card selects it, and the docked inspector shows it.
- **Medium (`760px .. 1079px`):** Slim navigation panel (52px, or expanded at 252px) + Floor center. Two
  `PipelineBay` columns per row. Clicking an order card, or a filled lane in
  the rack, selects the order and opens the Station Inspector in a `Sheet`.
  The sheet is live: it reads its order by id from the floor as it is now, so
  an ask pressed there shows pending, refused or answered exactly as in the
  docked inspector. An order that ends while the sheet is open (closed or
  stopped, so no longer on the floor) replaces the sheet's content with one
  `StateMessage.empty` line saying how it ended, and its one action, Close.
- **Narrow (`< 760px`):** The navigation panel becomes a drawer behind a top app bar with its
  toggle + Needs you count + `+ Work order`. `PipelineBay` stations stack
  vertically (1 column). Clicking a card or a filled lane opens the inspector
  `Sheet`, as on medium. The worker rack below the stations is a list of
  full-width rows on narrow, one per lane and worker, each saying its state in
  a word and wrapping its title, summary and host rather than cutting them to
  one line. There is zero horizontal scrolling at any width
  (`overflow_test.dart` must pass at `390px`, `800px`, `1440px`, and text
  scale `2.0`).

The navigation panel's toggle expands it in place, or opens the drawer from the
top app bar. Expanded, it docks beside the Floor on desktop, where the Floor
responds to the remaining width. See the [navigation design](design-system.md#navigation).

## 4. Data truthfulness (zero fake bridge fields)

Every widget on the Factory Floor projects strictly from existing bridge
contracts in `app/lib/src/client/contract.g.dart` (`FactoryItem`, `FactoryPR`,
`FactoryWorker`, `FactoryRound`, `FactoryDecision`, `FactoryCompletion`,
`DaemonInfo`, `UsageReport`, `PullRecord`) via pure models under
`app/lib/src/model/`:

1. **Assembly Line stations (`FloorModel`)**:
   - Uses `stageOf(item)` (`work_item_model.dart`) to place every non-historical
     `FactoryItem` into `Stage.plan`, `Stage.implement`, `Stage.checks`, `Stage.review`, or
     `Stage.ready`.
   - Each `OrderCard` displays: short ID (`item.id`), project name
     (`projectName(item.projectRoot)`), title, status `Dot`, `Segments` bar
     across the item's nodes, progress count (`prs.length` or round count), and
     a single concise status summary (decision waiting / repair ratio / ready).
2. **The order's stages (`buildItemDag`, `dag_model.dart`)**:
   - Projects every item into its five lifecycle stages (`Plan & contract` →
     `Implement` → `Checks` → `Review` → `Ready to ship`), binding real worker
     roles, latest round CI state, pending `FactoryDecision`, and `FactoryPR`
     head SHA / URL to their corresponding stages. Never fabricates fake PR
     numbers or fake percentage bars.
   - The stages feed the order card's `Segments` bar and the inspector. The
     inspector describes the order's current stage: the one with a pending
     decision, else a failed one, else a running one, else the last.
   - There is no per-PR projection: the bridge opens a pull request only for
     an item that has none (`web/bridge/factory_controller.go`, the
     `create_pr` effect), so an item never holds two.
3. **Worker Rack (`RackModel`)**:
   - Projects every non-parked `FactoryWorker` from `FactoryStore` plus any
     active independent agents from `FleetStore` (excluding workers already
     counted under a factory item, matching F6 decision 13).
   - Groups or labels each slot with host name, worker role, short work-item
     code or agent title, status `Dot`, and `agentID` for `marshal attach`.
   - Does not invent fake host slot caps: shows live active count per host and
     host reachability (`HostCapacity` from `overview_model.dart`).
4. **Station Inspector Drawer**:
   - Its header names the order (code, project, title), and a read-only
     `StageStrip` under it says which stage the order is at, as the work item
     screen draws it.
   - Reuses existing `AskCard` (for pending decisions, drafts, recovery, and
     completion assessments), `PrCard` (for ready/failing/in-progress PRs),
     `GateList` (for round CI checks), and `Rows` (for contract settings).
   - Adds `TuiAttachBtn` (`marshal attach <agentId> [--host <host>]`) and a
     secondary *Open transcript* link to `Place(PlaceKind.thread, ...)`.
   - Includes a one-line planner steering input wired to the existing work-item
     steer command (`FactoryStore.sendCommand`).

## 5. New kit components (§5 & §10)

Every visual piece of the Factory Floor is added to `app/lib/src/ui/kit/` as a
pure, store-free widget, exported from `kit.dart`, demonstrated in
`app/lib/src/ui/gallery/gallery.dart`, and covered by its own
`app/test/kit/<name>_test.dart`:

| Component | File | Purpose |
|---|---|---|
| `Surface` | `kit/surface.dart` | Elevated surface container (`SurfaceLevel.bg`, `surface`, `card`) with optional `border` / `tone` (`BoxTone` + `active`, `ok`). Only container permitted to carry surface fill. |
| `NavPanel` | `kit/nav_panel.dart` | The one navigation panel: 52px slim with icons, required tooltips and count badges, or 252px expanded with labelled rows, host switcher, search and the project tree. Replaced `Rail`; see design-system.md, Navigation. |
| `TelemetryBar` | `kit/telemetry_bar.dart` | 48px top bar with title, host status pills, optional spend `Meter`, filter chip slot, and single primary action button. |
| `PipelineBay` | `kit/pipeline_bay.dart` | One numbered assembly-line station column (`01`, title, count, `SurfaceLevel.surface`, vertical stack of children, empty placeholder). |
| `OrderCard` | `kit/order_card.dart` | Selectable work-order card (`SurfaceLevel.card`, accent selection border, code/project mono header, status `Dot`, title, `Segments` progress strip, footer facts). |
| `DagCanvas` | `kit/dag_canvas.dart` | Interactive horizontal layered DAG on `canvasDot` grid with cubic Bezier status conduits (`active` dashed/highlighted when running, `ok`, `warn`, `err`, `border`) and clickable `DagNodeCard` tiles. Since §7, the queue view's graph of orders is its only Floor use. |
| `WorkerRack` | `kit/worker_rack.dart` | Compact horizontal strip of live worker slot tiles (`RackSlotCard`) showing host, role, status `Dot`, task label, and tap callback. |
| `TuiAttachBtn` | `kit/tui_attach_btn.dart` | Standard button (`>_ TUI` or `Open in TUI`) with required tooltip showing the exact `marshal attach …` command it copies/launches. |

## 6. Subagent guardrails & execution sequence

The work is decomposed into **5 small, mechanically gated plans** under
`docs/studio-flutter/plans/`. Less-skilled subagents execute one task at a time
and cannot merge or move on while any gate fails:

| Order | Plan | Depends on | Parallel-safe | Primary gate |
|---|---|---|---|---|
| 1 | `2026-12-03-ff-1-tokens-and-rules-plan.md` | `main` (`1a99dc76`) | — | `contrast_test`, `design_rules_test`, `tokens_test` |
| 2 | `2026-12-03-ff-2-floor-kit-plan.md` | FF-1 | Parallel-safe with FF-3 | `design_rules_test`, `gallery_test`, `test/kit/*` |
| 3 | `2026-12-03-ff-3-floor-models-plan.md` | FF-1 | Parallel-safe with FF-2 | `boundary_test`, `test/model/*` |
| 4 | `2026-12-03-ff-4-floor-screen-plan.md` | FF-2, FF-3 | — | `states_test`, `tooltips_test`, `overflow_test`, `ui_shots` |
| 5 | `2026-12-03-ff-5-shell-rail-cutover-plan.md` | FF-4 | — | full `flutter test`, `flutter build web --no-web-resources-cdn`, `ui_shots` light+dark |

## 7. Amendment 2026-12-11: no order graph on the Floor

The assembly line originally sat above a `DagCanvas` that drew the selected
order's graph (§3.1 as first written). That section is removed.

**Why.**
- For every order the bridge can produce, the graph is the same five-node
  chain: the assembly line's own stations again. The order card's `Segments`
  bar already shows the same progress, and the section's heading repeats the
  card's status and the inspector's ask.
- Its one distinct case, a graph of stacked pull requests within one item,
  cannot happen: the bridge opens a pull request only for an item with none.
- It cost the assembly line half the Floor's height
  (`floor_screen.dart`, `maxHeight: area.maxHeight / 2`). Cards were clipped
  and a full Plan station scrolled inside a short box, above a mostly empty
  canvas.

**Decisions.**
- **A1.** The assembly line takes the whole height between the telemetry bar
  and the worker rack, and scrolls as one. The queue view is unchanged and
  keeps its own `DagCanvas` of orders.
- **A2.** The inspector describes the order's current stage. There is no
  stage picker: `StageStrip` is a fact, not a control (`design-system.md`
  §5), and a worker in another stage is opened from its rack slot, which
  already shows its transcript and TUI command.
- **A3.** The inspector's header names the order: its code and project on
  the first line and its title under them, where the removed section used to
  carry them. A read-only `StageStrip` follows the header, and the current
  stage's card names its stage ("Implement · Needs you").
- **A4.** On medium and narrow widths a click on an order card or a filled
  lane opens the inspector `Sheet`, which a click on a graph node used to do.
  On wide it only selects, because the inspector is docked.
- **A5.** The per-PR projection and the graph-only parts of the stage model
  (edges, layers, node kinds) are removed from `dag_model.dart`. The type
  names stay: renaming them is churn this change does not need.

No token, scale or kit component changes: `StageStrip`, `Rows` and `Sheet` are
used as `design-system.md` already defines them, so the gallery and goldens
are untouched.

The plan is
[`plans/2026-12-11-floor-without-order-graph-plan.md`](plans/2026-12-11-floor-without-order-graph-plan.md).

## Queue navigation and live list behavior

The Floor's view controls stay above the scrollable content. The Queue
opens on ranked waiting work and keeps its own section controls visible. **Up next** shows the daemon's claim order.
**Blocked** explains what each item waits for. **Lanes** shows occupied
lanes as rows and groups free lane numbers on one line that wraps on
narrow screens. **Graph** opens the dependency view on demand.
The selection and scroll position are kept separately for each view
while the Floor stays open. Opening a queue item uses the same inspector
as opening an item in List. On a phone a linked row goes straight to its
chain, with an Open action on the node. Its item picker and chain sit
above the unlinked items on a phone. Queue counts appear after the host
answers.

An approval card owns the drafts it can open. Those drafts appear once,
including while the initial scheduler status is loading. A saved
decision or step timestamp establishes its order before scheduler ages
arrive. Rendered ages use the scheduler's timestamps. During live list updates,
the first still-visible row keeps its position when the operator has
scrolled down and is no longer scrolling. Explicit group, host and
project changes keep their usual navigation behavior.

List rows and the inspector share waiting-state words and colours.
In the Waiting on grouping, the group heading supplies the visible
status word and each row retains a labelled dot. On wide screens, the
stage, wait age and action occupy aligned columns. At phone width the
row puts its title and age together, with the stage and action below.
