# Studio: unified top bar and the Floor's "Moved" indicator

Status: approved design (brainstormed 2026-04). Scope for implementation.

Two independent deliveries, either of which can be built first:

| | What changes | Where |
| --- | --- | --- |
| **A. Unified Studio bar** | One 48px bar above every Studio page, carrying the page's title, subtitle, extras and actions, plus the shell's search and status chrome | `kit/top_bar.dart`, `shell.dart`, `page_body.dart`, `floor_screen.dart`, `thread_header.dart`, `sidebar.dart` |
| **B. "Moved" indicator** | A `Moved · 3m ago` pill on Floor work-item cards whose fingerprint changed while the card was not on screen | new `model/floor_seen_model.dart`, a `client/` storage + visibility seam, `OrderCard`, `floor_model.dart` |

The Studio's design system is normative (`docs/studio-flutter/design-system.md`); a
change to the kit updates the document, the kit, the gallery and the goldens
together (§10 of that document).

---

## A. The unified Studio bar

### A.1 One component, renamed

`TelemetryBar` is promoted to `TopBar`
(`app/lib/src/ui/kit/top_bar.dart`), keeping its 48px height.
`Layout.telemetryBar` becomes `Layout.topBar` in `tokens.dart`,
`design_rules_test.dart`'s `onScale`, `design-system.md` §4/§5, the gallery and
its golden. `docs/provider-usage/usage-ui-design.md` §2.6/§3/§5.3 is amended to
say `TopBar` where it says `TelemetryBar`, so the approved usage design lands
its chip in the unified bar.

### A.2 Where it sits

At the top of the content area, full width, to the right of the `Rail` and the
sidebar panel — the position `TelemetryBar` holds today (`factory-floor.md`
§3.1). It replaces the narrow `_appBar()` in `shell.dart` and each page's
in-content `PageBody` heading.

### A.3 Composition (approach B)

`TopBar` is a pure kit widget:

```dart
TopBar({
  required String title,
  String? subtitle,
  List<Widget> extras = const [],   // flexible page facts: running pill, host chips
  List<Widget> facts = const [],    // fixed page facts: spend meter, filter menu
  List<Widget> actions = const [],  // at most one primary Btn, and it comes first
  Widget? leading,                  // shell chrome: drawer toggle (compact)
  Widget? search,                   // shell chrome: search field (wide) or icon (compact)
  Widget? status,                   // shell chrome: usage indicator (wide); facts row (compact)
  bool compact = false,
})
```

- The existing private machinery is kept and generalised: `_SequentialHeader`
  (title, subtitle, extras) keeps its intrinsic-width rule; `_HostChipsStrip`
  becomes `_ExtrasStrip` with the same water-filling allocator over any
  children. `HostChip` stays as it is. `_SpendIndicator` becomes the public
  `SpendMeter` and `_RunningPill` becomes the public `RunningPill`, so
  `FloorScreen` can pass them as `facts` and `extras`.
- **Wide** (`compact: false`, 48px, `Surface.flush`, a `Hairline` below) is one
  row: `leading?` · `Expanded(_SequentialHeader([title, subtitle?, ...extras]))` ·
  `search?` · `status?` · `facts` · `actions`, with `Space.s12` before `facts`
  and `actions` as today.
- **Compact** (`compact: true`) is two rows:
  1. `Sizes.touch`: `leading` · `Expanded(title)` · `search` · `status` (the
     needs-you `IconBtn(Glyphs.tray)`).
  2. Only when non-empty: a `Wrap(spacing: Space.s8, runSpacing: Space.s8)` of
     `subtitle`, `status` (usage), `extras`, `facts`, `actions`. This is what
     the narrow Floor already draws (`_appBar` plus `_narrowStatusStrip`), so no
     control moves one tap further away and no new menu is invented.

### A.4 `TopBarScope`

In `kit/top_bar.dart`, exported from `kit.dart`:

```dart
typedef TopBarBuilder = TopBar Function({
  required String title,
  String? subtitle,
  List<Widget> extras,
  List<Widget> facts,
  List<Widget> actions,
});

class TopBarScope extends InheritedWidget {
  final TopBarBuilder bar;
  ...
}
```

The shell provides the scope; `TopBarScope.maybeOf(context)` returns null in
the gallery and in kit tests. It fills the shell's own slots:

- `leading`: the drawer toggle below `Layout.narrow`; nothing on desktop, where
  the rail owns the panel toggle.
