# The work item page in plain words

**Goal:** the page opens with the plan's goal alone, keeps its ID and branch in a menu, and shows one short card for a ready stack.

**Spec:** `docs/studio-item-page-words/feature-spec.md` (IW1–IW4)

**Factory key:** `studio-item-page-words`

**Needs:** `fdd7936ece42dff04dc360eb2a4e5157`, *Reviewing a draft opens over the page you are on*, which changes the same page

**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`

**Non-goals:** the bottom item of a stack; the merge itself; the tabs; the Work list.

**Assumptions, verified at the base:**

- `factoryPlanGoal` (`web/bridge/factory_overview.go`) joins every line after `**Goal:**` up to a blank line. Many plans put `**Spec:**` and the other labels on the next lines with no blank line between, so all of them are joined.
- `WorkItemHeader` draws the ID in `_breadcrumb` and in `_barMeta`, both through `_id`. `WorkItemScreen._overviewProperties` and the older list in `_properties` draw *Branch*.
- `_headerActions` builds the `⋯` menu for a wide window and a phone alike. `_header` passes `const []` instead when the item is discarded.
- `ItemAskController.lifted` is the one source of the buttons that move from the first card to the header. `_card` skips as many of its own as were lifted.
- In `work_item_model.dart` the completion ask of an item that is not at the bottom of a ready stack has *Merge stack (N)* as its only primary action. `bottomOfStack` and `stackCount` tell the two apart.
- `MergeOrderNeed.label` is the title with the short ID in brackets. Other sentences use it, so it stays.

`web/` is standard library only. Commit each task with the subject `studio-item-page-words: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_overview.go
// factoryPlanLabel matches a line that starts one of a plan header's bold
// labels: "**Spec:** …", "**Base commit.** …".
var factoryPlanLabel = regexp.MustCompile(`^\*\*[A-Z][^*]{0,60}[.:]\*\*`)
```

```dart
// app/lib/src/model/merge_order.dart, on MergeOrderNeed
/// The title alone in quotation marks, or the short ID when it is not loaded.
String get name;

// app/lib/src/model/merge_order.dart
/// The title of a ready item's card when everything under it is ready too.
String stackReadyTitle(MergeOrder order);

/// The sentence under [stackReadyTitle].
String stackReadyBody(MergeOrder order);

// app/lib/src/model/work_item_model.dart
/// Whether [ask] is the finish of an item built on others that are all ready:
/// its card is short and keeps its own buttons (IW3).
bool isStackFinish(Ask ask);
```

`isStackFinish` is true for a completion ask whose first action is primary and labelled `Merge stack (`….

## Task 1: The goal stops at the next label

**Goal:** IW1.

**Files:** `web/bridge/factory_overview.go`, `web/bridge/factory_overview_test.go`

**Steps:** in both loops of `factoryPlanGoal` that gather a paragraph, also stop at a line that `factoryPlanLabel` matches after trimming.

**Tests**, as rows of the table that already calls `factoryPlanGoal`:

- `labels on the next lines`: "**Goal:** One thing.\n**Spec:** `a.md`\n**Needs:** none" gives "One thing."
- `a goal over two lines before a label` gives both lines, joined.
- `bold words inside the goal`: a continuing line that starts "**Only** this" is kept.

**Verify:** `go test ./web/bridge -run Overview`

## Task 2: The ID and the branch move to the menu

**Goal:** IW2.

**Files:** `app/lib/src/ui/factory/work_item_header.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/test/ui/factory/work_item_screen_test.dart`, `app/test/ui/factory/work_item_overview_test.dart`, `docs/studio-flutter/design-system.md`

**Steps:**

1. Remove `_id`, and its use in `_breadcrumb` (with the slash before it) and `_barMeta`. Remove `WorkItemHeader.id` and its argument.
2. Remove the two *Branch* properties.
3. At the end of the menu in `_headerActions`, before *Stop the work*, add `Copy ID` ("The item's full ID") and, when `item.branch` is not blank, `Copy branch name` (the branch itself as the explanation). Each only writes to the clipboard, as the header's ID does now. A hold does not refuse them, so build them with `MenuChoice`, not with `choice`.
4. A discarded item's menu holds those two choices and nothing else. Two places hide the menu from it now: `_header` passes `const []`, and the phone's header, near the top of the method that calls `_headerActions` first, skips the `Menu` when `discarded` is true.
5. In `design-system.md`, the work item header's entry says where the ID and branch are.

**Tests:**

- `the page does not show the item's ID or branch`, at 1440 and at 390.
- `the menu copies the ID` and `the menu copies the branch name`: the clipboard holds each.
- `a discarded item still offers Copy ID`.

Change the tests that look for the ID or *Branch* on the page to use the menu.

**Verify:** run `app/test/ui/factory`, `app/test/tooltips_test.dart` and `app/test/words_test.dart`.

## Task 3: One card for a ready stack

**Goal:** IW3, IW4.

**Files:** `app/lib/src/model/merge_order.dart`, `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/item_asks.dart`, `app/test/ui/factory/item_asks_test.dart`, `app/test/ui/factory/work_item_screen_test.dart`, `app/test/support/screens.dart`

**Steps:**

1. The words, exactly:
   - one need: title `It is built on “X”, which has not merged yet`; body `That one is ready too. Merge stack merges them in order.`
   - more: title `It is built on “X” and “Y”, which have not merged yet`; body `Those are ready too. Merge stack merges them in order.`
2. In `work_item_model.dart`, when `order.blocked`, `stackCount >= 2` and not `bottomOfStack`, with no merge under way, the completion ask takes `stackReadyTitle(order)` and `stackReadyBody(order)` as its whole title and body. Its actions stay as they are.
3. `ItemAskController.lifted` answers `const []` for an ask that `isStackFinish`. The card then draws every button, and the header has none.
4. In `_card`, `orderDetail` is null for such an ask.
5. Register a work item screen state `ready, built on a ready item` in `screens.dart`, from the fixture the *Merge stack* tests use.

**Tests**, in `item_asks_test.dart`:

- `a ready stack's card names the other item without its ID`.
- `its Merge stack button is in the card`, and `it lists no rows`.
- `two needs are named together, in the plural`.
- `an item whose need is not ready keeps the longer card`.

In `work_item_screen_test.dart`: `the header has no button while the stack card has them`.

**Verify:** run `app/test/ui/factory`, `app/test/ui/palette` and `app/test/states_test.dart`.

## Final verification

- `go vet ./... && gofmt -l web` prints nothing.
- `go test ./web/bridge -run 'Overview|Factory'`
- Run the whole of `app/test`, without the browser tests.

## Integration note

The palette and a row's swipe also read `allActions`, which does not go through `lifted`, so *Merge stack* stays available there.
