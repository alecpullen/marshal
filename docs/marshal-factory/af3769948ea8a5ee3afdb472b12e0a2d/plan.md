# Studio kit: status marks, stage words, ask meta and order summary

**Factory key** `studio-kit-marks`
**Needs** None. **Not alongside** `e6abe8d6f44d2529623bb0c804924097`, `144632c889bb53c58988378430c73e07`, `19febe0d99e481ce5bb1d19bc6a79cec`.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `07c4bfe02`.
**Executed as** one commit per task, `studio-kit-marks: task N — <title>`.

**Goal** Four kit components fix the review's three Noticeable findings and two
of its Minor ones at the component: `Dot` draws a check for Ready and a cross
for Failed, `StageStrip` keeps every stage word on one line and whole in its
tooltip, `AskCard`'s meta row spans the card so the wait sits at the right end,
and `OrderCard`'s summary is whole in its tooltip. One task regenerates the
gallery goldens these changes move, so the PNGs are touched once.

**Tech stack** Dart / Flutter 3.50 (the Studio in `app/`), the kit in
`app/lib/src/ui/kit/`.

Read AGENTS.md and `docs/studio-flutter/design-system.md` (§2, §3, §5, §6, §9,
§11) before editing. Re-read every anchor named here on your execution base:
line numbers drift between the base the plan was authored against and the base
it runs on.

## Global constraints

- Screens and kit build from `tokens.dart` only: no new number, colour or size.
  `app/test/design_rules_test.dart` fails on an off-scale literal.
- No new kit component and no new public parameter: each change is inside an
  existing component's own `build`.
- `Dot` stays 8 × 8 (`Dot.size`), `StageStrip` keeps one `Expanded` word per
  segment and `AskCard`'s title, body, detail and actions keep their order.
- Every `Tip` carries a non-empty message: `app/test/tooltips_test.dart` fails
  on an empty one.
- Gallery goldens are pinned to Linux. Regenerate them only in Task 5, with
  `cd app && flutter test --update-goldens test/gallery_test.dart`, and never
  edit a PNG by hand.

## Review focus

- A `Dot(Status.ready)` is a check in `e.ok` and a `Dot(Status.failed)` a cross
  in `e.err`; needs you, running and idle are still the filled and hollow
  circles; every one keeps its tooltip and its 8 × 8 size.
- A stage word never breaks mid-word, at 390 or at 240 wide, and the whole word
  is in its tooltip.
- `AskCard`'s wait sits at the card's right edge, and `OrderCard`'s summary is
  whole in its tooltip.
- Only the two long gallery goldens changed, and the enforcement tests pass.

## Task 1 — `Dot` draws a check for Ready and a cross for Failed

**Files**
- `app/lib/src/ui/kit/dot.dart`
- `app/test/kit/dot_test.dart`

- [ ] Add failing coverage first in `app/test/kit/dot_test.dart`: a test
  `'Ready is a check and Failed a cross, never a bare dot'` that pumps
  `Dot(Status.ready)` and `Dot(Status.failed)` and asserts, for each, one `Icon`
  under the `Dot` with `Glyphs.checkmark` / `Glyphs.xmark`, the status colour
  (`e.ok` / `e.err`), size `Dot.size`, no `Container` under the `Dot`,
  `tester.getSize(find.byType(Dot)) == const Size(8, 8)`, and
  `hasTip(tester, find.byType(Icon), status.word)` true. Add
  `'Needs you, Running and Idle stay dots'`: those three statuses draw no
  `Icon`. Narrow the existing `'each status: its colour, its shape, its word'`
  loop to `needsYou`, `running` and `idle` (the `decorationUnder` assertion no
  longer applies to Ready and Failed, which draw a glyph instead).
- [ ] In `dot.dart`'s `_DotState.build`, replace the `Container` child of the
  `FadeTransition` with a switch on `widget.status`, keeping the `Tip` and
  `Semantics` around the `FadeTransition` unchanged:

  ```dart
          child: FadeTransition(
            // 1 → 0.45 and back: a breath, not a blink.
            opacity: _pulse.drive(Tween(begin: 1, end: 0.45)),
            // design-system.md §6: Ready is a check and Failed a cross, so the
            // two read apart without their hue.
            child: switch (widget.status) {
              Status.ready => Icon(
                Glyphs.checkmark,
                size: Dot.size,
                color: color,
              ),
              Status.failed => Icon(Glyphs.xmark, size: Dot.size, color: color),
              _ => Container(
                width: Dot.size,
                height: Dot.size,
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: hollow ? null : color,
                  border: hollow
                      ? Border.all(color: color, width: Sizes.border)
                      : null,
                ),
              ),
            },
          ),
  ```
- [ ] Say in `Dot`'s doc comment that Ready is a check and Failed a cross
  (§6), so the next reader knows why the mark is not always a dot.
