import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'brand_mark.dart';
import 'cut_text.dart';
import 'motion.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// The box above a list that opens in place: a mark, a title, up to two lines,
/// and an arrow. [child] is drawn under them while [open].
///
/// The border is `attention` while there is a [question] and `border`
/// otherwise. The title and the arrow are two controls: the title's tap is
/// [onTap], and the arrow opens and closes [child] through [onToggle].
class WatchBox extends StatelessWidget {
  const WatchBox({
    super.key,
    required this.title,
    required this.line,
    this.question,
    required this.open,
    required this.onToggle,
    required this.onTap,
    this.selected = false,
    this.child,
  });

  final String title;
  final String line;

  /// The question waiting on the person, shown under [line] while closed.
  final String? question;

  final bool open;
  final VoidCallback? onToggle;
  final VoidCallback? onTap;
  final bool selected;
  final Widget? child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final asked = (question ?? '').trim();
    final hasQuestion = asked.isNotEmpty;
    final toggleWords = open ? 'Hide updates' : 'Show updates';
    return Surface(
      level: SurfaceLevel.card,
      tone: hasQuestion ? SurfaceTone.attention : SurfaceTone.plain,
      padding: EdgeInsets.zero,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Press(
                  onTap: onTap,
                  selected: selected,
                  ringInside: true,
                  radius: Radii.panel,
                  builder: (context, state) => DecoratedBox(
                    decoration: BoxDecoration(
                      color: selected
                          ? e.selected
                          : state.hovered
                          ? e.hover
                          : null,
                      borderRadius: const BorderRadius.only(
                        topLeft: Radius.circular(Radii.panel),
                        bottomLeft: Radius.circular(Radii.panel),
                      ),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(
                        Space.s12,
                        Space.s12,
                        Space.s4,
                        Space.s12,
                      ),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          SizedBox(
                            width: Sizes.iconNav,
                            height: Space.s20,
                            child: Center(
                              child: MarshalIcon.draw(Sizes.iconNav, e.accent),
                            ),
                          ),
                          const SizedBox(width: Space.s12),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                CutText(
                                  title,
                                  maxLines: 1,
                                  style: e.bodyStrong,
                                ),
                                const SizedBox(height: Space.s2),
                                CutText(
                                  line,
                                  maxLines: 2,
                                  style: e.small.tint(e.muted),
                                ),
                                if (hasQuestion && !open) ...[
                                  const SizedBox(height: Space.s4),
                                  CutText(
                                    asked,
                                    maxLines: 2,
                                    style: e.small.tint(e.warn),
                                  ),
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
              Tip(
                message: toggleWords,
                child: Press(
                  onTap: onToggle,
                  semanticLabel: toggleWords,
                  ringInside: true,
                  radius: Radii.control,
                  builder: (context, state) => SizedBox(
                    width: Sizes.control,
                    height: Sizes.control,
                    child: DecoratedBox(
                      decoration: BoxDecoration(
                        color: state.hovered ? e.hover : null,
                        borderRadius: BorderRadius.circular(Radii.control),
                      ),
                      child: Center(
                        child: Icon(
                          open ? Glyphs.chevron_up : Glyphs.chevron_down,
                          size: Sizes.iconRow,
                          color: state.enabled ? e.muted : e.faint,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ],
          ),
          Disclose(open: open, child: child ?? const SizedBox.shrink()),
        ],
      ),
    );
  }
}
