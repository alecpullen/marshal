# Floor attention 3: the attention list, its groupings and the health line

Factory: `key: floor-attention-3`, `needs: [floor-attention-1, floor-attention-2]`
and factory legibility 3 (`33639c135f5231c806a3f69c74bad5e8`) and 5 (`53a6e6df275c43831634435aea108a95`), `notAlongside: []`.

**Spec:** [floor-attention.md](../floor-attention.md), decisions D1, D3, D4,
D9 and D10's list rows.
**Authored against:** `main` at `a734260d`.
**Runs after:**
- Plan 1, for `waitingOn` and `waitingSince` in the contract.
- Plan 2, for tap tips.
- Factory legibility plans 3 and 5. They edit `floor_screen.dart`, legibility
  3 adds `nowOf` and the activity sentences, and legibility 5 adds
  `attentionLine` and the "work item" naming. This item needs both: it starts
  once both are ready, on a branch that holds their work.

## Goal

The Floor opens on a list of every work item, grouped by who has the next
move:

- each row says what the item waits on and for how long, and what it is doing
  now;
- two other groupings, Programme and Stage, are a control away;
- one health line, always shown, says whether the factory is running and how
  much time was lost.

Below `Layout.narrow` the rows become full-width cards that meet the touch
rules.

## Non-goals

- The item modal, pinning and `/floor?item=`. That is plan 4. In this plan a
  row opens the existing inspector, as an order card does today.
- The Timeline view. That is plan 5; its tab is added here but disabled.
- Removing `PipelineBay` or `OrderCard` from the kit. Plan 5 removes them once
  nothing on the Floor uses them.
- Any Go change.

## Assumptions

- `buildFloorModel` (`app/lib/src/model/floor_model.dart`) builds `FloorModel`
  from items, hosts, queue rows, health rows, worker agents and plan progress.
  `FloorOrderSummary` carries `host`, `item`, `code`, `projectName`, `stage`,
  `status`, `summaryLabel`, `summaryStatus` and `held`.
- `FactoryStore.statusOf(host, id)` (`app/lib/src/model/factory_store.dart`)
  answers the item's `FactoryItemStatus`, with plan 1's `waitingOn` and
  `waitingSince` once the contract is regenerated.
- `FloorScreen.build` (`app/lib/src/ui/floor/floor_screen.dart`) draws:
  - `_narrowStatusStrip` below `Layout.narrow`;
  - `_healthSection`;
  - `_bayLayout`, with a `PipelineBay` per stage of `OrderCard`s;
  - `_workerRack`;
  - the queue through `_queueSection` when `showQueue` is set.
- The shell builds the Floor at `shell.dart` around `buildFloorModel(` and
  keeps the selection in `_floorItemId`.
- Preferences are read and written through `PreferenceStore.read`/`write`
  (`app/lib/src/client/preference_store.dart`). `GeneralPreferences`
  (`app/lib/src/model/general_model.dart`) shows how a model keeps one.
- The kit has `Surface`, `Label`, `Segments`, `StageStrip`, `Dot`, `Btn`,
  `Tabs`, `Tip`, `StateMessage` and `Rows`.

## Contracts

In `app/lib/src/model/floor_list_model.dart` (new):

```dart
enum FloorGrouping { waitingOn, programme, stage }

enum FloorWaitGroup { you, working, checks, queued, merged }

@immutable
class FloorListRow {
  const FloorListRow({
    required this.order,
    required this.group,
    required this.forLabel,
    required this.nowLine,
    required this.programmeLine,
    this.action,
    this.since,
  });
  final FloorOrderSummary order;
  final FloorWaitGroup group;
  /// How long the item has waited on [group], e.g. "8h 23m", or a merge time.
  final String forLabel;
  final String nowLine;
  /// "<programme> · <n of m> · #<pr>", parts left out when unknown.
  final String programmeLine;
  /// The row's primary action, only for items waiting on you: "Answer",
  /// "Review plans", "Retry"…
  final String? action;
  final DateTime? since;
}

@immutable
class FloorListGroup {
  const FloorListGroup({
    required this.key,
    required this.title,
    required this.rows,
    this.blockerLine,
    this.progress = const [],
    this.mergedLine,
  });
  final String key;
  final String title;
  final List<FloorListRow> rows;
  /// For a programme: "Blocked on you: …", when it is.
  final String? blockerLine;
  /// For a programme: one entry per member, in order, for `Segments`.
  final List<ThreadStatus> progress;
  /// For a programme: "{merged} of {size} merged".
  final String? mergedLine;
}

@immutable
class FloorHealthLine {
  const FloorHealthLine({
    required this.scheduler,
    required this.lostNow,
    required this.lanesBusy,
    required this.lanes,
    required this.lostRecent,
  });
  final String scheduler; // running | waiting | stopped
  final int lanesBusy;
  final int lanes;
  final int lostNow;      // items whose current span is lost
  final Duration lostRecent;
}

List<FloorListGroup> floorListGroups(
  List<FloorOrderSummary> orders,
  Map<(String, String), FactoryItemStatus> statuses,
  FloorGrouping grouping,
  DateTime now,
);

FloorHealthLine floorHealthLine(/* the health rows and statuses the shell has */);

const floorGroupingPreference = 'floor.grouping';
const floorFoldedPreference = 'floor.folded';
```

