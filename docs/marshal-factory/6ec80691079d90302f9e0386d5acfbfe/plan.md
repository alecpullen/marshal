# R0 — Ember v3: type, motion and the new kit

**Goal.** Ember v3 from [`design.md`](../design.md) §9 is in the design system,
`tokens.dart`, the kit, the gallery and the goldens, ready for R2–R7 to build
screens from.

**Non-goals.** No screen changes layout. Screens pick up the new type sizes
only because they name roles. Nothing is routed. `MenuChoice` and `Sheet` are
not removed.

**Assumptions.** Written against `origin/main` `f7444ecb0`. Every anchor below
was checked there; re-check line numbers before editing.

**Base:** `main`. **Spec:** `../design.md` §4 (D6), §5.2 (D10), §6.1 (D12),
§8 (D15–D20), §9. **Visual rules:** `README.md` › *The visual loop*.

## Contracts

```dart
// tokens.dart

/// §9 — motion. Reduce Motion turns every one into Duration.zero (see
/// Motion.of).
abstract final class Motion {
  static const Duration fast = Duration(milliseconds: 120);
  static const Duration base = Duration(milliseconds: 200);
  static const Duration emphasized = Duration(milliseconds: 300);
  static const Curve curve = Curves.easeOutCubic;

  /// [d], or Duration.zero when MediaQuery.disableAnimationsOf(context).
  static Duration of(BuildContext context, Duration d);
}

final class Ember {
  // New field. Text roles read it; colours do not.
  final bool compact;

  /// Below Layout.narrow (by MediaQuery.maybeSizeOf), the compact step.
  static Ember of(BuildContext context); // existing; now width-aware
  static Ember resolve(Brightness brightness, {bool compact = false});

  TextStyle get largeTitle; // 28/600
  // title 16/600, reading 15/400/1.5, body 14 (15 compact),
  // bodyStrong 14/500, small 13, caption 12/500, label 12/600 no tracking.
}

// kit/stage_marker.dart
class StageMarker extends StatelessWidget {
  const StageMarker({super.key, required this.stages, required this.current,
      required this.status, required this.tooltip});
  final int stages;      // segments drawn, normally 5
  final int current;     // 0-based; segments before it are done
  final Status status;   // the current segment's colour
  final String tooltip;  // "Implement · round 1 of 3"
}

// kit/property_list.dart
class Property {
  const Property(this.label, this.value, {this.mono = false, this.onTap,
      this.tone});
  final String label;
  final String value;
  final bool mono;
  final VoidCallback? onTap; // a value with onTap is drawn as a link
  final Status? tone;        // colours the value (e.g. ok for "1 of 1 passed")
}
class PropertyList extends StatelessWidget {
  const PropertyList({super.key, required this.properties,
      this.labelWidth = Sizes.propertyLabel});
  final List<Property> properties;
  final double labelWidth;
}

// kit/work_row.dart
enum WorkRowForm { wide, narrow }
class WorkRow extends StatelessWidget {
  const WorkRow({super.key, required this.status, required this.title,
      required this.sentence, this.stage, this.where, required this.age,
      this.actions = const [], this.selected = false, this.onTap,
      this.form = WorkRowForm.wide, this.semanticsLabel});
  final Status status;
  final String title;
  final String sentence;   // the bridge's words (D2)
  final StageMarker? stage; // hidden in the narrow form
  final String? where;     // "marshal · studio-box"
  final String age;        // "6h", "12m"
  final List<AskAction> actions; // at most two (asserted)
  final bool selected;
  final VoidCallback? onTap;
  final WorkRowForm form;
  final String? semanticsLabel;
}

// kit/why_block.dart
class WhyBlock extends StatelessWidget {
  const WhyBlock({super.key, required this.status, required this.heading,
      required this.sentence, this.excerpt, this.actions = const []});
  final Status status;      // failed → failing border, needsYou → attention
  final String heading;     // "Why it stopped"
  final String sentence;    // may carry bold spans: see `emphasis`
  final String? excerpt;    // mono, in a codeBg block
  final List<AskAction> actions;
}

// kit/detail_pane.dart
class DetailPane extends StatelessWidget {
  const DetailPane({super.key, required this.header, required this.body,
      this.onClose, this.width = Layout.inspector});
  final Widget header; // status chip, title, meta line
  final Widget body;   // scrolls
  final VoidCallback? onClose; // null hides the close button
  final double width;
}

// kit/swipe_row.dart
class SwipeAction {
  const SwipeAction(this.label, {required this.onTap, required this.status,
      this.icon});
  final String label;
  final VoidCallback onTap;
  final Status status; // fill colour
  final IconData? icon;
}
class SwipeRow extends StatefulWidget {
  const SwipeRow({super.key, required this.child, this.leading,
      this.trailing = const []});
  final Widget child;
  final SwipeAction? leading;          // full swipe right commits it
  final List<SwipeAction> trailing;    // at most two, revealed by swipe left
}

// kit/action_bar.dart
class ActionBar extends StatelessWidget {
  const ActionBar({super.key, required this.actions});
  final List<AskAction> actions; // one or two; the primary is last, wider
}

// kit/tab_bar_bottom.dart
class BottomTab {
  const BottomTab(this.label, this.icon, {this.badge});
  final String label;
  final IconData icon;
  final int? badge;
}
class TabBarBottom extends StatelessWidget {
  const TabBarBottom({super.key, required this.tabs, required this.current,
      required this.onSelect});
  final List<BottomTab> tabs;
  final int current;
  final ValueChanged<int> onSelect;
}

// kit/triage_deck.dart
class TriageCard extends StatelessWidget {
  const TriageCard({super.key, required this.eyebrow, required this.age,
      required this.context, required this.title, this.body, this.detail,
      required this.actions, required this.status});
  final String eyebrow;    // "Question · implementer"
  final String age;
  final String context;    // "Restack the capture branch · marshal"
  final String title;      // the question, at 20/600 on a phone
  final String? body;
  final Widget? detail;    // a WhyBlock excerpt, a command
  final List<AskAction> actions; // stacked, primary first
  final Status status;
}
class TriageDeck extends StatelessWidget {
  const TriageDeck({super.key, required this.position, required this.total,
      required this.card, this.next});
  final int position;   // 1-based
  final int total;
  final TriageCard card;
  final Widget? next;   // the lip of the next card; null at the last
}

// kit/command_palette.dart
class PaletteEntry {
  const PaletteEntry(this.title, {this.subtitle, this.group, this.shortcut,
      required this.onRun});
  final String title;
  final String? subtitle;
  final String? group;   // "Places", "Items", "Actions"
  final String? shortcut;
  final VoidCallback onRun;
}
class CommandPalette extends StatefulWidget {
  const CommandPalette({super.key, required this.entries,
      required this.onClose, this.hint = 'Search places, items and actions'});
  final List<PaletteEntry> entries; // filtered here by every word in order
  final VoidCallback onClose;
  final String hint;
}
```

