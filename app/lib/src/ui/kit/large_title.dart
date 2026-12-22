import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'press.dart';
import 'tip.dart';

/// A round button in a phone page's title row (design-system.md §5): an icon
/// in a circle of `Sizes.touch`. The primary one is filled with `accent`.
class TitleButton extends StatelessWidget {
  const TitleButton(
    this.icon, {
    super.key,
    required this.tooltip,
    this.onTap,
    this.primary = false,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback? onTap;
  final bool primary;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: tooltip,
      child: Press(
        onTap: onTap,
        radius: Radii.full,
        semanticLabel: tooltip,
        builder: (context, state) {
          final filled = primary && state.enabled;
          return Container(
            width: Sizes.touch,
            height: Sizes.touch,
            decoration: BoxDecoration(
              shape: BoxShape.circle,
              color: filled ? e.accent : (state.hovered ? e.hover : e.card),
              border: filled
                  ? null
                  : Border.all(color: e.border, width: Sizes.border),
            ),
            child: Icon(
              icon,
              size: Sizes.iconNav,
              color: !state.enabled
                  ? e.faint
                  : filled
                  ? e.onAccent
                  : e.fg,
            ),
          );
        },
      ),
    );
  }
}

/// A phone place (design-system.md §5, D15): a large title with its buttons in
/// the title row, which collapses to a bar as the page scrolls under it.
class LargeTitleScaffold extends StatefulWidget {
  const LargeTitleScaffold({
    super.key,
    required this.title,
    this.actions = const [],
    required this.slivers,
    this.controller,
    this.scrollKey,
  });

  /// 28/600 at rest, 17/600 in the collapsed bar.
  final String title;

  /// [TitleButton]s, the primary last.
  final List<Widget> actions;

  final List<Widget> slivers;

  /// The scroll's controller, when the caller keeps one.
  final ScrollController? controller;

  /// Keys the scroll position, so it is restored when the page is rebuilt.
  final Key? scrollKey;

  @override
  State<LargeTitleScaffold> createState() => _LargeTitleScaffoldState();
}

class _LargeTitleScaffoldState extends State<LargeTitleScaffold> {
  bool _collapsed = false;

  /// The bar takes over once the large title has scrolled under it.
  bool _scrolled(ScrollNotification notification) {
    if (notification.depth != 0) return false;
    final collapsed = notification.metrics.pixels > Sizes.touch;
    if (collapsed != _collapsed) setState(() => _collapsed = collapsed);
    return false;
  }

  Widget _buttons() => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      for (final (index, action) in widget.actions.indexed) ...[
        if (index > 0) const SizedBox(width: Space.s12),
        action,
      ],
    ],
  );

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final header = Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s16,
        Space.s16,
        Space.s16,
        Space.s8,
      ),
      child: Row(
        children: [
          Expanded(
            child: Semantics(
              header: true,
              child: Text(
                widget.title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.largeTitle,
              ),
            ),
          ),
          const SizedBox(width: Space.s12),
          _buttons(),
        ],
      ),
    );
    final bar = ColoredBox(
      color: e.surface,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          SizedBox(
            height: Sizes.touch + Space.s8,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: Space.s16),
              child: Stack(
                alignment: Alignment.center,
                children: [
                  Text(widget.title, style: e.barTitle),
                  Align(alignment: Alignment.centerRight, child: _buttons()),
                ],
              ),
            ),
          ),
          const Hairline(),
        ],
      ),
    );
    return Stack(
      children: [
        Positioned.fill(
          child: NotificationListener<ScrollNotification>(
            onNotification: _scrolled,
            child: CustomScrollView(
              key: widget.scrollKey,
              controller: widget.controller,
              slivers: [
                SliverToBoxAdapter(child: header),
                ...widget.slivers,
              ],
            ),
          ),
        ),
        Positioned(
          top: 0,
          left: 0,
          right: 0,
          child: AnimatedSwitcher(
            duration: Motion.of(context, Motion.fast),
            child: _collapsed ? bar : const SizedBox.shrink(),
          ),
        ),
      ],
    );
  }
}