## Task 1: The list model

**Goal:** `floorListGroups` turns the Floor's orders and statuses into groups
in all three groupings.

**Files:**
- `app/lib/src/model/floor_list_model.dart` (new)
- `app/test/model/floor_list_model_test.dart` (new)

**Steps:**
1. Map `waitingOn` to `FloorWaitGroup`:
   - `person` → you;
   - `worker` → working;
   - `checks` → checks;
   - `forge` → checks too (D3 puts it in *Waiting on checks*), with the
     forge now line below;
   - `need` and `lane` → queued;
   - `none` on a merged item → merged.

   A `none` item that is not merged, or merged before local midnight, is
   left out.
2. With no status, an item falls back by its `ThreadStatus`: needs-you is you,
   running is working, everything else is queued. Its `forLabel` is empty;
   never guess a time.
3. `forLabel`:
   - "<h>h <mm>m" or "<m>m" from `waitingSince` to `now`;
   - "2d" and so on past 48 hours;
   - for merged, the merge time as "HH:mm".
4. `nowLine`:
   - you: the decision's question or reason, first line;
   - working: the worker's last activity, from `summaryLabel`;
   - queued: "Waits for <title of the first need>" when the status names one,
     else "Waits for a free lane";
   - forge: "GitHub can't be read; the factory retries".
5. `action` is set only for the you group:
   - "Answer" for a question;
   - "Review plans" for a plan approval;
   - "Retry" for a stop whose cause is retryable;
   - "Open" otherwise.
6. Groupings:
   - **Waiting on:** groups in the order you, working, checks, queued,
     merged. Rows in each are sorted by `since`, oldest first, except queued,
     which keeps the queue's rank order, and merged, which is newest first.
   - **Programme:** one group per submission (`FactorySubmissionRef`), named
     by the submission's title, in the order the queue ranks each one's first
     open item. Items with no submission go in a last group, *Other work
     items*. Rows are in position order.
     - `progress` is each member's status, merged ones included.
     - `mergedLine` is "{merged} of {size} merged".
     - `blockerLine` is "Blocked on you: <title> holds <n> more" when a member
       waits on you and others in the submission need it.
   - **Stage:** one group per `Stage`, then queued and merged. Rows are
     ordered as in Waiting on.
7. Empty groups are dropped.

**Tests:**
- `items group by who has the next move`: one of each `waitingOn`.
- `the longest wait comes first`.
- `an item without a status falls back by its thread status, with no time`.
- `a programme names what blocks it`.
- `stage grouping keeps the assembly line's order`.
- `only today's merges are shown`.

**Verify:** `cd app && flutter test test/model/floor_list_model_test.dart`
passes.

## Task 2: The health line model

**Goal:** `floorHealthLine` says whether the factory is running, and how much
item time was lost now and in the last twelve hours.

**Files:**
- `app/lib/src/model/floor_list_model.dart`
- `app/test/model/floor_list_model_test.dart`

**Steps:**
1. `scheduler` comes from the factory health the shell already reads into
   `HealthRow`s. Read the scheduler state the same way `_healthSection` does
   today. `lanesBusy` and `lanes` are the `held` and `lanes` that
   `buildFloorModel` already takes from the queue.
2. `lostNow` counts items whose status has an uncertain last effect, or whose
   decision kind is `recovery`.
3. `lostRecent` sums `lost` seconds from timelines the store has already
   fetched. Plan 5 fetches them for the Timeline view. Until then it is
   `Duration.zero`, and the line omits "lost in 12h". Never show a number
   that was not read.

**Tests:**
- `a stopped scheduler is reported`.
- `lost now counts uncertain items`.
- `lost in 12h is left out when no timeline was read`.

**Verify:** as Task 1.

Parallel-safe with: Task 1 only if done in a separate file. They share
`floor_list_model.dart`, so run them in order.

## Task 3: The list on the Floor, wide and narrow

