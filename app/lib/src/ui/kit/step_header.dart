import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A step as one row (design-system.md §5): its title, what came of it at the
/// right and — where it holds rows — a disclosure that opens them.
///
/// [large] is the step being worked on, in the heading role. [live] draws the
/// running dot beside the title.
class StepHeader extends StatelessWidget {
  const StepHeader({
    super.key,
    required this.headline,
    this.result,
    this.resultFailed = false,
    this.live = false,
    this.large = false,
    this.foldable = false,
    this.folded = false,
    this.onTap,
  });

  /// The step's title: the agent's own headline, or the label worked out from
  /// its calls. It is the tree's own, never re-derived.
  final String headline;

  /// What came of it — "Tests passed", "2 failed" — or how long it took. Null
  /// when the record says neither.
  final String? result;

  /// Whether [result] reports a failure.
  final bool resultFailed;

  /// Whether the step is still being worked on.
  final bool live;

  /// Whether this is the current step, drawn larger.
  final bool large;

  /// Whether the step has rows to open.
  final bool foldable;

  /// Whether those rows are hidden.
  final bool folded;

  /// Opens or folds the step. A step with no [onTap] is plain text.
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final result = this.result;
    final row = Row(
      children: [
        if (live) ...[
          const Dot(Status.running),
          const SizedBox(width: Space.s8),
        ],
        Expanded(
          // The title has most of the row; the result keeps to its right edge.
          flex: 3,
          child: Text(
            headline,
            style: large ? e.title : e.bodyStrong,
            maxLines: large ? 3 : 2,
            overflow: TextOverflow.ellipsis,
          ),
        ),
        if (result != null) ...[
          const SizedBox(width: Space.s8),
          // A result is read, not decoration: design-system.md §2 keeps
          // `faint` for what never carries information by itself.
          Expanded(
            child: Text(
              result,
              style: e.monoSmall.tint(resultFailed ? e.err : e.muted),
              textAlign: TextAlign.end,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
        if (foldable) ...[
          const SizedBox(width: Space.s6),
          Tip(
            message: folded ? 'Unfold this step' : 'Fold this step',
            child: Icon(
              folded ? Glyphs.chevron_right : Glyphs.chevron_down,
              size: Sizes.iconInline,
              color: e.faint,
            ),
          ),
        ],
      ],
    );

    final body = Padding(
      padding: const EdgeInsets.symmetric(vertical: Space.s6),
      child: row,
    );
    if (onTap == null) return body;
    return Press(
      onTap: onTap,
      semanticLabel: foldable
          ? (folded ? 'Unfold step $headline' : 'Fold step $headline')
          : headline,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: body,
      ),
    );
  }
}
