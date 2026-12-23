import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'vocabulary.dart';

/// One line for what is folded beneath it (design-system.md §5): everything a
/// finished turn did, a running turn's earlier steps, a turn's repeated
/// warnings or a written report.
///
/// Its words say what it holds, so it needs no tooltip; a failure inside the
/// fold is counted on it, in words and in `err`.
class WorkLine extends StatelessWidget {
  const WorkLine({
    super.key,
    required this.words,
    required this.open,
    required this.onTap,
    this.failed,
  });

  /// "Worked for 13 min · 4 steps".
  final String words;

  /// "2 commands failed", or null when nothing did.
  final String? failed;

  /// Whether what it folds is shown.
  final bool open;

  /// Opens or folds it.
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final failed = this.failed;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Press(
        onTap: onTap,
        semanticLabel: [words, ?failed, open ? 'Hide' : 'Show'].join(', '),
        builder: (context, state) => DecoratedBox(
          decoration: BoxDecoration(
            color: state.hovered ? e.hover : null,
            border: Border.symmetric(
              horizontal: BorderSide(color: e.border, width: Sizes.border),
            ),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: Space.s8),
            child: Row(
              children: [
                Icon(
                  open ? Glyphs.chevron_down : Glyphs.chevron_right,
                  size: Sizes.iconInline,
                  color: e.faint,
                ),
                const SizedBox(width: Space.s8),
                Expanded(
                  child: Text.rich(
                    TextSpan(
                      text: words,
                      style: e.small.tint(e.muted),
                      children: [
                        if (failed != null)
                          TextSpan(
                            text: ' · $failed',
                            style: e.small.tint(e.err),
                          ),
                      ],
                    ),
                  ),
                ),
                const SizedBox(width: Space.s8),
                Text(open ? 'Hide' : 'Show', style: e.caption.tint(e.muted)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