- `search`: one `Field.search` whose focus node, controller and popover state
  the shell owns (the existing `_searchFocus` / `FocusSearchIntent` path).
- `status`: the usage indicator from `usage-ui-design.md`, with its `UsageMenu`
  popover.

### A.5 `PageBody` keeps its API

`PageBody` keeps `title`, `subtitle`, `actions`, `width`, `children` and adds
optional `extras` and `facts`, forwarded to the bar.

- With a scope above it: `Column([scope.bar(...), Expanded(scroll of children with
  no heading and no actions)])`.
- With no scope (gallery, kit widget tests): today's rendering untouched, so
  `page_body_test.dart` and existing goldens hold and the kit stays usable on
  its own.

### A.6 Shell (`app/lib/src/ui/shell/shell.dart`)

All in the state that already builds `Shell` and `FloorScreen`.

| New state / input | Purpose |
| --- | --- |
| `_search`, `_searchQuery`, `_searchOpen` | Owned by the shell now, replacing `Sidebar._query`. `FocusSearchIntent` focuses the field on every place, Settings included; the `place.kind == PlaceKind.settings` refusal is removed. |
| `Shell.usage` (`Widget?`) | The bar's `status` slot; null today, filled by the usage-tracking plan's indicator and `UsageMenu`. |
| `Shell.workItems` (`List<FloorOrderSummary>`) and `Shell.workers` (`List<RackSlot>`) | Search inputs; the composition root already holds the `FloorModel` it passes to `FloorScreen`, so it passes these too. |
| `Shell.onOpenWorkItem` (`void Function(String host, String itemID)?`) | A work-item search result calls it; the composition root implements it as the Floor's own card opener (`setState(() => _floorItemId = id)`), so search opens the same inspector. |

`_ShellState` gains `_bar({title, subtitle, extras, facts, actions})` returning

```dart
TopBar(
  compact: MediaQuery.sizeOf(context).width < Layout.narrow,
  leading: ...,
  search: ...,
  status: ...,
  title: ..., subtitle: ..., extras: ..., facts: ..., actions: ...,
)
```

and the scope wraps `_content()` in both `_desktop()` and the narrow branch.
The narrow `_appBar()` is deleted. `onNew` becomes an
`IconBtn(Glyphs.plus, tooltip: 'New')` appended to `actions` (an `IconBtn` is
not a `Btn`, so the one-primary rule holds). `onAddProject` stays beside
*Projects* in the tree.

### A.7 `Sidebar` loses the search field

`sidebar.dart` loses the search field, its plus, `searchFocus`, `_query`,
`_results`, `_openFirst`, `_escape`, and its `onNew` parameter — the bar draws
New now. Everything else in the sidebar is untouched: the host switcher, the nav
rows, the project tree and the foot.

### A.8 Search popover (`app/lib/src/ui/shell/search_popover.dart`, new)

The `Field.search` (controller and focus from the shell) over a `RawMenuAnchor`
popover — the same mechanism `kit/menu.dart` uses — with a `Tabs` scope
(`All`, `Places`, `Work items`) over one result list.

- `Places` is today's `searchNav(fixed, tree, query)`
  (`model/nav_model.dart`) ranked places, threads and projects.
- `Work items` is a new pure `searchWork(orders, workers, query)` beside it,
  matching by code, title, project and host, plus worker agents from the rack.
- Enter opens the first match; Escape empties and closes. Selecting a place calls
  `onSelect`; opening a work item calls `onOpenWorkItem`.
- Compact opens the same widget in a `Sheet`.

### A.9 `FloorScreen` and `ThreadHeader`

- `FloorScreen` calls `TopBarScope.of(context)?.bar(...)` instead of building
  `TelemetryBar` itself: title `Factory floor`, subtitle
  `attentionLine(model.allOrders)`, extras `[RunningPill, host chips]`, facts
  `[spend, filter]`, actions `[_workOrderAction]`. `runningCount` becomes an
  extra. `_narrowStatusStrip` is deleted — the compact bar draws its controls.
  Under the pausing banner and the state stand-ins the bar stays where `bar` sits
  today.
- `ThreadHeader` (which draws no `PageBody`) calls the same builder directly:
  title = thread title, subtitle = the existing `kind · agent · branch · host`
  line, actions = Share and Hand to the factory (overflow below narrow).
- Settings keeps its section sidebar and Back row under the bar; each section's
  `PageBody` supplies the bar title.

