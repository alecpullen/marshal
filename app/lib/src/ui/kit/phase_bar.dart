import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';

/// The phases a [PhaseBar] tells apart.
enum Phase { build, checks, review }

/// One phase's share of a [PhaseBar].
@immutable
class PhaseSpan {
  const PhaseSpan(this.phase, this.seconds, {this.running = false});

  final Phase phase;
  final int seconds;

  /// The phase under way, drawn in `active`.
  final bool running;
}

/// One round's time as a bar (design-system.md §5): a segment per phase, as
/// wide as its share, `Space.s2` apart. Finished phases are `ok` at three
/// strengths, the one under way is `active`, and [open] leaves a `border`
/// stretch for what is still to come. The words that say the same stand
/// beside it, so the bar is never the only telling.
class PhaseBar extends StatelessWidget {
  const PhaseBar({
    super.key,
    required this.spans,
    required this.tooltip,
    this.open = false,
  });

  final List<PhaseSpan> spans;

  /// The bar in words.
  final String tooltip;

  /// Whether a stretch is left for phases the round has not reached.
  final bool open;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final shown = [
      for (final span in spans)
        if (span.seconds > 0 || span.running) span,
    ];
    return Tip(
      message: tooltip,
      child: Semantics(
        label: tooltip,
        child: ClipRRect(
          borderRadius: BorderRadius.circular(Radii.bar),
          child: SizedBox(
            height: Space.s6,
            width: double.infinity,
            // An open bar keeps two fifths for what is to come.
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Expanded(flex: 3, child: _filled(e, shown)),
                if (open) ...[
                  const SizedBox(width: Space.s2),
                  Expanded(flex: 2, child: ColoredBox(color: e.border)),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  /// The phases, each at least `Sizes.span` wide and the rest shared by time.
  Widget _filled(Ember e, List<PhaseSpan> shown) => LayoutBuilder(
    builder: (context, box) {
      final gaps = shown.isEmpty ? 0 : shown.length - 1;
      final spare = box.maxWidth - Space.s2 * gaps - Sizes.span * shown.length;
      final total = shown.fold<int>(0, (sum, span) => sum + span.seconds);
      double widthOf(PhaseSpan span) =>
          Sizes.span +
          (spare <= 0
              ? 0
              : total == 0
              ? spare / shown.length
              : spare * span.seconds / total);
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (index, span) in shown.indexed) ...[
            if (index > 0) const SizedBox(width: Space.s2),
            SizedBox(
              width: widthOf(span),
              child: ColoredBox(
                color: span.running
                    ? e.active
                    : switch (span.phase) {
                        Phase.build => e.phaseBuild,
                        Phase.checks => e.phaseChecks,
                        Phase.review => e.phaseReview,
                      },
              ),
            ),
          ],
        ],
      );
    },
  );
}
