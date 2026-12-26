# A quick outline of a work item — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `work-item-outline`
**Needs** None.
**Base commit:** `main` at `bff4a4a6192a2803f63dc7d12581b0774e758435`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

Resting on a work item's row, or holding it on a phone, shows who builds and reviews it and how far it has got (spec O1–O11).

## Non-goals

`marshal/watch_panel.dart`, `marshal/talk_items.dart`, the Queue and Timeline views, controls inside the outline, any
daemon or wire change, and tooltips anywhere else.

## Assumptions (verified at the base)

- Read `docs/studio-flutter/design-system.md` before Task 2. §5 lists the kit; §9 holds the tooltip rules; §10 says
  the document, the kit, the gallery and the goldens change together.
- `Tip` in `app/lib/src/ui/kit/tip.dart` wraps Flutter's `RawTooltip`. When two `RawTooltip`s nest, only the inner
  one answers a hover, and when one is already open the next opens with no delay. Both are what O4 and O5 want.
- `TooltipPositionContext.target` is the **centre** of the target in global coordinates; `targetSize`, `tooltipSize`
  and `overlaySize` are beside it.
- `WorkRow` in `app/lib/src/ui/kit/work_row.dart` draws its sentence with the private `_CutText`, whose `tip`
  argument is `!flush` today.
- `PropertyList` and `Property(label, value, {tone, note})` in `app/lib/src/ui/kit/property_list.dart` already draw a
  label, a value and a quiet second line.
- The Work list is `FloorList` in `app/lib/src/ui/floor/floor_list.dart`: `_FloorListView._row` builds a `PhoneRow`
  for a phone and a `WorkRow` otherwise, with `column` true for the narrow list. `FloorScreen._floorList` builds it,
  `app/lib/src/ui/places/work_place.dart` builds `FloorScreen`. Now's rows are `NowList._row` and
  `app/lib/src/ui/now/now_phone.dart`, built by `NowPlace` from `app/lib/src/ui/shell/shell.dart`.
- `NowEntry.order` is the item's `FloorOrderSummary`, or null for a row about something else.
- `PhoneRow._hold` in `app/lib/src/ui/shared/phone_row.dart` opens the actions sheet.
- `workItemTurnsOf` in `app/lib/src/model/work_item_model.dart` finds the newest turn's pool route for each side and
  falls back to `RouteSpec.of(config.implementerRouting)` or `reviewerRouting`. `RouteSpec.label` names an external
  agent. `FactoryConfig.implementerPool` and `reviewerPool` name the pools.
- A list item is a hydrated summary: `draft.plan` and the latest approval's `plan` hold the plan's first prose line
  and one `## Task N` line per task, not the whole plan. `item.rounds.length` is true but only the last round has content.
- `modelName`, `providerOfModel` (`inference_model.dart`), `providerDisplayName`, `roundLineOf`,
  `ChecksProgress.of(item).words`, `blockingQueuedWords` and `relativeAge` (`age.dart`) already word these facts.
- `FactoryStore.readOverview(host, id)` answers a `FactoryItemOverview`, or null when that daemon has no such route.
  `FactoryStore.byId(host, id)` gives the item with its `version`.
- `FactoryServices` in `app/lib/src/ui/scope/services.dart` is built in `app/lib/main.dart` and
  `app/test/support/fake_services.dart`.

## Contracts

`app/lib/src/model/work_item_outline.dart`:

