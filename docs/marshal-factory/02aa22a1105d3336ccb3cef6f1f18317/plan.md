# Nothing in the Studio is left unexplained — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `studio-tips-everywhere`
**Needs** `work-item-outline` (its `Peek` and `WorkRow.peeked`).
**Base commit:** `main` at `bff4a4a6192a2803f63dc7d12581b0774e758435`, with `work-item-outline` merged. Re-find each anchor.
**Skill:** `marshal-writing-plans`

## Goal

Cut text, disabled buttons and ages explain themselves on every screen, and a test fails when one does not (spec T1–T8).

## Non-goals

Tooltips on pressable buttons with words, durations, new wording for existing tooltips, any daemon or wire change, and
any change of layout, size or colour.

## Assumptions (verified at the base)

- Read `docs/studio-flutter/design-system.md` before Task 1: §8 words, §9 tooltips, §10 how the kit grows, §11 tests.
- `app/test/tooltips_test.dart` pumps every case of `app/test/support/screens.dart` at 390, 800 and 1440 and walks the
  tree in `untipped`. It pumps **one** frame.
- `TextOverflow.ellipsis` appears in about 85 files under `app/lib/src/ui/`, most of them once or twice. `git grep -c
  "TextOverflow.ellipsis" -- app/lib/src/ui` lists them.
- `app/test/design_rules_test.dart` holds the source rules, each a `test(…)` that scans `lib/src/ui/`.
- `Tip` nests: inside another `Tip` or a `Peek`, only the innermost answers a hover. So a tooltip must exist only while
  text is really cut, or it would hide the one around it.
- `_CutText` in `work_row.dart` picks a shorter sentence for its width with a `LayoutBuilder`. A `LayoutBuilder` throws
  inside `IntrinsicWidth` or `IntrinsicHeight`, so it is not a pattern for the whole app.
- `RenderParagraph.didExceedMaxLines` says, after layout, whether text was cut.
- `Btn` is in `app/lib/src/ui/kit/btn.dart`; with no `onTap` it is disabled. `AskAction.note` and
  `_selectionBar` in `floor_screen.dart` are existing ways of giving a reason.
- `exactTimeLabel(DateTime)` in `app/lib/src/model/work_item_model.dart` words an exact time. `ActivityRow` already
  has `ageTip`; `FloorListRow.since` and `NowEntry.since` hold the time behind a row's age.

## Contracts

`app/lib/src/ui/kit/cut_text.dart`:

```dart
/// Text that may be shortened with "…" (design-system.md §5, §9). While it is
/// cut it carries a [Tip] with all of it; while it fits it carries none. It is
/// the only way the app cuts text.
class CutText extends StatefulWidget {
  const CutText(
    this.text, {
    super.key,
    this.style,
    this.maxLines = 1,
    this.textAlign,
    this.strutStyle,
    this.softWrap,
    this.tip = true,
  }) : span = null;

  const CutText.rich(
    InlineSpan this.span, {
    super.key,
    this.style,
    this.maxLines = 1,
    this.textAlign,
    this.strutStyle,
    this.softWrap,
    this.tip = true,
  }) : text = null;

  final String? text;
  final InlineSpan? span;
  final TextStyle? style;
  final int maxLines;
  final TextAlign? textAlign;
  final StrutStyle? strutStyle;
  final bool? softWrap;

  /// False only where the whole text is one press away in the same place, or a
  /// [Peek] says it (spec T3). Say which in a comment beside it.
  final bool tip;
}
```

`Btn` and `Btn.primary` gain:

```dart
  /// Why the button cannot be pressed, said in a [Tip] while [onTap] is null
  /// (spec T4). Ignored while it can be.
  final String? reason;

  /// Whether the reason is already in words beside the button, so it needs no
  /// tooltip.
  final bool reasonShown;
```

`WorkRow`, `PhoneRow` and `TalkRow` gain `final String? ageTip;`, the exact time behind the age, as `ActivityRow` has.

## Task 1: CutText, and every cut goes through it

**Goal:** all cut text says itself in full (T1–T3).

**Files:** new `app/lib/src/ui/kit/cut_text.dart`; `kit.dart`; every file the `git grep` above lists;
`gallery.dart` and its goldens; `design-system.md`; `app/test/design_rules_test.dart`; `app/test/tooltips_test.dart`; new
`app/test/kit/cut_text_test.dart`.

**Steps**

1. Write `CutText`. Draw a `Text` with `TextOverflow.ellipsis` inside a small render proxy that, after layout, reads the
   paragraph's `didExceedMaxLines`. When the answer changes, set state after the frame, and wrap the text in a `Tip` with the
   plain text only while it is cut. Intrinsic sizes and baselines pass straight through. No `LayoutBuilder`.
2. Replace every `Text` that uses `TextOverflow.ellipsis` with `CutText`, keeping its style, line count and place in the
   layout. Where a `Tip` with the same words already wraps it, remove that `Tip`.
3. `tip: false`, each with its reason in a comment: `WhyBlock`'s excerpt, the composer's own text, a `flush` or `peeked`
   `WorkRow`, and any text inside a control whose own `Tip` already contains all of it. Use it nowhere else.
