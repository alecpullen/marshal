# FF-5 — Slim Icon Rail shell, `/floor` home route & live Factory Floor cutover

- **Goal:** Make `Place.floor()` (`/floor`, with `/` parsing to it) the Studio's default home screen, replace the wide thread-sidebar on desktop with the 52px `Rail` (`Floor`, `Needs you`, `Pull requests`, `Automations`, `Library`, `Settings`, plus bottom `Open Fleet in TUI` button), wire `FloorScreen` and `FloorInspector` live to `FactoryStore` / `FleetStore` / `PullsStore` / `Clipboard`, preserve every legacy deep link (`/overview`, `/inbox`, `/pulls`, `/project/...`, `/thread/...`, `/marshal/...`), and verify the full Flutter suite and production web bundle (`--no-web-resources-cdn`).
- **Non-goals:**
  - Do NOT delete `Overview`, `ThreadScreen`, `ProjectPage`, or `MarshalPlace` — keep all deep links and existing tests intact so nothing regresses.
  - Do NOT change any Go backend route (`route_parity_test.dart` must remain 100% green without adding fake routes).
  - Do NOT add Material or Cupertino imports to `shell.dart` or any screen file.
- **Depends on:** FF-4 (`2026-12-03-ff-4-floor-screen-plan.md`).
- **Base commit:** `1a99dc76` (+ FF-1 through FF-4)
- **Spec:** [`../factory-floor.md`](../factory-floor.md) §1, §3

## Contracts

Additions to `app/lib/src/model/place.dart` and `app/lib/src/model/nav_model.dart`:

```dart
// app/lib/src/model/place.dart
enum PlaceKind {
  floor,        // NEW: default home ('/floor', and '/' parses to Place.floor())
  overview,     // kept for '/overview' deep links
  inbox,
  pulls,
  marshal,
  project,
  thread,
  automations,
  library,
  settings,
}

class Place {
  const Place.floor() : this(PlaceKind.floor);
  // Existing Place.overview(), Place.inbox(), etc. unchanged.
}
```

And in `app/lib/src/ui/shell/shell.dart`:
- `Shell`'s `initialPlace` defaults to `const Place.floor()`.
- Desktop (`width >= Layout.narrow`) uses `Rail` (`Layout.rail` = 52px) instead of the 252px thread sidebar, except when Settings is open (Settings keeps its existing section-list navigation).
- Narrow (`width < Layout.narrow`) keeps the existing compact top app bar + drawer sheet listing the rail destinations + Needs you badge + New work order button.
- Every `onAttachTui(String command)` callback copies `command` to `Clipboard.setData(ClipboardData(text: command))` and surfaces a transient `Notice`/toast banner naming the exact copied command.

---

## Task 1: Add `PlaceKind.floor` and update `parsePlace` / `formatPlace` / `NavModel`

- **Goal:** Register `PlaceKind.floor` as the default home route (`/floor` and `/`) while preserving `/overview` and every existing route.
- **Files:**
  - `app/lib/src/model/place.dart`
  - `app/lib/src/model/nav_model.dart`
  - `app/test/model/place_test.dart` (check exact filename under `app/test/model/` before editing)
  - `app/test/model/nav_model_test.dart`
- **Steps:**
  1. In `app/lib/src/model/place.dart`:
     - Add `floor` to `PlaceKind` and `const Place.floor() : this(PlaceKind.floor);`.
     - Add `PlaceKind.floor: 'floor'` to `_segments`.
     - Update `_placeOf` so `parts.isEmpty` and `'floor'` return `const Place.floor()`, `'overview'` returns `const Place.overview()`, and unknown paths fall back to `const Place.floor()`.
  2. In `app/lib/src/model/nav_model.dart`:
     - Add `PlaceKind.floor` with label `'Factory floor'` as the first fixed place in `buildNav(...)`.
     - Keep `NavModel.projects` populated so search and legacy callers keep working.
  3. Update `place_test.dart` and `nav_model_test.dart` to assert: `parsePlace('/') == const Place.floor()`, `parsePlace('/floor') == const Place.floor()`, `parsePlace('/overview') == const Place.overview()`, `formatPlace(const Place.floor()) == '/floor'`, and `buildNav` places `'Factory floor'` first.
- **Verify:**
  - `cd app && flutter test test/model/ test/boundary_test.dart`
- **Commit:** `ff-5: task 1 — add PlaceKind.floor as default Studio home route`

---

## Task 2: Replace desktop sidebar with `Rail` in `Shell` and wire live `FloorScreen`