**Goal:** the Floor draws the list in place of the bays, with the grouping
control, folding groups and the health line.

**Files:**
- `app/lib/src/ui/floor/floor_list.dart` (new)
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/floor/floor_list_test.dart` (new)
- `app/test/support/screens.dart`

**Steps:**
1. `FloorList` takes `List<FloorListGroup>`, a grouping, folded keys, and
   callbacks for open, act, change grouping and toggle a group.
2. **The header** holds:
   - `Tabs` with List, Timeline and Queue. Timeline is disabled with a `Tip`
     saying "Coming in the next update" until plan 5. Queue shows the existing
     `_queueSection`.
   - The grouping control as `Segments`-style choice chips from the kit:
     Waiting on · Programme · Stage. Below `Layout.narrow` each chip is at
     least 44 tall.
   - **The health line**, always shown and wrapping on narrow:
     - the scheduler `Dot` and its word;
     - "Lanes <busy> of <lanes>";
     - "Lost now <n>";
     - "Lost in 12h <d>" when known;
     - a "Timeline →" text button, disabled like the tab until plan 5.
3. **Groups.** Each group heading is a 44-tall button with a chevron, the
   title in the group's status colour (you: warn; working: active; checks:
   terminal blue; others: default) and the count. A programme heading also
   carries its `Segments` bar (full width below `Layout.narrow`), its merged
   line and its blocker line, which wraps. A tap folds the
   group.
   - The default folded set: queued and merged fold at every width. Below
     `Layout.narrow`, programmes that are not blocked fold too.
   - The folded set and the grouping are kept with `PreferenceStore`, under the
     two keys in Contracts.
4. **Wide rows** (at and above `Layout.narrow`) are one table line each:
   - the status `Dot` and word;
   - the title;
   - the programme line, faint;
   - the now line, one line, ellipsised, with a `Tip` holding all of it;
   - a compact `StageStrip`;
   - the for label in mono, in warn for the you group, with a `Tip` holding
     the exact time;
   - the action `Btn` for the you group, and an open `IconBtn` with a tooltip
     for every other row.

   The whole row is a tap target that opens the item. The action button
   never acts from the row: it opens the item (plan 4 shows it at its
   `AskCard`), because the `AskCard` stays the only way an ask is shown
   (D3). Until plan 4, it opens the item as a row tap does.

   **Medium** (from `Layout.narrow` to `Layout.medium`): the stage column
   folds into the item cell, as a compact `StageStrip` under the title.
5. **Narrow rows** (below `Layout.narrow`) are a full-width `Surface` card, in
   this order:
   - the status dot and word, with the for label at the right;
   - the title, up to 2 lines;
   - the programme line;
   - the now line, up to 2 lines;
   - the `StageStrip`;
   - for the you group, a full-width primary action button, 44 tall, under
     the card's tap area. It opens the item, as on wide rows.
6. In `floor_screen.dart`:
   - replace `_bayLayout` and the empty-bay branch with `FloorList`;
   - keep `_workerRack` under the list at medium and wide widths, and fold it
     into a "Workers" group at the end below narrow;
   - remove `_narrowStatusStrip`: the health line replaces it;
   - keep the loading, empty, stale, error and unavailable states, with
     `StateMessage`, around the list.
7. In the shell, build the groups with `floorListGroups` from the
   `floorModel`'s orders and the store's statuses, and pass them in. Opening a
   row sets `_floorItemId` as `onSelectOrder` does today.
8. Register `floor · attention list` and `floor · attention list (narrow)` in
   `screens.dart`. Give each fixture data for every state, using the shapes
   of 2026-12-12: an answered-question item, an uncertain restack, a queued
   chain behind a person, and two merges.

**Tests:**
- `the you group comes first and its rows act`.
- `a folded group shows its count and no rows`.
- `the grouping is remembered`: a fake `PreferenceStore`.
- `narrow rows are cards with a 44-tall action`.
- `the health line shows lanes and lost now`.
- `the action button opens the item and answers nothing`.
- `a forge-failing item sits in waiting on checks`.
- `items without a submission group as other work items`.
- The enforcement suite passes with the new screens: `design_rules_test`,
  `tooltips_test`, `states_test`, `overflow_test` (390, 800, 1440 and text
  scale 2) and `boundary_test`.

**Verify:** `cd app && flutter test test/ui/floor test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart
test/boundary_test.dart` passes.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test`
  prints nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux.
- `scripts/ui-shots.sh` renders the Floor at 390 and 1440. A lead checks the
  PNGs: the you group is first, the narrow cards have no clipped text, and
  the health line wraps cleanly.

**Needs a Mac:** nothing.
