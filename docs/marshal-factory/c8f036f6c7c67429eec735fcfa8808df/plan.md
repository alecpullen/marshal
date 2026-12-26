# Studio: finishing the Order page and the Picture review sheet: plan

- **Goal:** make the six visual corrections in the spec, each through the kit.
- **Spec:** `docs/studio-order-finish/feature-spec.md` (O1–O6)
- **Base commit:** `2a00083e4` on `main`. Anchors for Tasks 1 to 4 were checked there. Task 5's sheet comes from pull request #830 (this item's need); its anchors were checked at that pull request's head, `cdb605c61`.
- **Non-goals:** daemon changes, new screens, changed wording, other uses of `RowItem.trailing`.
- **Assumptions:** #830 is in the branch this work starts from, so `app/lib/src/ui/project/picture_review_sheet.dart` exists. If it does not, stop and say so.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Use only the kit and `tokens.dart`; write no other number or
colour. Each kit change edits the matching row of that document's §5 table in
the same commit.

## Contracts

In `app/lib/src/ui/kit/menu.dart`, on `MenuChoice`:

```dart
/// A choice that opens another page rather than picking a value: drawn in
/// `accent`, under a line that parts it from the choices before it. It never
/// carries the check.
const MenuChoice.place(this.name, {required this.onSelect})
  : explanation = '',
    selected = false,
    place = true;

/// Whether this choice opens another page ([MenuChoice.place]).
final bool place;
```

The existing constructor sets `place = false` in its initializer list.

In `app/lib/src/ui/kit/menu.dart`, on `_MenuState`:

```dart
/// The gap a popover of [width] keeps to the left and right edges of a window
/// [window] wide: `Space.s8`, or half of what is left when there is less.
static double _edge(double window, double width);
```

In `app/lib/src/ui/kit/rows.dart`, on `RowItem` (an optional named parameter of
the main constructor, null in `RowItem.planned`):

```dart
/// A control at the row's right end, in the place of [value]: a `Toggle` that
/// sets what the row names. A row gives a [value] or a control, never both.
final Widget? control;
```

In `app/lib/src/ui/kit/btn.dart`, a changed meaning and no new signature:
`expand` together with `opens` is a field that shows a value: the label at the
left, the chevron at the right end, as wide as the space it is given. It is
`Sizes.control` high on a wide window and `Sizes.touch` below `Layout.narrow`.

## Task 1: *Next* is green

**Goal:** the row work goes to next stands out.

**Files:** `app/lib/src/ui/kit/order_list.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/inference_test.dart`, `app/test/goldens/`

**Steps:**

1. In `order_list.dart`, change `const Pill('Next')` to `const Pill('Next', status: Status.ready)`. Import `vocabulary.dart` if the file does not already.
2. In the design system's `OrderList` row, change "*Next* is a `Pill` at the title's right" to say that the `Pill` is in the ready colour.
3. Update the gallery goldens that show `OrderList`, on Linux.

**Tests**, in `app/test/kit/inference_test.dart`, which already tests `OrderList`:

- `Next is drawn in the ready colour`: with one row whose `next` is true, the one `Pill` has `status` equal to `Status.ready`.

**Verify:** `cd app && flutter test test/kit/inference_test.dart test/gallery_test.dart test/contrast_test.dart` passes.

**Commit:** `studio-order-finish: task 1 — Next is green`, with the trailer `Plan-step: 1`.

## Task 2: Model and Effort are fields

**Goal:** the add sheet's two pickers fill the sheet's width on every window.

**Files:** `app/lib/src/ui/kit/btn.dart`, `app/lib/src/ui/settings/order_add_sheet.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/btn_test.dart`, `app/test/ui/settings/order_add_sheet_test.dart`

**Steps:**

