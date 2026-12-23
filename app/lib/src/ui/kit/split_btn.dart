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
        alignment: Alignment.center,
        padding: const EdgeInsets.symmetric(horizontal: Space.s8),
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: corners,
        ),
        child: child,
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
    return DecoratedBox(
      decoration: BoxDecoration(
        border: Border.all(color: e.border, width: Sizes.border),
        borderRadius: const BorderRadius.all(radius),
      ),
      child: IntrinsicHeight(
        child: Row(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            main,
            SizedBox(
              width: Sizes.border,
              child: ColoredBox(color: e.border),
            ),
            Menu(
              choices: choices,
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
      ),
    );
  }
}
