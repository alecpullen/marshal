import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'gauge_button.dart';
import 'hairline.dart';
import 'new_button.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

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

  /// [TitleButton]s, the primary last. Under a [NewScope] the row ends with
  /// its [NewButton].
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
    if (notification.depth == 0) _settle(notification.metrics);
    return false;
  }

  void _settle(ScrollMetrics metrics) {
    final collapsed = metrics.pixels > Sizes.touch;
    if (collapsed == _collapsed) return;
    // Metrics arrive during layout, when nothing may be rebuilt.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) setState(() => _collapsed = collapsed);
    });
  }

  Widget _buttons(List<Widget> actions) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      for (final (index, action) in actions.indexed) ...[
        if (index > 0) const SizedBox(width: Space.s12),
        action,
      ],
    ],
  );

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final actions = [
      ...widget.actions,
      if (GaugeScope.maybeOf(context) case final gauge?)
        gauge.button(context, true),
      if (NewScope.maybeOf(context) case final choices?)
        NewButton(choices, large: true),
    ];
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
          _buttons(actions),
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
              // Beside each other, never one over the other: a gauge that has
              // something to say leaves no room for a centred title.
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      widget.title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.barTitle,
                    ),
                  ),
                  const SizedBox(width: Space.s12),
                  _buttons(actions),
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
          child: NotificationListener<ScrollMetricsNotification>(
            // A restored position scrolls nothing: the first layout says it.
            onNotification: (notification) {
              if (notification.depth == 0) _settle(notification.metrics);
              return false;
            },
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

/// A phone page's way back: a chevron and where it goes, in `accent`
/// (design-system.md §5, D18).
class BackLink extends StatelessWidget {
  const BackLink(this.label, {super.key, required this.onTap});

  final String label;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      semanticLabel: 'Back to $label',
      builder: (context, state) => Padding(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s12,
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Glyphs.chevron_left, size: Sizes.iconNav, color: e.accent),
            const SizedBox(width: Space.s4),
            Text(label, style: e.body.tint(e.accent)),
          ],
        ),
      ),
    );
  }
}