**Unchanged:** the `Rail`, the sidebar panel's rows and host switcher, deep links
(`place.dart`), and the shell's `_leave` guard.

### A.10 Tests

| File | Status | What it covers |
| --- | --- | --- |
| `test/kit/top_bar_test.dart` | renamed from `telemetry_bar_test.dart` | Existing cases kept and re-pointed at `TopBar`. Adds: `subtitle` beside `title`; an `extras` widget drops in order as the row narrows and a `facts` widget never shrinks; `leading`, `search`, `status` occupy their slots; the one-primary-`Btn` assertion fails for two and for one after a non-`Btn`; `compact: true` draws two rows, and the second row disappears when `subtitle`, `status`, `extras` and `facts` are all absent; a `Hairline` under the row. |
| `test/kit/page_body_test.dart` | extended | With a `TopBarScope` above it, `PageBody` draws the bar (title, subtitle, extras, actions) and no in-content heading; with no scope, today's rendering, so existing cases and goldens hold. |
| `test/ui/shell_test.dart` | extended | `⌘K` focuses the bar's search on every place, Settings included (the existing refusal is deleted and its test inverted); the sidebar has no search field; the narrow shell draws the drawer toggle, an icon search that opens the `Sheet`, and the overflow `Menu`. |
| `test/ui/shell/search_popover_test.dart` | new | Tabs switch between All, Places and Work items; a query matches a place by the sidebar's ranking and a work item by code, title, project and host, plus a worker agent; Enter opens the first match; Escape empties and closes; choosing a work item calls `Shell.onOpenWorkItem`, and the composition root turns it into the Floor's own inspector. |
| `test/model/nav_model_test.dart` | extended | `searchWork` beside `searchNav`: by code, title, project, host, worker; no match; an empty query. |
| `test/design_rules_test.dart` | extended | `Layout.telemetryBar` → `Layout.topBar`; the bar's children stay on the token scale and it imports no `client/`. |
| `test/gallery_test.dart` + `test/goldens/` | moved | The gallery's `TelemetryBar` section becomes `TopBar`, with samples: title only; title and subtitle with extras; with a `SpendMeter`; compact; with an action. Goldens regenerate on Linux with `flutter test --update-goldens test/gallery_test.dart`. |
| `test/tooltips_test.dart`, `overflow_test.dart`, `states_test.dart` | extended | The registry's changed screens (Floor, Thread, Settings) are enumerated; each has every state and a tooltip on the bar's icon-only controls. |
| `test/ui/composition_root_test.dart` | extended | The composition root wires `Shell.usage`, `workItems`, `workers` and `onOpenWorkItem`. |
| `docs/studio-flutter/design-system.md` §4/§5, `docs/provider-usage/usage-ui-design.md` | amended | Document first, per §10: the kit, the gallery and the goldens move in the same commit. |

---

## B. The "Moved" indicator

### B.1 Fingerprint

A per-item fingerprint is built from the item already in
`FloorOrderSummary.item` (`FactoryItem`). The inputs are:

- `stage`;
- `state` / status;
- pending `decision` / ask kind and id;
- `pRs` head SHA and check state;
- round / attempt count;
- the worker's summary line;
- `held` / departed;
- the item's `updatedAt`.

`snapshotOf(order)` returns a canonical string over those inputs, and
`describeMoved(before, after)` yields the worded change between two snapshots:
`Stage: Implement → Checks`, `Needs you: decision`, `PR: new commit`,
`Checks: failed`.

### B.2 Seen bookkeeping and the look rule

The store keeps `(host, itemID)` → `{ fingerprint, at }`, where `at` is the
item's own `updatedAt`, so `Moved · 3m ago` is the change's own age, not the
detection time.

**Look rule.** A look starts when the card becomes visible in a foreground tab
(the Floor is the open place and the document is visible). At the start of a look
the stored fingerprint is compared with the current one: a difference latches the
card's marker with the described change, then the stamp catches up to current.
While the card stays visible the stamp keeps up, so a change witnessed on screen
never marks. Opening the item (inspector, work item screen, transcript) stamps it
and clears its latched marker. No marker is drawn for an item whose card was
never seen.

### B.3 `model/floor_seen_model.dart` (new)

Pure — `package:flutter/foundation.dart` only, no widgets, unit-testable:

