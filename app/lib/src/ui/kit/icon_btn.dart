import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// An icon-only button (design-system.md §5). It has no words of its own,
/// so its [tooltip] is required: it names the control or states what it
/// does, and is also its name for assistive technology.
class IconBtn extends StatelessWidget {
  const IconBtn(
    this.icon, {
    super.key,
    required this.tooltip,
    this.onTap,
    this.count,
    this.countTone = Status.needsYou,
  });

  /// What waits behind the control, drawn as a badge on its corner. Null, or
  /// zero, draws none.
  final int? count;
  final Status countTone;

  final IconData icon;
  final String tooltip;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final count = this.count;
    final waiting = count != null && count > 0;
    return Tip(
      message: tooltip,
      child: Press(
        onTap: onTap,
        semanticLabel: waiting ? '$tooltip, $count' : tooltip,
        builder: (context, state) {
          final box = Container(
            width: Sizes.control,
            height: Sizes.control,
            decoration: BoxDecoration(
              color: state.hovered ? e.hover : null,
              borderRadius: BorderRadius.circular(Radii.control),
            ),
            child: Icon(
              icon,
              size: Sizes.iconRow,
              color: !state.enabled
                  ? e.faint
                  : state.hovered
                  ? e.fg
                  : e.muted,
            ),
          );
          if (!waiting) return box;
          return Stack(
            clipBehavior: Clip.none,
            children: [
              box,
              Positioned(
                top: -Space.s4,
                right: -Space.s4,
                child: ExcludeSemantics(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: countTone.color(e),
                      borderRadius: BorderRadius.circular(Radii.full),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: Space.s4),
                      child: Text(
                        '$count',
                        style: e.monoSmall.tint(e.onAccent),
                      ),
                    ),
                  ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}
