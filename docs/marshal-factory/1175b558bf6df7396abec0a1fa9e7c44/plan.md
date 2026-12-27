# Work list follow-ups — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `work-list-follow-ups`
**Needs:** `review-escape-warning` (item `6f3beda5`), which edits `floor_screen.dart` and `work_place.dart`.
**Base commit:** `main` at `73d244c32` (#877). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

Work counts all of today's merges, Factory view always loads its timeline and has a way back on a phone, "Left for a person" lists
only a person's steps, and the notes #877's review left are fixed (F1–F6).

## Non-goals

A new route, query parameter or wire field; rewriting lists already journalled; the parked group's place in the workers panel;
processes a worker leaves behind.

## Assumptions (verified at the base)

- `factorySummaryList` (`web/bridge/factory_item_summary.go`) skips `closed && !needed && !includeClosed`. Its one caller is the
  items route in `web/bridge/factory_http.go`.
- `factoryArchived(i, now)` and `factoryArchiveAfter` (24 h) are in `web/bridge/factory_store.go`. `List()` already leaves archived
  items out; the route reads `ListAll()` when discarded items are asked for, so the summary list must check the age itself.
- The Studio (`isMergedToday` in `floor_model.dart`) and the terminal (`floorMergedToday` in `internal/app/tui/fleet/model.go`)
  both filter closed items to the day themselves.
- `TestSummaryListLeavesOutClosedAndDiscardedByDefault` uses items last written on 1 December 2026, over a day before any real
  clock, so it keeps passing.
- `WorkPlace` (`app/lib/src/ui/places/work_place.dart`) is a `StatelessWidget`; `floorRange` is its final field. The shell's
  `onTimelineRange` calls `setState`, so the closure that then calls `_readFloorTimelines` still holds the old range.
- `FloorScreen.initState` tells the host about Factory view after the first frame. Nothing tells it about items that load later.
- `BackLink` (`app/lib/src/ui/kit/large_title.dart`) is the phone's way back; `_phonePage` in
  `app/lib/src/ui/factory/work_item_screen.dart` draws it in a `Row` padded by `Space.s8` on each side.
- `factoryCleanLeftForPerson` (`web/bridge/factory_synthesize.go`) cleans the list for both the synthesized and the parsed report
  (`factory_prompts.go`).
- The set tag's `ConstrainedBox` is inside the padded, bordered `Container` (`_setTag`, `app/lib/src/ui/kit/work_row.dart`).

## Contracts

`web/bridge/factory_item_summary.go`, a changed signature:

```go
// factorySummaryList answers the items a summary request asks for. The default
// list is the live work and what closed within factoryArchiveAfter of now, so a
// client can say what merged today. An older closed item stays out, except one
// a listed item needs, so an edge to finished work still resolves, and one an
// archived request asked for through `include=closed` (spec D3). `state=closed`
// answers the closed items alone, newest first, a page at a time from the
// `before` cursor the previous page returned.
func factorySummaryList(items []FactoryItem, closedOnly, includeClosed bool, before string, limit int, signals map[string][]FactorySignal, now time.Time) (FactoryItemPage, error)
```

`web/bridge/factory_synthesize.go`:

```go
// factoryOwnStepNames are the factory's own steps after a turn. An entry is
// only dropped when it names one of them.
var factoryOwnStepNames map[string]bool

// factoryOwnStepWords are the only words an entry about nothing but the
// factory's own steps is made of, the names included.
var factoryOwnStepWords map[string]bool

// factoryWordSet is the set of the words in words, which are parted by spaces.
func factoryWordSet(words string) map[string]bool

// factoryOwnStep reports whether entry is about the factory's own steps and
// nothing else: every word is in factoryOwnStepWords and one is in
// factoryOwnStepNames. A word it does not know makes it false, so an entry that
// names a tag, a token, a device or a file is always kept.
func factoryOwnStep(entry string) bool
```

`app/lib/src/ui/floor/floor_screen.dart`, on `FloorScreen`:

```dart
  /// The items whose timelines Factory view draws, by host and id. While the
  /// view is open an id that was not there before calls [onTimelineItems].
  final Set<(String, String)> timelineItems;

  /// Reads the timelines again because an item joined [timelineItems]. Null
  /// reads nothing, as a fixture does.
  final VoidCallback? onTimelineItems;
```

`app/lib/src/ui/places/work_place.dart`, a changed signature:

```dart
  /// Reads the timelines Factory view draws over [range], or over the page's
  /// own range when it is null. A press on a range passes the one pressed: this
  /// widget still holds the old one until it is built again.
  Future<void> _readFloorTimelines(
    BuildContext context,
    FloorModel model,
    DateTime now, {
    FloorRange? range,
  });
```

## Task 1: Today's closed items are in the list

**Goal:** the default summary list holds what closed within the last day (F1).

**Files:** `web/bridge/factory_item_summary.go`, `web/bridge/factory_http.go`, `web/bridge/factory_item_summary_test.go`,
`web/bridge/contract/factory.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**
1. Give `factorySummaryList` the `now` argument and the doc comment in Contracts. The skip becomes: the item is closed, no listed
   item needs it, closed items were not asked for, and `factoryArchived(item, now)`.
2. In the items route pass `time.Now()`, and correct the comment above `view :=` that says closed items are left out.
3. Say in the `ClosedWorkerIDs` comment that the closed items left out are those closed more than a day ago. Regenerate the Dart
   contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests** (`factory_item_summary_test.go`, with `summaryRoute` and `getSummaries`):
- `TestSummaryListHoldsWhatClosedWithinADay`: an item closed an hour ago is listed, and its worker is not in `ClosedWorkerIDs`.
- `TestSummaryListLeavesOutWhatClosedBeforeThat`: an item closed 25 hours ago is not listed, and its worker is in
  `ClosedWorkerIDs`.

**Verify:** `go test ./web/bridge/ -run 'TestSummary|TestClosedItems|TestListRoute' -count=1`,
`go test ./web/bridge/contract/... ./internal/fleetclient/... ./internal/app/tui/fleet/... -count=1`

**Commit:** `work-list-follow-ups: task 1 — today's closed items are listed`, trailer `Plan-step: 1`

## Task 2: Factory view always reads its timelines

**Goal:** the timeline loads however the view was opened and whenever items arrive, over the range pressed (F2, F3).

**Files:** `app/lib/src/ui/floor/floor_screen.dart`, `app/lib/src/ui/places/work_place.dart`,
`app/test/ui/floor/work_one_list_test.dart`, `app/test/ui/shell_test.dart`.

**Steps:**
1. Add `timelineItems` (default `const {}`) and `onTimelineItems` to `FloorScreen`.
2. In `didUpdateWidget`, after the block that follows `widget.factoryView`: when `_shownView` is `FloorView.factory` and
   `widget.timelineItems` holds an id `oldWidget.timelineItems` does not, call `widget.onTimelineItems` in a post-frame callback
   that first checks `mounted` and that Factory view is still shown. An id that only left calls nothing.
3. In `_readFloorTimelines` use `range ?? floorRange` for both `floorRangeSince` and `floorTimelineReads`. `onTimelineRange` passes
   the range it was given.
4. In `WorkPlace` pass `timelineItems` as the `(host, id)` pairs of `floorTimelineReads(floorModel.timelineOrders,
   floorModel.allOrders, floorRange, store.now)`, and `onTimelineItems` as a call to `_readFloorTimelines`.

**Tests:**
- `work_one_list_test.dart`: `an item that joins factory view asks for its timeline`; `an item that leaves asks for nothing`;
  `an item that joins the list asks for nothing` (the list is shown, not Factory view).
- `shell_test.dart`, beside `opening Factory view reads the timelines and closing it stops them`:
  `Factory view opened by its address reads the timelines once the items load`, starting at `Place.work(view: 'factory')` and
  expecting a read of `/items/wo-impl/timeline`; `choosing a range reads from that range`, expecting the last read's `since` to be
  about three days old after *3 d* is pressed.

**Verify:** `cd app && flutter test test/ui/floor test/ui/shell_test.dart`

**Commit:** `work-list-follow-ups: task 2 — factory view reads its timelines`, trailer `Plan-step: 2`

## Task 3: A way back on a phone

**Goal:** a phone's Factory view starts with *Work* as a back link (F4).

**Files:** `app/lib/src/ui/floor/floor_screen.dart`, `app/test/ui/floor/work_one_list_test.dart`,
`docs/studio-flutter/design-system.md`.

**Steps:**
1. In `_phone`, make the pushed Factory view's child a stretched `Column`: a `Padding` of `Space.s8` on each side holding a `Row`
   with `BackLink('Work', onTap: () => _showView(FloorView.list))` and a `Spacer`, then an `Expanded` around the present
   `SingleChildScrollView`. The link does not scroll away. Keep the `PhoneBack` around it.
2. In the design system's paragraph on the phone's Work page, say that Factory view has the same back link an item's page has.

**Tests:** `a phone's factory view goes back to the list by its link` (390 wide; the link is found, and a tap shows the list and
reports `FloorView.list`).

**Verify:** `cd app && flutter test test/ui/floor test/states_test.dart`, then
`scripts/ui-shots.sh "floor · factory view · a chain on a phone"` and look at the picture.

**Commit:** `work-list-follow-ups: task 3 — factory view's way back on a phone`, trailer `Plan-step: 3`

## Task 4: Only a person's steps are left for a person

**Goal:** the factory's own steps are neither asked for nor kept (F5).

**Files:** `internal/agent/report_synth.go`, `internal/agent/report_synth_test.go`, `web/bridge/factory_synthesize.go`,
`web/bridge/factory_left_for_person_test.go`.

**Steps:**
1. In the implementer instructions of `report_synth.go`, replace the words "a push, a token, a machine, a live service, a release
   tag it has no access for" with "a token, a machine, a device, a live service, a release tag it has no access for", and add at
   the end of that bullet, exactly:

```text
Never list the factory's own steps: pushing the branch, the pull request, its CI run and its review happen after every turn without a person. Never list a test the plan leaves to CI, work the turn finished, or a statement that nothing was pushed or merged.
```

2. Add the two word sets, `factoryWordSet` and `factoryOwnStep`. `factoryOwnStep` lowercases the entry, removes `'`, `’` and
   backticks, and splits on everything that is not a letter or a digit. The words are the contract, because one too many hides a
   real step:

```go
	factoryOwnStepNames = factoryWordSet("push pushes pushing pushed pr prs pull ci review reviews reviewing")
	factoryOwnStepWords = factoryWordSet("push pushes pushing pushed pr prs pull ci review reviews reviewing " +
		"a after all and any are as be branch by checks delivery do done every factory factorys for from happen happens in " +
		"instructed is it its itself left needs of on open opening or own part perform performed performs remain remaining remains " +
		"report request requests resulting round run running runs s side step steps still take taken that the then these they this " +
		"those to turn turns wait waiting will with work")
```

   No word for merging, tagging, a token, a device or a named check is in the list.
3. `factoryCleanLeftForPerson` skips an entry `factoryOwnStep` reports, before it checks for a repeat. Say so in its doc comment.

**Tests:**
- `TestFactoryOwnStepDropsTheFactorysSteps`: `Pushing the branch.`, `Push, delivery PR CI and review are the factory's steps.`,
  `the delivery PR's CI and review`, `Pushing the branch and the delivery pull request's CI/review are the factory's own steps
  after this round.` and `The delivery PR's CI run and its review happen after this round.` are dropped, the third also with a
  curly apostrophe.
- `TestFactoryOwnStepKeepsAPersonsStep`: `push the tag`, `push the release tag; needs a token`, `Merge the pull request`,
  `Re-run the Argos check after the push`, `Confirm the review notification on an installed iPhone app` and `run on Fedora` are kept.
- `TestReportInstructionsLeaveOutTheFactorysSteps` in `report_synth_test.go`: the implementer instructions hold the first added
  sentence.

**Verify:** `go test ./internal/agent/ -run 'Report|Synth' -count=1`,
`go test ./web/bridge/ -run 'LeftForPerson|OwnStep|Synthes' -count=1`

**Commit:** `work-list-follow-ups: task 4 — only a person's steps are left`, trailer `Plan-step: 4`

## Task 5: The review's notes on rows and sets

**Goal:** the set tag, the queued number and the set filter do what their documentation says (F6).

**Files:** `app/lib/src/ui/kit/work_row.dart`, `app/lib/src/model/floor_list_model.dart`, `app/test/kit/work_row_test.dart`,
`app/test/model/floor_run_order_test.dart`, `app/test/goldens/gallery_light.png`, `app/test/goldens/gallery_dark.png`.

**Steps:**
1. In `_setTag` put the `ConstrainedBox` around the bordered `Container`, so padding and border are inside `Sizes.rowSet`.
2. Give the tag's `CutText` `tip: false`, with a comment that the tag's own tooltip says all of it, and make the outer `Tip`'s
   message the set's title, a line break, and `set.tooltip`.
3. In `_lead` replace the number's `Semantics` with `ExcludeSemantics`: `_said` already says the number once.
4. In `_setGroup` return the group as it is only when every row is kept and it has no unreadable items. Otherwise build the
   filtered group, whose `unreadable` is already empty.
5. Regenerate the gallery goldens on Linux: `cd app && flutter test --update-goldens test/gallery_test.dart`.

**Tests:** in `work_row_test.dart` change `a long tag is cut and says itself in a tooltip` to measure the tag's whole outline and to
expect one tooltip holding both the title and the action; extend `a numbered row says its place and draws no dot` so that the
words "in the queue" are said once. In `floor_run_order_test.dart` add `a set that fills a group leaves out its unreadable items`.

**Verify:** `cd app && flutter test test/kit/work_row_test.dart test/model/floor_run_order_test.dart test/gallery_test.dart`

**Commit:** `work-list-follow-ups: task 5 — the set tag, the number and the filter`, trailer `Plan-step: 5`

## Task 6: Unreachable code and old names

**Goal:** nothing on these screens describes a view that is gone (F6). No behaviour changes.

**Files:** `app/lib/src/ui/floor/floor_screen.dart`, `app/lib/src/ui/floor/floor_graph.dart`, `app/lib/src/ui/floor/floor_list.dart`,
`app/lib/src/ui/places/work_place.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/support/screens.dart`,
`app/test/ui/floor/floor_list_test.dart`, `docs/studio-flutter/design-system.md`.

**Steps:**
1. `floor_screen.dart`: remove `_onRangeChanged` and pass `widget.onTimelineRange` on alone; remove `count` from `_phonePage` and
   `_phone`, and the `openCount` only they read. In the comments by `final body`, `final gap`, `_bar` and `_columnOn`, say *Factory
   view* where they name the Timeline and the queue as views.
2. `floor_graph.dart`: remove `_empty`, and make the switch's `empty` and `stale` arms one arm that returns `_graph(context)`, in
   place of the `if` above it that returns early for them. A null state still returns `_graph(context)` first.
3. `floor_list.dart`: `FloorHealthBar`'s comment no longer says it reports that every lane is busy.
4. `work_place.dart`: "The attention list's three groupings" becomes "The attention list's groups".
5. `shell.dart`: the three-line comment above `_nowMode` that starts "Which groups of the Floor's attention list" belongs to
   `_floorFoldOverrides`. Move it there, joined with that field's own comment, and end `_nowMode`'s comment at "kept in the
   preference store". Name `?view=factory` in the comments of `_workViewOf` and `_writeWorkView`.
6. `screens.dart` near the `work ·` cases: remove "its three groupings". `floor_list_test.dart`: the same in its opening comment, and
   rename the test `the health line says when every lane is busy` to say what it asserts now.
7. `design-system.md`: "the queue's order graph" becomes "Factory view's *What waits for what*"; remove the queue's priority picker
   as the example of a `trailing` control, and leave the rule.

**Tests:** the present ones; `flutter analyze` reports nothing.

**Verify:** `cd app && flutter analyze && flutter test test/ui/floor test/ui/shell_test.dart test/states_test.dart`

**Commit:** `work-list-follow-ups: task 6 — unreachable code and old names`, trailer `Plan-step: 6`

## Final verification

- `gofmt -l internal web cmd` prints nothing; `go vet ./...`
- `go test ./web/... ./internal/agent/... ./internal/fleetclient/... ./internal/app/tui/fleet/... -count=1`
- `cd app && flutter analyze && flutter test test/kit test/model test/ui/floor test/ui/shell test/ui/shell_test.dart
  test/design_rules_test.dart test/boundary_test.dart test/tooltips_test.dart test/states_test.dart test/gallery_test.dart`
- `test/overflow_test.dart` is left to CI.

## Integration note

The bridge and the Studio ship together from this repository. Task 1 changes which items an existing answer holds, not its shape. A
Studio that reads an older daemon shows the short count it shows today. After the change, open Factory view by its address and
reload it: the timeline fills without a press.