```dart
/// Who does one side of a work item: the model and provider its newest turn
/// ran on, else the approved choice (spec O2).
@immutable
class WorkItemMaker {
  const WorkItemMaker(this.value, {this.detail = ''});

  /// The model, the external agent, "<name> pool", or "The project's default".
  final String value;

  /// "Openscale · low effort", or empty when neither is known.
  final String detail;
}

/// Who builds and who reviews [item] (spec O2).
({WorkItemMaker builder, WorkItemMaker reviewer}) workItemMakersOf(
  FactoryItem item,
);

/// One labelled fact of an outline.
@immutable
class OutlineFact {
  const OutlineFact(this.label, this.value, {this.note = '', this.failed = false, this.passed = false});

  final String label;
  final String value;
  final String note;

  /// Whether the checks this fact counts have a failure, or have all passed.
  final bool failed;
  final bool passed;
}

/// What a work item's outline says, in the order it is drawn (spec O1).
@immutable
class WorkItemOutline {
  const WorkItemOutline({
    required this.title,
    required this.now,
    required this.goal,
    required this.facts,
  });

  final String title;

  /// The row's status words and sentence with its age: "Implementing · 12m".
  final String now;

  /// What the item is for, or empty.
  final String goal;
  final List<OutlineFact> facts;
}

/// Builds [order]'s outline. [now] is the row's own words, [overview] the
/// item's overview when one has been read, and [host] is given only when the
/// list shows more than one.
WorkItemOutline workItemOutlineOf(
  FloorOrderSummary order, {
  required String now,
  FactoryItemOverview? overview,
  int holdsUp = 0,
  String host = '',
});

/// Reads overviews for outlines and keeps the last few (spec O7, O8).
class OutlineReader extends ChangeNotifier {
  OutlineReader({required this.factory, DateTime Function()? now});

  final FactoryStore factory;

  /// The overview held for the item, or null.
  FactoryItemOverview? of(String host, String id);

  /// Asks for the item's overview unless a fresh one is held, one is on its
  /// way, or [host] does not serve them. Never throws; a failure is dropped.
  Future<void> want(String host, String id);
}
```

`app/lib/src/ui/kit/peek.dart`:

```dart
/// Where a [Peek]'s bubble opens.
enum PeekSide { beside, below }

/// A bubble with more than a line to say about the row beneath the pointer
/// (design-system.md §5). It opens as a [Tip] does, takes no pointer events,
/// and gives way to a [Tip] inside [child].
class Peek extends StatefulWidget {
  const Peek({
    super.key,
    required this.builder,
    required this.child,
    this.side = PeekSide.beside,
    this.onRest,
    this.listenable,
  });

  /// Draws what the bubble says. Built only while it is open.
  final WidgetBuilder builder;
  final Widget child;
  final PeekSide side;

  /// Called once the pointer has rested on [child] for 200 ms.
  final VoidCallback? onRest;

  /// Redraws the open bubble when it changes.
  final Listenable? listenable;
}
```

`app/lib/src/ui/shared/work_item_outline_view.dart`:

```dart
/// A work item's outline as its row's [Peek] and a phone's sheet draw it.
class WorkItemOutlineView extends StatelessWidget {
  const WorkItemOutlineView(this.outline, {super.key, required this.status, this.showTitle = true});

  final WorkItemOutline outline;

  /// Colours the outline's status line, as the row's dot does.
  final Status status;

  /// False in a sheet, which has the title as its own.
  final bool showTitle;
}
```

`Layout.peek` in `app/lib/src/ui/tokens.dart`: `static const double peek = 360;`, documented as the bubble's width.

## Task 1: the outline's words

**Goal:** the model says everything O1 and O2 list, from data the list holds, plus the overview when there is one.

**Files:** new `app/lib/src/model/work_item_outline.dart`; `app/lib/src/model/work_item_model.dart`; new
`app/test/model/work_item_outline_test.dart`.

**Steps**

1. In `work_item_model.dart`, move the search for a side's newest pool route out of `workItemTurnsOf` into one
   function both files use. `workItemTurnsOf` must answer exactly what it does now.
2. Write `workItemMakersOf` with the config of the latest approval, else the draft's. For each side, in order: the newest
   turn's route; the approved routing's external agent or model; the approved pool as "<name> pool"; "The project's
   default". A turn's route with no `thinking` says "default effort"; an approved model with none says no effort.
3. Write `workItemOutlineOf`. Goal: the overview's `goal` when not empty, else the first prose line of the plan, with
   a leading "Goal:" (plain or bold) removed; for a plan that has only headings it is empty. Markdown marks are
   stripped with the helper the app already uses for one-line Markdown, if there is one; otherwise drop `*`, `_` and
   backticks around words only.
4. Plan: the overview's steps when read (`done` counted, the `doing` step's title as the note), otherwise the number of
   `## Task` lines as "6 steps" ("1 step"). No line when there are none.
5. Rounds: `roundLineOf(item)`, else "Round n of max" when the item has rounds. The note is the newest overview round
   with an end time and a `line`: "Round 3: " and its first sentence.