- **Verify** `cd app && flutter test test/kit/dot_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Task 2 — `StageStrip` keeps every stage word on one line, whole in its tooltip

**Files**
- `app/lib/src/ui/kit/stage_strip.dart`
- `app/test/kit/stage_strip_test.dart`

- [ ] Add failing coverage first in `app/test/kit/stage_strip_test.dart`: a test
  `'a narrow strip keeps every stage word on one line'` that pumps the strip at
  width `390` and at width `240` with `current: 2` and asserts every label's
  height equals the height of `'Plan'` (same non-current style), so a word that
  wrapped mid-word is twice as tall and fails; and that
  `hasTip(tester, find.text('Implement'), 'Implement')` is true. The 240 case
  is the one that must ellipsize.
- [ ] In `stage_strip.dart`, import `tip.dart` and wrap each stage word in a
  `Tip` with the whole label, and give the `Text` one line:

  ```dart
              Expanded(
                child: Tip(
                  message: label,
                  onTapOwned: false,
                  child: Text(
                    label,
                    maxLines: 1,
                    softWrap: false,
                    overflow: TextOverflow.ellipsis,
                    style: index == current
                        ? e.bodyStrong
                        : e.small.tint(e.faint),
                  ),
                ),
              ),
  ```
  `onTapOwned: false` because the strip is a fact, not a control: a tap opens
  the tip on a touch screen (§9).
- [ ] Say in the strip's comment that a word the segment cannot hold is cut
  with an ellipsis and whole in its tooltip (§3).
- **Verify** `cd app && flutter test test/kit/stage_strip_test.dart test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart`

## Task 3 — `AskCard`'s meta row spans the card

**Files**
- `app/lib/src/ui/kit/ask_card.dart`
- `app/test/kit/ask_card_test.dart`

- [ ] Add failing coverage first in `app/test/kit/ask_card_test.dart`: a test
  `'the wait sits at the right end of the meta row'` that pumps a 480-wide
  `AskCard` with a `source` and `waiting: '12m'`, and asserts
  `tester.getTopRight(find.text('waiting 12m')).dx` is within 0.5 of the card's
  content right edge — `tester.getTopRight(find.byType(Box)).dx - Space.s16 -
  Sizes.border` (the `Box` pads 16 plus its 1 px border).
- [ ] In `ask_card.dart`'s `build`, change the `Column`'s `crossAxisAlignment`
  from `CrossAxisAlignment.start` to `CrossAxisAlignment.stretch`, so the meta
  `Wrap` with `alignment: WrapAlignment.spaceBetween` takes the card's width and
  the wait reaches the right end. The title, body, detail and actions keep their
  order and their left alignment; the actions' `Wrap` is unchanged.
- [ ] Keep the behaviour when the card is too narrow: the `Wrap` still drops
  `_since(...)` to its own line on the right rather than overflowing. Add a row
  at width `240` to the new test asserting `tester.takeException()` is null.
- **Verify** `cd app && flutter test test/kit/ask_card_test.dart test/design_rules_test.dart test/overflow_test.dart`

## Task 4 — `OrderCard`'s summary is whole in its tooltip

**Files**
- `app/lib/src/ui/kit/order_card.dart`
- `app/test/kit/order_card_test.dart`

- [ ] Add failing coverage first in `app/test/kit/order_card_test.dart`: a test
  `'the summary is whole in its tooltip'` that pumps a 200-wide `OrderCard` with
  `summaryLabel: '2 of 5 checks passed'` and asserts
  `hasTip(tester, find.text('2 of 5 checks passed'), '2 of 5 checks passed')` is
  true. A second card with `summaryLabel: ''` draws no `Tip` for it (an empty
  `Tip` fails `tooltips_test.dart`).
- [ ] In `order_card.dart`, import `tip.dart` and wrap the summary `Text` in a
  `Tip`, leaving `onTapOwned` at its default `true`: the card is pressable, so a
  tap selects it and a long press opens the tooltip. Skip the `Tip` when
  `summaryLabel.isEmpty`:

  ```dart
              Flexible(
                child: summaryLabel.isEmpty
                    ? const SizedBox.shrink()
                    : Tip(
                        message: summaryLabel,
                        child: Text(
                          summaryLabel,
                          // Two lines, not one: a station narrower than the
                          // words ("2 of 5 checks passed") would otherwise cut
                          // the part of them that matters.
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          textAlign: TextAlign.end,
                          style: e.monoSmall.tint(
                            summaryStatus?.color(e) ?? e.muted,
                          ),
                        ),
                      ),
              ),
  ```
- **Verify** `cd app && flutter test test/kit/order_card_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Task 5 — Regenerate the gallery goldens and confirm the enforcement tests

**Files**
- `app/test/goldens/gallery_light.png`
- `app/test/goldens/gallery_dark.png`
- `app/test/goldens/gallery_menu_*.png`, `app/test/goldens/gallery_sheet_*.png`
  (only if the regenerated pixels differ; check before committing)

- [ ] On Linux, regenerate: `cd app && flutter test --update-goldens test/gallery_test.dart`.
  The gallery draws every status's `Dot`, `StageStrip` and `AskCard`, so
  `gallery_light.png` and `gallery_dark.png` change.
- [ ] Check which goldens moved: `git status --short app/test/goldens`. Expect
  `gallery_light.png` and `gallery_dark.png`. If `gallery_menu_*` or
  `gallery_sheet_*` changed, say so in the commit message; if any other golden
  changed, stop and report — it means a component outside these tasks moved.
- [ ] Run the enforcement suite without `-update`:
  `cd app && flutter test test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart`
- [ ] Run the whole app suite once:
  `cd app && flutter test` and `cd app && flutter analyze`.
- **Verify** `cd app && flutter test test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart`
