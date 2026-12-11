# Marshal Studio — Factory Floor redesign

Status: **approved direction**, 2026-12-03. Authored against `main` at `1a99dc76`.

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
  projects, an interactive PR/task dependency graph (DAG), a contextual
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
| `bg` | `#0C0D10` | `#F7F4EE` | Ground canvas (DAG floor, app root) |
| `surface` | `#12141A` | `#EFEBE3` | Structural chrome: icon rail, telemetry bar, pipeline bays, inspector drawer, worker rack |
| `card` | `#181B23` | `#FFFFFF` | Selectable objects: work-order cards, DAG nodes, rack slots |
| `border` | `#262B36` | `#DDD6CA` | Every 1px border and hairline |
| `fg` | `#ECE9E4` | `#1E1B18` | Primary text and neutral data marks |
| `muted` | `#9EA4B0` | `#5C544C` | Secondary text, labels, metadata |
| `faint` | `#757C8C` | `#756C63` | Decoration only: chevrons, placeholders, pending marks, idle dots |
| `accent` | `#F0865E` | `#AD3D17` | Primary action, selection border/ring, active rail item, TUI handoff affordance |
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
| `Layout.rail` | `52` | Desktop slim icon rail width |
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
│Rail│ TelemetryBar (48px): Floor title · Host pills · Spend · + Work order │
│52px├───────────────────────────────────────────────┬──────────────────────┤
│    │ Assembly Line (4 PipelineBay columns):        │ Station Inspector    │
│[FL]│  01 Intake · 02 Build · 03 Verify · 04 Ship   │ Drawer (360px):      │
│[NY]├───────────────────────────────────────────────┤  Selected node header│
│[PR]│ DagCanvas (dot-grid background):              │  + [>_ TUI] button   │
│[AU]│  Interactive PR / stage dependency DAG with   │  Decision / Recovery │
│[LB]│  curved status conduits for selected order    │  / Ready PR card     │
│[ST]├───────────────────────────────────────────────┤  Contract summary    │
│    │ WorkerRack (96px): live worker slots across   │  One-line planner    │
│[>_]│ hosts; click slot → Open in TUI / inspect     │  steer bar           │
└────┴───────────────────────────────────────────────┴──────────────────────┘
```

### 3.2 Responsive breakpoints (§4)

- **Wide (`>= 1080px`):** Slim `Rail` (52px) + Floor center + docked Station
  Inspector (`360px`). Four `PipelineBay` columns in one row.
- **Medium (`760px .. 1079px`):** Slim `Rail` (52px) + Floor center. Two
  `PipelineBay` columns per row (2x2 grid). Clicking a DAG node opens the
  Station Inspector in a `Sheet`.
- **Narrow (`< 760px`):** Slim `Rail` collapses to a top app bar with drawer
  toggle + Needs you count + `+ Work order`. `PipelineBay` stations stack
  vertically (1 column). `DagCanvas` lays nodes out as a compact vertical chain
  with short vertical connectors so there is zero horizontal scrolling at any
  width (`overflow_test.dart` must pass at `390px`, `800px`, `1440px`, and text
  scale `2.0`).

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
2. **Interactive DAG (`DagModel`)**:
   - **Multi-PR / stacked PRs**: When `item.pRs` has 2+ PRs, each `FactoryPR`
     becomes a `DagNode`. Dependency edges connect `prA -> prB` whenever
     `prB.baseRef == prA.headRef`; unlinked PRs chain in bridge order.
   - **Single-PR or pre-PR work item**: Projects the item's truthful lifecycle
     pipeline (`Plan & contract` → `Implement` → `Verify & review` → `Ready to ship`),
     binding real worker roles, latest round CI state, pending `FactoryDecision`,
     and `FactoryPR` head SHA / URL to their corresponding nodes. Never fabricates
     fake PR numbers or fake percentage bars.
3. **Worker Rack (`RackModel`)**:
   - Projects every non-parked `FactoryWorker` from `FactoryStore` plus any
     active independent agents from `FleetStore` (excluding workers already
     counted under a factory item, matching F6 decision 13).
   - Groups or labels each slot with host name, worker role, short work-item
     code or agent title, status `Dot`, and `agentID` for `marshal attach`.
   - Does not invent fake host slot caps: shows live active count per host and
     host reachability (`HostCapacity` from `overview_model.dart`).
4. **Station Inspector Drawer**:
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
| `Rail` | `kit/rail.dart` | 52px slim vertical icon navigation rail with `RailItem` (icon, required tooltip, active accent bar, optional count badge) and trailing footer slot (TUI shortcut). |
| `TelemetryBar` | `kit/telemetry_bar.dart` | 48px top bar with title, host status pills, optional spend `Meter`, filter chip slot, and single primary action button. |
| `PipelineBay` | `kit/pipeline_bay.dart` | One numbered assembly-line station column (`01`, title, count, `SurfaceLevel.surface`, vertical stack of children, empty placeholder). |
| `OrderCard` | `kit/order_card.dart` | Selectable work-order card (`SurfaceLevel.card`, accent selection border, code/project mono header, status `Dot`, title, `Segments` progress strip, footer facts). |
| `DagCanvas` | `kit/dag_canvas.dart` | Interactive horizontal layered DAG on `canvasDot` grid with cubic Bezier status conduits (`active` dashed/highlighted when running, `ok`, `warn`, `err`, `border`) and clickable `DagNodeCard` tiles. |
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
