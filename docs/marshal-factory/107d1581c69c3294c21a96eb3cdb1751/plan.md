# Studio: the Floor's "Moved" indicator

**Factory key** `studio-moved-indicator`
**Needs** `key:studio-top-bar` (the other plan of this submission; both touch
`floor_screen.dart`, `shell.dart` and `test/support/screens.dart`, so this plan
runs after it).
**Spec** [feature-design.md](../feature-design.md), delivery B, included as the submission's spec.
**Authored against** `main` at `ee2c98bb9`.
**Executed as** one commit per task, `studio-moved-indicator: task N — <title>`.

**Goal** A Floor work-item row whose item changed while the person was not
looking draws a `Moved · 3m ago` pill, with the worded change in its tooltip.
What "changed" means is one canonical fingerprint per item (`snapshotOf`);
what the person last saw is kept in this browser's `localStorage` (desktop: the
preference file) under `floor.seen`; a look starts when the Floor is open and
the document is foreground, and a change seen on screen never marks. Opening an
item clears its pill.

**Tech stack** Dart / Flutter 3.50 (the Studio in `app/`), `model/` pure view
models, `client/` the one browser/IO seam, tokens and the kit in
`app/lib/src/ui/`.

Read AGENTS.md and `docs/studio-flutter/design-system.md` (§5, §9, §11) before
editing. Re-read every anchor named here on your execution base: line numbers
drift between the base this plan was authored against and the base it runs on,
and the Floor's list files move most.

## Non-goals

- No "New" marker: the pill's vocabulary is `Moved` only, and an item whose
  row was never seen draws nothing.
- No marker on the rail, host chips, the `FloorItemView` panel, the queue's or
  timeline's views, the worker rack, or the sidebar's tree — only the Floor
  list's work-item row (`floor_list.dart`).
- No per-card scroll instrumentation: a look is place-level, and the screen
  hands `beginLook`/`witness` every order in `model.allOrders`.
- No ticker and no live re-age of a visible pill: the label is composed when
  the row builds, and the tooltip carries the change words.
- No server or per-host persistence: the stamp is browser `localStorage`
  (`marshal:studio:floor.seen`), or the desktop's `studio.json`.

## Assumptions

Anchors below were verified on `main` at `ee2c98bb9`:

- `app/lib/src/ui/floor/floor_list.dart`: `FloorList` (line 23; fields
  `groups` 39, `grouping` 41, `folded` 45, `showHosts` 50, `rowKey` 52,
  `onOpen` 55, `onAct` 59, `onGrouping` 61, `onToggleGroup` 63, `workers` 67),
  its `LayoutBuilder` (`narrow = width < Layout.narrow`, `wide = width >=
  Layout.medium`) and its two row builders `_wideRow` (312) and `_narrowRow`
  (433), with `_titleLine` (title + `PriorityPill`), `_strip` (`StageStrip` at
  `!compact`, `Segments` + a stage word at `compact`), and `_forLabel`.
  **The spec's "work-item card" is this row**: `OrderCard` was retired on main
  (`docs/studio-flutter/design-system.md` line 571), so `FloorList`'s narrow
  card `_narrowRow` and its wide table line `_wideRow` are where the pill
  draws.
- `app/lib/src/model/floor_list_model.dart`: `FloorListRow` (line 42, with
  `order` 54, `group` 55, `priority` 60, `forLabel` 64, `nowLine` 67,
  `programmeLine` 70, `action` 74, `since` 77) and `floorListGroups` (305).
  No model change is needed: the mark is passed to `FloorList` beside its
  `groups`.
- `app/lib/src/ui/floor/floor_screen.dart`: `FloorScreen` (line 21), its state
  `_FloorScreenState` (269), the `FloorList(` builder `_floorList` (1377,
  building `FloorList` 1392 with `onOpen: (row) => _selectOrder(row.order,
  openSheet: openSheet, scrollToAsk: true)`), `_selectOrder` (1623, signature
  `void _selectOrder(FloorOrderSummary order, {required bool openSheet, bool
  scrollToAsk = false})`), `_floorList`'s inputs (`isWide`, `isNarrow`, `rack`,
  `folded`, `groups`).
