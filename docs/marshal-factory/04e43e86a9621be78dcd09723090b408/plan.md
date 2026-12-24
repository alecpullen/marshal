# Work and Now polish: implementation plan

**Goal.** Work's phone list speaks the wide list's words, a held item has one main button, Now's moved
marks are there from the start, and several items can be held at once.

**Spec.** `docs/work-now-polish/feature-spec.md` (W1 to W4).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to the Timeline's words, to grouping by programme or stage, or to who may hold
an item. No new daemon route.

**Assumptions.**

- `floorColumnGroups` (`app/lib/src/model/floor_list_model.dart`) already cuts the wide list's groups;
  `floor_screen.dart` uses it only when `column` is true.
- `FloorSeenModel.beginLook` is what reads the stored stamps against the items. Only the Work screen
  calls it.

## Contracts

In `app/lib/src/model/floor_seen_model.dart`:

```dart
  /// Latches a mark for each item whose stored stamp differs from [orders],
  /// and stamps nothing: Now shows what moved without the person having looked
  /// (W3). An item with no stamp gets no mark.
  void notice(List<FloorOrderSummary> orders);
```

In `app/lib/src/model/bulk_hold.dart` (new):

```dart
/// What became of one item of a bulk hold or release.
typedef BulkHoldResult = ({String host, String itemID, String? failure});

/// Runs [act] for each item, one at a time and in list order, and answers for
/// each. One failure does not stop the rest.
Future<List<BulkHoldResult>> holdEach(
  List<({String host, String itemID})> items,
  Future<void> Function(String host, String itemID) act,
);
```

## Task 1 — The names

**Goal.** W1.

**Files.** `app/lib/src/ui/floor/floor_screen.dart`, `app/lib/src/ui/floor/floor_wait.dart`,
`app/lib/src/ui/factory/work_item_screen.dart`, and their tests.

**Steps.**

1. When the grouping is Waiting on, give the phone's list `floorColumnGroups(groups)` too. Keep each
   group's key, so folding choices hold.
2. `waitWord` answers "Needs you" for `you` and "Running" for `working`. Where the caller knows the row
   is stopped it says "Stopped". Update the comment above it, which argues for the old words.
3. Search `app/lib` for "Waiting on you" and "Agents working". Leave the Timeline's spans and the bots tab.

**Tests.**

- `the phone's groups are the wide list's`
- `a stopped item is under Stopped on the phone`
- `an item's header says what its group says`

**Verify.** The floor and work item tests.

**Commit.** `Work and Now: Task 1 — the names`

## Task 2 — One main button

**Goal.** W2.

**Files.** `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/factory/item_asks.dart`,
`app/test/ui/factory/` (the hold's tests), `app/test/support/screens.dart`.

**Steps.** Where the page draws a `HoldBlock` whose release is primary, give the page's asks and finish
card no primary action; change their emphasis and nothing else. Register a held, ready item as a
screen case.

**Tests.** `a held, ready item has one main button`, `the finish is still offered`,
`a ready item that is not held keeps its main button`.

**Verify.** The hold and work item tests.

**Commit.** `Work and Now: Task 2 — one main button`

## Task 3 — Moved marks from the start

**Goal.** W3.

**Files.** `app/lib/src/model/floor_seen_model.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/model/` (the seen model's test), `app/test/ui/now/`.

**Steps.**

1. Write `notice`, sharing the comparison with `beginLook`. It writes nothing to storage.
2. Call it when Now's data arrives: after the frame, and only when the orders changed. A look at Work
   in progress is left alone.

**Tests.** `notice marks a moved item without stamping it`, `notice does nothing for an unknown item`,
`Now shows the mark before Work is opened`, `opening the item clears it`.

**Verify.** The seen model's and Now's tests.

**Commit.** `Work and Now: Task 3 — moved marks from the start`

## Task 4 — Several at once

**Goal.** W4.

**Files.** `app/lib/src/model/bulk_hold.dart` (new), `app/lib/src/ui/floor/floor_screen.dart`,
`app/lib/src/ui/floor/floor_list.dart`, `app/lib/src/ui/factory/hold_sheets.dart`,
`app/test/model/bulk_hold_test.dart` (new), `app/test/ui/floor/`.

**Steps.**

1. Use the list's selection if it has one; the discard command already acts on several drafts, so look
   there first. If the list has none, add a *Select* choice to a row's menu, which puts a check before
   each row and a bar with the count, the actions and *Done*.
2. Offer an action only when each selected item's status offers `hold`, or each offers `release_hold`.
   Otherwise disable it, with the reason in its tooltip.
3. Let `showHoldSheet` take several subjects: the heading counts them, and one reason and end time go to
   all. A release asks how to continue once, for all.
4. Afterwards keep the failed rows selected, each with its reason in the row, and say
   "Held 4 of 5" in the bar.

**Tests.**

- `holds each in order and goes on past a failure`
- `one form holds three items`
- `a mixed selection cannot be held, and says why`
- `what failed stays selected with its reason`

**Verify.** The tests above, and pictures of the selection at 390 and 1440.

**Commit.** `Work and Now: Task 4 — several at once`

## Final verification

- `cd app && flutter analyze`, then the app's whole suite
- `git diff --check`

**Integration note.** The Overview page work also edits `work_item_screen.dart`. Task 2 is the only one
that touches the page's cards; keep it small.
