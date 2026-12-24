import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One bar of a [Chart]: what it stands for, how much, and — when the height's
/// meaning is a status — that status. A bar with no [tone] is drawn in `fg`.
@immutable
class ChartBar {
  const ChartBar({required this.label, required this.value, this.tone});

  final String label;
  final double value;

  /// `ok`, `warn` or `err`, when the value is a status. Null draws `fg`.
  final Status? tone;
}

/// The Studio's one chart (design-system.md §5, §10): a row of bars, each
/// labelled directly with its own name and value.
///
/// A single series is `fg`; a bar whose value is a status takes that status's
/// colour, and never more than `ok`, `warn` and `err`. Every bar is labelled
/// and tipped, so there is no legend and the numbers are readable without the
/// shape. Text scaled up grows the chart rather than being clipped.
class Chart extends StatelessWidget {
  const Chart({
    super.key,
    required this.bars,
    this.unit = '',
    this.emptyMessage = 'Nothing to show yet.',
    this.limit,
  });

  final List<ChartBar> bars;

  /// What the values are of, appended to a bar's tooltip: "usd", "tokens".
  final String unit;

  /// What the chart says when it has no bars.
  final String emptyMessage;

  /// The most bars the chart draws. Past it, the first `limit - 1` bars are
  /// drawn and the rest fold into one last bar, labelled with how many it
  /// holds and carrying their total, so every bar keeps room for its label.
  /// Null draws every bar: a series whose length the caller bounds, such as
  /// the days of a window.
  final int? limit;

  /// The bars as drawn: [bars], with the tail past [limit] folded into one.
  List<ChartBar> get shown {
    final cap = limit;
    if (cap == null || cap < 2 || bars.length <= cap) return bars;
    final rest = bars.sublist(cap - 1);
    var total = 0.0;
    for (final bar in rest) {
      total += bar.value;
    }
    return [
      ...bars.sublist(0, cap - 1),
      ChartBar(label: '${rest.length} more', value: total),
    ];
  }

  /// How tall the bars stand; the labels are outside it.
  static const double height = Space.s32 * 4;

  /// The widest a bar's slot (the bar, its label and the gap after it) is
  /// drawn. A chart with few bars keeps them this wide from the start of the
  /// row rather than stretching one bar across the page.
  static const double maxSlot = Space.s32 * 4;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final bars = shown;
    if (bars.isEmpty) {
      return Text(emptyMessage, style: e.body.tint(e.muted));
    }
    var max = 0.0;
    for (final bar in bars) {
      if (bar.value > max) max = bar.value;
    }
    return LayoutBuilder(
      builder: (context, constraints) {
        final width = constraints.maxWidth.isFinite
            ? math.min(constraints.maxWidth, bars.length * maxSlot)
            : bars.length * maxSlot;
        return Align(
          alignment: Alignment.centerLeft,
          child: SizedBox(width: width, child: _bars(e, bars, max)),
        );
      },
    );
  }

  Widget _bars(Ember e, List<ChartBar> bars, double max) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(
          height: height,
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              for (final (index, bar) in bars.indexed) ...[
                if (index > 0) const SizedBox(width: Space.s8),
                Expanded(
                  child: Tip(
                    message: _tip(bar),
                    child: Semantics(
                      label: _tip(bar),
                      child: Align(
                        alignment: Alignment.bottomCenter,
                        child: FractionallySizedBox(
                          heightFactor: max == 0
                              ? 0
                              : (bar.value / max).clamp(
                                  bar.value > 0 ? 0.02 : 0,
                                  1,
                                ),
                          child: _Bar(
                            colour: bar.tone == null
                                ? e.fg
                                : bar.tone!.color(e),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
        const SizedBox(height: Space.s8),
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (final (index, bar) in bars.indexed) ...[
              if (index > 0) const SizedBox(width: Space.s8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      bar.label,
                      style: e.small,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                    ),
                    Text(
                      _value(bar),
                      style: e.small.tint(e.muted),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ],
                ),
              ),
            ],
          ],
        ),
      ],
    );
  }

  /// The value as the chart writes it: a whole number, or dollars to the cent.
  String _value(ChartBar bar) {
    final text = unit == 'usd'
        ? '\$${bar.value.toStringAsFixed(2)}'
        : bar.value == bar.value.roundToDouble()
        ? '${bar.value.round()}'
        : bar.value.toStringAsFixed(1);
    return unit.isEmpty || unit == 'usd' ? text : '$text $unit';
  }

  String _tip(ChartBar bar) => unit.isEmpty
      ? '${bar.label}: ${_value(bar)}'
      : '${bar.label}: ${_value(bar)}';
}

/// One bar: a filled rectangle whose ends are as round as a bar's are.
class _Bar extends StatelessWidget {
  const _Bar({required this.colour});

  final Color colour;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: colour,
        borderRadius: const BorderRadius.vertical(
          top: Radius.circular(Radii.bar),
        ),
      ),
      child: const SizedBox.expand(),
    );
  }
}

/// A day of a [DayChart].
@immutable
class DayBar {
  const DayBar({
    required this.label,
    required this.value,
    required this.words,
    required this.tip,
    this.current = false,
  });

  /// The day under the bar: "Mon", "Today".
  final String label;
  final double value;

  /// The amount over the bar.
  final String words;

  /// The bar in full, for its tooltip and assistive technology.
  final String tip;

  /// The day still under way, drawn in `accent`.
  final bool current;
}

/// An amount a day (design-system.md §5): a bar for each day with its amount
/// over it. Where the days do not have room for their words — a month, or a
/// phone — only every few days are named and the amounts are in the tooltips.
class DayChart extends StatelessWidget {
  const DayChart({super.key, required this.days});

  final List<DayBar> days;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final scaler = MediaQuery.textScalerOf(context);
    var max = 0.0;
    for (final day in days) {
      if (day.value > max) max = day.value;
    }
    return LayoutBuilder(
      builder: (context, constraints) {
        final slot = constraints.maxWidth / math.max(1, days.length);
        final roomy = slot >= scaler.scale(Space.s32 + Space.s4);
        final gap = roomy ? math.min(Space.s16, slot * 0.2) : Space.s2;
        // Every nth day is named, and always the last.
        final every = roomy
            ? 1
            : (scaler.scale(Space.s32 + Space.s12) / math.max(1, slot)).ceil();
        final wordRoom = scaler.scale(Space.s20);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SizedBox(
              height: Chart.height + wordRoom,
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.end,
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
                              mainAxisAlignment: MainAxisAlignment.end,
                              children: [
                                if (roomy)
                                  SizedBox(
                                    height: wordRoom,
                                    child: Text(
                                      day.words,
                                      maxLines: 1,
                                      softWrap: false,
                                      style: e.monoSmall.tint(e.muted),
                                    ),
                                  ),
                                SizedBox(
                                  height: max == 0
                                      ? 0
                                      : Chart.height *
                                            (day.value / max).clamp(
                                              day.value > 0 ? 0.02 : 0,
                                              1,
                                            ),
                                  width: double.infinity,
                                  child: _Bar(
                                    colour: day.current ? e.accent : e.muted,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
            const SizedBox(height: Space.s8),
            Row(
              children: [
                for (final (i, day) in days.indexed)
                  if ((days.length - 1 - i) % every == 0)
                    Expanded(
                      flex: math.min(every, i + 1),
                      child: Text(
                        day.label,
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.clip,
                        textAlign: every == 1
                            ? TextAlign.center
                            : TextAlign.end,
                        style: e.caption.tint(e.muted),
                      ),
                    ),
              ],
            ),
          ],
        );
      },
    );
  }
}