`AskPlacement` gains `detail` (the detail pane) and `deck` (a triage card).

## Task 1: Type v3, the compact step, and motion tokens

**Goal.** The type roles have their v3 sizes. Below `Layout.narrow` they are
one step larger. The `Motion` tokens exist. Section labels are sentence case.

**Files.** `app/lib/src/ui/tokens.dart`, `app/lib/src/ui/kit/label.dart`,
`app/lib/src/ui/kit/ember_app.dart`, `docs/studio-flutter/design-system.md`
(§3, §9), `app/test/tokens_test.dart`, the goldens under `app/test/goldens/`.

**Steps.**
1. In `Ember`, add the `compact` field (default `false` in both consts) and a
   private `_withCompact(bool)` that copies every field.
   - `Ember.resolve(brightness, {compact})` returns `dark` or `light`, then
     applies `_withCompact` when `compact` is true.
   - `Ember.of` passes
     `compact: (MediaQuery.maybeSizeOf(context)?.width ?? Layout.page) < Layout.narrow`.
2. Rewrite the text getters (today about lines 240–274) to match the table in
   `design.md` §9.1.
   - In the compact step, `body` and `bodyStrong` are 15, and every other
     role keeps its size.
   - Add `largeTitle` at 28 / 600.
   - `label` loses its `letterSpacing`.
   - The doc comment on each getter gives its size.
