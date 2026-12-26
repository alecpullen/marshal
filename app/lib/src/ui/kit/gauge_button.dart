import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// The bar's one way into *Inference* (design-system.md §5): a bordered gauge
/// button that says nothing until there is something to say. [warning] names a
/// provider that is nearly full (`warn`) or at its limit ([fault], `err`);
/// [spend] is today's spend, in mono.
class GaugeButton extends StatelessWidget {
  const GaugeButton({
    super.key,
    required this.tooltip,
    required this.onTap,
    this.warning,
    this.fault = false,
    this.spend,
    this.large = false,
    this.iconOnly = false,
  });

  /// Where the bar has no room for the warning's words: the gauge takes its
  /// colour and the tooltip says it.
  final bool iconOnly;

  final String tooltip;
  final VoidCallback? onTap;
  final String? warning;
  final bool fault;
  final String? spend;

  /// Drawn at the touch size of a phone page's title row.
  final bool large;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final tone = this.warning == null ? null : (fault ? e.err : e.warn);
    final warning = iconOnly ? null : this.warning;
    final spend = this.spend;
    final height = large ? Sizes.touch : Sizes.control;
    // A warning with a long name is cut rather than taking the title's room.
    final most = MediaQuery.sizeOf(context).width < Layout.narrow
        ? Space.s32 * 5
        : Space.s32 * 10;
    return Tip(
      message: tooltip,
      child: Press(
        onTap: onTap,
        radius: large ? Radii.full : Radii.control,
        semanticLabel: tooltip,
        builder: (context, state) {
          final box = Container(
            height: height,
            constraints: BoxConstraints(minWidth: height),
            padding: EdgeInsets.symmetric(
              horizontal: warning == null && spend == null ? 0 : Space.s12,
            ),
            decoration: BoxDecoration(
              color: state.hovered ? e.hover : null,
              border: Border.all(
                color: tone == null
                    ? e.border
                    : (fault ? e.failing : e.attention),
                width: Sizes.border,
              ),
              borderRadius: BorderRadius.circular(
                large ? Radii.full : Radii.control,
              ),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                Icon(Glyphs.gauge, size: Sizes.iconNav, color: tone ?? e.muted),
                if (warning != null) ...[
                  const SizedBox(width: Space.s8),
                  ConstrainedBox(
                    constraints: BoxConstraints(maxWidth: most),
                    child: Text(
                      warning,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.small.tint(tone!),
                    ),
                  ),
                ],
                if (spend != null) ...[
                  const SizedBox(width: Space.s8),
                  Text(spend, maxLines: 1, style: e.mono.tint(e.muted)),
                ],
              ],
            ),
          );
          if (!iconOnly || tone == null) return box;
          // No room for the warning's words: its colour and a dot say one is
          // there, and the tooltip still names it.
          return Stack(
            clipBehavior: Clip.none,
            children: [
              box,
              Positioned(
                top: Space.s2,
                right: Space.s2,
                child: ExcludeSemantics(
                  child: Container(
                    width: Space.s8,
                    height: Space.s8,
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      color: tone,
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

/// Carries the shell's gauge button to a phone page's own header, as
/// `NewScope` carries *New*: a large title's row and a compact `TopBar` draw
/// it just before *New*.
class GaugeScope extends InheritedWidget {
  const GaugeScope({super.key, required this.button, required super.child});

  /// Builds the button; `large` for a title row.
  final Widget Function(BuildContext context, bool large) button;

  static GaugeScope? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<GaugeScope>();

  @override
  bool updateShouldNotify(GaugeScope old) => true;
}
