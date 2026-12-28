import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';

/// One day of a [ShareWeek].
@immutable
class ShareDay {
  const ShareDay({
    required this.label,
    required this.value,
    required this.tip,
    this.today = false,
    this.later = false,
    this.limit,
  });

  /// "Mon", or "Today".
  final String label;

  /// The fraction of the plan's window, 0 to 1.
  final double value;

  /// The day in full, for its tooltip and assistive technology.
  final String tip;

  final bool today;

  /// A day to come: drawn as a dashed outline, and its amount begins with "~".
  final bool later;

  /// Today's share, as a line across the bar.
  final double? limit;
}

/// How a plan's window is spread over its days (design-system.md §5, §10).
///
/// Only for a plan's own days, where today has a share and later days are
/// still to come. A day series of tokens is a [DayChart].
class ShareWeek extends StatelessWidget {
  const ShareWeek({super.key, required this.days});

  final List<ShareDay> days;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final scaler = MediaQuery.textScalerOf(context);
    if (days.isEmpty) return const SizedBox.shrink();
    var max = 0.0;
    for (final day in days) {
      if (day.value > max) max = day.value;
      final limit = day.limit;
      if (limit != null && limit > max) max = limit;
    }
    final wordRoom = scaler.scale(Space.s20);
    return LayoutBuilder(
      builder: (context, constraints) {
        if (!constraints.hasBoundedWidth) {
          // A day row is drawn against a known width, as a [DayChart] is;
          // inside an unbounded parent there is no slot to give a day.
          return const SizedBox.shrink();
        }
        final slot = constraints.maxWidth / math.max(1, days.length);
        final roomy = slot >= scaler.scale(Space.s32 + Space.s4);
        final gap = roomy ? math.min(Space.s16, slot * 0.2) : Space.s2;
        return Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (final day in days)
              Expanded(
                child: Padding(
                  padding: EdgeInsets.symmetric(horizontal: gap / 2),
                  child: Tip(
                    message: day.tip,
                    child: Semantics(
                      label: day.tip,
                      excludeSemantics: true,
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          SizedBox(
                            height: wordRoom,
                            child: roomy
                                ? Text(
                                    _amount(day),
                                    maxLines: 1,
                                    softWrap: false,
                                    textAlign: TextAlign.center,
                                    style: e.monoSmall.tint(e.muted),
                                  )
                                : const SizedBox.shrink(),
                          ),
                          SizedBox(
                            height: Sizes.shareWeek,
                            child: _bar(day, max, e),
                          ),
                          const SizedBox(height: Space.s8),
                          Text(
                            day.label,
                            maxLines: 1,
                            softWrap: false,
                            overflow: TextOverflow.clip,
                            textAlign: TextAlign.center,
                            style: e.caption.tint(e.muted),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        );
      },
    );
  }

  static String _amount(ShareDay day) =>
      '${day.later ? '~' : ''}${(day.value.clamp(0.0, 1.0) * 100).round()}%';

  Widget _bar(ShareDay day, double max, Ember e) {
    final height = max == 0
        ? 0.0
        : Sizes.shareWeek *
              (day.value / max).clamp(day.value > 0 ? 0.02 : 0.0, 1.0);
    final limit = day.limit;
    final limitHeight = limit == null || limit <= 0 || max == 0
        ? null
        : Sizes.shareWeek * (limit / max).clamp(0.0, 1.0);
    return Stack(
      alignment: Alignment.bottomCenter,
      children: [
        if (day.later)
          SizedBox(
            key: ValueKey('share-bar-${day.label}'),
            height: height,
            width: double.infinity,
            child: CustomPaint(painter: _DashedOutline(e.muted)),
          )
        else
          SizedBox(
            key: ValueKey('share-bar-${day.label}'),
            height: height,
            width: double.infinity,
            child: DecoratedBox(
              decoration: BoxDecoration(
                color: day.today ? e.accent : e.muted,
                borderRadius: const BorderRadius.vertical(
                  top: Radius.circular(Radii.bar),
                ),
              ),
            ),
          ),
        if (limitHeight != null)
          Positioned(
            left: 0,
            right: 0,
            bottom: (limitHeight - Space.s2 / 2).clamp(
              0.0,
              Sizes.shareWeek - Space.s2,
            ),
            child: SizedBox(
              key: ValueKey('share-limit-${day.label}'),
              height: Space.s2,
              child: ColoredBox(color: e.fg),
            ),
          ),
      ],
    );
  }
}

/// A dashed outline in one colour: a day of a [ShareWeek] that is still to come.
class _DashedOutline extends CustomPainter {
  _DashedOutline(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    if (size.width <= 0 || size.height <= 0) return;
    final radius = Radius.circular(Radii.bar);
    final path = Path()
      ..addRRect(
        RRect.fromRectAndCorners(
          Offset.zero & size,
          topLeft: radius,
          topRight: radius,
        ),
      );
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = Sizes.border;
    for (final metric in path.computeMetrics()) {
      var at = 0.0;
      while (at < metric.length) {
        final end = math.min(at + Space.s4, metric.length);
        canvas.drawPath(metric.extractPath(at, end), paint);
        at += Space.s4 + Space.s4;
      }
    }
  }

  @override
  bool shouldRepaint(_DashedOutline old) => old.color != color;
}
