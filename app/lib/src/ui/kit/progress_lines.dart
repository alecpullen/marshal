import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// One line of what became of a work item, in the daemon's words.
@immutable
class ProgressLine {
  const ProgressLine({required this.time, required this.text, this.name});

  /// When, short: "14:02".
  final String time;

  /// The item it is about, where the lines are of more than one.
  final String? name;

  final String text;
}

/// The lines that fell between two turns of a conversation
/// (design-system.md §5), oldest first.
///
/// They are quieter than anything said: `small` tinted `muted`, with no icon,
/// rule or fill. Past [shown] of them the older ones are folded behind one
/// control, so a busy item never drowns the talk. Nothing animates.
class ProgressLines extends StatelessWidget {
  const ProgressLines({
    super.key,
    required this.lines,
    this.open = false,
    this.onToggle,
  });

  final List<ProgressLine> lines;

  /// Whether the older lines are shown.
  final bool open;

  /// Shows or folds the older lines. Null draws every line.
  final VoidCallback? onToggle;

  /// How many of the newest lines are drawn while the older are folded.
  static const shown = 4;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    // One line behind a control would take the room the line does.
    final folds = onToggle != null && lines.length > shown + 1;
    final older = folds ? lines.length - shown : 0;
    final words = open
        ? 'Hide $older earlier updates'
        : 'Show $older earlier updates';
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (folds)
            Press(
              onTap: onToggle,
              semanticLabel: words,
              builder: (context, state) => Padding(
                padding: const EdgeInsets.symmetric(vertical: Space.s2),
                child: Text(
                  words,
                  style: e.caption.tint(state.hovered ? e.fg : e.muted),
                ),
              ),
            ),
          for (final line in lines.skip(open ? 0 : older))
            Padding(
              padding: const EdgeInsets.symmetric(vertical: Space.s2),
              child: Text.rich(
                TextSpan(
                  style: e.small.tint(e.muted),
                  children: [
                    TextSpan(
                      text: '${line.time}  ',
                      style: e.monoSmall.tint(e.muted),
                    ),
                    if (line.name case final name?)
                      TextSpan(text: '$name · ', style: e.small.tint(e.fg)),
                    TextSpan(text: line.text),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}
