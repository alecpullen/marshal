# Floor attention 2: `TimeTrack`, and tips that open on tap

Factory: `key: floor-attention-2`, `needs: []`, `notAlongside: []`.

**Spec:** [floor-attention.md](../floor-attention.md), decisions D8 and D10.
**Authored against:** `main` at `a734260d`.
**Runs after:** nothing. This plan touches only the kit, the design-system
document, the gallery and their tests. It can run alongside plan 1.

## Goal

The kit gains the two pieces the Floor's later plans need:

- `TimeTrack`: one row of time spans on a shared axis. Each span is labelled
  for assistive technology, and a tap or hover on it shows its details.
- `Tip` opens on a tap where there is no hover, so a touch screen can read
  every tooltip in the Studio.

## Non-goals

- Using either piece on a screen. Plans 3–5 do that.
- Any model or client change. `TimeTrack` takes plain kit data, not contract
  types.
- Pinch, horizontal scrolling or zooming inside a track. The range belongs to
  the caller.

## Assumptions

- `docs/studio-flutter/design-system.md` §10 is the process for a kit
  addition: the document, the kit, the gallery and the goldens, in one pull
  request.
- `Tip` (`app/lib/src/ui/kit/tip.dart`) wraps `RawTooltip` with a 500 ms hover
  delay and `semanticsTooltip: message`. It is used in about 57 places.
- `Layout.narrow` is 760 (`app/lib/src/ui/tokens.dart`).
- Status colours come from `Ember.of(context)`. They include an accent, the
  active, ok, warn and err colours, and the terminal blue and magenta used for
  checks and review.
- The gallery lives in `app/lib/src/ui/gallery/gallery.dart`, with goldens
  `test/goldens/gallery_dark.png` and `gallery_light.png`, regenerated on
  Linux only.
- Each kit component has `app/test/kit/<component>_test.dart`.

## Contracts

In `app/lib/src/ui/kit/time_track.dart` (new, exported from `kit.dart`):

```dart
/// What a span of an item's time was spent on.
enum TimeSpanKind { working, reviewing, checks, person, lost, queued, merged }

@immutable
class TimeSpanData {
  const TimeSpanData({
    required this.kind,
    required this.start,
    required this.end,
    required this.label,
    this.onTap,
  });
  final TimeSpanKind kind;
  final DateTime start;
  /// Null while the span is still open: it runs to [TimeTrack.until].
  final DateTime? end;
  /// The span in words, for its tip and for assistive technology, e.g.
  /// "Waiting on you, 04:42 to now, 8h 23m".
  final String label;
  final VoidCallback? onTap;
}

class TimeTrack extends StatelessWidget {
  const TimeTrack({
    super.key,
    required this.since,
    required this.until,
    required this.spans,
    this.now,
    this.height,
  });
  final DateTime since;
  final DateTime until;
  final List<TimeSpanData> spans;
  /// Where the now line is drawn; null draws none.
  final DateTime? now;
  /// Defaults to the track height token.
  final double? height;
}
```

In `tokens.dart`: one track-height token and one minimum span-width token
(4).

## Task 1: Tips open on tap

**Goal:** a `Tip` opens on a tap where there is no hover. A target that
already acts on a tap opens its tip on a long press.

**Files:**
- `app/lib/src/ui/kit/tip.dart`
- `docs/studio-flutter/design-system.md` (§9 Behaviour)
- `app/test/kit/tip_test.dart` (new, or extend the existing tooltip test)

**Steps:**
1. Give `RawTooltip` a trigger mode that opens on tap as well as hover, with
   a dismiss after a few seconds or on the next tap elsewhere.
   - If `RawTooltip` takes a trigger setting, use it.
   - If it does not, wrap the child in a gesture detector that shows the
     tooltip through the tooltip's own state key. Do not draw a second
     bubble.
