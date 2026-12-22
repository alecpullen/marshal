# Studio: the unified top bar

**Factory key** `studio-top-bar`
**Needs** None.
**Spec** [feature-design.md](../feature-design.md), delivery A, included as the submission's spec.
**Authored against** `main` at `ee2c98bb9`.
**Executed as** one commit per task, `studio-top-bar: task N — <title>`.

**Goal** Every Studio page draws one 48px `TopBar` above its content — the
page's title, optional subtitle, flexible extras, fixed facts and at most one
primary action first among its actions — with the shell's leading, search and
status chrome on the same bar. `PageBody` and the pages that draw none take the
bar from `TopBarScope`, which the shell provides. The sidebar loses its search
field; the bar's search searches both places and work items in one popover, opens
with `⌘K` in every place including Settings, and is the compact bar's icon
below `Layout.narrow`.

**Tech stack** Dart / Flutter 3.50 (the Studio in `app/`), the kit in
`app/lib/src/ui/kit/`, tokens in `app/lib/src/ui/tokens.dart`.

Read AGENTS.md and `docs/studio-flutter/design-system.md` (§4, §5, §10, §11)
before editing. Re-read every anchor named here on your execution base: line
numbers drift between the base this plan was authored against and the base it
runs on, and `shell.dart` moves most.

## Non-goals

- The usage indicator itself and its `UsageMenu`: the shell's `status` slot is
  where the provider-usage plan lands them, and `Shell.usage` stays null here.
- The `Rail`, the sidebar's rows and host switcher, deep links (`place.dart`),
  and the shell's `_leave` guard: untouched.
- The sidebar's project tree and its `onAddProject` plus: untouched.
- No new kit component besides `TopBar` (renamed from `TelemetryBar`) and its
  `TopBarScope`; `Pill`, `Tabs`, `Field`, `Menu`, `Sheet`, `IconBtn` and
  `Btn` are used as they are.

## Assumptions

Anchors below were verified on `main` at `ee2c98bb9`:

- `app/lib/src/ui/kit/telemetry_bar.dart` is the same file this checkout has:
  `HostChip` (line 14), `TelemetryBar` (line 31) with `title`, `subtitle`,
  `hosts`, `spendLabel`, `spendFraction`, `spendTooltip`, `filter`,
  `primaryAction`, `runningCount`; `_HostChipTile` (line 153),
  `_SpendIndicator`, `_RunningPill`, `_SequentialHeader` and
  `_HostChipsStrip`.
- `app/lib/src/ui/kit/page_body.dart` is the same file this checkout has:
  `PageBody` with `title`, `subtitle`, `actions`, `width`, `children`, the
  one-primary-`Btn` assertion, the `heading`/`buttons` rendering and the
  `SingleChildScrollView`.
- `app/lib/src/ui/tokens.dart`: `Layout.narrow = 760` (line 472) and
  `Layout.telemetryBar = 48` (line 481).
- `app/lib/src/ui/kit/kit.dart` exports `'telemetry_bar.dart'` (line 76) and
  `'page_body.dart'` (line 60).
- `app/lib/src/ui/shell/shell.dart`: `Shell` (line 216, `onNew` 234,
  `searchFocus` 239), `_ShellState` (371), the `FocusSearchIntent` handler
  (451, refusing Settings at 454 and opening `_panel` at 457), `_desktop()` (469),
  `_sidebar(...)` (517, `searchFocus:` 540), `_appBar()` (648, its `Hairline`
  below), `_content()` (693), `Studio` (999), `_StudioState` (1337),
  `_floorSelection` (1359), `_searchFocus` (1529), `Shell(` (2190,
  `searchFocus:` 2226), `FloorScreen(` (4119), `_showFloorItem` (2367).
- `app/lib/src/ui/shell/sidebar.dart`: `Sidebar` (line 20), `this.onNew` (30),
  `final VoidCallback? onNew` (58), `final FocusNode? searchFocus` (84),
  `_query` (101), `searchNav` (116), the `escape` shortcut (194), `Field.search`
  (196), `_openFirst` (202), `_results` (223), `_clear` (423), `_escape`
  (430).
- `app/lib/src/ui/floor/floor_screen.dart`: `_telemetryBar` (1020, returning
  `TelemetryBar` 1039 with `title: 'Factory floor'`, `subtitle: showAttention
  ? attentionLine(model.allOrders) : null`, `hosts`, `spendLabel`,
  `spendFraction`, `spendTooltip`, `filter: _filterMenu(model)`,
  `primaryAction: showPrimaryAction ? _workOrderAction(model) : null`),
  `_workOrderAction` (1073), `_narrowStatusStrip` (1195), `_filterMenu` (1292),
  the `bar = isNarrow ? _narrowStatusStrip(...) : _telemetryBar(...)` choice
  (575–584), `_floorList` (1377, building `FloorList` 1392).
- `app/lib/src/ui/thread/thread_header.dart`: `ThreadHeader` (line 18) and its
  `build` (108) drawing the `identity` line, the `Dot` + title + headline row,
  and the Inspector, Hand-to-factory, Share and overflow controls.
