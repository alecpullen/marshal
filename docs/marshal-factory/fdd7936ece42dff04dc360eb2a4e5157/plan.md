# Reviewing a draft opens over the page you are on

**Goal:** reading and approving a draft happens in a sheet, and the page behind it stays as it was.
**Spec:** `docs/studio-review-sheet/feature-spec.md` (RS1–RS7)
**Factory key:** `studio-review-sheet`
**Needs:** none
**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`
**Non-goals:** new content in the review; the plans card in a thread; any bridge change.

**Assumptions, verified at the base:**

- Every way in is a `Place.review(...)`: `LinkScope.open` in `work_item_place.dart`, and `_go` or `navigation.go` in `app/lib/src/ui/shell/shell.dart`. An address is adopted through `_adoptPlace`, `_adoptRouted` or `_adoptStartPage`, and `Studio.didUpdateWidget` runs whenever the address changes, also after the shell wrote it.
- `_reviewPlace` in `shell.dart` builds `ReviewPlace` (`app/lib/src/ui/places/review_place.dart`), which draws `DraftReviewScreen` (`app/lib/src/ui/factory/draft_review_screen.dart`).
- A `Sheet` is a route of the root navigator, outside the Studio's subtree. It sees none of the shell's scopes, such as `LinkScope` and `TopBarScope`, and is not rebuilt when the shell is.
- On a wide window a `Sheet` takes its content's height. `DraftReviewScreen` needs a bounded height, because its body is `Expanded` between a fixed head and foot.
- Closing a worker replaces the address instead of adding to the history (`_go`, `_writeAddress(replace: true)`).

## Contracts

```dart
// app/lib/src/ui/kit/sheet.dart, a new field of Sheet
/// At and above `Layout.narrow`: fill the height the window leaves, less its
/// margins, whatever the content's own height. Below it, nothing changes.
final bool fullHeightWide; // default false
```

```dart
// app/lib/src/ui/tokens.dart, in Layout
/// The review sheet: the reading column and its two sides.
static const double reviewSheet = reading + 2 * pageSide;
```

```dart
// app/lib/src/ui/places/review_place.dart
/// The draft under review and what steps through them, for the sheet.
/// Replaces the onOpen, onBack and onDone callbacks' navigation: onOpen moves
/// the sheet to another draft, and onClose closes it.
final void Function(DraftRef draft) onOpen;
final VoidCallback onClose;
```

`DraftReviewScreen` loses `onBack`, `backLabel`, `position`, `count`, `onPrevious` and `onNext`, and gains `onClose`. The count and steps move to a widget of their own in the same file, for the sheet's header:

```dart
/// "2 of 5" and the two steps; draws nothing for one draft.
class DraftReviewSteps extends StatelessWidget
```

## Task 1: A sheet that fills the window

**Goal:** the kit can draw RS2.
**Files:** `app/lib/src/ui/kit/sheet.dart`, `app/lib/src/ui/tokens.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/sheet_test.dart`, the gallery's `Sheet` pictures, `docs/studio-flutter/design-system.md`

**Steps:**

1. Add `fullHeightWide` and honour it in `_Framed`, beside the existing `fullHeightNarrow` rule. Add the token.
2. Describe the field in the design system's `Sheet` row, and say there that a confirmation may open over a `fullHeightWide` sheet and returns to it.
3. Add the variant to the gallery's `Sheet` section and regenerate that section's pictures.

**Tests**, in `sheet_test.dart`:

- `a fullHeightWide sheet keeps its height for short and long content`.
- `a fullHeightWide sheet changes nothing below narrow`.

**Verify:** run `app/test/kit/sheet_test.dart` and `app/test/gallery_test.dart`.

## Task 2: The review, drawn for a sheet

**Goal:** RS3, RS4.
**Files:** `app/lib/src/ui/factory/draft_review_screen.dart`, `app/lib/src/ui/places/review_place.dart`, `app/test/support/review_screens.dart`, `app/test/support/screens.dart`, `app/test/ui/factory/draft_review_screen_test.dart`, `app/test/ui/places/review_place_test.dart`

**Steps:**

1. `DraftReviewScreen` draws no bar and no back link. Its empty state's action is *Close*. The draft's title, its one line of facts, *Approve … together*, the tabs, the body and the footer stay as they are.
2. Move the count and steps into `DraftReviewSteps`, with their present tooltips.
3. `ReviewPlace` stays the one that reads the store. It offers what the header needs to its parent, so the sheet's header and body always name the same draft.
4. After an approval, a discard or *Not now*, `ReviewPlace` opens the next waiting draft as today. With none left it calls `onClose`.
5. The registered review screens draw the review inside the `Sheet` Task 3 uses, for each state and tab they have now, at the same sizes.

**Tests:**

- `approving the last draft closes the review`, in `review_place_test.dart`.
- `Not now on the only draft closes the review`.
- `the header and the body name the same draft after a step`.
- The existing tests keep their meaning. The one for an address that names no draft expects *Close*.

**Verify:** run both test files, and the states and overflow tests for the review screens.

## Task 3: The shell opens it over the page

**Goal:** RS1, RS2, RS5, RS6, RS7.
**Files:** `app/lib/src/ui/shell/shell.dart`, new `app/test/ui/shell/review_sheet_test.dart`, `app/test/ui/places/review_place_test.dart`, `docs/studio-flutter/design-system.md`, `docs/issue-drafts/feature-spec.md`

**Steps:**

1. A review is never the shell's `_place`. Keep the open review's place in a field of its own, in a notifier the sheet listens to.
2. `_go` and every path that adopts an address send a `Place.review` to one function. It sets the notifier, and opens the sheet if none is open. It does not ask the unsaved-edits guard, because the page behind is not left. A second review while the sheet is open changes the draft in the same sheet.
3. When the address that started the Studio is a review, the page behind is `Place.floor()`. The sheet opens after the first frame.
4. Opening writes the review's address as a new entry. Moving to another draft replaces it. Closing replaces it with the address of the page behind. `didUpdateWidget` ignores an address that the open review already has.
5. Any other place reaching `_go` or the adopt paths closes the sheet first, with any confirmation above it. So Back in a browser closes the review, and a link in the review opens its place. Close only this sheet's own route, never one that was open below it.
6. Open it with `Sheet.showLive` listening to the notifier and the factory store, with `title: 'Review'`, `DraftReviewSteps` as `headerTrailing`, `scrollable: false`, `fullHeightNarrow: true`, `fullHeightWide: true` and `maxWidth: Layout.reviewSheet`. Give its content the scopes the *Thread* tab and links need, `LinkScope` among them, because the sheet is outside the shell.
7. When the sheet closes by itself, clear the field and write the address in one place, whichever way it was closed.
8. In the design system, say in the Work section that a draft is reviewed in a sheet over the page. In the issue-drafts spec, I1 says "one review" in place of "one page" and names this spec.

**Tests**, in `review_sheet_test.dart`, with the whole Studio on fake services:

- `Review on Work opens over Work`: Work is still in the tree, with its filter and scroll offset, and after closing they are the same.
- `Close, Escape and a click outside each leave the draft waiting`.
- `a step keeps one sheet open and replaces the address`.
- `an address that names a draft opens Work with the review over it`.
- `going back to the page's address closes the review`.
- `Ask for a change closes the review and opens Marshal`, for a draft with no thread.
- `a link in the Thread tab closes the review and opens its place`.
- `words typed in the Thread tab are there when the review opens again`.
- `Discard asks over the review, and Cancel returns to it`.
- `a draft approved elsewhere says so in the open review`.

**Verify:** run `app/test/ui/shell` and `app/test/ui/places`.

## Final verification

- The analyzer reports nothing in `app/`.
- The design rules, tooltips, states, boundary, words and gallery tests in `app/test/`, and everything under `app/test/ui/shell`, `app/test/ui/places` and `app/test/ui/factory`.
- `scripts/ui-shots.sh` renders the review at 1440 and at 390 wide. Look at both: the page behind is visible and dimmed on the wide one, and the four buttons are on screen without scrolling.

## Integration note

Addresses are unchanged, so links in notifications and threads keep working. The screens still to come for issue drafts (Summary, Decisions, Issue) are tabs of this same review.