2. A tap on a child that is itself a button still goes to the button. For
   that child the tip opens on a long press instead. Decide this from the
   child's semantics, or from an explicit `Tip(…, child:, onTapOwned: true)`
   flag. Prefer the flag if the semantics are not reliable in tests; if you
   add it, add it to the Contracts of this plan's commit message.
3. Update §9 of the design system with one paragraph: on touch, a tip opens
   on a tap, or on a long press where the tap already acts.

**Tests:**
- `a tip opens on tap without hover`: a test pointer of kind touch taps a
  `Tip` around a plain `Text`, and the bubble shows.
- `a tip over a button opens on long press and the tap still acts`.
- `a tip still opens on hover`, as before.
- `tooltips_test.dart` still passes unchanged.

**Verify:** `cd app && flutter test test/kit/tip_test.dart
test/tooltips_test.dart` passes.

## Task 2: `TimeTrack`

**Goal:** the kit draws a row of spans on an axis, accessibly, at any width
from 300 px up.

**Files:**
- `app/lib/src/ui/kit/time_track.dart` (new)
- `app/lib/src/ui/kit/kit.dart`
- `app/lib/src/ui/tokens.dart`
- `docs/studio-flutter/design-system.md` (§5 table row and a §10 entry)
- `app/test/kit/time_track_test.dart` (new)

**Steps:**
1. Add the §10 entry before writing code.
   - What it is: one row of an item's time by kind on a shared axis.
   - When to use it: an item's timeline, in the item modal and in the
     Timeline view.
   - What it must not be used for: a progress bar (that is `Segments` or
     `Meter`), or a chart of counts (that is `Chart`).
2. Draw the track with a `Surface`-coloured background, a hairline border and
   the radius token. Its height is the new track-height token.
3. Each span is positioned by its start and end within `[since, until]`,
   clipped to it.
   - A span narrower than the minimum span-width token is drawn at that
     width.
   - Colours by kind:
     - working: active;
     - reviewing: terminal magenta;
     - checks: terminal blue;
     - person: warn, hatched;
     - lost: err, hatched;
     - queued: a thin dashed faint line at mid-height;
     - merged: a small ok diamond at its start.
   - The hatching is a painted pattern, not an image.
4. Each span is wrapped in `Tip(message: label)`, so hover and tap (Task 1)
   both show it. It has `Semantics(label: label, button: onTap != null)`.
   When it has an `onTap`, the tap target is at least 44 tall below
   `Layout.narrow`. Pad the hit area vertically; do not grow the drawn bar.
5. When `now` is inside the range, draw a 1 px accent line at it.
6. Add a `§5` table row naming `TimeTrack` and pointing at its §10 entry.

**Tests:**
- `spans sit where their times say`: on a 400 px track, a span covering the
  middle half starts at 100 and is 200 wide.
- `a tiny span is still visible`.
- `an open span runs to until`.
- `each span is labelled`.
- `a tap on a span calls its onTap`.
- `the now line is drawn only inside the range`.
- `spans outside the range are not drawn`.

**Verify:** `cd app && flutter test test/kit/time_track_test.dart
test/design_rules_test.dart test/contrast_test.dart` passes.

## Task 3: Gallery and goldens

**Goal:** the gallery shows `TimeTrack`, and the goldens include it.

**Files:**
- `app/lib/src/ui/gallery/gallery.dart`
- `app/test/goldens/gallery_dark.png`, `gallery_light.png` (regenerated on
  Linux)

**Steps:**
1. Add a `TimeTrack` section to the gallery.
   - Show one track with every kind, plus an open span and the now line.
   - Show one track at 320 px wide with a one-minute span, to show the
     minimum width.
2. Regenerate the goldens on Linux with `flutter test --update-goldens
   test/gallery_test.dart`.

**Verify:** `cd app && flutter test test/gallery_test.dart` passes on Linux.
On a Mac it skips and says why.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test`
  prints nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux, goldens included.

**Needs a Mac:** nothing.