6. Pull request: the last of `item.pRs`, "#n" with " draft" when it is one, " merged" when it is, then
   `ChecksProgress.of(item).words` when it has evidence. Set `failed` and `passed` from the same tally.
7. Priority, Holds up and Runs on as in O1's table.

**Tests** (`app/test/model/work_item_outline_test.dart`)

- `a turn's own route names the model, the provider and the effort`
- `a turn with no thinking level says default effort`
- `before a turn, an approved pool is named as a pool`
- `an external agent is named by its label`
- `with no choice recorded, it is the project's default`
- `the plan counts done steps and names the one under way`
- `without an overview the plan says only how many steps`
- `the last finished round's result is the rounds note, and a running round is not`
- `a failed check marks the pull request fact`
- `normal priority, no blocked items and one host add no lines`
- `a leading Goal label is not repeated`

**Verify:** `cd app && flutter test test/model/work_item_outline_test.dart test/model/`

**Commit:** `Outline of a work item: its words` with trailer `Plan-step: 1`

## Task 2: the kit's Peek

**Goal:** the kit has one bubble that holds more than a line.

**Files:** new `app/lib/src/ui/kit/peek.dart`; `kit.dart`; `tokens.dart`; `app/lib/src/ui/gallery/gallery.dart`;
`docs/studio-flutter/design-system.md`; gallery goldens; new `app/test/kit/peek_test.dart`.

**Steps**

1. Build `Peek` on `RawTooltip`: 500 ms hover delay, no dismiss delay, `ignorePointer: true`,
   `triggerMode: TooltipTriggerMode.manual`, no animation, and a null `semanticsTooltip`. A `MouseRegion` around it with a
   200 ms `Timer` calls `onRest`; leaving or disposing cancels the timer.
2. The bubble is `Layout.peek` wide or the window less `Space.s8` each side, whichever is smaller: `card` fill,
   `border`, `Radii.panel`, `Space.s12` padding, and `Tip`'s text defaults. Taller than the window, it is clipped to it.
3. Position. `beside`: left edge `Space.s8` past the target's right edge, top level with the target's top. When that
   does not fit the width, use `below`. `below`: left edge at the target's, `Space.s8` under it, or above when only that
   side has room. Both are clamped inside the overlay with a `Space.s8` margin. Remember that `target` is the centre.
4. When `listenable` is given, the open bubble rebuilds with it.
5. Add the §5 table row, a §9 sentence saying when to use `Peek` and when `Tip` (a control's name or a consequence is a
   `Tip`; several facts about a row are a `Peek`, and never a control), a §10 entry, a gallery case and its goldens.

**Tests** (`app/test/kit/peek_test.dart`)

- `it opens after 500 ms and closes when the pointer leaves`
- `it opens beside its target and level with it`
- `with no room at the right it opens below, and above near the bottom`
- `a Tip inside the target shows alone`
- `onRest runs once after 200 ms, and not for a pointer passing over`
- `an open bubble redraws when its listenable changes`
- `a press on the target still reaches it`

**Verify:** `cd app && flutter test test/kit/peek_test.dart test/design_rules_test.dart test/gallery_test.dart`

**Commit:** `Outline of a work item: the kit's Peek` with trailer `Plan-step: 2`

## Task 3: the outline on Work's rows

**Goal:** a row on Work shows its outline on a computer (O3–O8).

**Files:** new `app/lib/src/ui/shared/work_item_outline_view.dart`; `work_row.dart`; `floor_list.dart`;
`floor_screen.dart`; `work_place.dart`; `services.dart`; `app/lib/main.dart`; `app/test/support/fake_services.dart`;
`app/lib/src/model/work_item_outline.dart`; `app/test/support/screens.dart`; new
`app/test/model/outline_reader_test.dart`; new `app/test/ui/shared/work_item_outline_view_test.dart`;
`app/test/ui/floor/floor_list_test.dart`; `app/test/kit/work_row_test.dart`.

**Steps**

1. Write `OutlineReader`. It keeps at most 50 answers, dropping the oldest. An answer is fresh while the item's
   `version` is the one it was read at and it is under 30 seconds old. One read per item at a time. A null answer marks
   the host as not serving overviews. After `dispose`, a late answer notifies nobody.