```dart
/// One item's tracked state, canonical: whether two reads differ is
/// `snapshotOf(a) != snapshotOf(b)`, and the same record words the change.
String snapshotOf(FloorOrderSummary order);

/// The sentences for a change between two snapshots: "Stage: Implement → Checks",
/// "Needs you: decision", "PR: new commit", "Checks: failed".
List<String> describeMoved(String before, String after);

@immutable
class MovedMark { final String label; final String tooltip; }

class FloorSeenModel extends ChangeNotifier {
  FloorSeenModel({
    String? Function(String key)? read,
    void Function(String key, String value)? write,
    DateTime Function()? now,
  });

  bool get foreground;                  // set by the composition root from the watch
  MovedMark? movedFor(String host, String itemId);
  void beginLook(List<FloorOrderSummary> orders);   // look starts: compare, latch, stamp
  void witness(List<FloorOrderSummary> orders);     // still looking: stamp, never latch
  void endLook();                                  // Floor left, or window went behind
  void markSeen(String host, String itemId);        // opened: stamp and clear the mark
  void reread();                                   // another tab wrote the store
}
```

- The store holds one JSON map under key `floor.seen`: key
  `jsonEncode([host, itemId])`, value `{"s": snapshot, "at": item.updatedAt}`.
  `at` is the item's own last-change time, so `Moved · 3m ago` is
  `relativeAge(at, now)` (`model/age.dart`). The label is assembled in the
  model; the widget only draws it.
- A card with no stamp is stamped silently on first look (never a marker).
  Stamping re-reads the stored map, merges and writes, so two tabs converge
  instead of clobbering.
- `floor.seen` is one more key under the `marshal:studio:` prefix, through the
  `read`/`write` closures handed in from `main.dart` exactly as `studioMemory`
  is.

### B.4 `client/seen_watch.dart` (new seam)

Mirrors `preference_store.dart` in shape (`_web`, `_io`, `_stub` conditional
imports):

```dart
abstract interface class SeenWatch {
  bool get foreground;
  set storeChanged(VoidCallback? on);
  set foregroundChanged(VoidCallback? on);
  void dispose();
}

SeenWatch openSeenWatch(String key);
```

- `seen_watch_web.dart`: `window.onStorage` filtered on `marshal:studio:$key`;
  `document.visibilityState` plus `visibilitychange` for `foreground`.
- `seen_watch_io.dart`: always foreground, no store events (one desktop window).
- `seen_watch_stub.dart`: foreground, no events.
- Browser APIs stay in the `_web` file, so `test/boundary_test.dart` holds and
  `ui/` never imports the watch.

### B.5 Composition root (`main.dart`)

```dart
final watch = openSeenWatch('floor.seen');
final seen = FloorSeenModel(
  read: preferenceStore?.read,
  write: preferenceStore?.write,
);
watch
  ..storeChanged = seen.reread
  ..foregroundChanged = () => seen.setForeground(watch.foreground);
seen.setForeground(watch.foreground);
```

`seen` is handed to the root widget and down to `FloorScreen(seen: seen)`.

### B.6 `FloorScreen` and `OrderCard`

`FloorOrderSummary` does **not** carry the mark (that would need `FloorModel`
rebuilt whenever a look stamps). The screen reads it while building the card:
`_CardView` gains `movedLabel` / `movedTooltip`, so the existing `_cards`
cache already rebuilds the card when its mark appears, changes age or clears.

- `FloorScreen.seen` is nullable (null = no marks, as in the gallery and
  tests). It listens to `seen`, calls `beginLook(visible cards)` in a post-frame
  callback when `seen.foreground`, `witness(...)` on later rebuilds inside a
  look, `endLook()` in `dispose()` and on going behind, and
  `markSeen(host, itemID)` in `_selectOrder` — the one tap path the composition
  root's `onOpenWorkItem` also goes through.

`OrderCard` gains one optional `MovedMark? moved`. After the title and above
`Segments`, in its own `Align` row with `Space.s6` above and the existing
`Space.s8` below:

```dart
Tip(message: moved.tooltip, child: Pill(moved.label, mono: true))
```

The gallery's two `OrderCard` entries gain no required argument; the gallery
adds a `moved:` sample. `design-system.md` §5 and the kit tests and goldens
move with it. Nothing is drawn on the rail, host chips, inspector or rack.

**Look granularity.** A look is place-level, so the screen hands `beginLook` /
`witness` every order in `model.allOrders`, not only the cards inside the
viewport — there is no scroll instrumentation. A card below the fold therefore
does not mark; it already shows current state when scrolled to.

### B.7 Storage faults

