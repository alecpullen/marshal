# Threads on the phone, one row each: implementation plan

**Goal.** At 390 wide, a thread's work items row and a blank thread's settings each take one line.

**Spec.** `docs/threads-phone-polish/feature-spec.md` (H1 to H3).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to the sheet of items, to the menus' contents or to wide windows.

**Assumptions.** The model and effort are already one pick on a phone (`_picks(joined)` in
`talk_page.dart`); three picks and the paperclip are what wrap.

## Contracts

```dart
/// The thread's items in one short line for a narrow row: how many, and how
/// many stand at the first of these that any does — waiting on you, ready to
/// merge, running, queued. "all done" when every one has merged or closed.
String talkItemsWords(TalkWork? work, String host, List<ThreadItem> items);
```

`Composer` gains no parameter: `talk` with a narrow width already identifies this row.

## Task 1 — The work items row

**Goal.** H1.

**Files.** `app/lib/src/ui/marshal/talk_items.dart`, `app/test/ui/talk/items_test.dart`,
`app/test/support/talk_items.dart`.

**Steps.**

1. Rewrite `talkItemsWords` to its contract, counting by the group `_standing` works out and not by its
   words. Checks count as running. A stopped item counts as waiting on you. With no factory to ask it
   says only the count.
2. Draw the row's words on one line with an ellipsis.
3. Correct the fixtures the earlier work left inconsistent: a finished thread that says "1 ready to
   merge", and a one-item thread whose update says two asked.

**Tests.**

- `names what waits on the person first`, `then what is ready`, `then what runs`
- `says all done`
- `twelve items take one line at 390`

**Verify.** `flutter test test/ui/talk/items_test.dart`

**Commit.** `Threads on the phone: Task 1 — the work items row`

## Task 2 — A blank thread's settings

**Goal.** H2 and H3.

**Files.** `app/lib/src/ui/kit/composer.dart`, `app/lib/src/ui/marshal/talk_page.dart`,
`app/test/kit/composer_test.dart`, `app/test/ui/talk/` (the start page's test),
`docs/studio-flutter/design-system.md`, the gallery and its goldens.

**Steps.**

1. Below `Layout.narrow`, a talk's paperclip and picks go in a `Row`, not the `Wrap`. Measure each pick's
   own width. When their sum is more than the room, take from the longest until it equals the next, and
   go on, with a floor added to `tokens.dart` beside the other sizes.
2. Join model and effort with the effort last and never cut: only the model's name shortens.
3. A doubled text size may still wrap: a row that would need less than the floor falls back to today's
   `Wrap`.
4. Say it in the design system's entry for the composer.

**Tests.**

- `three settings and Send take one row at 390`
- `the longest name shortens first`
- `the effort is never cut`
- `twice the text size wraps instead of clipping`
- `a wide composer is unchanged`

**Verify.** The tests above, `flutter analyze`, and the pictures of the start page and of a thread with
items at 390 in both themes.

**Commit.** `Threads on the phone: Task 2 — a blank thread's settings`

## Final verification

- `cd app && flutter analyze`, then the app's whole suite, goldens on Linux
- `git diff --check`