- `app/lib/src/model/nav_model.dart`: `NavSearch` (line 144), `searchNav`
  (171).
- `app/test/design_rules_test.dart`: `onScale` (line 75) and its
  `Layout.telemetryBar` comment (81); `48` is on the scale.
- `app/lib/src/ui/gallery/gallery.dart`: `_factoryFloor` (1645) with the
  `TelemetryBar(` specimen (1668).
- `app/test/ui/shell_test.dart`: `shellAt` (58), `sidebarAt` (91), 'the
  sidebar has New beside search' (1298), 'Settings sidebar omits thread search
  and duplicate host switcher' (2123) and the `TelemetryBar inspectorTelemetry()`
  helper (2907).
- `app/test/ui/floor/floor_screen_test.dart` names `TelemetryBar` at 267, 897,
  962, 1027 and 1051; `app/test/ui/floor/floor_list_test.dart` at 433.
- `app/test/support/screens.dart`: `_floorModel` (9028), `_floorScreen` (9863)
  and `_floorWith` (9958, building `FloorScreen`).
- `app/test/ui/composition_root_test.dart` builds `Studio(` (line 125).
- `app/lib/src/ui/shell/shell.dart`'s `FloorScreen` builder (4119+) has
  `allItems`, `items`, `workerAgents` and `floorModel` in `_content`'s `floor()`
  closure; `widget.factory` is `FactoryStore?`, with `items(host:)` and
  `workerAgentIds`.

## Global constraints

- Screens and kit build from `tokens.dart` only: no new number, colour or size.
  `app/test/design_rules_test.dart` fails on an off-scale literal.
- `ui/` never imports `client/` (`app/test/boundary_test.dart`): `Shell.usage` is
  a `Widget?` handed in by the composition root, never a store read.
- Every unlabelled control carries a tooltip (`app/test/tooltips_test.dart`).
- Gallery goldens are pinned to Linux: regenerate them with
  `cd app && flutter test --update-goldens test/gallery_test.dart`, never edit a
  PNG by hand.
- `docs/studio-flutter/design-system.md` §10 binds this work: the document, the
  kit, the gallery and the goldens move in the same commit (Task 2).
- Nothing reads the developer's machine: no real config, keychain or running
  daemon in a test.

## Review focus

- One 48px bar sits above every Studio page — Overview, Inbox, Pulls, Library,
  Automations, Settings, Floor and a thread — drawn from the one `TopBar`, and no
  page draws a second heading inside its scrolling content when a `TopBarScope`
  is above it.
- Wide: title, subtitle and extras sit left of the bar; extras give way before
  facts; at most one primary `Btn` and it comes first among actions.
- Compact: two rows, the first `Sizes.touch` tall with leading, title, search
  and status; the second a `Wrap` that is absent when it would be empty.
- `⌘K` focuses the bar's search in every place, Settings included; the sidebar
  has no search field; the popover has All, Places and Work items, Enter opens
  the first match, Escape empties and closes, and a work item opens the Floor's
  own item.
- The Floor keeps its attention line, host chips, spend meter, filter and New
  work item in the bar, and its narrow controls are the compact bar's.

## Contracts

Every type more than one task names, as it is declared (`super.key` and the
inherited members left out where they are not the point):

```dart
// app/lib/src/ui/kit/top_bar.dart (renamed from telemetry_bar.dart)

@immutable
class HostChip {
  const HostChip({required this.label, required this.status, required this.tooltip, this.onTap});
  final String label;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;
}

class TopBar extends StatelessWidget {
  const TopBar({
    super.key,
    required this.title,
    this.subtitle,
    this.extras = const [],   // flexible page facts: running pill, host chips
    this.facts = const [],    // fixed page facts: spend meter, filter menu
    this.actions = const [],  // at most one primary Btn, and it comes first
    this.leading,             // shell chrome: drawer toggle (compact)
    this.search,              // shell chrome: search field (wide) or icon (compact)
    this.status,              // shell chrome: usage indicator (wide and compact)
    this.compact = false,
  });
  final String title;
  final String? subtitle;
  final List<Widget> extras;
  final List<Widget> facts;
  final List<Widget> actions;
  final Widget? leading;
  final Widget? search;
  final Widget? status;
  final bool compact;
}

typedef TopBarBuilder = TopBar Function({
  required String title,
  String? subtitle,
  List<Widget> extras,
  List<Widget> facts,
  List<Widget> actions,
});

class TopBarScope extends InheritedWidget {
  const TopBarScope({super.key, required this.bar, required super.child});
  final TopBarBuilder bar;
  static TopBarScope? maybeOf(BuildContext context);
  static TopBarScope of(BuildContext context);
  @override
  bool updateShouldNotify(TopBarScope oldWidget);
}

/// The spend meter `_SpendIndicator` was, made public for the Floor's bar.
class SpendMeter extends StatelessWidget {
  const SpendMeter({super.key, this.label, this.fraction, this.tooltip});
  final String? label;
  final double? fraction;
  final String? tooltip;
}

/// The running pill `_RunningPill` was, made public for the Floor's bar.
class RunningPill extends StatelessWidget {
  const RunningPill({super.key, required this.count});
  final int count;
}
```