1. In `Btn.build`, read whether the window is narrower than `Layout.narrow` with `MediaQuery.sizeOf(context).width`. The least height stays `height` when it is given. Otherwise, when `expand && opens`, it is `Sizes.touch` on a narrow window and `Sizes.control` on a wide one. Every other case keeps the height it has now.
2. In the same method's `Row`, when `expand && opens`, use `MainAxisAlignment.start` and wrap the label in `Expanded` instead of `Flexible`, so the chevron ends at the right edge. Every other case keeps `Flexible` and its alignment. No caller passes both today, so nothing else changes.
3. Add to `Btn.expand`'s doc comment what it does together with `opens`, and the same sentence to the design system's `Btn` row.
4. In `order_add_sheet.dart`, give both `Btn`s inside the `Menu` anchors (`'Choose a model'` and `"The model's own"`) `expand: true`.

**Tests:**

- In `btn_test.dart`, `a field shows its value at the left and its chevron at the right`: `Btn('Haiku', opens: true, expand: true)` in a 300-wide box on a wide window is 300 wide and `Sizes.control` high, the label's left edge is within `Space.s16` of the button's left, and the chevron's right edge is within `Space.s16` of its right.
- In `btn_test.dart`, `a field takes the touch height on a phone`: the same button at `width: 390` is `Sizes.touch` high and still fills its box.
- In `order_add_sheet_test.dart`, `Model and Effort are as wide as the sheet`: at `width: 390`, after Claude agent is chosen, the buttons labelled `Choose a model` and `The model's own` have the same width as each other and as the `Rows` list above them. Give the file's `_open` helper an optional `width` that it passes to `pumpKit`.

**Verify:** `cd app && flutter test test/kit/btn_test.dart test/ui/settings/order_add_sheet_test.dart test/gallery_test.dart` passes.

**Commit:** `studio-order-finish: task 2 — Model and Effort are fields`, with the trailer `Plan-step: 2`.

## Task 3: The priority menu

**Goal:** a menu keeps off the window's edges, and *Change the order* reads as a way to another page.

**Files:** `app/lib/src/ui/kit/menu.dart`, `app/lib/src/ui/factory/priority_control.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/menu_test.dart`, `app/test/ui/factory/priority_control_test.dart`

**Steps:**

1. Add `_edge`. In the `overlayBuilder`, clamp `left` between `edge` and `info.overlaySize.width - width - edge`, where `edge` is `_edge(info.overlaySize.width, width)`. `_edge` never answers less than zero, and its upper bound is half the space left, so the clamp's lower bound never passes its upper one. When the menu is wider than the window, `left` is 0, as now.
2. Add `MenuChoice.place` and the `place` field.
3. In the popover's list of choices, draw a `Hairline` with `Space.s4` above and below it before a choice whose `place` is true, unless it is the first choice. In `_sheet`, which already draws a `Hairline` between choices, add nothing.
4. In `_Item`, draw the name of a `place` choice with `e.body.tint(e.accent)` when it has an `onSelect`. A disabled one stays muted.
5. In `priority_control.dart`, replace `MenuChoice('Change the order', '', onSelect: open)` with `MenuChoice.place('Change the order', onSelect: open)`.
6. In the design system's `Menu` row, add: a choice that opens another page is `MenuChoice.place`, last, under a line and in `accent`; and a menu keeps `Space.s8` from the window's edges.

**Tests:**

- In `menu_test.dart`, extend `near the right edge it stays on screen`: the popover's `DecoratedBox` ends at 390 less `Space.s8`.
- In `menu_test.dart`, `near the left edge it keeps its gap`: with the anchor at the top left of a 390-wide window, the popover starts at `Space.s8`.
- In `menu_test.dart`, `a choice that opens a page is under a line and in accent`: a menu of one `MenuChoice` and one `MenuChoice.place` has one `Hairline`, and the second name's colour is `accent`.
- In `priority_control_test.dart`, extend `each priority says its order`: the open `Menu`'s last choice has `place` true.

Other tests may measure a menu against its anchor. Where one now differs only by the new gap, correct its expectation; do not change the clamp for it.

**Verify:** `cd app && flutter test test/kit/menu_test.dart test/kit/new_button_test.dart test/ui/factory test/ui/floor test/ui/shell test/gallery_test.dart` passes.

