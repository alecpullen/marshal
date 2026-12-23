import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';

/// One tab: its name and, optionally, a count beside it.
///
/// A tab that is not yet built is [enabled] `false`: it is drawn muted, its
/// tap does nothing, and its [tip] says why, so a view that is coming is not
/// offered as a view that works.
@immutable
class TabItem {
  const TabItem(this.label, {this.count, this.enabled = true, this.tip});

  final String label;
  final int? count;
  final bool enabled;

  /// What an unavailable tab says when it is tapped, or on hover.
  final String? tip;
}

/// Underlined text tabs (design-system.md §5): views of one object, never
/// navigation between objects. The current tab is underlined in `accent`.
///
/// Tabs that do not fit wrap onto another line rather than scroll sideways
/// (§4: nothing scrolls sideways).
class Tabs extends StatelessWidget {
  const Tabs({
    super.key,
    required this.tabs,
    required this.index,
    required this.onChanged,
    this.spread = false,
  });

  /// Spaces the tabs across the whole width, closer at least than usual, so a
  /// phone's five stay on one row.
  final bool spread;

  final List<TabItem> tabs;
  final int index;
  final ValueChanged<int> onChanged;

  /// The underline's thickness.
  static const double underline = Space.s2;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Wrap(
      spacing: spread ? Space.s8 : Space.s16,
      alignment: spread ? WrapAlignment.spaceBetween : WrapAlignment.start,
      children: [
        for (var i = 0; i < tabs.length; i++)
          if (!tabs[i].enabled)
            Tip(
              message: tabs[i].tip ?? '${tabs[i].label} is not built yet',
              onTapOwned: false,
              child: Container(
                padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s6),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(tabs[i].label, style: e.body.tint(e.faint)),
                    if (tabs[i].count != null) ...[
                      const SizedBox(width: Space.s6),
                      Text(
                        '${tabs[i].count}',
                        style: e.monoSmall.tint(e.faint),
                      ),
                    ],
                  ],
                ),
              ),
            )
          else
            Press(
              onTap: () => onChanged(i),
              selected: i == index,
              radius: Radii.bar,
              builder: (context, state) {
                final current = i == index;
                final count = tabs[i].count;
                return Container(
                  padding: const EdgeInsets.only(
                    top: Space.s8,
                    bottom: Space.s6,
                  ),
                  decoration: BoxDecoration(
                    border: Border(
                      bottom: BorderSide(
                        color: current ? e.accent : e.none,
                        width: underline,
                      ),
                    ),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        tabs[i].label,
                        style: current
                            ? e.bodyStrong
                            : e.body.tint(state.hovered ? e.fg : e.muted),
                      ),
                      if (count != null) ...[
                        const SizedBox(width: Space.s6),
                        Text('$count', style: e.monoSmall.tint(e.muted)),
                      ],
                    ],
                  ),
                );
              },
            ),
      ],
    );
  }
}