```dart
// app/lib/src/ui/kit/page_body.dart
class PageBody extends StatelessWidget {
  const PageBody({
    super.key,
    required this.title,
    this.subtitle,
    this.extras = const [],
    this.facts = const [],
    this.actions = const [],
    this.width = PageWidth.full,
    required this.children,
  });
  final String title;
  final String? subtitle;
  final List<Widget> extras;
  final List<Widget> facts;
  final List<Widget> actions;
  final PageWidth width;
  final List<Widget> children;
}
```

```dart
// app/lib/src/model/nav_model.dart
// `FloorOrderSummary` from floor_model.dart, `RackSlot` from rack_model.dart.

/// What the bar's work-item search found: the orders and the worker agents
/// whose code, title, project, host or role hold every word of the query.
@immutable
class WorkSearch {
  const WorkSearch({this.items = const [], this.workers = const []});
  final List<FloorOrderSummary> items;
  final List<RackSlot> workers;
  bool get isEmpty => items.isEmpty && workers.isEmpty;
}

/// The orders and workers whose text holds every word of [query], ignoring
/// case; a blank query finds nothing.
WorkSearch searchWork(
  List<FloorOrderSummary> orders,
  List<RackSlot> workers,
  String query,
);
```

```dart
// app/lib/src/ui/shell/search_popover.dart

/// The bar's search field and its popover: one `Field.search` (the shell's
/// controller and focus node), and a `RawMenuAnchor` panel with a `Tabs` scope
/// (`All`, `Places`, `Work items`) over one result list.
class SearchPopover extends StatelessWidget {
  const SearchPopover({
    super.key,
    required this.controller,
    required this.focusNode,
    required this.query,
    required this.fixed,
    required this.projects,
    required this.workItems,
    required this.workers,
    required this.onQuery,
    required this.onSelect,
    required this.onOpenWorkItem,
    required this.onClose,
  });
  final TextEditingController controller;
  final FocusNode? focusNode;
  final String query;
  final List<NavPlace> fixed;
  final List<NavProject> projects;
  final List<FloorOrderSummary> workItems;
  final List<RackSlot> workers;
  final ValueChanged<String> onQuery;
  final ValueChanged<Place> onSelect;
  final void Function(String host, String itemID) onOpenWorkItem;
  final VoidCallback onClose;
}
```

```dart
// app/lib/src/ui/shell/shell.dart
class Shell extends StatefulWidget {
  // existing constructor parameters stay as they are; these are added.
  final Widget? usage;
  final List<FloorOrderSummary> workItems;
  final List<RackSlot> workers;
  final void Function(String host, String itemID)? onOpenWorkItem;
}
```

Task 1 — Document the bar and rename the token

**Files** — `docs/studio-flutter/design-system.md`,
`docs/provider-usage/usage-ui-design.md`, `app/lib/src/ui/tokens.dart`,
`app/lib/src/ui/kit/telemetry_bar.dart`,
`app/lib/src/ui/floor/transcript_modal.dart`,
`app/test/design_rules_test.dart`.

- [ ] `tokens.dart`: rename `static const double telemetryBar = 48;`
  (line 481) to `topBar`, keeping `48`.
- [ ] Replace every use of `Layout.telemetryBar` with `Layout.topBar`:
  `kit/telemetry_bar.dart`'s three uses inside `TelemetryBar.build` (the
  `minHeight` and the two chip-fit checks), and `floor/transcript_modal.dart`
  (line 207, `Layout.telemetryBar - ...`). No other file names the constant.
- [ ] `test/design_rules_test.dart`: the `onScale` comment (line 81) says
  `Layout.topBar`; `48` stays on the scale, so no member changes.
- [ ] `docs/studio-flutter/design-system.md`: the §5 kit table's
  `| TelemetryBar | A 48px Factory Floor header bar | ... |` row (line 241)
  becomes `| TopBar | A 48px Studio header bar above every page | ... |`,
  naming: the page's title, optional subtitle, flexible extras (running pill,
  host chips), fixed facts (spend `Meter`, filter menu), at most one primary
  action first among actions, and the shell's leading, search and status chrome;
  compact draws two rows; `TopBarScope` carries the shell's chrome into every
  `PageBody`. Add one line in §4 that the bar sits above the page content,
  full width right of the `Rail` and the sidebar. In §10 add the short entry
  for the rename and `TopBarScope`, as the later entries there are written.