4. `_CutText` in `work_row.dart` keeps choosing the sentence and draws it with `CutText(tip: false)`; its own `Tip` stays.
5. Add the source rule `text is cut only by CutText`: `TextOverflow.ellipsis` and `TextOverflow.fade` appear only in
   `cut_text.dart`.
6. In `tooltips_test.dart` pump a second frame, then report every paragraph that exceeded its lines with no `Tip` above it
   and no `CutText(tip: false)` around it.
7. §5 table row, §9's tooltip list, the §11 rows, a gallery case with a cut and an uncut text, and the goldens.

**Tests** (`cut_text_test.dart`)

- `cut text says all of it in a tooltip`
- `text that fits has no tooltip`
- `it gains the tooltip when its space shrinks and loses it when it grows`
- `text that fits leaves the tooltip around it alone`
- `it lays out inside IntrinsicWidth and IntrinsicHeight`
- `a rich text's tooltip is its plain words`
- `tip: false never adds one`

**Verify:** `cd app && flutter test test/kit test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart test/gallery_test.dart`

**Commit:** `Tips everywhere: cut text says itself` with trailer `Plan-step: 1`

## Task 2: a disabled button says why

**Goal:** no button is disabled without a reason (T4, T5).

**Files:** `btn.dart`; `app/test/kit/btn_test.dart`; the screens below; `app/test/support/screens.dart` and its fixtures;
`tooltips_test.dart`; `design-system.md`.

**Steps**

1. Add `reason` and `reasonShown` to `Btn`. With no `onTap` and a non-empty `reason`, the button sits in a `Tip` and its
   semantics hint is the reason.
2. In `tooltips_test.dart`, report a `Btn` with no `onTap`, no `Tip` inside or directly around it, `reasonShown` false, and a
   label that does not end in "…". Run it, and go through what it reports.
3. For each report decide which it is. **The page passes an action and only the sample data does not:** give the fixture a
   no-op callback. **The page really disables it:** pass `reason` from the condition that disabled it, or set `reasonShown`
   when the words are already beside it. **It can never be pressed there:** ask whether it should be drawn; if the design
   document says so, give the reason, otherwise leave it out as its neighbours do.
4. Known real cases: the save buttons in Settings and a project's defaults ("Nothing has changed", or the field that is
   wrong), *Add provider*, *Save draft* in the environment designer, *Approve the selected* ("Choose at least one"), *Write a
   preference* and the preference cards while their data is stale, *Reset* and *Withdraw the acknowledgement* in the
   hand-off form, *Grant factory work*, *Merge and complete* and *Accept and mark ready* on the item page, and the choices in
   the retry form's thinking menu.
5. Move the places that wrap a disabled `Btn` in a `Tip` by hand (`_selectionBar`, `pr_card.dart`) onto `reason`.

**Tests**

- `btn_test.dart`: `a disabled button says its reason`, `a button that can be pressed does not`,
  `the reason is its semantics hint`
- One test in the settings, project defaults, approve-together and hand-off suites:
  `the disabled <button> says what would enable it`, checked in two states where two reasons exist

**Verify:** `cd app && flutter test test/kit/btn_test.dart test/tooltips_test.dart test/states_test.dart test/ui`

**Commit:** `Tips everywhere: a disabled button says why` with trailer `Plan-step: 2`

## Task 3: an age says the exact time

**Goal:** every "since when" has its exact time (T6).

**Files:** `work_row.dart`, `talk_row.dart`, `phone_row.dart`, `floor_list.dart`, `now_list.dart`, `now_phone.dart`,
`app/lib/src/ui/marshal/talk_list.dart`, `watch_panel.dart`, `talk_items.dart`, `now_detail.dart`, `triage_deck.dart`, the
Settings audit list, `overview_sections.dart`; `tooltips_test.dart`; `design-system.md`.

**Steps**

1. Add `ageTip` to the three rows and put a `Tip` on the age when it is given. On a `flush` phone row draw none: holding the
   row opens its sheet.
2. Pass `exactTimeLabel` of the time the age was worked out from, at every caller that has it. Where a view model carries
   only the words, add the `DateTime` beside them; do not parse words back into a time.
3. In `tooltips_test.dart`, report a `WorkRow` that is not `flush`, a `TalkRow` or an `ActivityRow` whose age is not empty or
   "–" and whose `ageTip` is null. Give fixtures the times they lack.
4. Say in §8 which times are ages and which are durations.

**Tests**

- `work_row_test.dart`: `the age says the exact time`, `a phone's row does not`
- `floor_list_model_test.dart` or its UI suite: `a row's exact time is when its wait began`
- `now_list_test.dart`: `an entry with no time has no tooltip on its age`

**Verify:** `cd app && flutter test test/kit test/ui/now test/ui/floor test/ui/marshal test/tooltips_test.dart`

**Commit:** `Tips everywhere: an age says the exact time` with trailer `Plan-step: 3`

## Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
```

Look at the gallery goldens' diffs: only the added cases may differ. A change to an existing picture means the layout
moved, which this plan does not allow.

## Integration note

Task 1 touches most files under `app/lib/src/ui/`, one line or two in each. On a conflict take the other side's change and
replace its `Text` with `CutText` again; the source rule finds any that were missed.
