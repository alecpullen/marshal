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
    this.lead,
    this.quiet = false,
  });

  /// The line as a chat draws it under an answer: no rules and no Show or
  /// Hide, only the chevron and the words.
  final bool quiet;

  /// What pressing the line does where it is not opening the fold: the fold
  /// then has its own control at the end of the line.
  final VoidCallback? lead;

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
    if (lead case final lead?) return _leading(e, lead);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Press(
        onTap: onTap,
        semanticLabel: [words, ?failed, open ? 'Hide' : 'Show'].join(', '),
        builder: (context, state) => DecoratedBox(
          decoration: BoxDecoration(
            color: state.hovered ? e.hover : null,
            border: _rules(e),
          ),
          child: Padding(
            padding: EdgeInsets.symmetric(
              vertical: quiet ? Space.s4 : Space.s8,
            ),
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
                if (!quiet) ...[
                  const SizedBox(width: Space.s8),
                  Text(open ? 'Hide' : 'Show', style: e.caption.tint(e.muted)),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Border? _rules(Ember e) => quiet
      ? null
      : Border.symmetric(
          horizontal: BorderSide(color: e.border, width: Sizes.border),
        );

  Widget _leading(Ember e, VoidCallback lead) => Padding(
    padding: const EdgeInsets.only(bottom: Space.s8),
    child: DecoratedBox(
      decoration: BoxDecoration(border: _rules(e)),
      child: Row(
        children: [
          Expanded(
            child: Press(
              onTap: lead,
              ringInside: true,
              builder: (context, state) => ColoredBox(
                color: state.hovered ? e.hover : e.none,
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: Space.s8),
                  child: Row(
                    children: [
                      Icon(
                        Glyphs.chevron_right,
                        size: Sizes.iconInline,
                        color: e.faint,
                      ),
                      const SizedBox(width: Space.s8),
                      Expanded(
                        child: Text(words, style: e.small.tint(e.muted)),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
          const SizedBox(width: Space.s8),
          Press(
            onTap: onTap,
            semanticLabel: open ? 'Hide the work' : 'Show the work',
            ringInside: true,
            builder: (context, state) => ColoredBox(
              color: state.hovered ? e.hover : e.none,
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: Space.s8),
                child: Text.rich(
                  TextSpan(
                    text: open ? 'Hide' : 'Show',
                    style: e.caption.tint(e.muted),
                    children: [
                      if (failed != null)
                        TextSpan(
                          text: ' · $failed',
                          style: e.caption.tint(e.err),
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
  );
}