`preference_store_web.dart` wraps every read and write because storage can be
refused (private browsing, policy, quota): a refused read is nothing stored, a
refused write keeps nothing. The seen model inherits that contract exactly and
never surfaces an error.

| Fault | Behaviour |
| --- | --- |
| Refused read | Nothing stored → no marks this visit; every card is silently stamped on the look. |
| Refused write | The in-memory map is still correct for this page's life, so latching and `Moved · 3m ago` work; only persistence fails. A later visit compares against the older stored stamp and may re-mark a change already seen once. No way to tell a refused write from a fresh device; accepted and documented. |
| `floor.seen` is not a JSON object, or an entry is not `{s: String, at: String}` | **Per entry**: a bad entry is dropped, every good entry is kept — one corrupt record from an older build must not erase everyone else's. A bad whole value reads as no stamps. |
| `at` is not ISO-8601 | The entry is dropped; an unstamped item behaves exactly like a never-seen one, so nothing else is affected. |
| `at` later than `now` (clock disagrees) | `relativeAge` already returns `now` for a future time, so the pill reads `Moved · now`, never a negative. |
| No store at all (`openPreferenceStore()` null: a test build, or a desktop with no home) | Null closures; the in-memory map is the whole store, so a session's marks and clears still work and nothing persists. `FloorScreen.seen` null (gallery, tests) means no marks at all. |

### B.8 Cross-tab, cross-window and look boundaries

- **Merge-on-write.** Every stamp re-reads the stored map, merges this entry,
  writes the whole map back. On web `read` hits localStorage live, so tab B's
  entry is there for tab A's write and neither clobbers the other. Desktop's
  `IoPreferenceStore` caches the file at open, but a desktop has one window and
  `seen_watch_io` reports no store events, so no merge is needed there.
- **`reread()` refreshes the map only; it never re-decides a look.** A storage
  event reloads the in-memory stamps and leaves every latched marker alone — a
  pill that is showing stays until the card is opened or the Floor is left.
  Otherwise another tab's background stamp would silently clear a marker you are
  looking at. On the *next* look the refreshed stamp is what is compared, which
  is the point of sharing: an item another tab looked at does not mark for you.
- **`beginLook` writes the current snapshot for every visible card**, so two
  tabs starting a look at once write the same fingerprint and converge.
- **A look starts** when the Floor is the open place *and* the document is
  foreground. Going behind (`visibilitychange` → hidden), leaving the Floor for
  another place, or dismissing the screen calls `endLook()`; coming back starts a
  new look, so anything changed in between marks.
- **An item that appears during a look** — a work item created while you are
  watching — has no stamp and is silently stamped, never marked. Likewise an item
  that arrived while you were away: it is in `allOrders` at `beginLook` with no
  stamp, so it is silent.
- **An item deleted while you were away** takes its card, and its mark, with it;
  the stamp stays until pruned.
- **Opening clears.** Both tap paths into an item — the card's own selection and
  a work-item result from the bar's search — go through the one `_selectOrder`,
  so both stamp and clear; so do the inspector's open and the work-item screen's.
  It is one call site in `FloorScreen`, not four.

### B.9 Pruning, the label's age, and explicit non-goals