3. In `label.dart`, remove `toUpperCase()` (line 36). Labels are sentence
   case.
4. Add `Motion` exactly as in Contracts, after `Layout`. `Motion.of` returns
   `Duration.zero` when `MediaQuery.disableAnimationsOf(context)` is true.
5. In `design-system.md`:
   - replace §3's table with the v3 table and add a sentence about the
     compact step;
   - add the `Motion` tokens and the §9.4 motion table to §9;
   - add §9.2's border and surface rules to §4.
6. Tests in `tokens_test.dart`:
   - `type roles follow v3` checks every role's size and weight.
   - `compact step below narrow` pumps a 390-wide `MediaQuery` and reads
     `body` at 15.
   - `motion collapses under reduce motion` checks that `Motion.of` returns
     zero when `disableAnimations` is set.
7. Run `flutter test test/overflow_test.dart`. The larger type may overflow a
   few screens. Fix each one by letting its text wrap or ellipsise, never by
   shrinking the role. List every screen you fixed in the commit message.

**Verify.** `cd app && flutter analyze && flutter test test/tokens_test.dart
test/overflow_test.dart test/design_rules_test.dart test/contrast_test.dart`
passes. Then `flutter test --update-goldens test/gallery_test.dart`. Commit
the regenerated goldens with this task.

## Task 2: `StageMarker` and `PropertyList`

**Goal.** Two small display pieces exist in the kit, with specimens.

**Files.** `kit/stage_marker.dart`, `kit/property_list.dart`, `kit/kit.dart`
(exports), `tokens.dart` (`Sizes.stageSegment` = 14,
`Sizes.stageSegmentHeight` = 4, `Sizes.propertyLabel` = 120),
`gallery/gallery.dart`, `design-system.md` §5, `test/kit/stage_marker_test.dart`,
`test/kit/property_list_test.dart`.

**Reference.** Open `mockups/desktop-work-item.png` with `image.view`, and
read `desktop-work-item.html`.
- `StageMarker`: the five segments under the title.
- `PropertyList`: the *Properties* block on the right.

**Measurements.**
- StageMarker: `stages` segments, each 14×4, with a gap of `Space.s4` and
  radius `Radii.bar`. Segments before `current` are `ok`. Segment `current`
  takes `status`'s colour. The rest are `border`. The marker is wrapped in
  `Tip(tooltip)`.
- PropertyList: two columns. The label is `small` `muted` at `labelWidth`.
  The value is `small` `fg`, or `mono` when `mono` is set. Rows are
  `Space.s8` apart. A value with `onTap` is `accent` and underlined. A
  `tone` colours the value.

**Tests.**
- `stage_marker_test`: *colours segments by progress*; *shows the tooltip*.
- `property_list_test`: *draws a label and value per row*; *a linked value
  calls onTap*; *mono values use the mono role*.

**Check.** Render the gallery (`scripts/ui-shots.sh gallery`). Are the stage
segments the same proportion as the mockup's (short, thin, evenly spaced)? Do
the property labels line up in one column?

**Verify.** `flutter test test/kit/stage_marker_test.dart
test/kit/property_list_test.dart test/design_rules_test.dart`. Regenerate the
gallery goldens.

## Task 3: `WorkRow`

**Goal.** One row draws an item, an ask or a stopped item, in a wide form
and a narrow form (D6).

**Files.** `kit/work_row.dart`, `kit/kit.dart`, `gallery/gallery.dart`,
`design-system.md` §5, `test/kit/work_row_test.dart`.

**Reference.**
- `mockups/desktop-now-stopped.png`: the list in the middle column, both
  rows with inline buttons and rows without them.
- `mockups/phone-now-list.png`: the narrow form.

