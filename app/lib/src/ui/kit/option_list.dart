import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// One answer of an [OptionList].
@immutable
class OptionItem {
  const OptionItem(this.label, {this.description});

  final String label;

  /// What choosing it means. Null or blank draws no second line.
  final String? description;
}

/// Answers a person chooses from, one row each, with the label and its
/// description in full (design-system.md §10). Nothing is sent by choosing:
/// the caller has its own action.
class OptionList extends StatelessWidget {
  const OptionList({
    super.key,
    required this.options,
    required this.chosen,
    this.several = false,
    this.onChoose,
  });

  final List<OptionItem> options;

  /// The indexes of the chosen rows.
  final Set<int> chosen;

  /// Whether more than one row may be chosen. It changes the mark and what a
  /// screen reader says; the caller keeps [chosen].
  final bool several;

  /// Called with the row that was pressed. Null draws every row disabled.
  final ValueChanged<int>? onChoose;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < options.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          _OptionRow(
            item: options[i],
            chosen: chosen.contains(i),
            several: several,
            onChoose: onChoose == null ? null : () => onChoose!(i),
          ),
        ],
      ],
    );
  }
}

class _OptionRow extends StatelessWidget {
  const _OptionRow({
    required this.item,
    required this.chosen,
    required this.several,
    required this.onChoose,
  });

  final OptionItem item;
  final bool chosen;
  final bool several;
  final VoidCallback? onChoose;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final enabled = onChoose != null;
    final description = item.description?.trim() ?? '';
    final label = item.label.trim();
    final semantic = description.isEmpty ? label : '$label. $description';
    return MergeSemantics(
      child: Semantics(
        inMutuallyExclusiveGroup: !several,
        child: Press(
          onTap: onChoose,
          radius: Radii.control,
          selected: chosen,
          semanticLabel: semantic,
          builder: (context, state) => DecoratedBox(
            decoration: BoxDecoration(
              color: chosen ? e.selected : (state.hovered ? e.hover : null),
              border: Border.all(
                color: chosen ? e.accent : e.border,
                width: Sizes.border,
              ),
              borderRadius: BorderRadius.circular(Radii.control),
            ),
            child: Padding(
              padding: const EdgeInsets.all(Space.s12),
              // The row's content is already said once by Press's
              // semanticLabel; absorbing the two Texts as well would read
              // every label and description twice.
              child: ExcludeSemantics(
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: Sizes.iconNav,
                      height: Sizes.iconNav,
                      child: CustomPaint(
                        painter: _MarkPainter(
                          chosen: chosen,
                          round: !several,
                          edge: enabled ? e.muted : e.faint,
                          fill: enabled ? e.accent : e.faint,
                        ),
                      ),
                    ),
                    const SizedBox(width: Space.s12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            label,
                            style: enabled ? e.body : e.body.tint(e.muted),
                          ),
                          if (description.isNotEmpty) ...[
                            const SizedBox(height: Space.s4),
                            Text(description, style: e.small.tint(e.muted)),
                          ],
                        ],
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// A row's mark: round for one choice, square for several, filled when
/// chosen so the choice is never colour alone.
class _MarkPainter extends CustomPainter {
  _MarkPainter({
    required this.chosen,
    required this.round,
    required this.edge,
    required this.fill,
  });

  final bool chosen;
  final bool round;
  final Color edge;
  final Color fill;

  @override
  void paint(Canvas canvas, Size size) {
    final rect = Offset.zero & size;
    final stroke = Paint()
      ..color = chosen ? fill : edge
      ..style = PaintingStyle.stroke
      ..strokeWidth = Sizes.border;
    final solid = Paint()
      ..color = fill
      ..style = PaintingStyle.fill;
    if (round) {
      canvas.drawOval(rect, stroke);
      if (chosen) {
        canvas.drawOval(rect.deflate(size.width * 0.28), solid);
      }
      return;
    }
    final radius = Radius.circular(Radii.bar);
    canvas.drawRRect(RRect.fromRectAndRadius(rect, radius), stroke);
    if (chosen) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(rect.deflate(size.width * 0.28), radius),
        solid,
      );
    }
  }

  @override
  bool shouldRepaint(_MarkPainter old) =>
      old.chosen != chosen ||
      old.round != round ||
      old.edge != edge ||
      old.fill != fill;
}