- `app/lib/src/model/floor_model.dart`: `FloorOrderSummary` (line 20) with
  `host`, `item` (`FactoryItem`), `code`, `projectName`, `stage`, `status`,
  `doneSteps`, `totalSteps`, `progressLabel`, `summaryLabel`, `priority` (58),
  `summaryStatus` (62), `dag` (63), `held` (67), `handover` (71), `hold` (76),
  `workerAsk` (82), `placedHost` (87), `unreachableSince` (92), `hostLoss`
  (97); `attentionLine` (1144); `buildFloorModel` (1181).
- `app/lib/src/client/contract.g.dart`: `FactoryItem` with `state`, `stage`,
  `decision` (`FactoryDecision` 13330, with `id`, `kind`, `question`,
  `reason`, `effectID`, `needID`, `needIDs`, `createdAt`, `choices`,
  `personOnly`), `pRs` (`FactoryPR` 11168, with `number`, `url`, `headSHA`,
  `baseSHA`, `state`, `draft`, `mergeable`), `rounds` (`FactoryRound` 11973,
  with `number`, `ci` (`FactoryCI` 11356, with `headSHA`, `checks`
  (`FactoryCheck` 11287: `key`, `id`, `sha`, `status`, `conclusion`, `url`,
  `logTail`, `observedAt`, `completedAt`), `complete`, `observedAt`),
  `finishedAt`, `acceptance`), `workers` (`FactoryWorker` 11102, with `role`,
  `agentID`, `sessionID`), `effects`, `updatedAt`.
- `app/lib/src/model/age.dart`: `relativeAge(DateTime at, DateTime now)`
  returning `'now'`, `'Nm'`, `'Nh'`, `'Nh Nm'` or `'Nd'`, and `'now'` for a
  future time.
- `app/lib/src/ui/kit/pill.dart`: `Pill(this.label, {this.tooltip, this.mono =
  false})`; `mono: true` sets the label in mono, and `tooltip` is the pill's
  tip.
- `app/lib/src/client/preference_store.dart`: `abstract interface class
  PreferenceStore` (`String? read(String key)`, `void write(String key, String
  value)`) and `Future<PreferenceStore?> openPreferenceStore()` over the
  conditional imports `preference_store_stub.dart` / `if
  (dart.library.js_interop) preference_store_web.dart` / `if (dart.library.io)
  preference_store_io.dart`. `preference_store_web.dart` keeps every key under
  `const _prefix = 'marshal:studio:'` in `web.window.localStorage`, wrapping
  reads and writes in `try/catch` (a refused read is nothing, a refused write
  keeps nothing).
- `app/lib/main.dart`: `final preferenceStore = await openPreferenceStore();`
  (line 147); `Studio(` (365) with `readPreference: preferenceStore?.read`
  (370) and `writePreference: preferenceStore?.write` (371).
- `app/lib/src/ui/shell/shell.dart`: `Studio` (999), `_StudioState` (1337),
  `FloorScreen(` (4119) inside `_content`'s `floor()` closure, `_floorSelection`
  (1359), `_showFloorItem` (2367).
- `app/test/support/screens.dart`: `_floorModel` (9028), `_floorScreen` (9863),
  `_floorWith` (9958, building `FloorScreen` with `groups`,
  `foldOverrides`, `itemBuilder`, `onSelectOrder`, ...).
- `app/test/boundary_test.dart`: `model/` imports only
  `package:flutter/foundation.dart` (no `dart:io`, no browser API); `dart:io`
  only in `daemon/cli.dart` and `client/*_io.dart`; browser APIs only in
  `client/*_web.dart`; `ui/` never imports `client/`.
- `app/test/tooltips_test.dart`: every `Tip` carries a non-empty message, and
  every icon-only control a tooltip. `app/test/design_rules_test.dart`: every
  literal is on `tokens.dart`'s scale (`Space.s6`, `Space.s8`,
  `Layout.narrow`, ...).
- `app/test/client/preference_store_io_test.dart` (`IoPreferenceStore`
  round-trips a key) and `app/test/client/transport_web_test.dart` (the
  `@TestOn('browser')` pattern for a `_web.dart` seam test).

## Global constraints

