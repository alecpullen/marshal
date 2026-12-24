import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'brand_mark.dart';
import 'hairline.dart';
import 'motion.dart';
import 'press.dart';

/// One bottom tab: its label, its icon and, optionally, a count.
@immutable
class BottomTab {
  const BottomTab(this.label, IconData this.icon, {this.badge}) : draw = null;

  /// A tab whose mark the kit paints itself.
  const BottomTab.drawn(this.label, IconDraw this.draw, {this.badge})
    : icon = null;

  final String label;
  final IconData? icon;
  final IconDraw? draw;

  /// The count on the icon's top right.
  final int? badge;
}

/// The phone's bottom navigation (design-system.md §5, D15).
///
/// It is `surface`-filled with a [Hairline] on top and one equal slot per
/// tab: an icon (`Sizes.iconTab`) over a `caption` label. The current slot
/// is `accent` and the rest `muted`. A badge is a small `warn` pill with
/// the count at the icon's top right. Its height is `Sizes.touch` plus
/// `Space.s8`, plus the bottom safe-area inset.
class TabBarBottom extends StatelessWidget {
  const TabBarBottom({
    super.key,
    required this.tabs,
    required this.current,
    required this.onSelect,
  });

  final List<BottomTab> tabs;

  /// The index of the current tab.
  final int current;
  final ValueChanged<int> onSelect;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final inset = MediaQuery.paddingOf(context).bottom;
    return DecoratedBox(
      decoration: BoxDecoration(color: e.surface),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Hairline(),
          Padding(
            padding: EdgeInsets.only(bottom: inset),
            child: SizedBox(
              height: Sizes.touch + Space.s8,
              child: Row(
                children: [
                  for (final (i, tab) in tabs.indexed)
                    Expanded(
                      child: Press(
                        onTap: () => onSelect(i),
                        selected: i == current,
                        semanticLabel: tab.label,
                        builder: (context, state) {
                          // The colour follows the selection across the bar.
                          Widget inked(Widget Function(Color ink) build) =>
                              TweenAnimationBuilder<Color?>(
                                tween: ColorTween(
                                  end: i == current ? e.accent : e.muted,
                                ),
                                duration: Motion.of(context, Motion.fast),
                                curve: Motion.curve,
                                builder: (context, ink, _) => build(ink!),
                              );
                          return Column(
                            mainAxisAlignment: MainAxisAlignment.center,
                            children: [
                              Stack(
                                clipBehavior: Clip.none,
                                children: [
                                  inked(
                                    (ink) =>
                                        tab.draw?.call(Sizes.iconTab, ink) ??
                                        Icon(
                                          tab.icon,
                                          size: Sizes.iconTab,
                                          color: ink,
                                        ),
                                  ),
                                  if (tab.badge case final badge?)
                                    Positioned(
                                      top: -Space.s4,
                                      right: -Space.s8,
                                      child: FadeOnChange(
                                        on: badge,
                                        duration: Motion.base,
                                        child: _badge(e, badge),
                                      ),
                                    ),
                                ],
                              ),
                              const SizedBox(height: Space.s2),
                              Flexible(
                                child: inked(
                                  (ink) => Text(
                                    tab.label,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: e.caption.tint(ink),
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
            ),
          ),
        ],
      ),
    );
  }

  Widget _badge(Ember e, int count) => Container(
    padding: const EdgeInsets.symmetric(
      horizontal: Space.s4,
      vertical: Space.s2,
    ),
    decoration: BoxDecoration(
      color: e.warn,
      borderRadius: BorderRadius.circular(Radii.full),
    ),
    child: Text('$count', style: e.monoSmall.tint(e.onAccent)),
  );
}