**Measurements.**
- **Wide.** A `Row`:
  - a dot (`Dot`, status) in a `Space.s16` lead;
  - a `Column` holding the title (`bodyStrong`, one line, ellipsis) and the
    sentence (`small`, one line; `err` colour for `Status.failed`, `fg` for
    `needsYou`, `muted` otherwise);
  - then `stage` (if any);
  - then `where` (`small` `muted`);
  - then `age` (`caption` mono `muted`), right-aligned.
  - The actions sit under the sentence, indented to the title, as `Btn`s
    `Space.s8` apart. The first is primary when its `AskAction.primary` is
    set.
  - Padding is `Space.s8` vertical and `Space.s12` horizontal. There is no
    border. Fill is `selected` when selected and `hover` on hover. Radius is
    `Radii.control`.
- **Narrow.** The stage is dropped. The sentence may wrap to two lines.
  Padding is `Space.s12` vertical. The touch target is at least
  `Sizes.touch`. Actions follow the same rule.
- Assert `actions.length <= 2`. The `Semantics` label is `semanticsLabel`,
  or `"$title, ${status.label}, $sentence"`.

**Tests.** *wide shows title, sentence, where and age*; *narrow hides the
stage*; *a stopped row colours its sentence err*; *tapping the row calls
onTap but tapping a button does not*; *more than two actions asserts*; *its
semantics label names the status*.

**Check.** Render the gallery at 1440 and 390, and compare with the two
mockups. In the mockup, is the title the loudest text and the age the
quietest? Is there no border around a row or around a group? Does the
selected specimen look like the mockup's selected row: a soft accent fill,
rounded?

**Verify.** `flutter test test/kit/work_row_test.dart
test/design_rules_test.dart test/tooltips_test.dart`. Regenerate the gallery
goldens.

## Task 4: `WhyBlock` and the `AskCard` placements

**Goal.** A stopped or failed item explains itself in one bordered block.
`AskCard` can be drawn in a detail pane or on a deck card.

**Files.** `kit/why_block.dart`, `kit/ask_card.dart`, `kit/kit.dart`,
`gallery/gallery.dart`, `design-system.md` §5, `test/kit/why_block_test.dart`,
`test/kit/ask_card_test.dart`.

**Reference.**
- `mockups/desktop-work-item.png`: *Why it stopped*.
- `mockups/desktop-now-question.png`: the ask in the right pane.

**Measurements.**
- WhyBlock: a `Box` with `card` fill and a 1px border, `failing` for
  `Status.failed` and `attention` for `needsYou`. Radius is `Radii.panel`.
  Padding is `Space.s20`.
- Inside it, in order:
  - the heading (`bodyStrong` in `err` or `warn`);
  - `Space.s8`;
  - the sentence in `reading`;
  - `Space.s12`;
  - the excerpt in an `OutputBlock` or a `codeBg` box in `mono`;
  - `Space.s16`;
  - the actions as `Btn`s.
- AskCard: add `AskPlacement.detail` and `AskPlacement.deck`.
  - `detail` draws with no outer border, because the pane is the border.
    Its title is `title` and its body is `reading`.
  - `deck` puts its actions full-width and stacked. The primary is first and
    `Sizes.touch` tall. Two secondaries may share a row.

**Tests.**
- `why_block_test`: *failed takes the failing border*; *shows the excerpt in
  mono*; *actions call back*.
- `ask_card_test`: *detail placement has no border*; *deck stacks its actions
  full width*.

**Check.** Compare the gallery with the mockup's *Why it stopped*. Is the
block's border tinted and not grey? Is the sentence larger than the excerpt?

**Verify.** `flutter test test/kit/why_block_test.dart
test/kit/ask_card_test.dart test/design_rules_test.dart`. Regenerate the
goldens.

## Task 5: `DetailPane`

**Goal.** The frame the shell shows beside a list on desktop (D8, D10).

**Files.** `kit/detail_pane.dart`, `kit/kit.dart`, `gallery/gallery.dart`,
`design-system.md` §5, `test/kit/detail_pane_test.dart`.

**Reference.** `mockups/desktop-now-stopped.png`: the right column.

**Measurements.** A `SizedBox(width: width)` with `card` fill and a 1px
`border` on its leading edge only. The header is padded `Space.s20`, with a
close `IconBtn` (tooltip "Close") at its top right when `onClose` is set.
Below it is a `Hairline`. The body is a `SingleChildScrollView` padded
`Space.s20`, with a `PageStorageKey` of the header's key, so that scroll
position survives a change of item.

