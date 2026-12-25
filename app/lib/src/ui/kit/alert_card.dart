import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'surface.dart';
import 'vocabulary.dart';

/// Trouble above a list (design-system.md §5): what happened and what it means,
/// in full. It wraps at every width and never cuts a word.
class AlertCard extends StatelessWidget {
  const AlertCard({
    super.key,
    required this.title,
    this.detail = '',
    this.status = Status.needsYou,
    this.age,
    this.command,
    this.actions = const [],
  });

  final String title;

  /// Drawn under the title when it is not empty.
  final String detail;

  /// [Status.failed] is red, [Status.needsYou] amber, anything else plain.
  final Status status;

  /// Drawn at the end of the title's row when given.
  final String? age;

  /// A command, drawn in `mono` under [detail]. It wraps.
  final String? command;

  /// The card's buttons, under everything else.
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final age = this.age;
    final command = this.command;
    final tone = switch (status) {
      Status.failed => SurfaceTone.failing,
      Status.needsYou => SurfaceTone.attention,
      _ => SurfaceTone.plain,
    };
    final word = switch (status) {
      Status.failed => 'Stopped',
      Status.needsYou => 'Warning',
      _ => 'On its way',
    };
    return Semantics(
      container: true,
      child: Surface(
        level: SurfaceLevel.bg,
        tone: tone,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Dot(status, tooltip: word, pulse: false),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Expanded(child: Text(title, style: e.strong)),
                      if (age != null) ...[
                        const SizedBox(width: Space.s8),
                        Text(age, style: e.monoSmall.tint(e.muted)),
                      ],
                    ],
                  ),
                  if (detail.isNotEmpty) ...[
                    const SizedBox(height: Space.s4),
                    Text(detail, style: e.small.tint(e.muted)),
                  ],
                  if (command != null) ...[
                    const SizedBox(height: Space.s4),
                    Text(command, style: e.mono),
                  ],
                  if (actions.isNotEmpty) ...[
                    const SizedBox(height: Space.s8),
                    Wrap(
                      spacing: Space.s8,
                      runSpacing: Space.s8,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: actions,
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
