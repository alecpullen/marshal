import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'brand_mark.dart';
import 'hairline.dart';
import 'label.dart';
import 'motion.dart';
import 'nav_row.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One destination of a [NavPanel]: an icon, a label, an optional count.
///
/// Expanded, the panel draws it as a [NavRow]; collapsed, as its icon alone
/// with the label as its tooltip and the count as a badge. It is the same item
/// in both, so what is highlighted in one is highlighted in the other.
@immutable
class NavPanelItem {
  const NavPanelItem({
    this.icon,
    this.draw,
    required this.label,
    required this.onTap,
    this.active = false,
    this.count,
    this.countTone = Status.needsYou,
    this.note,
  }) : assert((icon == null) != (draw == null), 'an icon or a painted one');

  /// Words the expanded row says instead of its count, in the count's colour:
  /// "1 ready". The slim panel badges the count.
  final String? note;

  final IconData? icon;

  /// The mark the kit paints in place of [icon].
  final IconDraw? draw;

  /// What the row says, and what the icon's tooltip says when collapsed.
  final String label;

  final VoidCallback onTap;

  /// This item is where the person is.
  final bool active;

  /// What the item counts. Null, or zero, draws nothing.
  final int? count;

  /// The collapsed badge's status colour. Null counts without asking for
  /// attention: a plain number on the row, and no badge on the icon.
  final Status? countTone;
}

/// The Studio's one navigation panel (design-system.md §5, Navigation): slim
/// or expanded, never both at once.
///
/// **Collapsed** it is [Layout.rail] wide and holds the toggle and each item as
/// an icon. **Expanded** it is [Layout.sidebar] wide and holds the same toggle
/// and the same items as labelled rows, then [header] and [body] below them.
/// The icon of every item sits in the same place in both states, so the toggle
/// changes what is drawn around the icons and moves none of them.
///
/// The app's places and Settings' sections are both drawn by this component, so
/// they share a width, a padding, a row height, a type role and a selection
/// style. [back] is the row that leaves Settings; [heading] names a group of
/// items when expanded and is a hairline when collapsed.
///
/// With no [onToggle] the panel has no toggle of its own: the shell's bar
/// holds it. [docked] false
/// lets it fill its parent rather than take its own width.
class NavPanel extends StatelessWidget {
  const NavPanel({
    super.key,
    required this.items,
    this.expanded = true,
    this.onToggle,
    this.back,
    this.heading,
    this.header,
    this.lead,
    this.foot,
    this.body = const [],
    this.footer = const [],
    this.docked = true,
  });

  /// The destinations, in order.
  final List<NavPanelItem> items;

  /// Expanded draws labels, [header] and [body]; collapsed draws icons only.
  final bool expanded;

  /// Collapses or expands the panel. Null leaves the toggle out.
  final VoidCallback? onToggle;

  /// The row above [items] that leaves the place they belong to (Settings'
  /// Back).
  final NavPanelItem? back;

  /// The label above [items], when expanded.
  final String? heading;

  /// Drawn under [items] when expanded only: the host switcher and search.
  final Widget? header;

  /// Drawn above [items] when expanded only (Studio redesign D5): the
  /// workspace name and the search field.
  final Widget? lead;

  /// Pinned to the foot of the panel, above [footer] when expanded only:
  /// the foot places and the hosts (Studio redesign D5).
  final Widget? foot;

  /// Drawn under [header] when expanded only, in the panel's one scroll.
  final List<Widget> body;

  /// Pinned to the foot of the panel, below [body].
  final List<NavPanelItem> footer;

  /// Takes its own width ([Layout.rail] or [Layout.sidebar]) and a trailing
  /// hairline. False fills its parent, as the narrow layout's panel does.
  final bool docked;