**Tests.** *draws header and body*; *close calls onClose*; *no close button
when onClose is null*.

**Verify.** `flutter test test/kit/detail_pane_test.dart
test/tooltips_test.dart`. Regenerate the goldens.

## Task 6: `SwipeRow`

**Goal.** A row reveals up to two trailing actions on a left swipe, and
commits its leading action on a full right swipe (D17).

**Files.** `kit/swipe_row.dart`, `kit/kit.dart`, `gallery/gallery.dart`,
`design-system.md` §5 and §9, `test/kit/swipe_row_test.dart`.

**Reference.** `mockups/phone-now-list.png`: the row shown mid-swipe.

**Measurements.**
- Each revealed action is 76 wide (add `Sizes.swipeAction` = 76) and full
  row height.
- The fill is the action's status colour and the label is `onAccent`
  `caption`.
- Snap open at 40% of the revealed width. Snap closed below it.
- A full right swipe past 60% of the row's width runs `leading`.
- Animate with `Motion.of(context, Motion.base)` and `Motion.curve`.
- Under Reduce Motion, a horizontal drag of any length opens the actions
  with no slide.
- Each action is also in the row's `Semantics` `customSemanticsActions`, so
  that a screen reader can reach it without swiping.

**Tests.** *a left drag reveals the trailing actions*; *a full right drag
runs the leading action*; *a short drag snaps back*; *semantics actions run
the same callbacks*; *reduce motion reveals without animating*.

**Verify.** `flutter test test/kit/swipe_row_test.dart`. Regenerate the
goldens.

## Task 7: `ActionBar` and `TabBarBottom`

**Goal.** The phone's pinned actions (D18) and bottom navigation (D15).

**Files.** `kit/action_bar.dart`, `kit/tab_bar_bottom.dart`, `kit/kit.dart`,
`gallery/gallery.dart`, `design-system.md` §5, `test/kit/action_bar_test.dart`,
`test/kit/tab_bar_bottom_test.dart`.

**Reference.**
- `mockups/phone-work-item.png`: the bottom bar with *Retry as is* and *Retry
  on new base*.
- `mockups/phone-now-list.png`: the tab bar.

**Measurements.**
- ActionBar: `surface` fill, a `Hairline` on top, padding `Space.s16`, plus
  the bottom safe-area inset (`MediaQuery.paddingOf`). One or two `Btn`s
  `Sizes.touch` tall. With two, the primary is second and takes about two
  thirds of the width (flex 2 : 1). Assert one or two actions.
- TabBarBottom: `surface` fill and a `Hairline` on top. Five equal slots.
  Each slot is an icon (`Sizes.iconNav` × 1.5: add `Sizes.iconTab` = 22) over a `caption` label. The current
  slot is `accent`, the rest `muted`. A badge is a small `warn` `Pill` with
  the count on the icon's top right. Height is `Sizes.touch` plus
  `Space.s8`, plus the bottom inset. Each slot's `Semantics` is
  `selected:` and `button:`.

**Tests.** *ActionBar puts the primary last and wider*; *three actions
assert*; *TabBarBottom marks the current tab and calls onSelect*; *a badge
shows its count*.

**Verify.** `flutter test test/kit/action_bar_test.dart
test/kit/tab_bar_bottom_test.dart test/tooltips_test.dart`. Regenerate the
goldens.

## Task 8: `TriageCard` and `TriageDeck`

**Goal.** One ask at a time, with its answers in thumb reach (D19, D20).

**Files.** `kit/triage_deck.dart`, `kit/kit.dart`, `gallery/gallery.dart`,
`design-system.md` §5, `test/kit/triage_deck_test.dart`.

**Reference.**
- `mockups/phone-now-triage.png`: the question card.
- `mockups/phone-triage-stopped.png`: the stopped card.
- Read `phone-now-triage.html` for the order of the elements.

**Measurements.**
- TriageDeck: a header row with `"Needs you · $position of $total"` in
  `label` `warn` and dots on the right (one per item up to 5, the current one
  a 16×4 bar). Then the card. Then `next`, if any, drawn as a 12-high lip
  peeking below, in `card` with a border.