- `model/floor_seen_model.dart` is pure: `package:flutter/foundation.dart` only
  (`ChangeNotifier`, `immutable`), no widgets, no `dart:io`, no browser API
  (`app/test/boundary_test.dart`).
- Browser APIs stay in `client/seen_watch_web.dart`, IO in
  `client/seen_watch_io.dart`, the conditional import in
  `client/seen_watch.dart` — the shape `preference_store.dart` has. `ui/` reads
  `model/`'s `FloorSeenModel` and `MovedMark` and never imports `client/`.
- Every literal in `ui/` is on `tokens.dart`'s scale (`Space.s6`, `Space.s8`);
  `Pill(..., mono: true, tooltip: ...)` is the pill's one spelling.
- Silent failure on storage faults: a refused read is nothing stored, a refused
  write keeps the in-memory map; a malformed entry is dropped per entry. No
  error is ever surfaced.
- No test reads the developer's storage or a real `localStorage`; tests inject
  the `read`/`write` closures (or `FloorSeenModel`'s map) and use
  `test/support/seen.dart`'s fakes.

## Review focus

- An item whose fingerprint changed while the person was away draws
  `Moved · 3m ago` with the change words (`Stage: Implement → Checks`,
  `Needs you: decision`, `PR: new commit`, `Checks: failed`) in its tooltip;
  an unseen item draws nothing; a change that arrived while the row was on
  screen draws nothing.
- Opening an item (a row's tap, or a work-item search result) clears its pill;
  the stamp advances silently on the next look.
- Two tabs share the one `floor.seen` map: a stamp merges rather than clobbers,
  and a `storage` event refreshes the stamps without clearing a latched pill.
- A hidden document ends the look; returning starts a new one, so anything that
  changed in between marks.
- `FloorScreen(seen: null)` (standalone tests, gallery) draws no pills; the
  boundary, tooltip and design-rule enforcement tests pass.

## Contracts

```dart
// app/lib/src/model/floor_seen_model.dart

/// One item's tracked state, canonical: whether two reads differ is
/// `snapshotOf(a) != snapshotOf(b)`, and the same record words the change.
String snapshotOf(FloorOrderSummary order);

/// The sentences for a change between two snapshots:
/// "Stage: Implement → Checks", "Needs you: decision", "PR: new commit",
/// "Checks: failed".
List<String> describeMoved(String before, String after);

@immutable
class MovedMark {
  const MovedMark({required this.label, required this.tooltip});
  final String label;
  final String tooltip;
}

/// What the person last saw of each item, kept under the store key
/// `floor.seen` as one JSON map: `jsonEncode([host, itemId])` →
/// `{"s": snapshot, "at": updatedAt}`.
class FloorSeenModel extends ChangeNotifier {
  FloorSeenModel({
    String? Function(String key)? read,
    void Function(String key, String value)? write,
    DateTime Function()? now,
  });

  bool get foreground;
  void setForeground(bool value);
  MovedMark? movedFor(String host, String itemId);
  void beginLook(List<FloorOrderSummary> orders);
  void witness(List<FloorOrderSummary> orders);
  void endLook();
  void markSeen(String host, String itemId);
  void reread();
}
```

```dart
// app/lib/src/client/seen_watch.dart (conditional imports like preference_store.dart)

abstract interface class SeenWatch {
  bool get foreground;
  set storeChanged(VoidCallback? on);
  set foregroundChanged(VoidCallback? on);
  void dispose();
}

SeenWatch openSeenWatch(String key);
```

```dart
// app/lib/src/ui/floor/floor_list.dart
class FloorList extends StatelessWidget {
  const FloorList({
    // existing parameters stay as they are; this is added.
    this.moved,
  });
  final MovedMark? Function(FloorListRow row)? moved;
}

// app/lib/src/ui/floor/floor_screen.dart
class FloorScreen extends StatefulWidget {
  // existing constructor parameters stay as they are; this is added.
  final FloorSeenModel? seen;
}

// app/lib/src/ui/shell/shell.dart
class Studio extends StatefulWidget {
  // existing constructor parameters stay as they are; this is added.
  final FloorSeenModel? seen;
}
```

```dart
// app/test/support/seen.dart

/// A clock a test moves: pass `clock.call` as the model's `now`.
class FakeClock {
  FakeClock(this.now);
  DateTime now;
  DateTime call() => now;
}

/// A watch a test drives: flips `foreground` and fires the two callbacks.
class FakeSeenWatch implements SeenWatch {
  @override
  bool foreground = true;
  @override
  set storeChanged(VoidCallback? on) {}
  @override
  set foregroundChanged(VoidCallback? on) {}
  @override
  void dispose() {}
  void store() => storeChanged?.call();
  void behind() {
    foreground = false;
    foregroundChanged?.call();
  }
  void front() {
    foreground = true;
    foregroundChanged?.call();
  }
}
```

Task 1 — `FloorSeenModel`, its fingerprint and its look rules

**Files** — `app/lib/src/model/floor_seen_model.dart` (new),
`app/test/model/floor_seen_model_test.dart` (new),
`app/test/support/seen.dart` (new).

- [ ] Write `test/model/floor_seen_model_test.dart` first. A fixture helper
  builds a `FloorOrderSummary` from a `FactoryItem.fromJson` map (as
  `test/support/screens.dart` builds fixtures) and lets one field at a time
  change. Cases:
  - `snapshotOf` — one case per input, each changing that field alone and
    asserting the snapshot differs: `stage`, `status`, `item.state`,
    `item.decision` (kind and id), `item.pRs` (`headSHA`, `state`, `draft`,
    `mergeable`), `item.rounds` count and the last round's `ci` (`headSHA`,
    a check's `status` and `conclusion`), `summaryLabel`, `progressLabel`,
    `held`, `handover`, `hold`, `workerAsk`, `placedHost`, `unreachableSince`,
    `hostLoss`, `priority`, `item.updatedAt`; and one asserting two equal
    orders snapshot equal.
  - `describeMoved` — `Stage: Implement → Checks`, `Needs you: decision`,
    `PR: new commit`, `Checks: failed`, and several sentences for a change in
    two inputs at once; an identical pair gives an empty list.
  - the look rules with a `Map<String, String>` store and `FakeClock`:
    first look stamps silently (no mark); a change away latches `Moved · <age>
    ago` whose tooltip holds the sentence and whose age is the new
    `updatedAt`'s `relativeAge` against `clock.now`; a change while looking
    stamps without marking; `markSeen(host, id)` clears a latched mark and
    stamps; `beginLook` twice with the same state does not mark; an unseen
    item is stamped silently; a change with `foreground` false (after
    `setForeground(false)`) does not stamp; `endLook` then `beginLook`
    compares again.
  - persistence: the map is read from and written to `floor.seen` as JSON;
    `reread()` reloads the map and leaves a latched mark alone; an entry whose
    `at` is older than 30 days is dropped on read; a malformed whole value
    reads as no stamps; a bad entry among good ones drops only the bad one; a
    bad `at` drops its entry; an `at` in the future reads `Moved · now`;
    a `write` that throws leaves the in-memory map working; two models over one
    map converge (merge-on-write: each stamp re-reads, merges its one entry
    and writes the whole map back).
- [ ] Write `app/lib/src/model/floor_seen_model.dart` to make them pass.
  - `snapshotOf`: `jsonEncode` of a fixed-key map holding the inputs listed
    above (canonical, so equality is string equality); `describeMoved` parses
    both maps and compares field by field, returning the sentences in a fixed
    order (stage, needs you, state, PR, checks, round, held/handover,
    reachability).
  - `FloorSeenModel`: one `_stamps` map (key `jsonEncode([host, id])` →
    `_Stamp(snapshot, at)`), one `_marks` map (key → `MovedMark`), one
    `_latest` map (key → the order from the last look/witness). `read`/`write`
    are the PreferenceStore closures; the store key is the constant
    `'floor.seen'`.
  - `beginLook(orders)`: with `foreground` false do nothing. For each order:
    `final now = snapshotOf(order)`; the stored stamp, when present and
    different, latches `MovedMark(label: _label(updatedAt, now()), tooltip:
    describeMoved(old.snapshot, current).join('\n'))`; then stamp current
    (`s: current, at: order.item.updatedAt`) and remember it in `_latest`.
    Then write the merged map. A new mark notifies; a look with no change does
    not (or notifies only when something visible changed).
  - `witness(orders)`: with `foreground` false do nothing. Stamp each order's
    current snapshot silently (no latch) and write the merged map; clear any
    mark whose item is now current. Never latch.
  - `endLook()`: forget `_latest` (the look is over); marks stay latched.
  - `markSeen(host, id)`: clear the key's mark; when `_latest` holds the
    order, stamp its current snapshot and `updatedAt` and write the merged
    map; notify when the mark was present.
  - `setForeground(value)`: set it; when false, call `endLook()`.
  - `reread()`: re-read `read`'s map (pruning), merge the in-memory latched
    marks' keys' existence untouched — do not clear marks, do not re-latch —
    and notify.
  - Writes merge: `_flush()` re-reads the stored map through `read`, overlays
    every entry this model changed since the last read, and calls `write` with
    the whole map (`jsonEncode`); a `write` that throws is swallowed.
  - The label: `final age = relativeAge(at, now()); return age == 'now' ?
    'Moved · now' : 'Moved · $age ago';`.
- [ ] `app/test/support/seen.dart`: `FakeClock` and `FakeSeenWatch` as
  Contracts declares.
- **Verify** `cd app && flutter test test/model/floor_seen_model_test.dart test/boundary_test.dart`

## Task 2 — `SeenWatch`, the client seam for cross-tab and visibility

**Files** — `app/lib/src/client/seen_watch.dart` (new),
`app/lib/src/client/seen_watch_web.dart` (new),
`app/lib/src/client/seen_watch_io.dart` (new),
`app/lib/src/client/seen_watch_stub.dart` (new),
`app/test/client/seen_watch_web_test.dart` (new, `@TestOn('browser')`),
`app/test/client/seen_watch_io_test.dart` (new).

- [ ] `seen_watch.dart`: shape it from `preference_store.dart`. A conditional
  import of `seen_watch_stub.dart`, `if (dart.library.js_interop)
  'seen_watch_web.dart'`, `if (dart.library.io) 'seen_watch_io.dart'`; the
  `SeenWatch` interface as Contracts declares it (import `package:flutter/
  foundation.dart show VoidCallback`); and `SeenWatch openSeenWatch(String key)
  => impl.openSeenWatch(key);`.
- [ ] `seen_watch_web.dart`: `import 'package:web/web.dart' as web;`. Keep the
  key `'marshal:studio:$key'` (the same prefix `preference_store_web.dart`
  uses). `foreground` is `web.document.visibilityState != 'hidden'`. On the
  first non-null callback assignment attach a `web.window.addEventListener(
  'storage', ...)` that calls `onStoreChanged` only when `(event as web.
  StorageEvent).key == keyName`, and a `web.document.addEventListener(
  'visibilitychange', ...)` that calls `onForegroundChanged`. `dispose()`
  removes both listeners and nulls the callbacks. Wrap listener registration so
  a browser that refuses it keeps a foreground watch with no events (the
  store's own `try/catch` contract).
- [ ] `seen_watch_io.dart` and `seen_watch_stub.dart`: `foreground` is always
  `true`; `storeChanged` and `foregroundChanged` accept and drop their
  callbacks; `dispose()` is empty. (A desktop has one window; a test build has
  no events.)
- [ ] `test/client/seen_watch_io_test.dart`: the io and stub watches report
  `foreground` true and accept and drop callbacks.
- [ ] `test/client/seen_watch_web_test.dart` (`@TestOn('browser')`, the shape
  `transport_web_test.dart` uses): open `openSeenWatch('floor.seen')`; set
  `storeChanged`; dispatch a `StorageEvent` on the window with another key
  (`marshal:studio:appearance`) and assert the callback did not fire; dispatch
  one with `marshal:studio:floor.seen` and assert it fired once; assert
  `foreground` is true while the page is visible; `dispose()` leaves no
  callback firing. (The `visibilitychange` handler is two lines reading
  `web.document.visibilityState != 'hidden'`; the model's `setForeground`
  tests cover the hidden case.)
- **Verify** `cd app && flutter test test/client/seen_watch_io_test.dart test/boundary_test.dart` and, where Chrome is installed,
  `cd app && flutter test --platform chrome test/client/seen_watch_web_test.dart`

## Task 3 — The Floor row draws `Moved · 3m ago`

**Files** — `app/lib/src/ui/floor/floor_list.dart`,
`app/test/ui/floor/floor_list_test.dart`.

- [ ] `floor_list.dart`: import `../../model/floor_seen_model.dart` (for
  `MovedMark`); add `this.moved` and `final MovedMark? Function(FloorListRow
  row)? moved;` to `FloorList` as Contracts declares.
- [ ] `_narrowRow` (line 433 — the narrow card): read `final mark =
  moved?.call(row);` at the top; after the title block (after both the title
  row and the `if (showStatusWord) ... _titleLine(...)` line, before `if
  (secondary.isNotEmpty)`) insert:
  `if (mark != null) ...[const SizedBox(height: Space.s6), Align(alignment:
  Alignment.centerLeft, child: Pill(mark.label, mono: true, tooltip:
  mark.tooltip))],`.
- [ ] `_wideRow` (line 312 — the wide and medium line): in the title column,
  after `_titleLine(context, row, title, maxLines: 1)` and before `if
  (secondary.isNotEmpty) Text(...)`, insert the same `if (mark != null) ...[
  const SizedBox(height: Space.s6), Align(alignment: Alignment.centerLeft,
  child: Pill(mark.label, mono: true, tooltip: mark.tooltip))],`.
- [ ] `test/ui/floor/floor_list_test.dart`: add cases — a row whose `moved`
  returns a mark draws `Moved · 3m ago` (and its tooltip) in the narrow card
  (390 wide) and in the wide line (1200 wide); a row whose `moved` returns
  null draws no `Moved` pill; `moved` absent draws no pill; a row with a mark
  at 390 still fits the action button (no overflow). Keep every existing case
  (the `FloorList` fixtures just pass no `moved`, so they are unchanged).
- **Verify** `cd app && flutter test test/ui/floor/floor_list_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Task 4 — `FloorScreen`: the look, the mark and `_selectOrder`

**Files** — `app/lib/src/ui/floor/floor_screen.dart`,
`app/test/ui/floor/floor_moved_test.dart` (new),
`app/test/support/seen.dart`.

- [ ] `FloorScreen` (line 21): add `this.seen` and `final FloorSeenModel?
  seen;` as Contracts declares. It is nullable: null draws no marks (the
  gallery and the standalone Floor tests).
- [ ] `_FloorScreenState` (269): add `bool _looking = false;` and `bool
  _lookQueued = false;`.
  - `initState` (394): after `super.initState();` add
    `widget.seen?.addListener(_onSeen);`.
  - `didUpdateWidget` (485): when `oldWidget.seen != widget.seen`, remove the
    old listener and add the new one; when `!identical(oldWidget.model,
    widget.model)`, call `_scheduleLook()`.
  - `dispose` (535): `widget.seen?.removeListener(_onSeen);` and, while
    `_looking`, call `widget.seen?.endLook()`; then `super.dispose()`.
  - `_onSeen()`: if `!mounted || widget.seen == null` return; when
    `!seen.foreground && _looking` call `seen.endLook()` and set
    `_looking = false`; call `setState(() {})` (the marks it draws changed);
    when `seen.foreground`, call `_scheduleLook()`.
  - `_scheduleLook()`: return when `_lookQueued` or `widget.seen == null` or
    `!widget.seen!.foreground`; set `_lookQueued = true`; add a post-frame
    callback (`SchedulerBinding.instance.addPostFrameCallback`) that clears the
    flag and, when still mounted and foreground, calls `seen.witness(widget
    .model.allOrders)` when `_looking`, else sets `_looking = true` and calls
    `seen.beginLook(widget.model.allOrders)`; call `SchedulerBinding.instance
    .ensureVisualUpdate()`. Call `_scheduleLook()` at the top of `build` (the
    flag coalesces several rebuilds into one look step).
  - `_floorList` (1380): in the `FloorList(` construction (1392) add `moved:
    widget.seen == null ? null : (row) => widget.seen!.movedFor(row.order
    .host, row.order.item.id),`.
  - `_selectOrder` (1623): make `widget.seen?.markSeen(order.host, order
    .item.id);` its first line — the one tap path both a row and a
    work-item search result (through `_showFloorItem`) reach, so opening
    always stamps and clears.
- [ ] `test/ui/floor/floor_moved_test.dart` (new): build a `FloorScreen` with
  a seeded `FloorSeenModel` (a `Map<String, String>` store, `FakeClock`) and
  the fixture's `_floorModel`-like model (import `seen.dart`; build the orders
  locally or through `test/support/screens.dart`). Cases:
  - a row whose item changed while away draws `Moved · 3m ago` and its
    tooltip holds the change sentence (`Stage: Implement → Checks`);
  - an item never seen draws no `Moved` pill;
  - a change that arrives while the row is on screen draws no pill (a witness
    rebuild stamps without marking);
  - tapping the row to open it clears the pill;
  - `seen.setForeground(false)` then a change marks nothing, and
    `seen.setForeground(true)` followed by a rebuild marks it;
  - `FloorScreen(seen: null)` draws no pill and does not throw.
- **Verify** `cd app && flutter test test/ui/floor/floor_moved_test.dart test/ui/floor/floor_list_test.dart`

## Task 5 — The composition root hands `seen` to the Floor

**Files** — `app/lib/main.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/support/screens.dart`, `app/test/ui/composition_root_test.dart`.

- [ ] `main.dart`: import `src/client/seen_watch.dart` and
  `src/model/floor_seen_model.dart`. After `final preferenceStore = await
  openPreferenceStore();` (line 147) add:
  ```dart
  final seenWatch = openSeenWatch('floor.seen');
  final seen = FloorSeenModel(
    read: preferenceStore?.read,
    write: preferenceStore?.write,
  );
  seenWatch
    ..storeChanged = seen.reread
    ..foregroundChanged = () => seen.setForeground(seenWatch.foreground);
  seen.setForeground(seenWatch.foreground);
  ```
  and pass `seen: seen` in the `Studio(` construction (line 365).
- [ ] `shell.dart` `Studio` (999): add `this.seen` and `final FloorSeenModel?
  seen;` (importing `../../model/floor_seen_model.dart`); in `_StudioState`'s
  `floor()` closure, at `FloorScreen(` (4119), add `seen: widget.seen,`.
- [ ] `test/support/screens.dart`: `_floorWith` (9958) gains `FloorSeenModel?
  seen` and passes `seen: seen` to `FloorScreen(`; every other `FloorScreen(` in
  the file keeps `seen: null`.
- [ ] `test/ui/composition_root_test.dart`: add one case that builds `Studio`
  with a preference store whose `floor.seen` holds a stamp and asserts the Floor
  place's `FloorScreen` receives that `FloorSeenModel` (a `seen` that is not
  null, with the stamp's host and id in its map).
- **Verify** `cd app && flutter test test/ui/composition_root_test.dart test/ui/floor/floor_screen_test.dart test/ui/floor/floor_moved_test.dart`

## Final verification

- [ ] `cd app && dart format --output=none --set-exit-if-changed lib test`
  passes (format the files you touched with `dart format lib test` first).
- [ ] `cd app && flutter test test/model/floor_seen_model_test.dart test/client/seen_watch_io_test.dart test/ui/floor/floor_list_test.dart test/ui/floor/floor_moved_test.dart test/kit/order_card_test.dart test/design_rules_test.dart test/tooltips_test.dart test/gallery_test.dart test/boundary_test.dart` (drop `order_card_test.dart` if the file is not in your base: `OrderCard` is not in the kit on `main`).
- [ ] `cd app && flutter test` passes (the whole Studio suite; the factory
  runs on Linux, where the goldens are compared).
- [ ] Re-read the spec's delivery B (§B.1–B.10) and confirm every decision is
  met — specifically: a pill on the Floor's work-item row under the title, above
  the stage strip (`Segments`); the pill's age is the new `updatedAt`'s
  `relativeAge`; opening clears it; a marker never draws for a change seen on
  screen; storage faults stay silent; `floor.seen` is one JSON map under
  `marshal:studio:` with merge-on-write and a 30-day prune.

