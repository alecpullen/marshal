import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A work item's stages as short segments, the current one in its status
/// colour (design-system.md §5, D6).
///
/// There are no labels: the tooltip names the stage and round. A segment
/// before [current] is done (`ok`), the segment at [current] takes [status]'
/// colour, and every segment after it is `border`.
class StageMarker extends StatelessWidget {
  const StageMarker({
    super.key,
    required this.stages,
    required this.current,
    required this.status,
    required this.tooltip,
  });

  /// The number of segments drawn, normally five.
  final int stages;

  /// The 0-based index of the current segment; the ones before it are done.
  final int current;

  /// The current segment's colour.
  final Status status;

  /// The stage and round: "Implement · round 1 of 3".
  final String tooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: tooltip,
      onTapOwned: false,
      child: Semantics(
        label: tooltip,
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (var i = 0; i < stages; i++) ...[
              if (i > 0) const SizedBox(width: Space.s4),
              Container(
                width: Sizes.stageSegment,
                height: Sizes.stageSegmentHeight,
                decoration: BoxDecoration(
                  color: i < current
                      ? e.ok
                      : i == current
                      ? status.color(e)
                      : e.border,
                  borderRadius: BorderRadius.circular(Radii.bar),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
