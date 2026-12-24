import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'menu.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// Two joined controls (design-system.md §5): the main part does the named
/// thing, and the arrow opens a menu of that thing and its siblings.
class SplitBtn extends StatelessWidget {
  const SplitBtn({
    super.key,
    required this.label,
    required this.onTap,
    required this.choices,
    required this.menuTooltip,
    this.icon,
    this.tooltip,
  });

  /// What the main part reads.
  final String label;
  final IconData? icon;
  final VoidCallback? onTap;

  /// The main part's full name, where [label] is short for it: its tooltip and
  /// its name for assistive technology.
  final String? tooltip;

  /// What the arrow offers.
  final List<MenuChoice> choices;

  /// The arrow's tooltip.
  final String menuTooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    const radius = Radius.circular(Radii.control);
    Widget segment({
      required Widget child,
      required BorderRadius corners,
      required VoidCallback? onTap,
      String? name,
    }) => Press(
      onTap: onTap,
      semanticLabel: name,
      builder: (context, state) => Container(
        constraints: const BoxConstraints(minHeight: Sizes.control),
        padding: const EdgeInsets.symmetric(horizontal: Space.s8),
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: corners,
        ),
        child: Center(widthFactor: 1, heightFactor: 1, child: child),
      ),
    );

    Widget main = segment(
      onTap: onTap,
      name: tooltip,
      corners: const BorderRadius.horizontal(left: radius),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (icon != null) ...[
            Icon(icon, size: Sizes.iconRow, color: e.fg),
            const SizedBox(width: Space.s6),
          ],
          Text(
            label,
            maxLines: 1,
            style: e.body,
            semanticsLabel: tooltip == null ? null : '',
          ),
        ],
      ),
    );
    if (tooltip case final tooltip?) main = Tip(message: tooltip, child: main);
    // The outline is one control high, or as high as enlarged text. It is
    // drawn behind the two parts so that a phone's 44 touch area (§4) grows
    // around it rather than inside it.
    final height = math.max(
      Sizes.control,
      MediaQuery.textScalerOf(context)
          .scale((e.body.fontSize ?? 0) * (e.body.height ?? 1)),
    );
    return Stack(
      children: [
        Positioned.fill(
          child: Center(
            child: Container(
              height: height,
              decoration: BoxDecoration(
                border: Border.all(color: e.border, width: Sizes.border),
                borderRadius: const BorderRadius.all(radius),
              ),
            ),
          ),
        ),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            main,
            SizedBox(
              width: Sizes.border,
              height: height,
              child: ColoredBox(color: e.border),
            ),
            Menu(
              choices: choices,
              // Each choice's line reads whole, under the button's own end.
              wide: true,
              alignEnd: true,
              anchor: (context, toggle) => Tip(
                message: menuTooltip,
                child: segment(
                  onTap: toggle,
                  name: menuTooltip,
                  corners: const BorderRadius.horizontal(right: radius),
                  child: Icon(
                    Glyphs.chevron_down,
                    size: Sizes.iconInline,
                    color: e.muted,
                  ),
                ),
              ),
            ),
          ],
        ),
      ],
    );
  }
}