  @override
  Widget build(BuildContext context) {
    final panel = Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (onToggle != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s8,
                Space.s8,
                Space.s8,
                Space.s2,
              ),
              child: Align(
                alignment: Alignment.centerLeft,
                child: _IconItem(
                  icon: Glyphs.sidebar_left,
                  tooltip: expanded
                      ? 'Collapse the navigation'
                      : 'Expand the navigation',
                  onTap: onToggle!,
                ),
              ),
            )
          else
            const SizedBox(height: Space.s8),
          Expanded(child: _scroll(context)),
        ],
      ),
    );
    if (!docked) return panel;
    return SizedBox(
      width: expanded ? Layout.sidebarLabelled : Layout.rail,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(child: panel),
          const Hairline.vertical(),
        ],
      ),
    );
  }

  /// The one scroll: the items, then the header and the body, with the footer
  /// at the foot of the panel — or under the last row when they are taller.
  Widget _scroll(BuildContext context) {
    final foot = footer;
    return CustomScrollView(
      slivers: [
        if (expanded && lead != null)
          SliverToBoxAdapter(
            child: Padding(
              padding: const EdgeInsets.only(top: Space.s8),
              child: lead,
            ),
          ),
        SliverPadding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s8),
          sliver: SliverList.list(
            children: [
              if (back != null) ...[_row(back!), _rule()],
              if (heading != null && expanded)
                Padding(
                  padding: const EdgeInsets.fromLTRB(
                    Space.s4,
                    Space.s6,
                    Space.s4,
                    Space.s4,
                  ),
                  child: Label(heading!),
                ),
              if (heading != null && !expanded && back == null) _rule(),
              for (final item in items) _row(item),
            ],
          ),
        ),
        if (expanded && header != null)
          SliverToBoxAdapter(
            child: Padding(
              padding: const EdgeInsets.only(top: Space.s8),
              child: header,
            ),
          ),
        if (expanded && body.isNotEmpty)
          SliverPadding(
            padding: const EdgeInsets.fromLTRB(Space.s8, 0, Space.s8, Space.s8),
            sliver: SliverList.list(children: body),
          ),
        SliverFillRemaining(
          hasScrollBody: false,
          child: Column(
            mainAxisAlignment: MainAxisAlignment.end,
            children: [
              if (expanded && this.foot != null)
                Padding(
                  padding: const EdgeInsets.all(Space.s8),
                  child: this.foot,
                ),
              if (foot.isNotEmpty) ...[
                const Hairline(),
                Padding(
                  padding: const EdgeInsets.all(Space.s8),
                  child: Column(
                    children: [for (final item in foot) _row(item)],
                  ),
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }

  Widget _rule() => const Padding(
    padding: EdgeInsets.symmetric(vertical: Space.s6),
    child: Hairline(),
  );

  /// One item in the panel's current state, with the gap under it.
  Widget _row(NavPanelItem item) => Padding(
    padding: const EdgeInsets.only(bottom: Space.s2),
    child: expanded
        ? NavRow(
            label: item.label,
            icon: item.icon,
            draw: item.draw,
            count: item.count != null && item.count! > 0 ? item.count : null,
            countTone: item.countTone,
            note: item.note,
            noteTone: item.countTone,
            selected: item.active,
            onTap: item.onTap,
          )
        : _IconItem(
            icon: item.icon,
            draw: item.draw,
            tooltip: item.label,
            onTap: item.onTap,
            active: item.active,
            count: item.count,
            countTone: item.countTone,
          ),
  );
}

/// The mark at the head of the navigation: it folds and unfolds the panel, and
/// shows that it does under the pointer. With no [onToggle] it is the mark.
class BrandToggle extends StatelessWidget {
  const BrandToggle({
    super.key,
    required this.brand,
    required this.expanded,
    required this.onToggle,
  });

  final String brand;
  final bool expanded;
  final VoidCallback? onToggle;

  @override
  Widget build(BuildContext context) => _IconItem(
    icon: Glyphs.sidebar_left,
    tooltip: onToggle == null
        ? brand
        : (expanded ? 'Collapse the navigation' : 'Expand the navigation'),
    onTap: onToggle ?? () {},
    mark: true,
  );
}

/// An item as its icon alone: the collapsed panel's row, and the toggle in
/// both states. As wide as [Layout.rail] leaves inside the panel's padding and
/// its hairline, so its icon sits where an expanded [NavRow]'s does.
class _IconItem extends StatelessWidget {
  const _IconItem({
    required this.icon,
    this.draw,
    required this.tooltip,
    required this.onTap,
    this.active = false,
    this.count,
    this.countTone = Status.needsYou,
    this.mark = false,
  });

  final IconData? icon;
  final IconDraw? draw;
  final String tooltip;
  final VoidCallback onTap;
  final bool active;
  final int? count;
  final Status? countTone;

  /// Draws Marshal's mark, and [icon] only under the pointer.
  final bool mark;

  Widget _icon(Color ink) =>
      draw?.call(Sizes.iconNav, ink) ??
      Icon(icon, size: Sizes.iconNav, color: ink);

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final count = this.count;
    final countTone = this.countTone;
    final showBadge = count != null && count > 0 && countTone != null;
    return Tip(
      message: tooltip,
      child: Press(
        onTap: onTap,
        selected: active,
        semanticLabel: tooltip,
        builder: (context, state) => Stack(
          clipBehavior: Clip.none,
          children: [
            AnimatedContainer(
              duration: Motion.of(context, Motion.fast),
              curve: Motion.curve,
              width: Layout.rail - 2 * Space.s8 - Sizes.border,
              height: Sizes.row,
              decoration: BoxDecoration(
                color: active ? e.selected : (state.hovered ? e.hover : null),
                borderRadius: BorderRadius.circular(Radii.control),
              ),
              alignment: Alignment.center,
              child: mark && !state.hovered && !state.focused
                  ? const BrandMark()
                  : _icon(active ? e.accent : (state.hovered ? e.fg : e.muted)),
            ),
            if (showBadge)
              Positioned(
                top: -Space.s2,
                right: -Space.s4,
                child: FadeOnChange(
                  on: count,
                  duration: Motion.base,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: countTone.color(e),
                      borderRadius: BorderRadius.circular(Radii.full),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: Space.s4),
                      child: Text(
                        '$count',
                        style: e.monoSmall.tint(e.onAccent),
                      ),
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