- **Prune on read:** entries whose `at` (the item's own `updatedAt`) is older
  than 30 days are dropped. Safe because a pruned entry is indistinguishable
  from a never-seen one — silent stamp, no marker. It bounds the map for a
  long-lived browser session on a host that keeps adding items.
- **No ticker.** `Moved · 3m ago` is composed when the card builds, so the age
  advances on the next rebuild of the screen (an event arriving, a filter change,
  a resize) rather than every minute. A timer for one pill is not worth it, and
  the tooltip's absolute time is always right. This is a decision, not an
  accident.
- **Explicit non-goals:**
  - No "New" marker. The pill's vocabulary is `Moved` only; an item whose card
    was never seen draws nothing.
  - No marker on the rail, host chips, inspector, rack or the sidebar's tree.
  - No per-card scroll instrumentation; the look is place-level.
  - No ticker and no live re-age of a visible pill.
  - No server-side or per-host persistence: the stamp is browser `localStorage`
    (desktop: the local preference file), so another browser profile or machine
    starts fresh.

### B.10 Tests

| File | Status | What it covers |
| --- | --- | --- |
| `test/model/floor_seen_model_test.dart` | new | Pure, no widgets. `snapshotOf` for each input it reads (stage, state, decision, PR head, check state, round, worker line, held, `updatedAt`) — one case per input, each asserting a change to that field alone changes the snapshot; `describeMoved` for each sentence, including several at once; the look rules: first look stamps silently, a change away marks, a change while looking stamps without marking, `markSeen` clears a latched mark, `beginLook` twice with the same state does not mark, an unseen item is silent; `reread` keeps latched marks; prune at 30 days; a malformed store value, a bad entry, a bad `at`, and a future `at`; a throwing `write` keeps the in-memory map working; two models over one map converge (merge-on-write). |
| `test/ui/floor/floor_moved_test.dart` | new | Widget: a card showing `Moved · 3m ago` with its tooltip; a card not in `allOrders` shows no pill; opening the item clears the pill; a hidden document does not mark and a returning one does; a change arriving while visible shows no pill; `FloorScreen(seen: null)` draws no pills. |
| `test/kit/order_card_test.dart` | extended | `moved: null` is today's card; with a mark the pill sits under the title, above `Segments`; a narrow bay never splits the pill from the title; the pill's contrast holds. |
| `test/support/seen.dart` | new | `FakeSeenWatch` (flips `foreground`, fires `storeChanged`) and `FakeClock`, plus the throwing `read`/`write` maps the model tests use. |
| `test/client/preference_store_io_test.dart` | extended | If it already round-trips another key, one more case asserts `floor.seen` reads back what it wrote. |
| `test/client/seen_watch_web_test.dart` | new, `@TestOn('browser')` like `transport_web_test.dart` | In Chrome: a `storage` event for another key is ignored, one for this key fires `storeChanged`; `visibilitychange` flips `foreground`. On the VM the io and stub variants have their own tiny tests for the same interface. |
| `test/boundary_test.dart` | extended | No `dart:io` or browser API in `model/floor_seen_model.dart`; `ui/` never imports `client/` (the mark arrives as `MovedMark` values). |
| `test/gallery_test.dart` + goldens | moved | An `OrderCard` sample with a mark, light and dark. |
| `test/support/screens.dart` | extended | The Floor screen case gains a fixture with marks and one with a `FakeSeenWatch`. |

**Runner commands** for each lane:

```bash
cd app
flutter test test/model/floor_seen_model_test.dart test/kit/top_bar_test.dart
flutter test test/design_rules_test.dart test/tooltips_test.dart \
  test/states_test.dart test/overflow_test.dart test/contrast_test.dart \
  test/gallery_test.dart test/boundary_test.dart
flutter test --platform chrome test/client/seen_watch_web_test.dart
```

---

## Implementation order

Both deliveries are independent; each is a self-contained sequence.

**A (bar).**
1. `design-system.md` §4/§5 and `usage-ui-design.md` §2.6/§3/§5.3 first, per §10.
2. `kit/top_bar.dart` renamed and generalised (`TopBar`, `TopBarScope`,
   `SpendMeter`, `RunningPill`, `_ExtrasStrip`), `tokens.dart`
   `Layout.topBar`, `design_rules_test.dart`; gallery section + goldens.
3. `kit/page_body.dart` reads `TopBarScope`; `page_body_test.dart`.
4. `sidebar.dart` search removed; `shell.dart` owns search, `_searchOpen`,
   `Shell.usage` / `workItems` / `workers` / `onOpenWorkItem`, `_bar(...)`,
   deletes `_appBar()`; narrow shell gets the drawer toggle, icon search
   `Sheet` and overflow `Menu`.
5. `shell/search_popover.dart` + `model/nav_model.dart:searchWork`.
6. `floor_screen.dart` (`_telemetryBar` → scope builder, delete
   `_narrowStatusStrip`), `thread_header.dart`, Settings sections.
7. `main.dart` passes work items, workers and `onOpenWorkItem` into `Shell`.

**B (moved).**
1. `model/floor_seen_model.dart` and its unit tests (pure, no widgets).
2. `client/seen_watch.dart` + `_web` / `_io` / `_stub` and its tests.
3. `kit/order_card.dart` optional `moved` + `design-system.md` §5 + gallery
   sample + goldens.
4. `floor_screen.dart` wiring (`seen`, `_selectOrder`, `_CardView` mark fields)
   and `floor_moved_test.dart`.
5. `main.dart` composition root wiring; screenshot fixtures in
   `test/support/screens.dart`.

`docs/studio-flutter/design-system.md` is written before the kit; the gallery,
kit tests and goldens land in the same commit as the component (§10).
