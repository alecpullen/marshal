# Factory merge stack 2: the button, the sheet and the progress

**Goal:** a person merges a stack from an item's page or the Work list, and sees how far it is.
**Spec:** `docs/factory-merge-stack/feature-spec.md`, M1 to M3 and M9 to M13
**Factory key:** `factory-merge-stack-2`
**Needs:** `factory-merge-stack-1`
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** any change to the daemon; the Now page; merging items of two projects; a new kit component.

**Approved pictures:** `stack-ready-wide`, `stack-bottom-dark`, `stack-sheet-wide`, `stack-running-wide`, `stack-stopped-wide`, `stack-sheet-phone`. Build the card, the sheet and the grouped rows as they show them, with the kit's pieces, colours and sizes. The rest of the page in the pictures is simplified: keep the present header, tabs and Overview.

**From the item it needs:**

- `BridgeClient.factoryStackPreview(id)` answers `FactoryStackPreview{rows, blocked}`. Each row has `itemID`, `title`, `version`, `number`, `url`, `headSHA`, `needs`, `checks`, `findings` and `blocked`, in merge order.
- `mergeFactoryStack(FactoryStackMergeRequest{requestID, strategy, items})` starts it, and `stopFactoryStack(id)` ends it for what has not been sent.
- `FactoryItem.completion.stack` is `FactoryStackMerge{id, items, state, reason}` on every item it covers. `state` is waiting, merging, merged or stopped.

**Assumptions, verified at the base:**

- `asksOf` in `app/lib/src/model/work_item_model.dart` builds the ready card from `mergeOrderOf` and `dependentsOf`, and `item_asks.dart` draws it and runs its actions. On an item built on another, *Merge and complete* is drawn disabled and the primary opens the other item.
- The Studio's own merge always squashes (`mergeAndComplete` in `app/lib/src/model/factory_store.dart`), and nothing tells the app which styles a repository allows. The daemon takes `merge`, `squash` and `rebase`.
- `floorListGroups` builds the Work list's groups, and `FloorList._group` draws each `FloorListRow` as a `MotionRow`. `isListedReady` says whether an item is ready there.

Commit each task with the subject `factory-merge-stack-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/stack_merge.dart (new)

/// The ready items [item] would merge with, in merge order and itself included:
/// what it is built on, and what is built on it. Empty when there are fewer
/// than two, or when one it is built on is not ready.
List<FactoryItem> readyStackOf(
  FactoryItem item, {
  required List<FactoryItem> items,
  required bool Function(FactoryItem item) ready,
});

/// Where a stack stands, read from the items it covers.
@immutable
class StackProgress {
  const StackProgress({
    required this.id,
    required this.rows,
    required this.merged,
    required this.state,
    required this.line,
    this.reason = '',
  });

  final String id;
  final List<({String itemID, String title, int number, FactoryStackMergeState state, String line})> rows;
  final int merged;

  /// running, stopped or done.
  final StackProgressState state;

  /// "Merged 1 of 2. Waiting for checks on #17."
  final String line;
  final String reason;
}

enum StackProgressState { running, stopped, done }

/// The stack [item] is part of, or null.
StackProgress? stackProgressOf(
  FactoryItem item, {
  required List<FactoryItem> items,
  FactoryItemStatus? Function(String itemID)? status,
});

/// The sheet's model: the preview, what is left off, the style, and the press.
class StackMergeModel extends ChangeNotifier {
  StackMergeModel({
    required String itemID,
    required Future<FactoryStackPreview> Function(String itemID) preview,
    required Future<FactoryStackMergeAnswer> Function(FactoryStackMergeRequest request) merge,
  });

  List<FactoryStackPreviewRow> get rows;
  bool isOff(String itemID);

  /// Whether a row can be left off or put back: no kept row needs it.
  bool canLeaveOff(String itemID);
  void toggle(String itemID);
  String strategy; // squash until the person chooses another

  /// Why it cannot be pressed, or null.
  String? get blocked;
  bool get sending;
  String? get failure;
  Future<bool> press();
}

// app/lib/src/ui/factory/stack_merge_sheet.dart (new)
Future<void> showStackMergeSheet(BuildContext context, StackMergeModel model);

// app/lib/src/ui/factory/stack_progress_card.dart (new)
class StackProgressCard extends StatelessWidget {
  const StackProgressCard({super.key, required this.progress, this.onOpenItem, this.onStop});
}
```

`FloorListGroup` gains `final List<List<FloorListRow>> stacks`, the rows of its `rows` that belong together, in merge order.

## Task 1: The models

**Goal:** everything the screens say is worked out and tested without a widget.
**Files:** `app/lib/src/model/stack_merge.dart`, `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/floor_list_model.dart`, `app/test/model/stack_merge_test.dart`, `app/test/model/merge_order_test.dart`, `app/test/model/floor_list_model_test.dart`.