- TriageCard:
  - `card` fill, a 1px `attention` (or `failing`) border, radius
    `Radii.panel` × 1.5 (add `Radii.sheet` = 18).
  - Padding `Space.s20`.
  - Eyebrow (`caption` coloured by status) and age (`caption` mono `muted`)
    on one row.
  - Context in `small` `muted`.
  - Title in `largeTitle`'s weight at 20 (add the role `cardTitle` 20/600 to
    `tokens.dart` and to `design-system.md` §3).
  - Body in `reading`.
  - `detail`.
  - Then the actions as `AskCard`'s deck placement does them.
- The deck advances with a slide and a fade at `Motion.emphasized`, collapsed
  by `Motion.of`.

**Tests.** *shows position and total*; *the primary action is first and full
width*; *the lip appears only with next*; *advancing animates, and is
immediate under reduce motion*.

**Check.** Render the gallery at 390 and compare it with both phone triage
mockups. Are the answer buttons in the lower half of the card? Is the card's
title clearly the largest text on it?

**Verify.** `flutter test test/kit/triage_deck_test.dart`. Regenerate the
goldens.

## Task 9: `CommandPalette`

**Goal.** A searchable list of entries that R7 fills.

**Files.** `kit/command_palette.dart`, `kit/kit.dart`, `gallery/gallery.dart`,
`design-system.md` §5, `test/kit/command_palette_test.dart`.

**Measurements.**
- A `Surface` 560 wide (add `Layout.palette` = 560) with a maximum height of
  60% of the window, `card` fill, a border, radius `Radii.panel`, and the
  scrim behind it.
- A `Field` with `hint` and autofocus.
- Results are grouped under their `group` label. Each row shows the title
  (`body`), the subtitle (`small` `muted`) and the shortcut (`caption` mono).
- Matching: every word of the query is a case-insensitive substring of
  `title + subtitle`.
- `↑`/`↓` move, `Enter` runs the entry and closes, and `Esc` closes.

**Tests.** *filters by every word*; *arrow keys move the selection*; *enter
runs and closes*; *escape closes*; *no match shows "Nothing matches"*.

**Verify.** `flutter test test/kit/command_palette_test.dart`. Regenerate the
goldens.

## Task 10: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze \
  && flutter test