- [ ] `docs/provider-usage/usage-ui-design.md`: §1's "**What the Studio has**"
  (line 32) says `TopBar` (`kit/top_bar.dart`) for the floor's top bar;
  §2.6's "**The floor top bar** (`TelemetryBar`, `kit/telemetry_bar.dart`)"
  bullet (line 170) becomes the unified top bar and says its usage indicator is
  the shell's `status` slot; the flow diagram at line 203 says `TopBar status
  chip + popover`. §3 and §5.3 keep their wording otherwise.
- **Verify** `cd app && flutter test test/design_rules_test.dart test/kit/telemetry_bar_test.dart`

## Task 2 — `TopBar` and `TopBarScope` in the kit, documented and in the gallery

**Files** — `app/lib/src/ui/kit/top_bar.dart` (new, replacing
`app/lib/src/ui/kit/telemetry_bar.dart`), `app/lib/src/ui/kit/kit.dart`,
`app/test/kit/top_bar_test.dart` (renamed from `telemetry_bar_test.dart`),
`app/lib/src/ui/gallery/gallery.dart`, `app/test/goldens/gallery_light.png`,
`app/test/goldens/gallery_dark.png`,
`app/lib/src/ui/floor/floor_screen.dart`,
`app/test/ui/floor/floor_screen_test.dart`,
`app/test/ui/floor/floor_list_test.dart`, `app/test/ui/shell_test.dart`.

- [ ] `git mv app/lib/src/ui/kit/telemetry_bar.dart
  app/lib/src/ui/kit/top_bar.dart`; `git mv
  app/test/kit/telemetry_bar_test.dart app/test/kit/top_bar_test.dart`.
- [ ] In `top_bar.dart`: rename `TelemetryBar` to `TopBar` and give it the
  constructor in Contracts. Keep `HostChip` as it is. Rename `_SpendIndicator`
  to `SpendMeter` and `_RunningPill` to `RunningPill`, making both public, and
  keep `_HostChipTile` and `_SequentialHeader`'s layout machinery (comment
  and `_RenderSequentialHeader`) as they are, generalised as below.
- [ ] Rename `_HostChipsStrip` to `_ExtrasStrip` and keep its water-filling
  layout unchanged: its children are the row's flexible extras at their intrinsic
  width whenever they fit, water-filled only when constrained. In
  `_SequentialHeader`, replace `hasRunning`/`hasHosts` with one
  `hasExtras = extras.isNotEmpty`; the children are `title`, `subtitle` when
  given, then `...extras` with the same gaps (`Space.s8` between the header's
  runs, `Space.s16` before the first extra as the hosts strip had).
- [ ] Wide `TopBar` (`compact: false`): `Surface.flush(level:
  SurfaceLevel.surface, bordered: false, radius: Radii.bar)` and a `Column` of
  the `ConstrainedBox(minHeight: Layout.topBar - Sizes.border)` row and a
  `Hairline` below it (as today). The row is `leading?` (gap `Space.s12` when
  given), then `Expanded(_SequentialHeader([title, subtitle?, ...extras]))`,
  then `search?`, `status?`, `facts` and `actions`, each with `Space.s12`
  before it when non-null/non-empty (the order the spend and primary action
  keep today). The padding is `EdgeInsets.symmetric(horizontal: Space.s16)`.
- [ ] Compact `TopBar` (`compact: true`): a `Column` with two rows under the
  same `Surface` and `Hairline`. Row 1, `SizedBox(height: Sizes.touch)` and
  `Padding(horizontal: Space.s8)`: `leading?`, `Expanded(Text(title, maxLines:
  1, overflow: ellipsis, style: e.bodyStrong))`, `search?`, `status?`, with
  `Space.s6` between them as the narrow `_appBar` has today. Row 2, only when
  `subtitle != null || extras.isNotEmpty || facts.isNotEmpty ||
  actions.isNotEmpty`: `Padding(fromLTRB(Layout.pageSide, 0, Layout.pageSide,
  Space.s8), child: Wrap(spacing: Space.s8, runSpacing: Space.s8,
  crossAxisAlignment: WrapCrossAlignment.center, children: [if (subtitle !=
  null) Text(subtitle, maxLines: 2, overflow: ellipsis, style:
  e.monoSmall.tint(e.muted)), ...extras, ...facts, ...actions]))`.
- [ ] Add the one-primary assertion from `PageBody.build` to `TopBar.build`:
  among `actions`, at most one `Btn` is primary and it is first (`actions
  .whereType<Btn>().where((b) => b.primary)`); `PageBody` keeps its own assert
  for the no-scope path.
- [ ] Add `TopBarBuilder` and `TopBarScope` in the same file; `maybeOf` returns
  `context.dependOnInheritedWidgetOfExactType<TopBarScope>()?.bar` as a null
  check (or the scope and a `maybeOf` helper), `updateShouldNotify` returns
  true (the builder closes over the shell's state and its `build` rebuilds).
- [ ] `kit.dart`: replace `export 'telemetry_bar.dart';` (line 76) with
  `export 'top_bar.dart';` in its alphabetical place.
- [ ] Call sites the rename breaks, kept behaviour-identical:
  - `floor_screen.dart`'s `_telemetryBar` (1020): return `TopBar(...)` instead
    of `TelemetryBar(...)`, with `hosts:` becoming `extras: [for (final h in
    model.hosts) HostChip(...)]` (the `HostChip` list unchanged),
    `spendLabel`/`spendFraction`/`spendTooltip` becoming one `SpendMeter` in
    `facts` (the existing `_spend...` locals; `facts: [_spendMeter(...),
    _filterMenu(model)]`, the filter only when non-null), `filter:` becoming
    that same fact, and `primaryAction:` becoming
    `actions: [if (showPrimaryAction) _workOrderAction(model)]`. Add the
    private helper `Widget _spendMeter(FloorModel model)` that returns the
    `SpendMeter` built from the spend locals (`label` `\$spent`,
    `fraction` when `capUSD > 0`, the tooltip as today), or
    `SizedBox.shrink()` is not used — omit it from `facts` when there is no
    spend. Leave `showAttention` wiring (subtitle) as it is.
  - `test/ui/floor/floor_screen_test.dart` and
    `test/ui/floor/floor_list_test.dart` and `test/ui/shell_test.dart`: every
    `TelemetryBar` type reference becomes `TopBar`; the assertions stay.
- [ ] Update `test/kit/top_bar_test.dart`: keep every existing case pointed at
  `TopBar`; add: subtitle beside title; a widget in `extras` drops in order as
  the row narrows while one in `facts` never shrinks; `leading`, `search` and
  `status` occupy their slots; the one-primary assertion fails for two primary
  `Btn`s and for one after a non-`Btn`; `compact: true` draws two rows and the
  second row is absent when `subtitle`, `extras`, `facts` and `actions` are all
  empty; a `Hairline` under the row.
- [ ] `gallery.dart` `_factoryFloor` (1645): the `TelemetryBar(` specimen
  (1668) becomes `TopBar` with the same title, subtitle, host chips as
  `extras`, a `SpendMeter` and `_filterMenu`-like `Pill` in `facts`, and a
  primary `Btn` in `actions`; add a second compact (`compact: true`) specimen,
  and update the comment at 1645 to name `TopBar`. Then regenerate the goldens
  with `cd app && flutter test --update-goldens test/gallery_test.dart` (Linux
  only).
- **Verify** `cd app && flutter test test/kit/top_bar_test.dart test/design_rules_test.dart test/gallery_test.dart test/ui/floor/floor_screen_test.dart test/ui/floor/floor_list_test.dart test/ui/shell_test.dart`

## Task 3 — `PageBody` draws through `TopBarScope`

**Files** — `app/lib/src/ui/kit/page_body.dart`,
`app/test/kit/page_body_test.dart`.

- [ ] Add `extras` and `facts` (`List<Widget>`, `const []`) to `PageBody` as
  Contracts declares.
- [ ] In `PageBody.build`: after the assertion, read
  `final scope = TopBarScope.maybeOf(context);`. When `scope` is non-null,
  return `Column(crossAxisAlignment: CrossAxisAlignment.stretch, children:
  [scope.bar(title: title, subtitle: subtitle, extras: extras, facts: facts,
  actions: actions), Expanded(child: content)])`, where `content` is the
  existing `SingleChildScrollView(padding: …, child: Center(child:
  ConstrainedBox(constraints: BoxConstraints(maxWidth: width.max), child:
  Column(crossAxisAlignment: CrossAxisAlignment.stretch, children:
  children))))` with the `heading`, `buttons` and the `SizedBox(height:
  Space.s20)` before the children left out. When `scope` is null, render exactly
  as today (heading, actions row or `Wrap`, `Space.s20`, children), so
  `page_body_test.dart`'s existing cases and any goldens hold.
- [ ] `test/kit/page_body_test.dart`: add a case wrapping `PageBody` in a
  `TopBarScope` whose `bar` records its arguments, and assert `PageBody` draws
  no in-content `Text(title)` and no action `Btn`s, that `bar` received `title`,
  `subtitle`, `extras`, `facts` and `actions`, and that the children still
  render inside the scroll. Keep the four existing cases as they are.
- **Verify** `cd app && flutter test test/kit/page_body_test.dart test/kit/top_bar_test.dart`

## Task 4 — `searchWork` and the bar's search popover

**Files** — `app/lib/src/model/nav_model.dart`,
`app/test/model/nav_model_test.dart`,
`app/lib/src/ui/shell/search_popover.dart` (new),
`app/test/ui/shell/search_popover_test.dart` (new).

- [ ] `nav_model.dart`: add `WorkSearch` and `searchWork` as Contracts
  declares, importing `floor_model.dart` and `rack_model.dart`. Match with the
  same word split `searchNav` uses (lowercase, split on `RegExp(r'\s+')`, every
  word must be contained; a blank query returns `const WorkSearch()`). One order
  matches when every word is held by `order.code`, `order.item.title`,
  `order.projectName` or `order.host`; one worker (`RackSlot`) matches when
  every word is held by `slot.role`, `slot.host`, `slot.detail`, `slot.slotCode`,
  `slot.summary` or `slot.agentId`.
- [ ] `test/model/nav_model_test.dart`: add cases for `searchWork` — by code,
  title, project, host, worker role and worker host; no match; an empty query
  (and whitespace only); two words needing both.
- [ ] `app/lib/src/ui/shell/search_popover.dart`: build `SearchPopover` per
  Contracts. It draws `Field.search(controller: controller, focusNode:
  focusNode, ...)` with its text fed to `onQuery`, and a `RawMenuAnchor` panel
  (the mechanism `kit/menu.dart` uses) below the field, open while the field has
  focus or its text is not empty. Inside: a `Tabs` scope (`All`, `Places`,
  `Work items`) over one list. `Places` lists `searchNav(fixed, projects,
  query)` — places (calling `onSelect`), then threads (calling `onSelect` with
  their thread place) and projects (`onSelect` with the project place). `Work
  items` lists `searchWork(workItems, workers, query)` — item hits (code, title,
  project and host) calling `onOpenWorkItem(order.host, order.item.id)`, then
  worker hits (role, host, detail) calling `onOpenWorkItem(slot.host,
  slot.itemId!)` when `itemId` is non-null (a lane slot with none is drawn as a
  fact only). `All` draws places, then work items, then workers. One line,
  `Nothing is called "<query>"`, when the active scope found nothing and the
  query is non-blank. Enter (`onSubmitted`) opens the first result of the active
  scope; Escape calls `onClose` (which the shell uses to clear the controller,
  the query and close the panel). Every icon-only control carries a tooltip.
- [ ] `test/ui/shell/search_popover_test.dart`: pump `SearchPopover` inside
  `EmberApp` with fixed places, projects, two orders and two workers. Assert:
  the tabs switch what the list shows; a query matches a place by `searchNav`'s
  ranking and a work item by code, title, project and host, plus a worker role;
  Enter calls the first result's opener; Escape calls `onClose`; selecting a
  work item calls `onOpenWorkItem` with its host and item id; a blank query
  shows no list; no match shows the one line.
- **Verify** `cd app && flutter test test/model/nav_model_test.dart test/ui/shell/search_popover_test.dart`

## Task 5 — The shell owns the search and the bar; the sidebar loses it

**Files** — `app/lib/src/ui/shell/sidebar.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/ui/shell_test.dart`,
`app/test/support/screens.dart`.

- [ ] `sidebar.dart` (line 20 `class Sidebar`): remove `this.onNew` (30) and
  `final VoidCallback? onNew` (58), `final FocusNode? searchFocus` (84),
  `_query` (101), the search row with `Field.search` (196), its
  `SingleActivator(LogicalKeyboardKey.escape)` (194), `_openFirst` (202),
  `_results` (223), `_clear` (423), `_escape` (430) and the `IconBtn(Glyphs.plus,
  tooltip: 'New')` beside it. Keep the host switcher, the nav rows, the project
  tree, the Settings sidebar and the foot untouched.
- [ ] `shell.dart` `Shell` (216): add the four fields in Contracts as optional
  constructor parameters with defaults (`usage` null, `workItems`/`workers`
  `const []`, `onOpenWorkItem` null). Keep `onNew` (234) and `searchFocus`
  (239) — `_StudioState` still passes the node at 2226.
- [ ] `_ShellState` (371): add `final _search = TextEditingController();`,
  `String _searchQuery = '';`, `bool _searchOpen = false;`; dispose `_search` in
  `dispose()` beside `_searchFocus`'s disposal. Add `_closeSearch()` (clears
  `_search`, sets `_searchQuery = ''` and `_searchOpen = false`) and
  `_openSearch()` (sets `_searchOpen = true`).
- [ ] `FocusSearchIntent` (451): drop the Settings refusal (454) and the
  `_panel` open (457); the handler just calls
  `widget.searchFocus?.requestFocus();` and returns null. `⌘K` now focuses the
  bar's search on every place, Settings included.
- [ ] Add `_ShellState._bar({required String title, String? subtitle,
  List<Widget> extras = const [], List<Widget> facts = const [],
  List<Widget> actions = const []})` returning `TopBar(compact:
  MediaQuery.sizeOf(context).width < Layout.narrow, leading: narrow ?
  IconBtn(_panel ? Glyphs.xmark : Glyphs.sidebar_left, tooltip: _panelTooltip,
  onTap: _togglePanel) : null, search: narrow ? IconBtn(Glyphs.magnifyingglass,
  tooltip: 'Search', onTap: () => _openSearchSheet(context)) :
  SearchPopover(...), status: widget.usage, title: title, subtitle: subtitle,
  extras: extras, facts: facts, actions: actions)`, where the wide
  `SearchPopover` gets `controller: _search`, `focusNode: widget.searchFocus`,
  `query: _searchQuery`, `fixed: widget.nav.fixed`, `projects:
  widget.nav.projects`, `workItems: widget.workItems`, `workers:
  widget.workers`, `onQuery:`, `onSelect: (place) => _leave(() =>
  _select(place))`, `onOpenWorkItem: widget.onOpenWorkItem`, `onClose:
  _closeSearch`. The narrow `search` icon (`_openSearchSheet`) opens a `Sheet`
  holding the same `SearchPopover`, with the same arguments, and closes the
  sheet from `onClose`.
- [ ] Provide the scope around the content: in `_desktop()` (469) wrap the
  `Expanded(child: LayoutBuilder(... child: _content()))`'s `_content()` in
  `TopBarScope(bar: _bar, child: _content())`; in the narrow `build` (440)
  wrap `_content()` in the same `TopBarScope(bar: _bar, ...)` (the sidebar
  stays outside the scope). Both branches keep `_content()`'s existing behavior.
- [ ] Delete `_appBar()` (648) and its call in the narrow `build` (440): the
  narrow layout's leading row is now the shell's `Title`? No — it is the bar the
  pages supply through the scope; when a place draws no page body the bar is still
  drawn by `_bar` wherever the shell itself draws one. Set `onNew` (234) to be
  passed into the `actions` of the shell's bar only for the pages that draw no
  `PageBody` (Thread and Settings) as `IconBtn(Glyphs.plus, tooltip: 'New',
  onTap: () => _leave(widget.onNew!))`; a `PageBody` page keeps its own actions.
  The needs-you tray (`IconBtn(Glyphs.tray, tooltip: 'Needs you')`) moves from
  `_appBar`'s row into the shell's `widget.usage` slot when no usage is handed
  in: pass `status: Row(mainAxisSize: MainAxisSize.min, children:
  [IconBtn(Glyphs.tray, tooltip: 'Needs you', onTap: () => _leave(() =>
  widget.onSelect(const Place(PlaceKind.inbox)))), if (widget.usage != null)
  widget.usage!])`.
- [ ] `_sidebar(...)` (517): drop `onNew:` and `searchFocus:` passes to
  `Sidebar` (lines 540 and the `onNew` one); keep everything else.
- [ ] `test/ui/shell_test.dart`: update `shellAt`/`sidebarAt` helpers and the
  tests that typed into the sidebar's search or asserted its field: search tests
  now type into the bar's `Field.search` and read `SearchPopover`'s list;
  'the sidebar has New beside search' (1298) becomes a test that the bar's
  search exists and the sidebar has no `Field.search`;
  'Settings sidebar omits thread search...' (2123) keeps its host-switcher
  assertion and adds that no `Field.search` is in the sidebar. Add: `⌘K` focuses
  the bar's search in Settings (the refusal is gone); the narrow shell draws the
  drawer toggle, the icon search and the compact bar's second row; a
  `workItems`/`workers` entry is searchable through the popover and selecting
  it calls `onOpenWorkItem`.
- [ ] `test/support/screens.dart`: update every fixture that builds `Shell` or
  `Sidebar` with the removed or added parameters (`searchFocus`, `onNew`,
  `workItems`, `workers`, `usage`, `onOpenWorkItem`) — omitting the new optional
  ones is enough where a fixture does not exercise them.
- **Verify** `cd app && flutter test test/ui/shell_test.dart test/ui/shell/keys_test.dart`

## Task 6 — Floor, Thread and Settings take their bar from the scope

**Files** — `app/lib/src/ui/floor/floor_screen.dart`,
`app/lib/src/ui/thread/thread_header.dart`,
`app/test/ui/floor/floor_screen_test.dart`,
`app/test/ui/floor/floor_list_test.dart`, `app/test/ui/shell_test.dart`.

- [ ] `floor_screen.dart`: replace `_telemetryBar` (1020) and
  `_narrowStatusStrip` (1195) with one
  `Widget _bar(BuildContext context, FloorModel model, {required bool
  showPrimaryAction, bool showAttention = true})`:
  - Build the pages' arguments once: `title: 'Factory floor'`, `subtitle:
    showAttention ? attentionLine(model.allOrders) : null`, `extras: [for
    (final h in model.hosts) HostChip(...)]` (the existing chip list),
    `facts: [if (model.spend != null) _spendMeter(model), if (_filterMenu(model)
    != null) _filterMenu(model)!]`, `actions: [if (showPrimaryAction)
    _workOrderAction(model)]`.
  - Read `final scope = TopBarScope.maybeOf(context);` and return
    `scope?.bar(title: ..., subtitle: ..., extras: ..., facts: ..., actions:
    ...) ?? TopBar(compact: MediaQuery.sizeOf(context).width < Layout.narrow,
    title: ..., subtitle: ..., extras: ..., facts: ..., actions: ...)`. The
    fallback keeps the screen self-contained when it has no scope (the Floor's
    own widget tests and the gallery).
- [ ] In `FloorScreen.build` (around 575): `final bar = isNarrow ?
  _narrowStatusStrip(...) : _telemetryBar(...)` becomes `final bar = _bar(
  context, model, showPrimaryAction: !isEmpty, showAttention: !unread)`.
  Delete `_narrowStatusStrip` (its `hostMenu`, `summary` row, `controls` and
  `Surface` are what the compact `TopBar` now draws); keep the pausing banner
  and the state stand-ins exactly where they are. `_hostMenu` stays as the
  narrow host switcher only if it is still called; otherwise remove it with
  its only caller (check `_hostMenu` references first).
- [ ] `thread_header.dart`: in `ThreadHeader.build`, read `final scope =
  TopBarScope.maybeOf(context);`. When it is non-null, return `Column(
  crossAxisAlignment: CrossAxisAlignment.stretch, children: [scope.bar(title:
  thread.title, subtitle: rest, extra(...), facts: ..., actions: [...the
  existing Inspector, hand-to-factory, Share and overflow Menu controls...]),
  if (headline != null && headline.isNotEmpty && thread.status !=
  model.ThreadStatus.needsYou) Padding(fromLTRB(Layout.pageSide, Space.s8,
  Layout.pageSide, Space.s8), child: Text(headline, style: e.small.tint(e.muted),
  maxLines: 1, overflow: ellipsis))])` — `rest` is the existing
  `'$_kindWord  ·  ${[...]}'` line, and the `Dot(_status(thread.status))`
  becomes one extra (`extras: [Dot(_status(thread.status))]`). Keep the
  no-scope branch exactly as it is today (title, identity line, dot/title row,
  controls), so `thread_screen_test.dart` and any goldens hold.
- [ ] Settings needs no code change: each section draws a `PageBody`, which
  above a scope supplies the bar; the section sidebar and its Back row stay
  where they are.
- [ ] `test/ui/floor/floor_screen_test.dart` and `floor_list_test.dart`: the
  `TopBar` type references already stand from Task 2; update the subtitle and
  narrow assertions for the single bar (`bar = _bar(...)` — a standalone
  `FloorScreen` still draws a `TopBar` at every width, so the existing
  `findsOneWidget`/`findsNothing` stay, with `compact` assertions where the
  narrow controls moved into the bar). In `test/ui/shell_test.dart` add: a Floor
  inside a `Shell` draws exactly one `TopBar`, whose `title` is `Factory floor`
  and whose leading/search/status come from the shell.
- **Verify** `cd app && flutter test test/ui/floor/floor_screen_test.dart test/ui/floor/floor_list_test.dart test/ui/shell_test.dart`

## Task 7 — The composition root passes search sources and opens work items

**Files** — `app/lib/src/ui/shell/shell.dart`,
`app/test/ui/shell_test.dart`, `app/test/ui/composition_root_test.dart`,
`app/test/support/screens.dart`.

- [ ] In `_StudioState` (shell.dart, line 1337): add two methods that build the
  shell's search inputs from the store it already holds:
  `List<FloorOrderSummary> _searchOrders()` — `buildFloorModel(items: [for
  (final host in widget.store.hosts) for (final item in widget.factory?.items(
  host: host.name) ?? const <FactoryItem>[]) (host: host.name, item: item)],
  independentAgents: const [], hosts: const [], needsYouCount: 0,
  readyPullCount: 0, now: widget.store.now)` and return `.allOrders` — and
  `List<RackSlot> _searchWorkers()` — the same call with `workerAgents: [for
  (final host in widget.store.hosts) for (final agent in
  widget.store.agents(host: host.name)) if ((widget.factory?.workerAgentIds ??
  const <String>{}).contains(agent.id)) model.ThreadRef...]`? No: pass the
  `ThreadRef` values `store.agents(host:)` returns (the same list
  `_content`'s floor closure builds as `workerAgents`), and return `.rack`.
  Keep the two calls independent of the Floor place, so the search works on every
  page.
- [ ] In `_StudioState.build`, at the `Shell(` construction (2190):
  - `workItems: _searchOrders()`,
  - `workers: _searchWorkers()`,
  - `onOpenWorkItem: _showFloorItem` (the floor's own item opener at 2367;
    its signature `(String? host, String? id)` accepts the two strings),
  - leave `usage` unset (null; the usage plan fills it).
- [ ] `test/ui/shell_test.dart`: add a case that the Studio's shell receives
  work items and workers and that invoking `onOpenWorkItem('h', 'w-1')` sets the
  Floor's selection so the next Floor build opens on that item (use the
  composition root's `Studio` under a fake bridge, as
  `test/ui/composition_root_test.dart` does).
- [ ] `test/ui/composition_root_test.dart`: add one case that builds the
  composition root's `Studio` (line 125) and asserts a search over its work
  items finds an item from the fake bridge's factory list.
- [ ] `test/support/screens.dart`: update the `Shell` fixtures that need the
  new optional parameters; omit them where the fixture does not exercise search.
- **Verify** `cd app && flutter test test/ui/composition_root_test.dart test/ui/shell_test.dart`

## Final verification

- [ ] `cd app && dart format --output=none --set-exit-if-changed lib test`
  passes (format the files you touched with `dart format lib test` first).
- [ ] `cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart test/gallery_test.dart test/boundary_test.dart` passes with the regenerated
  goldens committed.
- [ ] `cd app && flutter test test/kit/top_bar_test.dart test/kit/page_body_test.dart test/model/nav_model_test.dart test/ui/shell_test.dart test/ui/shell/search_popover_test.dart test/ui/floor/floor_screen_test.dart test/ui/floor/floor_list_test.dart test/ui/composition_root_test.dart` passes.
- [ ] `cd app && flutter test` passes (the whole Studio suite; the factory runs
  on Linux, where the goldens are compared).
- [ ] Re-read the spec's delivery A (§A.1–A.10) and confirm every decision is
  met; the usage indicator and its `UsageMenu` remain the usage plan's work and
  `Shell.usage` is the slot they land in.

