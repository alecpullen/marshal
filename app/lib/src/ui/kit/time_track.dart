import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';

/// What a span of an item's time was spent on (design-system.md §10).
enum TimeSpanKind {
  /// An effect that moved the item: an implementer, a restack, a publish.
  working,

  /// A review.
  reviewing,

  /// The item waits on CI, after a publish.
  checks,

  /// The item waits on a person: a question, an approval, a stop card.
  person,

  /// The factory could not tell what happened.
  lost,

  /// Before the first spawn, waiting on a need or a lane.
  queued,

  /// The moment the work merged.
  merged,
}

/// One span of an item's time: its kind, its start and end, and the words
/// for it (design-system.md §10).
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

/// One row of an item's time by kind on a shared axis (design-system.md §5,
/// §10): a fill per kind, a now line, and a label on every span.
///
/// `person` and `lost` are hatched as well as coloured, so the kinds differ
/// by more than hue, and a span's details open in a [Tip] on a hover or on a
/// tap, so nothing is reachable by hover alone (§9, D10).
///
/// It is not a progress bar (that is `Segments` or `Meter`) and not a chart
/// of counts (that is `Chart`). The range belongs to the caller: there is no
/// scrolling, pinching or zooming inside a track, so a track never scrolls a
/// page sideways (§10, D10).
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

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final bar = height ?? Sizes.track;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    // The drawn bar keeps its height; below the narrow layout the area that
    // takes the tap grows to the touch target around it (§4, D10).
    final outer = narrow ? math.max(bar, Sizes.touch) : bar;
    final band = (outer - bar) / 2;

    return SizedBox(
      height: outer,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth;
          if (!width.isFinite || width <= 0) return const SizedBox.shrink();
          final slots = _slots(width);
          return Stack(
            children: [
              Positioned(
                left: 0,
                right: 0,
                top: band,
                height: bar,
                child: _bar(e, slots, _nowLeft(width)),
              ),
              for (final slot in slots)
                Positioned(
                  left: slot.left,
                  width: slot.width,
                  top: 0,
                  bottom: 0,
                  child: _target(slot.span),
                ),
            ],
          );
        },
      ),
    );
  }

  /// Where each span sits, in order, inside [since]–[until] on a track of
  /// [width]. A span outside the range is not drawn; one narrower than the
  /// minimum width is drawn at it, so a short step stays visible (§10).
  ///
  /// The test of each span's place reads the painted span's box, keyed
  /// `time-span-<its index in [spans]>`.
  List<_Slot> _slots(double width) {
    final total = until.difference(since).inMicroseconds;
    if (total <= 0) return const [];
    final slots = <_Slot>[];
    for (final (index, span) in spans.indexed) {
      final start = math.max(
        0,
        math.min(span.start.difference(since).inMicroseconds, total),
      );
      final end = math.max(
        0,
        math.min((span.end ?? until).difference(since).inMicroseconds, total),
      );
      if (start >= total || end <= 0) continue;
      final wide = math.max(width * (end - start) / total, Sizes.span);
      slots.add(
        _Slot(
          index,
          span,
          math.max(0, math.min(width * start / total, width - wide)),
          wide,
        ),
      );
    }
    return slots;
  }

  /// Where the now line is drawn, or null when [now] is outside the range.
  double? _nowLeft(double width) {
    final at = now;
    if (at == null) return null;
    if (at.isBefore(since) || at.isAfter(until)) return null;
    final total = until.difference(since).inMicroseconds;
    if (total <= 0) return null;
    final left = width * at.difference(since).inMicroseconds / total;
    return math.min(math.max(left, 0), width - Sizes.border);
  }

  /// The track's ground, the spans on it, the now line, and its hairline.
  Widget _bar(Ember e, List<_Slot> slots, double? nowLeft) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.surface,
        borderRadius: BorderRadius.circular(Radii.bar),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(Radii.bar),
        child: Stack(
          children: [
            for (final slot in slots)
              Positioned(
                left: slot.left,
                width: slot.width,
                top: 0,
                bottom: 0,
                child: _paint(e, slot),
              ),
            if (nowLeft != null)
              Positioned(
                left: nowLeft,
                width: Sizes.border,
                top: 0,
                bottom: 0,
                child: ColoredBox(
                  key: const ValueKey('time-now'),
                  color: e.accent,
                ),
              ),
            // Drawn last, so a span that reaches an end does not paint over
            // the track's own edge.
            Positioned.fill(
              child: DecoratedBox(
                position: DecorationPosition.foreground,
                decoration: BoxDecoration(
                  border: Border.all(color: e.border, width: Sizes.border),
                  borderRadius: BorderRadius.circular(Radii.bar),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// One span's fill and its pattern, if it has one. The first child of the
  /// box keyed `time-span-<index>` is its fill, when it has one.
  Widget _paint(Ember e, _Slot slot) {
    final fill = switch (slot.span.kind) {
      TimeSpanKind.working => e.active,
      // Not `accent`: that is the now line's own colour, so a reviewing span
      // would erase the line drawn across it. `fg` is the palette's neutral
      // data mark, as `Chart`'s emphasised bar uses it, and it leaves
      // `accent` meaning what §2 says it means — what is current.
      TimeSpanKind.reviewing => e.fg,
      TimeSpanKind.checks => e.muted,
      TimeSpanKind.person => e.warn,
      TimeSpanKind.lost => e.err,
      TimeSpanKind.queued || TimeSpanKind.merged => null,
    };
    return Stack(
      key: ValueKey('time-span-${slot.index}'),
      fit: StackFit.expand,
      children: [
        if (fill != null) ColoredBox(color: fill),
        switch (slot.span.kind) {
          TimeSpanKind.person ||
          TimeSpanKind.lost => CustomPaint(painter: _Hatch(e.surface)),
          TimeSpanKind.queued => CustomPaint(painter: _Dash(e.faint)),
          TimeSpanKind.merged => CustomPaint(painter: _Diamond(e.ok)),
          _ => const SizedBox.shrink(),
        },
      ],
    );
  }

  /// What a span says and what a tap on it does, over the drawn bar: the
  /// target is at least the touch target tall below the narrow layout, and
  /// the bar underneath keeps its own height (§4, D10).
  Widget _target(TimeSpanData span) {
    return Tip(
      message: span.label,
      onTapOwned: span.onTap != null,
      child: Semantics(
        label: span.label,
        button: span.onTap != null,
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: span.onTap,
          child: const SizedBox.expand(),
        ),
      ),
    );
  }
}

/// One span where it sits on the track.
@immutable
class _Slot {
  const _Slot(this.index, this.span, this.left, this.width);

  final int index;
  final TimeSpanData span;
  final double left;
  final double width;
}

/// A diagonal stripe pattern, in the track's own ground, over a span that is
/// hatched: the kind differs from its neighbours by more than hue (§10).
class _Hatch extends CustomPainter {
  _Hatch(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..color = color
      ..strokeWidth = Sizes.border;
    canvas.save();
    canvas.clipRect(Offset.zero & size);
    for (double x = -size.height; x < size.width + size.height; x += Space.s4) {
      canvas.drawLine(
        Offset(x, size.height),
        Offset(x + size.height, 0),
        paint,
      );
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_Hatch old) => old.color != color;
}

/// A thin dashed line at mid-height: a span the factory has not started yet.
class _Dash extends CustomPainter {
  _Dash(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..color = color
      ..strokeWidth = Sizes.border;
    final y = size.height / 2;
    for (double x = 0; x < size.width; x += Space.s6) {
      canvas.drawLine(
        Offset(x, y),
        Offset(math.min(x + Space.s4, size.width), y),
        paint,
      );
    }
  }

  @override
  bool shouldRepaint(_Dash old) => old.color != color;
}

/// A small diamond at the span's start: the moment the work merged.
class _Diamond extends CustomPainter {
  _Diamond(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final half = math.min(size.width, Space.s6) / 2;
    final cx = half;
    final cy = size.height / 2;
    final path = Path()
      ..moveTo(cx, cy - half)
      ..lineTo(cx + half, cy)
      ..lineTo(cx, cy + half)
      ..lineTo(cx - half, cy)
      ..close();
    canvas.drawPath(path, Paint()..color = color);
  }

  @override
  bool shouldRepaint(_Diamond old) => old.color != color;
}
