import '../../model/fleet_store.dart' show HostView;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../kit/kit.dart';
import 'sidebar.dart';

/// The wide layout: the one navigation panel, slim or expanded, beside the
/// page. The toggle changes the panel in place; there is no second column.
class ShellDesktop extends StatelessWidget {
  const ShellDesktop({
    super.key,
    required this.panel,
    required this.sidebar,
    required this.content,
  });

  final bool panel;
  final Widget sidebar;
  final Widget content;

  @override
  Widget build(BuildContext context) {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        sidebar,
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final media = MediaQuery.of(context);
              // Docking the expanded panel can make the page narrow enough to
              // need compact controls and a sheet inspector.
              return MediaQuery(
                data: panel
                    ? media.copyWith(
                        size: Size(constraints.maxWidth, media.size.height),
                      )
                    : media,
                child: content,
              );
            },
          ),
        ),
      ],
    );
  }
}

/// The navigation panel, expanded or slim, and its callback for a place.
class ShellSidebar extends StatelessWidget {
  const ShellSidebar({
    super.key,
    required this.nav,
    required this.hosts,
    required this.place,
    required this.onSelect,
    required this.expanded,
    required this.docked,
    required this.onHost,
    required this.onOpenFleetInTui,
    this.host,
    this.onAddProject,
    this.onNew,
    this.onLeaveSettings,
    this.now,
    this.onToggle,
    this.searchFocus,
  });

  final NavModel nav;
  final List<HostView> hosts;
  final Place place;
  final void Function(Place place) onSelect;
  final bool expanded;
  final bool docked;
  final void Function(String? host) onHost;
  final VoidCallback onOpenFleetInTui;
  final String? host;
  final VoidCallback? onAddProject;
  final VoidCallback? onNew;
  final VoidCallback? onLeaveSettings;
  final DateTime? now;
  final VoidCallback? onToggle;
  final FocusNode? searchFocus;

  @override
  Widget build(BuildContext context) => Sidebar(
    nav: nav,
    hosts: hosts,
    place: place,
    host: host,
    onHost: onHost,
    onSelect: onSelect,
    onAddProject: onAddProject,
    onNew: onNew,
    onOpenFleetInTui: onOpenFleetInTui,
    // Settings' Back row is a way out of a place like any other, so it asks
    // the one guard through [_leave] as the rows do (design-system.md §9).
    onLeaveSettings: onLeaveSettings,
    now: now,
    expanded: expanded,
    docked: docked,
    onToggle: onToggle,
    searchFocus: searchFocus,
  );
}

/// The bar the narrow layout needs: the way into the navigation, the place
/// it is showing, and Needs you one tap away.
class ShellAppBar extends StatelessWidget {
  const ShellAppBar({
    super.key,
    required this.panel,
    required this.panelTooltip,
    required this.onTogglePanel,
    required this.title,
    required this.onNew,
    required this.onNeedsYou,
  });

  final bool panel;
  final String panelTooltip;
  final VoidCallback onTogglePanel;
  final String title;
  final VoidCallback? onNew;
  final VoidCallback onNeedsYou;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      children: [
        SizedBox(
          height: Sizes.touch,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: Space.s8),
            child: Row(
              children: [
                IconBtn(
                  panel ? Glyphs.xmark : Glyphs.sidebar_left,
                  tooltip: panelTooltip,
                  onTap: onTogglePanel,
                ),
                const SizedBox(width: Space.s6),
                Expanded(
                  child: Text(
                    title,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.bodyStrong,
                  ),
                ),
                if (onNew != null) ...[
                  IconBtn(Glyphs.plus, tooltip: 'New', onTap: onNew),
                  const SizedBox(width: Space.s6),
                ],
                IconBtn(
                  Glyphs.tray,
                  tooltip: 'Needs you',
                  onTap: onNeedsYou,
                ),
              ],
            ),
          ),
        ),
        const Hairline(),
      ],
    );
  }
}

/// The line a link from the old Studio or a TUI handoff confirmation shows.
class ShellNoticeLine extends StatelessWidget {
  const ShellNoticeLine({
    super.key,
    required this.notice,
    required this.onDismiss,
  });

  final String notice;
  final VoidCallback? onDismiss;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final dismiss = onDismiss;
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s12,
        Layout.pageSide,
        Space.s12,
      ),
      child: Row(
        children: [
          Expanded(child: Text(notice, style: e.small.tint(e.muted))),
          if (dismiss != null) ...[
            const SizedBox(width: Space.s8),
            IconBtn(Glyphs.xmark, tooltip: 'Dismiss', onTap: dismiss),
          ],
        ],
      ),
    );
  }
}
