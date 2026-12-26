# Work is one list — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `work-one-list`
**Needs** `studio-tips-everywhere` (which needs `work-item-outline`): both change the same rows.
**Base commit:** `main` at `b0e13da9c41a21d1447c27f3862156a452a254ad`, with both merged. Re-find each anchor.
**Skill:** `marshal-writing-plans`

## Goal

Work is one list with the queue and the lanes in it, and one *Factory view* page. The grouping tabs, the
Items/Timeline/Queue switch and the queue's five tabs are gone (spec N1–N11).

## Non-goals

Any daemon, wire or contract change; the terminal's fleet screen; the item page beyond its Checks fact; what a worker
reports as left for a person; new priority or ranking rules.

## Assumptions (verified at the base)

- Read `docs/studio-flutter/design-system.md` first: §5, §8, §9, "Navigation", "A list beside its page", §10, §11.
- `app/lib/src/ui/floor/floor_screen.dart` builds Work: `_column` (wide), `_phone`, and a full-page layout for the
  Timeline and the queue. `enum FloorView { list, timeline, queue }` is there; `_columnOn` is true for the list only.
- `_selectOrder` already returns to the list when an item is chosen in another view of a wide window.
- `FloorModel` (`app/lib/src/model/floor_model.dart`) has all the queue data: `queue` (`FloorQueueRow`, rank order),
  `queueNext` (`FloorQueueNextRow`, the daemon's claim order; null from an old daemon), `queueBlocked`
  (`FloorQueueBlocked` with `waitsOn`), `lanes`, `hostRacks`, `queueNodes`, `queueEdges`, `queueIsolated`, `rack`,
  `rackSummary`, `queueHost`. The queue is **one host's**: items of other hosts have no place in it.
- `floorListGroups` builds rows and `floorColumnGroups` re-cuts them. `floorTimelineRows` uses
  `FloorGrouping.programme`, so that value stays; `stage` has no other user than the list.
- `resolvedFloorFolded` (phone) folds *Queued* by default; `floorColumnFolded` (wide) does not.
- `RankedList` is also used by `app/lib/src/ui/project/backlog_tab.dart`, `BarFilter` by `now_list.dart`, `PhoneFilters`
  by `now_phone.dart`, and `PageViews` by the gallery. All stay in the kit.
- `RackSlot` has `host`, `itemId`, `route`, `activityAt`; a `FloorLaneSlot` has `host`, `itemID`, `step`, `heldFor`. A
  worker holds a lane when both the host and the item match.
- `_workersGroup` counts filled lanes and running workers together, so its "N running" is too high.
- `Btn` has `selected`. `PriorityPickerMenu` builds its tier choices inside its `build`.
- `app/lib/src/ui/shell/shell.dart` `_workViewOf` and `_writeWorkView` turn `?view=` into a `FloorView` and back.

## Contracts

`app/lib/src/model/floor_list_model.dart`:

```dart
/// How a list of items is cut into groups. Work's list is always [waitingOn];
/// the timeline is grouped by [programme].
enum FloorGrouping { waitingOn, programme }

/// Where a queued row stands in the queue of the host that runs it.
@immutable
class FloorQueuePlace {
  const FloorQueuePlace({
    this.number,
    required this.tier,
    this.waitsOn = const [],
  });

  /// Its place among the items that can start, from 1, in the daemon's own
  /// order. Null for one that waits for something else, and for every row when
  /// the daemon reports no order.
  final int? number;

  /// The tier *Move to top* and *Move to bottom* stay in.
  final FactoryPriority tier;

  /// The items it waits for, each of which its menu can open.
  final List<FloorQueueWaitOn> waitsOn;
}

/// Items submitted together, two or more, as a filter and a row's tag.
@immutable
class FloorSet {
  const FloorSet({
    required this.host,
    required this.id,
    required this.title,
    required this.size,
    required this.open,
  });

  final String host;
  final String id;
  final String title;

  /// How many were submitted, and how many of them are still open.
  final int size;
  final int open;

  /// "1 of 2 still open".
  String get words => '$open of $size still open';
}

/// The sets with an open item among [orders], by title.
List<FloorSet> floorSetsOf(List<FloorOrderSummary> orders);

/// [groups] with the Queued group in the order it will run: the rows of
/// [FloorModel.queueNext] first, numbered, then the rest in rank order, then
/// rows the queue does not hold (another host's). Every other group is
/// returned as it is.
List<FloorListGroup> floorGroupsInRunOrder(
  List<FloorListGroup> groups,
  FloorModel model,
);

/// [groups] with the rows of [set] alone; a group left empty is dropped.
List<FloorListGroup> floorGroupsOfSet(List<FloorListGroup> groups, FloorSet set);
```

`FloorListRow` gains `final FloorQueuePlace? queue;` and
`FloorListRow inQueue(FloorQueuePlace place, {String? nowLine})`.

`app/lib/src/ui/kit/rank_drag.dart`, exported from `kit.dart`:

```dart
/// The handle a ranked row is dragged by (design-system.md §5). [data] is what
/// the row it is dropped on is told; [title] is drawn under the pointer.
class RankGrip<T extends Object> extends StatelessWidget {
  const RankGrip({
    super.key,
    required this.data,
    required this.title,
    required this.tooltip,
  });

  final T data;
  final String title;
  final String tooltip;
}

/// A row that takes another's place when that one is dropped on it. It is
/// drawn with `selected` while an accepted row is over it.
class RankTarget<T extends Object> extends StatelessWidget {
  const RankTarget({
    super.key,
    required this.accepts,
    required this.onDrop,
    required this.child,
  });

  final bool Function(T data) accepts;
  final ValueChanged<T> onDrop;
  final Widget child;
}
```

`app/lib/src/ui/kit/work_row.dart`:

```dart
/// The set a row's item belongs to: a small outlined tag at the row's end.
@immutable
class RowSet {
  const RowSet(this.title, {required this.tooltip, this.onTap});

  final String title;
  final String tooltip;
  final VoidCallback? onTap;
}
```

`RowTail` gains `final RowSet? set;`. `WorkRow` gains `final int? number;` (drawn in the dot's place, `monoSmall`
`faint`) and `final Widget? grip;` (drawn before the age, `list` form only, while the row is hovered or focused).

`app/lib/src/ui/kit/worker_rack.dart`:

```dart
/// The lanes and workers of one host. [name] is null when there is one host,
/// and then no heading is drawn.
@immutable
class RackGroupData {
  const RackGroupData({
    this.name,
    this.facts = '',
    this.notes = const [],
    this.lost = false,
    required this.slots,
  });

  final String? name;

  /// "4 lanes · 3 held".
  final String facts;

  /// Whether it can be reached, and its capacity, in words.
  final List<String> notes;

  /// Draws the first note in `err`: the host cannot be reached.
  final bool lost;
  final List<RackSlotData> slots;
}
```

`WorkerRack.slots` becomes `final List<RackGroupData> groups;`. `RackSlotData` gains `final int? laneNumber;`: set on a
free or held lane **and** on the worker in one, so a lane is one row, never a chip and a card.

`app/lib/src/ui/floor/floor_screen.dart`:

```dart
/// Work's two pages: the list, and the factory as a whole.
enum FloorView { list, factory }
```

`app/lib/src/ui/floor/floor_factory_view.dart`:

```dart
/// The factory as a whole (work-one-list N7): the timeline, then what waits
/// for what. Each part has its own states.
class FloorFactoryView extends StatelessWidget {
  const FloorFactoryView({super.key, required this.timeline, required this.graph});

  final FloorTimeline timeline;
  final FloorGraph graph;
}
```

`FloorQueue` in `floor_queue.dart` is replaced by `FloorGraph` in `floor_graph.dart`: the present `_orderGraph` with its
state handling, and `model`, `state`, `stateDetail`, `staleAge`, `onRetry`, `onOpenOrder`, `chainItem`,
`onSelectChainItem`. `FloorQueueView` is deleted.

`app/lib/src/ui/factory/priority_control.dart`:

```dart
/// The four tiers as menu choices, the one in force selected. The picker and a
/// queued row's menu both use it.
List<MenuChoice> priorityChoices(
  PriorityInfo info,
  ValueChanged<FactoryPriority> onSelect, {
  String Function(FactoryPriority tier)? orderOf,
});
```

## Task 1: The model puts the queue in the list

**Goal:** rows carry their place in the queue, and sets can be listed and filtered (N3, N4).

**Files:** `app/lib/src/model/floor_list_model.dart`, `app/test/model/floor_run_order_test.dart` (new),
`app/test/model/floor_list_model_test.dart`, `app/test/model/floor_groups_cases_test.dart`.

**Steps**
1. Add the contract's types and functions. `floorGroupsInRunOrder` matches on `model.queueHost` **and** the item id.
2. Words: `nextPass` gives "Starts next". Otherwise number 1 gives "Starts next, when a lane frees" and later numbers
   keep "Waits for a free lane". A draft and an unnumbered row keep the line they have.
3. A `queueNext` item whose row is not in Queued (its next step waits while it is Running) is skipped, and the numbers
   stay 1, 2, 3 without a gap.
4. A set is an item's `submission` with `size` over 1, keyed by host and id. A blank title gives no set.
5. Remove `FloorGrouping.stage`, `_byStage`, the stage group keys and their folds, `floorGroupingPreference` and
   `floorGroupingOf`. Queued no longer folds by default on a phone.

**Tests**
- `the queued rows follow the claim order and are numbered from one`
- `a claimed item that is running leaves no gap in the numbers`
- `rows that wait for something else follow, unnumbered, in rank order`
- `another host's queued row is last and has no place`
- `a daemon with no claim order numbers nothing`
- `the first row says when a lane must free`
- `an item submitted alone is in no set`
- `a set counts what is still open`
- `filtering to a set drops the groups it empties`

**Verify:** `cd app && flutter test test/model && flutter analyze`

**Commit:** `Work one list 1: queued rows carry their place in the queue` · `Plan-step: 1`

## Task 2: The kit draws a number, a handle, a set and lanes

**Goal:** the pieces the list and Workers need, in the design system first (N3, N5, N6).

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/rank_drag.dart` (new), `kit.dart`,
`ranked_list.dart`, `work_row.dart`, `worker_rack.dart`, `app/lib/src/ui/tokens.dart`,
`app/lib/src/ui/gallery/gallery.dart`, `app/lib/src/ui/factory/priority_control.dart`, the kit tests and the goldens.

**Steps**
1. Move `RankedList`'s grip and drop target into `RankGrip` and `RankTarget`, and use them there. Its look and its tests
   do not change.
2. `WorkRow`: `number` replaces the dot, with `statusTip` as its tooltip; the row's `Semantics` says "number 1 in the
   queue". `grip` takes no width while hidden. A tag is outlined, `caption` `muted`, at most `Sizes.rowSet` (96, new)
   wide and cut with `CutText`. The tail's order is set, priority, moved. The tag has its own press and focus; pressing
   it does not open the row.
3. `WorkerRack`: a lane row is its number, the title in `bodyStrong`, the words in `small` `muted` and the age. A worker
   in a lane is that row with its progress and children lines under it. Lanes come in number order, then workers with no
   lane, then parked. A free lane is "Free". Delete `_LaneChip`.
4. Add `priorityChoices` and build the picker's menu from it.
5. Design system: the §5 rows of `WorkRow`, `WorkerRack` and `RankedList`, new rows for `RankGrip` and `RankTarget`, and
   the token. Add gallery cases: a numbered row, one with its handle shown, a row with a tag and a priority, and a rack
   with a busy, a held and a free lane. Regenerate the goldens on Linux.

**Tests**
- `a numbered row says its place and draws no dot`
- `the handle is drawn on hover and on focus, and takes no room otherwise`
- `pressing the tag does not open the row`
- `a long tag is cut and says itself in a tooltip`
- `dropping a row tells the target which one`
- `a row the target refuses is not dropped`
- `a lane with a worker is one row`
- `lanes come before workers with none`
- `a held lane says why it is held`
- `a second host has a heading and its notes`

**Verify:** `cd app && flutter test test/kit test/gallery_test.dart test/design_rules_test.dart test/contrast_test.dart`

**Commit:** `Work one list 2: rows with a number, a handle and a set; lanes as rows` · `Plan-step: 2`

## Task 3: The list is the queue

**Goal:** one list with no grouping, reordering in place, sets and lanes (N1–N6, N9).

**Files:** `app/lib/src/ui/floor/floor_list.dart`, `floor_screen.dart`, `app/lib/src/ui/places/work_place.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/shared/phone_filters_sheet.dart`,
`app/lib/src/ui/shared/work_row_parts.dart`, and the tests in `app/test/ui/floor/`.

**Steps**
1. Delete `FloorGroupingTabs`, `_groupingTabs`, `_groupingMenu`, `grouping`, `onGrouping`, `_programmeLines` and the
   shell's `_floorGrouping`. The sentence no longer names the party: its group does.
2. Pass the groups through `floorGroupsInRunOrder`, then, when a set is chosen, `floorGroupsOfSet`. The chosen set is the
   screen's state, kept while items are opened, and dropped when the set has no open item left.
3. Head: `ListHeader(title: '5 open')` counting every open item listed, and a filter `IconBtn` with the menu that
   `_filterMenu` builds, with the sets added first. The filter leaves the bar. `_filterChips` draws the line under the
   head, a set's chip with `FloorSet.words`.
4. A numbered row gets a `RankGrip`, and a `RankTarget` that accepts another numbered row of the **same tier**. Dropping
   above asks `onMoveQueueRow` with `before`, below with `after`, as `FloorQueue._moved` does now.
5. A row with a place adds to its menu, before what is there: `priorityChoices`, *Move up*, *Move down* (numbered rows,
   within the tier), *Move to top*, *Move to bottom*, and `Open <title>` for each `waitsOn`. The same choices join a phone
   row's `allActions`. The ones whose callback is null are left out.
6. Under the *Queued* heading, `FloorList.queueNotice`: "The work item was not moved: …", or "The run order could not be
   read" with *Try again* for a queue in error or unavailable. In the second case rows have no number and no handle.
7. Workers: build `RackGroupData` from `model.hostRacks`, or one unnamed group from `model.lanes`. A live worker whose
   host and item match a lane is that lane's row: the item's title, then its role and provider name, with the full model
   in the tooltip. Otherwise the lane says "Holds its lane, waiting for you" for an item that needs the person, or its
   step. The folded line is `model.rackSummary.line` on both widths.
8. `FloorHealthBar` says nothing for `running` and `waiting`, and no longer says that all lanes are busy.

**Tests**
- `the list has no grouping tabs and no view switch`
- `a saved grouping changes nothing`
- `dragging the second queued row onto the first asks to rank it before`
- `a row of another tier is not a target`
- `move up and move down rank a row without a pointer`
- `a row that waits opens what it waits for from its menu`
- `a refused move is said under Queued`
- `a failed queue read leaves the rows, with no numbers`
- `pressing a tag shows the set, and clearing it shows everything`
- `opening an item keeps the set filter`
- `the workers panel has one row for each lane`
- `a worker's row still opens its transcript and its subagents`
- `a running factory says nothing above the list`
- `a stuck factory says so`

**Verify:** `cd app && flutter test test/ui/floor test/ui/shell test/ui/places && flutter analyze`

**Commit:** `Work one list 3: the queue, the sets and the lanes are in the list` · `Plan-step: 3`

## Task 4: Factory view, and the phone

**Goal:** the timeline and the graph on one page, a phone with one list, and old links that work (N7, N8, N11).

**Files:** `app/lib/src/ui/floor/floor_factory_view.dart` (new), `floor_graph.dart` (new), `floor_queue.dart` (deleted),
`floor_timeline.dart`, `floor_screen.dart`, `app/lib/src/ui/places/work_place.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/model/place.dart`, and their tests.

**Steps**
1. `FloorFactoryView`: a scrolling page at the page's own insets. "Timeline" as a heading with its range control at the
   right, the timeline, then "What waits for what" and the graph. With nothing linked the graph says "Nothing waits for
   anything else." and lists no chips; otherwise "1 item is linked to nothing" keeps the chips behind it.
2. The bar's actions on Work: `Btn('Factory view', selected: …)`, then *Factory controls*. Below `Layout.medium` it is an
   `IconBtn` with the same words as its tooltip. On the page the path is `Work / Factory view`, and *Work* or the button
   goes back. Without the shell's bar the same choice is in the list head's menu. Remove `_pageViews`, `_viewTabs` and
   `_queueTabs`.
3. Move the timeline's reads (`includeClosed`, `_readFloorTimelines`, `_hideFloorTimelines`) from `FloorView.timeline` to
   `FloorView.factory`: they start when the page opens, a link included, and stop when it closes.
4. Phone: the title, "5 open · 1 needs you" with today's spend at its right, the filter line when there is one, then the
   list and Workers. `⋯` offers *Filter* (the filter sheet, with sets first), *Factory view* (pushed, with `PhoneBack` to
   Work) and *Factory controls*, a sheet of the present choices as `Rows`; it is left out when there are none.
5. Addresses: write `?view=factory`. Read `factory` and `timeline` as `FloorView.factory`, and `queue` or anything else as
   the list. Update the doc comment of `Place.workView`.

**Tests**
- `factory view shows the timeline and the graph and no tabs`
- `a failed timeline leaves the graph on screen`
- `opening an item from factory view shows it in the list`
- `the button and the path both lead back`
- `closing factory view stops the timeline reads`
- `an old timeline link opens factory view`
- `an old queue link opens the list`
- `a phone has a title, a list and no tabs`
- `the phone's menu opens the filter, the factory view and the controls`
- `holding a queued phone row offers its moves`

**Verify:** `cd app && flutter test test/ui/floor test/ui/shell test/ui/routing test/model/place_test.dart`

**Commit:** `Work one list 4: Factory view, a simpler phone, and old links` · `Plan-step: 4`

## Task 5: Honest checks, the fixtures and the documents

**Goal:** the Checks fact is true, and the screens and the design system describe what was built (N10).

**Files:** `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/work_item_screen.dart`,
`app/test/ui/factory/checks_fact_test.dart` (new), `app/test/support/screens.dart`,
`docs/studio-flutter/design-system.md`, `docs/work-one-list/feature-spec.md`.

**Steps**
1. Add `({String words, Status? tone}) checksFactOf(List<WorkItemCheck> checks)` to the model file and use it for both
   *Checks* properties: failed when one failed, ready when all passed, no tone otherwise. Running and pending checks are
   both counted as "running" in the words, and the count is left out when it is zero.
2. In `screens.dart` replace the `work · list ·` grouping cases and the `factory floor queue` cases with: queued rows
   numbered and blocked, a set filtered, the run order unread, a refused move, lanes busy, lanes held, lanes by host,
   Factory view in every state, and the phone's list and menu. Keep the large graph and the one-chain cases, on Factory
   view.
3. Rewrite "A list beside its page" and the phone list under "Navigation" in the design system, and remove the grouping,
   the view switch and the queue tabs wherever they are named. Commit the spec and its pictures with the work.
4. Search `app/` for `Waiting on`, `Programme`, `queue tab`, `showQueue`, `showTimeline` and remove what is left over.

**Tests**
- `checks still running are not green`
- `one failed check makes the fact red`
- `all passed is green and says no more`

**Verify:** `cd app && flutter test test/ui/factory test/states_test.dart test/tooltips_test.dart test/boundary_test.dart`

**Commit:** `Work one list 5: honest checks, fixtures and the design system` · `Plan-step: 5`

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=390,1440 UI_SHOTS_BRIGHTNESS=both scripts/ui-shots.sh 'work · shell' 'floor · factory view'
```

Compare the pictures with `docs/work-one-list/*.png` at both widths. The full app suite is long: leave
`overflow_test.dart` to CI when the time runs short, and say so.

## Integration note

Nothing in the daemon changes, so a new Studio works with an older daemon: without a claim order the queued rows have no
numbers. The preference `floor.grouping` stays in storage unread. `?view=timeline` links in old notifications keep
working.
