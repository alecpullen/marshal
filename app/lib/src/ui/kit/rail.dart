import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One navigation entry in [Rail].
@immutable
class RailItem {
  const RailItem({
    required this.icon,
    required this.tooltip,
    required this.onTap,
    this.active = false,
    this.count,
    this.countTone = Status.needsYou,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback onTap;
  final bool active;
  final int? count;
  final Status countTone;
}

/// 52px desktop vertical icon navigation rail (factory-floor.md §5).
class Rail extends StatelessWidget {
  const Rail({
    super.key,
    required this.items,
    this.footer = const [],
  });

  final List<RailItem> items;
  final List<RailItem> footer;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: Layout.rail,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final bounded = constraints.hasBoundedHeight;
          final body = Surface.flush(
            level: SurfaceLevel.surface,
            bordered: false,
            radius: Radii.bar,
            child: Padding(
              padding: const EdgeInsets.symmetric(vertical: Space.s12),
              child: Column(
                mainAxisSize: bounded ? MainAxisSize.max : MainAxisSize.min,
                children: [
                  for (var i = 0; i < items.length; i++) ...[
                    if (i > 0) const SizedBox(height: Space.s8),
                    _RailButton(items[i]),
                  ],
                  if (bounded)
                    const Spacer()
                  else if (footer.isNotEmpty)
                    const SizedBox(height: Space.s16),
                  for (var i = 0; i < footer.length; i++) ...[
                    if (i > 0) const SizedBox(height: Space.s8),
                    _RailButton(footer[i]),
                  ],
                ],
              ),
            ),
          );
          if (bounded) {
            return Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Expanded(child: body),
                const Hairline.vertical(),
              ],
            );
          }
          return IntrinsicHeight(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Expanded(child: body),
                const Hairline.vertical(),
              ],
            ),
          );
        },
      ),
    );
  }
}

class _RailButton extends StatelessWidget {
  const _RailButton(this.item);

  final RailItem item;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final count = item.count;
    final showBadge = count != null && count > 0;
    return SizedBox(
      width: double.infinity,
      child: Stack(
        alignment: Alignment.center,
        children: [
          if (item.active)
            Positioned(
              left: 0,
              child: Container(
                width: Space.s2,
                height: Space.s16,
                decoration: BoxDecoration(
                  color: e.accent,
                  borderRadius: BorderRadius.circular(Radii.bar),
                ),
              ),
            ),
          Tip(
            message: item.tooltip,
            child: Press(
              onTap: item.onTap,
              selected: item.active,
              radius: Radii.control,
              semanticLabel: item.tooltip,
              builder: (context, state) {
                return Stack(
                  clipBehavior: Clip.none,
                  children: [
                    Container(
                      width: Space.s32,
                      height: Space.s32,
                      decoration: BoxDecoration(
                        color: item.active
                            ? e.selected
                            : (state.hovered ? e.hover : null),
                        borderRadius: BorderRadius.circular(Radii.control),
                      ),
                      alignment: Alignment.center,
                      child: Icon(
                        item.icon,
                        size: Sizes.iconNav,
                        color: item.active
                            ? e.accent
                            : (state.hovered ? e.fg : e.muted),
                      ),
                    ),
                    if (showBadge)
                      Positioned(
                        top: -Space.s4,
                        right: -Space.s4,
                        child: DecoratedBox(
                          decoration: BoxDecoration(
                            color: item.countTone.color(e),
                            borderRadius: BorderRadius.circular(Radii.full),
                          ),
                          child: Padding(
                            padding: const EdgeInsets.symmetric(
                              horizontal: Space.s4,
                            ),
                            child: Text(
                              '$count',
                              style: e.monoSmall.tint(e.onAccent),
                            ),
                          ),
                        ),
                      ),
                  ],
                );
              },
            ),
          ),
        ],
      ),
    );
  }
}
