# Floor attention 5: the Timeline view, and the assembly line's retirement

Factory: `key: floor-attention-5`, `needs: [floor-attention-4]` and factory legibility 3 (`33639c135f5231c806a3f69c74bad5e8`) and 5 (`53a6e6df275c43831634435aea108a95`),
`notAlongside: []`.

**Spec:** [floor-attention.md](../floor-attention.md), decisions D7, D8, D9
(lost in 12h) and D10's stacked timeline.
**Authored against:** `main` at `a734260d`.
**Runs after:** plan 4, which adds the item view's timeline section, and
plan 1's route.

## Goal

The Floor's Timeline tab shows every item's last 2 hours, 12 hours or 3 days
as `TimeTrack` rows grouped by programme, from the bridge's timeline route:

- the item view's "Last 12 hours" fills from the same reads;
- the health line's "Lost in 12h" becomes real;
- `PipelineBay` and `OrderCard` leave the kit, since nothing draws them any
  more.

## Non-goals

- Any Go change. The route is plan 1's.
- Panning or pinch-zoom. The range control is the only zoom (D8).
- A timeline across hosts with different clocks. Each item's spans are drawn
  in the viewer's local time, as the bridge's UTC times converted.

## Assumptions

- Plan 1 serves `GET /api/factory/items/{id}/timeline?since=`, returning
  `FactoryTimeline` with `spans` and `totals`. The Dart types are generated
  into `contract.g.dart`.
- `BridgeClient` (`app/lib/src/client/bridge_client.dart`) reads factory
  routes as `factoryStatuses()` and `factoryItem(id)` do. The store
  (`app/lib/src/model/factory_store.dart`) keeps per-host maps and serves them
  through getters such as `statusOf(host, id)`.
- Plan 2's `TimeTrack` and `TimeSpanData` are in the kit.
- Plan 3's `FloorList` has a disabled Timeline tab and "Timeline →" button,
  and `floorHealthLine` leaves out "lost in 12h" until timelines are read.
- `PipelineBay` and `OrderCard` are used only by `floor_screen.dart` and the
  gallery once plan 3 is merged. Re-check with a search before deleting.

## Contracts

In `app/lib/src/client/bridge_client.dart`:

```dart
/// GET /api/factory/items/{id}/timeline?since=…
Future<FactoryTimeline> factoryTimeline(String id, {DateTime? since});
```

In `app/lib/src/model/factory_store.dart`:

```dart
/// The item's last-read timeline, or null when none has been read.
FactoryTimeline? timelineOf(String host, String id);

/// Reads the timelines of [ids] on [host] for [since], at most four at a
/// time, keeping each until its next read.
Future<void> readTimelines(String host, Iterable<String> ids, DateTime since);
```

In `app/lib/src/model/floor_timeline_model.dart` (new):

```dart
enum FloorRange { twoHours, twelveHours, threeDays }

@immutable
class FloorTimelineRow {
  const FloorTimelineRow({required this.order, required this.spans});
  final FloorOrderSummary order;
  final List<TimeSpanData> spans;
}

List<(String programme, List<FloorTimelineRow> rows)> floorTimelineRows(
  List<FloorOrderSummary> orders,
  FactoryTimeline? Function(String host, String id) timelineOf,
  FloorRange range,
  DateTime now,
  void Function(String host, String id) open,
);

/// "Waiting on you, 04:42 to now, 8h 23m".
String spanLabel(FactoryTimelineSpan span, DateTime now);

const floorRangePreference = 'floor.range';
```

## Task 1: Reading timelines

**Goal:** the client reads an item's timeline, and the store keeps and
refreshes them.

**Files:**
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/test/client/bridge_client_test.dart` (or the factory client test file
  that covers `factoryStatuses`)
- `app/test/model/factory_store_test.dart`

**Steps:**
1. Add `factoryTimeline(id, since:)`. It percent-encodes the id and sends
   `since` as RFC 3339 UTC.
   - A 404 throws the same not-found error `factoryItem` throws.
   - A daemon without the route (also 404, with no item error body) answers
     an empty timeline, so an older host is not an error.
2. Add `timelineOf` and `readTimelines` to the store.
   - Reads run at most four at once.
   - A failed read keeps the last good timeline and marks it stale, the way
     the statuses are kept.
   - The store notifies once when a batch finishes, not once per item.
3. Timelines refresh on the store's existing poll only while something shows
   them: the Timeline view, or an open item view. Never for every item on
   every poll.
4. A refresh asks only for what can still change (D8). Keep the closed spans
   already read. Ask again with `since` set to the start of the earliest span
   that was open in the last read, or to the last read's `until` when none
   was open. Merge the answer over the kept spans, replacing any span with
   the same start and kind. The totals are recomputed from the merged spans,
   clipped to the range.

**Tests:**
- `a timeline is read with an encoded id and a UTC since`.
- `a host without the route gives an empty timeline`.
- `a failed read keeps the last timeline as stale`.
- `reads run four at a time`.
- `a refresh asks only from the earliest open span, and keeps closed ones`.

**Verify:** `cd app && flutter test test/client test/model/factory_store_test.dart`
passes.

## Task 2: The timeline model

**Goal:** `floorTimelineRows` turns orders and timelines into labelled
`TimeSpanData` rows, grouped by programme.

**Files:**
- `app/lib/src/model/floor_timeline_model.dart` (new)
- `app/test/model/floor_timeline_model_test.dart` (new)

**Steps:**
1. Map each contract span kind to `TimeSpanKind` one-to-one. A merged item
   adds a `merged` span at its merge time.
2. `spanLabel` is "<kind words>, <start HH:mm> to <end HH:mm or now>,
   <duration>". The kind words are:
   - Working, Reviewing and Checks for those kinds;
   - "Waiting on you" for person;
   - "Lost: the factory could not tell what happened" for lost;
   - Queued.
3. Programmes are named, and ordered, as in plan 3's Programme grouping.
   Within one, rows follow the Waiting on order.
4. Items with no timeline read yet get a row with no spans. The row still
   shows, so the list does not jump when reads arrive.
5. `since` for a range is `now` minus 2 hours, 12 hours or 3 days.

**Tests:**
- `span kinds map one to one`.
- `a label reads as a sentence with times and duration`.
- `rows group by programme in the list's order`.
- `an unread item has an empty row`.