**Steps:**

1. `readyStackOf` follows `stack.needs` that have not merged down, and the items that name this one up. It orders as the daemon does: each after its needs. Items of another repository never join.
2. `stackProgressOf` reads `completion.stack` of each item the stack names. An item that is gone counts as merged only when its own record says so. The line for a running stack names the first item that has not merged and what it waits for: its rebase, its checks (with the count from its status), or its merge.
3. On the completion ask, with a ready stack of two or more: an item built on others gets *Merge stack (N)* as its primary, in place of the disabled *Merge and complete* and the button that opens the other item. The item at the bottom keeps *Merge and complete* first and gets *Merge stack (N)* second. Without a ready stack the card stays as it is, so it still names the item that comes first.
4. While a stack is running, the item's ask has no actions.
5. `floorListGroups` fills `stacks` for the Ready group, and for the items of a running stack wherever they are listed. Rows of one stack stand next to each other at the place of the first.

**Tests:** a chain of two and of three from each end; one that is not ready; two items built on the same one; another repository; the line for each wait; a stopped stack with its reason; the actions of step 3; the grouping of step 5.

**Verify:** `cd app && flutter test test/model/stack_merge_test.dart test/model/merge_order_test.dart test/model/floor_list_model_test.dart`

## Task 2: The sheet and the item's page

**Goal:** the press and its progress are on the work item.
**Files:** `app/lib/src/ui/factory/stack_merge_sheet.dart`, `app/lib/src/ui/factory/stack_progress_card.dart`, `app/lib/src/ui/factory/item_asks.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/test/ui/factory/stack_merge_sheet_test.dart`, `app/test/ui/factory/item_asks_test.dart`, `app/test/support/screens.dart`.

**Steps:**

1. The sheet reads the preview when it opens and draws the kit's loading rows meanwhile. Its title is *Merge N pull requests in order*. Each row has its title, its number, "Review passed" with the count of small notes, and its checks. A row others need says "Goes first: #17 needs it"; any other can be left off and put back.
2. Under the rows stand the merge style, as `Segmented`: Squash (chosen), Merge and Rebase, and the sentence "It stops if a rebase changes the reviewed work or a check fails. What has merged stays merged."
3. The primary is *Merge N and complete*. With one row left it is *Merge and complete*, and it sends that item's ordinary merge. A blocked row draws its reason, and the primary is disabled with it.
4. A press closes the sheet once the daemon accepted it. A conflict reads the preview again, keeps the sheet open and says which item changed.
5. `StackProgressCard` stands where the ready card does while `stackProgressOf` is not null and the item is not closed: a heading (*Merged 1 of 2*, *The stack stopped after 1 of 2*, *Both are merged*), one sentence, a row for each item that opens it, and *Stop after this one* while it is running. A stopped one shows the reason on the row it stopped at. A stopped item that is ready again keeps its ordinary merge under the card.
6. Register the sheet and the card in `screens.dart` for loading, ready, blocked, running, stopped, stale and error, at both widths.

**Tests:** the request carries versions, heads and order; leaving off and putting back; one row left; a conflict; *Stop after this one*; the card for each state.

**Verify:** `cd app && flutter test test/ui/factory test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart`

## Task 3: The Work list

**Goal:** ready items that build on each other stand together, with one button.
**Files:** `app/lib/src/ui/floor/floor_list.dart`, `app/lib/src/ui/places/work_place.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/ui/floor/floor_list_test.dart`, `docs/studio-flutter/design-system.md`.

**Steps:**

1. Draw each entry of `stacks` as one `Box` around its rows. The first row's line reads "Merges first · #16" and the others' "Built on the one above · #17". Rows keep their keys, selection, menu and keyboard order.
2. The foot of the box has "Built on each other" and *Merge stack (N)*, which opens the same sheet. For a running stack it has the progress line and no button.
3. A folded group folds its boxes too. A stack in a filtered list shows only the rows the filter keeps, and no button when one is missing.
4. Describe the grouped rows in the design system's section on the Work list.

**Tests:** the box holds both rows in order; the button opens the sheet for the top item; a running stack; a filter that hides one; moving with the keyboard through the box; a phone's width without overflow.

**Verify:** `cd app && flutter test test/ui/floor test/design_rules_test.dart test/tooltips_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render the item's page at both ends of the stack, the sheet, the running and stopped cards and the Work list, on a wide window and a phone, in light and dark. Compare them with the approved pictures.

**Integration note:** a daemon without the routes serves no `completion.stack`. When the preview answers 404, the sheet says "Update Marshal on this host to merge a stack." and offers nothing.