- **Goal:** Switch the desktop shell frame to the 52px `Rail`, wire `PlaceKind.floor` to `FloorScreen` + `FloorInspector` backed by `FactoryStore`, `FleetStore`, and `PullsStore`, and implement clipboard TUI handoff feedback.
- **Files:**
  - `app/lib/src/ui/shell/shell.dart`
  - `app/lib/src/ui/shell/keys.dart` (add keyboard shortcut `⌘1` → Floor if shortcuts are mapped there)
  - `app/test/ui/shell/` (update shell widget tests to expect `Rail` on desktop and `FloorScreen` on `/`)
- **Steps:**
  1. In `app/lib/src/ui/shell/shell.dart`:
     - Change default `initialPlace` (line ~635) and `_leaveSettings()` fallback (line ~1109) from `const Place.overview()` to `const Place.floor()`.
     - Replace the desktop wide sidebar (`Layout.sidebar`) with `Rail` (`items`: Floor `Glyphs.square_grid_2x2`, Needs you `Glyphs.tray` with live badge count, Pull requests `Glyphs.arrow_branch` with ready count, Automations `Glyphs.bolt`, Library `Glyphs.book`, Settings `Glyphs.gear`; `footer`: `Open Fleet in TUI` `Glyphs.chevron_right_square` calling `_copyTuiCommand(tuiFleetCommand(...))`).
     - Add a `_buildFloor(PlaceNavigation navigation)` branch for `place.kind == PlaceKind.floor`:
       - Read items from `FactoryStore`, independent agents + hosts from `FleetStore`, pull counts from `PullsStore`, and spend from existing overview usage snapshot.
       - Keep selected `itemId`, `nodeId`, and `projectFilter` in `Shell` state (preserving selection across 5s polls).
       - Pass `FloorScreen` an `inspectorBuilder` that builds `FloorInspector` with the real `WorkItemView` (`work_item_model.dart`) and wires `onApprove`, `onAnswer`, `onRetryWork`, `onReconcile`, `onComplete`, `onMergeAndComplete`, `onReopen`, `onProposeChange`, and `onSteerPlanner` to the exact same `FactoryStore` command methods `WorkItemScreen` already uses (`shell.dart` lines ~1283–1460).
       - Wire `onOpenTranscript` to `navigation.go(Place(PlaceKind.thread, host: host, id: id))`.
       - Wire `onAttachTui` to `_copyTuiCommand(command)`, which calls `Clipboard.setData(ClipboardData(text: command))` (`package:flutter/services.dart`) and shows a dismissible top notice banner: `'Copied for TUI: $command'`.
       - Wire `onNewWorkOrder` to open the existing new-work / handoff composer dialog pre-selected to Work item.
  2. Update `docs/studio-flutter/design-system.md` Navigation section to document the Slim Icon Rail as primary desktop chrome and `Factory floor` as the default place.
  3. Update any shell unit tests that asserted `Overview` as the default landing place or `Sidebar` width 252 on non-Settings screens.
- **Verify:**
  - `cd app && flutter test test/ui/shell/ test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`
- **Commit:** `ff-5: task 2 — wire Slim Icon Rail shell and live Factory Floor home`

---

## Task 3: Full verification, production web bundle & visual sign-off

- **Goal:** Prove zero regressions across the entire Flutter test suite, Go contract/route parity, no-CDN web build, and rendered light/dark visual screenshots.
- **Files:**
  - `docs/studio-flutter/plans/README.md` (if marking FF-1..FF-5 status)
- **Steps:**
  1. Run the entire Flutter test suite:
     `cd app && flutter test`
  2. Run route parity and gallery checks explicitly:
     `cd app && flutter test test/route_parity_test.dart test/gallery_test.dart test/contrast_test.dart test/design_rules_test.dart test/boundary_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart`
  3. Build the production Studio web bundle and verify zero CDN URLs (`AGENTS.md` requirement):
     `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
  4. Render full visual inspection screenshots in both dark and light mode across mobile and desktop:
     - `UI_SHOTS_BRIGHTNESS=dark UI_SHOTS_WIDTHS=390,1440 scripts/ui-shots.sh "factory floor" "shell"`
     - `UI_SHOTS_BRIGHTNESS=light UI_SHOTS_WIDTHS=390,1440 scripts/ui-shots.sh "factory floor" "shell"`
  5. Inspect the rendered PNGs visually to confirm:
     - Three clear surface steps (`bg` < `surface` < `card`) in dark and light.
     - Crisp Bezier conduits and dot grid in `DagCanvas`.
     - Zero text clipping, zero overflow, zero unlabelled icons.
     - `>_ TUI` affordance legible and aligned in both `FloorInspector` and `Rail`.
- **Verify:**
  - All commands in Steps 1–4 exit 0.
- **Commit:** `ff-5: task 3 — verify Factory Floor web bundle and visual suite`

---

## Needs Linux

- Regenerate gallery goldens (`cd app && flutter test --update-goldens test/gallery_test.dart`) on Linux so CI's `app` job matches the Ember v2 palette and new Factory Floor kit specimens.