**Verify:** `cd app && flutter test test/model/floor_timeline_model_test.dart`
passes.

Parallel-safe with: Task 1.

## Task 3: The Timeline view, the item timeline and lost in 12h

**Goal:** the Timeline tab and button work, the item view shows its last 12
hours, and the health line shows lost time.

**Files:**
- `app/lib/src/ui/floor/floor_timeline.dart` (new)
- `app/lib/src/ui/floor/floor_list.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/model/floor_list_model.dart` (`floorHealthLine`)
- `app/test/ui/floor/floor_timeline_test.dart` (new)
- `app/test/support/screens.dart`

**Steps:**
1. `FloorTimeline` draws:
   - a range control (2 h · 12 h · 3 d), kept under `floorRangePreference`;
   - an axis line with the start, the middle and "now";
   - one section per programme, each with its `Label`.
2. **Rows at and above `Layout.narrow`:** the title, fixed-width and
   ellipsised with a `Tip`, at the left of a `TimeTrack`.
3. **Rows below `Layout.narrow`:** the title on its own line (a 44-tall tap
   target that opens the item), then a full-width `TimeTrack` under it. There
   is no horizontal scroll.
4. Tapping a span shows its tip (plan 2). Tapping a title opens the item
   (plan 4).
5. Enable the Timeline tab and the health line's "Timeline →". Opening the
   view calls `readTimelines` for the shown items and range.
6. When the item view opens, read that item's 12-hour timeline. Pass it into
   `FloorItemView.timeline`.
7. `floorHealthLine.lostRecent` sums `lost` totals over the timelines the
   store holds for the last 12 hours. It is shown only when every owned
   item's timeline has been read; otherwise it is left out, as before.
8. Every state of the view uses `StateMessage`:
   - loading: the first read;
   - empty: no items;
   - stale: a failed refresh;
   - error;
   - unavailable: an older host, said in words.
9. Register `floor · timeline` and `floor · timeline (narrow)` in
   `screens.dart`. Use fixtures with the 2026-12-12 shapes: a lost span that
   is several hours long, and a person span still open.

**Tests:**
- `the timeline tab draws a track per item`.
- `the range is remembered`.
- `on a phone the title sits above a full-width track`.
- `a span tap shows its words`.
- `lost in 12h appears once every timeline is read`.
- The enforcement suite passes with the new fixtures.

**Verify:** `cd app && flutter test test/ui/floor test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart`
passes.

## Task 4: Retire the assembly line from the kit

**Goal:** `PipelineBay` and `OrderCard` are gone from the kit, the gallery,
the goldens and the design system, because nothing draws them.

**Files:**
- `app/lib/src/ui/kit/pipeline_bay.dart`, `order_card.dart` (deleted)
- `app/lib/src/ui/kit/kit.dart`
- `app/test/kit/pipeline_bay_test.dart`, `order_card_test.dart` (deleted)
- `app/lib/src/ui/gallery/gallery.dart` and the goldens (regenerated on
  Linux)
- `docs/studio-flutter/design-system.md`

**Steps:**
1. Search `lib/` for both names. If anything other than the gallery still
   uses one, stop and report it rather than deleting.
2. Delete them, their tests and their gallery sections. Remove their §5 rows
   and §10 entries, and add a one-line note in §10 that the attention list
   replaced them (floor-attention D1).
3. If `FloorDag` and `FloorOrderSummary.dag` are now unused, remove them too,
   with their tests.

**Verify:** `cd app && flutter analyze` is clean. `flutter test` passes on
Linux, goldens included.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test`
  prints nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux.
- Against a daemon built with plans 1–5, at 1440 and at 390:
  - the Timeline tab draws each item's spans;
  - an item that waited on a person shows a hatched span ending at its
    answer;
  - "Lost in 12h" matches the sum of the lost totals the route returns.

**Needs a Mac:** nothing.