**Commit:** `studio-order-finish: task 3 — the priority menu's gap and its way to the order`, with the trailer `Plan-step: 3`.

## Task 4: The chosen segment fills its half

**Goal:** on a phone the chosen segment's fill reaches the outline.

**Files:** `app/lib/src/ui/kit/segmented.dart`, `docs/studio-flutter/design-system.md`, new `app/test/kit/segmented_test.dart`

**Steps:**

1. The cause: below `Layout.narrow`, `Press` gives each segment a 44 by 44 target and centres the segment's 28-high `Container` in it, so the outline is 44 high and the fill is not. In `Segmented.build`, read whether the window is narrower than `Layout.narrow`. Give the `Container` a height of `Sizes.touch` when it is and `Sizes.control` when it is not, and on a narrow window a least width of `Sizes.touch`, through `constraints`. Do not change `Press`.
2. Add to the design system's `Segmented` row that each segment is `Sizes.touch` high on a narrow window.

**Tests**, in the new `app/test/kit/segmented_test.dart`, with `pumpKit` as the other kit tests use it:

- `on a phone the chosen segment fills the outline`: at `width: 390`, the `Container` that has the `selected` colour is as high as the whole `Segmented`.
- `on a wide window it is one control high`: at the default width, the `Segmented` is `Sizes.control` high.
- `choosing a segment answers its index`: a tap on the second label calls `onChanged` with 1.

**Verify:** `cd app && flutter test test/kit/segmented_test.dart test/kit/inference_test.dart test/gallery_test.dart` passes.

**Commit:** `studio-order-finish: task 4 — the chosen segment fills its half`, with the trailer `Plan-step: 4`.

## Task 5: The Picture review switch

**Goal:** the switch is at the right end of its row and nothing repeats its state.

**Files:** `app/lib/src/ui/kit/rows.dart`, `app/lib/src/ui/project/picture_review_sheet.dart`, `app/lib/src/ui/gallery/gallery.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/rows_test.dart`, `app/test/ui/project/picture_review_sheet_test.dart`, `app/test/goldens/`

**Steps:**

1. Add `RowItem.control`, with `assert(value == null || control == null)` in the constructor.
2. In `_Row.build`, after the block that draws `value`, draw `control` after a `SizedBox(width: Space.s12)`. It takes its own width and the name stays the row's one flexible child. The row itself has no `onTap` in this use; the control takes its own taps.
3. In `_PictureReviewBody`, on the row named `Look at the screens Argos took`, remove `value` and pass the same `Toggle` as `control` instead of `trailing`.
4. In the design system's `Rows` row, add: a `control` at the right end, in the value's place, for a switch that sets what the row names.
5. Add one row with a `Toggle` as its `control` to the gallery's `Rows` section, and update that golden on Linux.

**Tests:**

- In `rows_test.dart`, `a control is drawn at the right end`: at `width: 390`, the `Toggle`'s left edge is to the right of the name's, its right edge is within `Space.s16` of the row's, and tapping it calls its `onChanged`.
- In `picture_review_sheet_test.dart`, `the switch is beside its name and says its state once`: the `Toggle`'s vertical centre is within the row's name and description, and neither `On` nor `Off` is drawn as text.

**Verify:** `cd app && flutter test test/kit test/ui/project/picture_review_sheet_test.dart test/gallery_test.dart` passes.

**Commit:** `studio-order-finish: task 5 — the Picture review switch`, with the trailer `Plan-step: 5`.

## Final verification

```bash
cd app
dart format --output=none --set-exit-if-changed lib test
flutter analyze
flutter test
```

Then render the changed screens from the repository root and look at each one
at 1440 and 390 wide, beside the pictures attached to this item
(4 the phone list, 5 the add sheet, 6 the priority menu):

```bash
scripts/ui-shots.sh --review "Inference order · add sheet · provider chosen" "Inference order · agent full" "work item · priority menu open" "project · defaults · picture review"
```

## Integration note

Only the app, its tests and the design system change. No contract, route or
stored data changes, so an older daemon serves this app unchanged.
