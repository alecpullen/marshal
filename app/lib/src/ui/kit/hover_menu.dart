import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'vocabulary.dart';

/// A row's menu where the row has no room for a button (design-system.md §5):
/// `⋯` takes the place of the row's trailing fact while the pointer or the
/// keyboard is on the row, and a secondary click or a long press on the row
/// opens the same choices.
class HoverMenu extends StatefulWidget {
  const HoverMenu({
    super.key,
    required this.choices,
    required this.tooltip,
    required this.builder,
  });

  /// Null or empty draws the row as it is, with no menu.
  final List<MenuChoice>? choices;

  /// What the `⋯` says.
  final String tooltip;

  /// Draws the row, placing [trailing]'s answer where the fact goes.
  final Widget Function(
    BuildContext context,
    Widget Function(Widget fact) trailing,
  )
  builder;

  @override
  State<HoverMenu> createState() => _HoverMenuState();
}

class _HoverMenuState extends State<HoverMenu> {
  bool _hovered = false;
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final choices = widget.choices;
    if (choices == null || choices.isEmpty) {
      return widget.builder(context, (fact) => fact);
    }
    final shown = _hovered || _focused;
    return MouseRegion(
      onEnter: (_) => setState(() => _hovered = true),
      onExit: (_) => setState(() => _hovered = false),
      child: Focus(
        canRequestFocus: false,
        skipTraversal: true,
        onFocusChange: (value) => setState(() => _focused = value),
        child: Menu(
          choices: choices,
          anchor: (context, toggle) => GestureDetector(
            behavior: HitTestBehavior.translucent,
            onSecondaryTap: toggle,
            onLongPress: toggle,
            child: widget.builder(
              context,
              (fact) => Stack(
                alignment: Alignment.centerRight,
                clipBehavior: Clip.none,
                children: [
                  Opacity(opacity: shown ? 0 : 1, child: fact),
                  Positioned(
                    right: 0,
                    child: Opacity(
                      opacity: shown ? 1 : 0,
                      child: SizedBox.square(
                        dimension: Sizes.control,
                        child: IconBtn(
                          Glyphs.ellipsis,
                          tooltip: widget.tooltip,
                          onTap: toggle,
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
