import '../../model/fleet_store.dart' show HostView;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../kit/kit.dart';
import 'sidebar.dart';

/// The wide layout: the one bar across the whole window (design-system.md
/// §10), and under it the one navigation panel, slim or expanded, beside the
/// page. The panel changes in place; there is no second column.
class ShellDesktop extends StatelessWidget {
  const ShellDesktop({
    super.key,
    required this.panel,
    required this.bar,
    required this.sidebar,
    required this.content,
  });

  final bool panel;
  final Widget bar;
  final Widget sidebar;
  final Widget content;

  @override
  Widget build(BuildContext context) {
    // The keyboard goes through the bar, then the navigation, then the page.
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        FocusTraversalGroup(child: bar),
        Expanded(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              FocusTraversalGroup(child: sidebar),
              Expanded(
                child: LayoutBuilder(
                  builder: (context, constraints) {
                    final media = MediaQuery.of(context);
                    // Docking the expanded panel can make the page narrow
                    // enough to need compact controls and a sheet inspector.
                    return MediaQuery(
                      data: media.copyWith(
                        size: Size(
                          panel ? constraints.maxWidth : media.size.width,
                          constraints.maxHeight,
                        ),
                      ),
                      child: FocusTraversalGroup(child: content),
                    );
                  },
                ),
              ),
            ],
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
    required this.onHost,
    required this.onOpenFleetInTui,
    this.host,
    this.onAddProject,
    this.onLeaveSettings,
    this.now,
    this.projectFilter,
    this.onProjectFilter,
    this.onOpenProjectPage,
    this.lanes = const {},
    this.onWarm,
  });

  /// Reads a conversation's transcript ahead of its page (spec F5). Null reads
  /// none.
  final Future<void> Function(String host, String sessionId)? onWarm;

  final String? projectFilter;
  final void Function(String project)? onProjectFilter;
  final void Function(Place place)? onOpenProjectPage;
  final Map<String, String> lanes;

  final NavModel nav;
  final List<HostView> hosts;
  final Place place;
  final void Function(Place place) onSelect;
  final bool expanded;
  final void Function(String? host) onHost;
  final VoidCallback onOpenFleetInTui;
  final String? host;
  final VoidCallback? onAddProject;
  final VoidCallback? onLeaveSettings;
  final DateTime? now;

  @override
  Widget build(BuildContext context) => Sidebar(
    nav: nav,
    hosts: hosts,
    place: place,
    host: host,
    onHost: onHost,
    onSelect: onSelect,
    onAddProject: onAddProject,
    onOpenFleetInTui: onOpenFleetInTui,
    // Settings' Back row is a way out of a place like any other, so it asks
    // the one guard through [_leave] as the rows do (design-system.md §9).
    onLeaveSettings: onLeaveSettings,
    now: now,
    expanded: expanded,
    projectFilter: projectFilter,
    onProjectFilter: onProjectFilter,
    onOpenProjectPage: onOpenProjectPage,
    lanes: lanes,
    onWarm: onWarm,
  );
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