2. Write `WorkItemOutlineView`: title `bodyStrong` with no line limit, the status line in `small` in the status's ink
   (as `WorkRow` colours its sentence), the goal in `small` `muted` with `maxLines: 2`, a `Hairline`, then a `PropertyList`
   with a label column just wide enough for "Pull request" (add a `Sizes` token). A failed tally takes
   `Status.failed` as tone, an all-passed one the tone the item page uses for passed checks.
3. Give `WorkRow` a `peeked` flag, false by default. When true its sentence draws no tooltip of its own.
4. Add `outline` to `FactoryServices` as an `OutlineReader?`, built once in `main.dart` beside the factory store and
   disposed with it.
5. Give `FloorList` and `_FloorListView` an `outlines` argument, `OutlineReader?`, passed down from `work_place.dart`
   through `FloorScreen`. In `_row`, wrap the non-phone `WorkRow` in a `Peek` when `outlines` is given and the row is not
   the selected row of a `column` list. `side` is `beside` for `column`, else `below`. `onRest` calls `want`; `listenable`
   is the reader.
6. The outline's `now` is the row's `_statusTip` words, the sentence `_row` already works out, and `forLabel`, joined
   with " · ", each part once: leave the status words out when the sentence starts with them.
7. Register a `work · outline open` screen, with an outline drawn, in `screens.dart`, so its picture is taken.

**Tests**

- `outline_reader_test.dart`: `a fresh answer is not asked for again`, `a changed item is read again`,
  `a host without overviews is asked once`, `a failure is dropped and the next want asks again`,
  `two wants at once make one read`, `it keeps fifty`
- `work_item_outline_view_test.dart`: `it draws the whole title and every fact in order`,
  `without a title it starts with the status line`, `it holds at a text scale of two`
- `floor_list_test.dart`: `resting on a row shows who builds and reviews it`,
  `the outline opens before the overview has arrived and fills in after`,
  `the item open beside the list has no outline`, `sweeping over rows reads nothing`,
  `over the priority word only its own tooltip shows`, `a press on a row with an outline open opens the item`
- `work_row_test.dart`: `a peeked row's cut sentence has no tooltip`

**Verify:** `cd app && flutter test test/model/outline_reader_test.dart test/ui/shared test/ui/floor/floor_list_test.dart test/kit/work_row_test.dart test/tooltips_test.dart`

**Commit:** `Outline of a work item: on Work` with trailer `Plan-step: 3`

## Task 4: Now, and holding a row on a phone

**Goal:** Now's rows have the outline, and a phone shows it above the actions (O9, O10).

**Files:** `phone_row.dart`; `floor_list.dart`; `now_list.dart`; `now_phone.dart`; `now_place.dart`;
`shell.dart`; `app/test/ui/now/now_list_test.dart`; new `app/test/ui/shared/phone_row_test.dart`.

**Steps**

1. Give `PhoneRow` `outline`, a `WidgetBuilder?`, with `outlineListenable`, a `Listenable?`, and `onHold`, a
   `VoidCallback?` run as the sheet opens. The sheet draws the outline first, then `Space.s16`, then *Open* and the
   rest. A row with none is unchanged.
2. The phone rows of Work and Now pass a `WorkItemOutlineView` with `showTitle: false`, and call `want` in `onHold`.
3. `NowList._row` wraps its `WorkRow` in a `Peek` with `side: PeekSide.below` when `entry.order` is set. Pass the
   reader through `NowPlace` from `shell.dart`. `now_place.dart` builds `NowList` twice; give it to both.

**Tests**

- `phone_row_test.dart`: `holding a row shows the outline above its actions`,
  `a row with no outline opens the same sheet as before`,
  `every action can be reached at 390 with a long outline and a text scale of two`
- `now_list_test.dart`: `a work item's row on Now has an outline`, `a row about something else has none`

**Verify:** `cd app && flutter test test/ui/shared test/ui/now test/ui/floor test/states_test.dart test/tooltips_test.dart`

**Commit:** `Outline of a work item: Now and phones` with trailer `Plan-step: 4`

## Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
```

## Integration note

`studio-tips-everywhere` follows this item and builds on `Peek` and `WorkRow.peeked`. Loading shapes (#857) and Open
link also change the kit list, the gallery and its goldens: on a conflict keep both sides and regenerate the goldens on
Linux with `flutter test --update-goldens test/gallery_test.dart`.