```

Every test passes, including the gallery goldens (on Linux). Then render
`scripts/ui-shots.sh gallery` at 1440 and 390. Hand the PNGs, with the four
mockups named above, to the lead for the visual lane (`README.md`, step 6).


---

# Appendix A — the visual loop (from `docs/studio-redesign/plans/README.md`)

Paths in this plan such as `mockups/desktop-now-stopped.png` and `../design.md`
are relative to `docs/studio-redesign/`. The spec and mockups are committed on
branch `studio-redesign-spec` (PR #661). If your checkout lacks them, follow step 0 below.

## The visual loop: building towards a picture

The design was settled with mockups, and an executor must not redesign it.
Any task that changes what a screen looks like carries a **Reference**
section. Its executor works through the loop below.

### 0. Make sure the mockups are in your checkout

The mockups are committed in `docs/studio-redesign/mockups/`. If your
checkout predates that, because its base is a `main` from before the spec PR
merged, extract them into the gitignored `.marshal/` folder rather than into
`docs/`. That way they never end up in your commit:

```bash
test -f docs/studio-redesign/mockups/README.md || {
  git fetch origin studio-redesign-spec
  mkdir -p .marshal/mockups
  git archive origin/studio-redesign-spec docs/studio-redesign/mockups \
    | tar -x -C .marshal/mockups --strip-components=3
}
```

Then read every `mockups/<file>` in a plan as `.marshal/mockups/<file>`. The
spec itself (`design.md`, `architecture.md`) can be read the same way, with
`git show origin/studio-redesign-spec:docs/studio-redesign/design.md`.

### 1. Look at the target

Open each PNG the task names with `image.view`, for example
`image.view {"path": "docs/studio-redesign/mockups/desktop-now-stopped.png"}`.

The task also names the matching `.html` file. Read it for exact strings and
for which elements are grouped together. Measurements come from the task's
**Measurements** list, never from the HTML. The mockups were drawn at
today's type sizes, and Ember v3 is one step larger (see
`../mockups/README.md`).

If the model has no vision, `image.view` tells you so, or the image is
dropped. Then build from the **Measurements** list and the HTML alone, and
say so in the task's report.

### 2. Build

Use only the kit and tokens. The design-rule tests reject anything else.

### 3. Render your result

```bash
UI_SHOTS_WIDTHS=1440,390 scripts/ui-shots.sh "<screen name>"
```

The script prints the absolute path of each PNG it writes, named
`<screen>--ready--<width>px.png`. Open the ones for the widths the task names
with `image.view`.

### 4. Compare and fix

Put your render beside the mockup and go through the task's **Check** list
one item at a time. Each item is a yes/no question about the picture, for
example "Is the selected row's fill `selected`, with no border?". Fix every
*no*, then render again. Two rounds is normal. If you reach a fourth round,
stop and report the items that still fail.

### 5. Report

The task's report lists:
- the paths of the final PNGs;
- the mockup each one was compared with;
- each Check item, answered;
- anything that differs from the mockup on purpose, with the spec decision
  that requires it. The usual reasons are the v3 type step and D2's real
  wording.

### 6. A person looks

After the phase's last task, the lead (or the user) opens the final renders
beside the mockups. The subagent reviewers in
`.marshal/skills/marshal-reviewing-work.md` cannot see images, so this step
is the visual lane. A plan is not finished until it is done.

## What the pictures do not decide

- **Values**: type sizes, spacing, colours and radii come from `design.md`
  §9 and `tokens.dart`.
- **Words**: what each row and pane says comes from the bridge (D2). The
  mockups' text is sample data.
- **States the mockups do not show** (loading, empty, error, stale,
  unavailable): `StateMessage`, placed where the mockup puts content.

# Appendix B — the mockups (from `docs/studio-redesign/mockups/README.md`)

| File | Shows | Spec |
|---|---|---|
| `desktop-now-stopped.png` / `desktop-now.html` | Now at 1440: labelled sidebar with hosts, grouped list, the detail pane with a **stopped** item selected | D5, D6, D8–D10 |
| `desktop-now-question.png` | The same, with a **question** selected: the full question, both choices, *answer in your own words* | D10 |
| `desktop-now-approval.png` | The same, with an **approval** selected: the command excerpt and *Approve once* / *Deny* / *Always allow* | D10 |
| `desktop-work-item.png` / `desktop-work-item.html` | The work-item page at 1440, with the Work list on its left, the Why block, plan, agents and the property column | D11–D13 |
| `phone-now-list.png` / `phone-now-list.html` | Now on a phone in List mode: large title, grouped rows, inline answers, a row mid-swipe, the tab bar | D15–D17 |
| `phone-work-item.png` / `phone-work-item.html` | The phone item page: Why, plan, properties, the pinned action bar | D18 |
| `phone-now-triage.png` / `phone-now-triage.html` | Now in Triage mode: one card with answers in thumb reach, *Up next*, the one-line strip | D19, D20 |
| `phone-triage-stopped.png` / `phone-triage-stopped.html` | A stopped item as a deck card, with its actions | D20 |

## How a task uses them

**The mockup decides the layout. The spec and the tokens decide the values.**

The mockup decides where things are: what is shown, in what order and
grouping, which text is loud and which is quiet, and where the actions sit.

The spec's numbers win wherever the two differ: type sizes (`design.md` §9.1),
spacing (`Space`), colours (`Ember`), radii, and the touch-target minimum. The
mockups were drawn at today's type sizes, one step smaller than Ember v3.

Never copy a number out of the HTML into Dart. Find the token it corresponds
to. When none does, the kit lacks something: extend the design system
(design-system §10), don't hard-code it.

Data in the mockups is made up. The real screen shows the bridge's words
(`design.md` D2).

Some states have no mockup: an empty Now, a loading pane, Triage's "All
clear". For those, follow the spec and the visual language of the nearest
mockup. Do not invent a new pattern.
