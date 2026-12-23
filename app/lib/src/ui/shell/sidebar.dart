import '../../model/fleet_store.dart' show HostView;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/thread_ref.dart' as model;
import '../kit/kit.dart';
import '../kit/press.dart';
import '../settings/settings_place.dart';

/// The Studio's navigation (design-system.md §5, Navigation): one [NavPanel],
/// slim or expanded. Every fixed place is an item of it, once, with its icon
/// and its label; expanded, the workspace name, the projects with their threads
/// and the foot's *Open Fleet in TUI* follow them. In Settings the items are
/// its sections under a Back row (F7 decision 7), drawn by the same panel at
/// the same width, padding, row height and selection.
///
/// It draws the model it is given and never fetches (F2 decision 3): the same
/// [NavModel] makes the same sidebar in a test as on screen.
class Sidebar extends StatefulWidget {
  const Sidebar({
    super.key,
    required this.nav,
    required this.hosts,
    required this.place,
    required this.onSelect,
    this.host,
    this.onHost,
    this.onAddProject,
    this.onOpenFleetInTui,
    this.onLeaveSettings,
    this.now,
    this.expanded = true,
    this.onToggle,
    this.docked = true,
    this.projectsOnly = false,
    this.onNew,
    this.stateMessage,
  });

  /// What the fleet's state says, over *Chats*' projects (§7).
  final Widget? stateMessage;

  /// Starts new work, from the phone's *Chats* title row.
  final VoidCallback? onNew;

  final NavModel nav;
  final List<HostView> hosts;
  final Place place;

  /// Opens a place: a thread, a project, or one of the fixed places.
  final void Function(Place place) onSelect;

  /// The host whose work the tree shows, or null for every host.
  final String? host;
  final void Function(String? host)? onHost;

  /// Adds a project — blank, cloned or a folder already on a host
  /// (new-project.md): the plus beside *Projects*. Null leaves the control
  /// out, so a Studio that wires no bridge offers no sheet.
  final VoidCallback? onAddProject;

  /// Copies the fleet command for the selected host.
  final VoidCallback? onOpenFleetInTui;

  /// Leaves Settings for the place it was opened from: the Back row above the
  /// sections while Settings is open (F7 decision 7).
  final VoidCallback? onLeaveSettings;

  /// What a host's age is measured against.
  final DateTime? now;

  /// Drawn with labels, the workspace name and tree; false draws the slim,
  /// icons-only panel.
  final bool expanded;

  /// Collapses or expands the panel. Null leaves the toggle out: the narrow
  /// layout's panel is opened and closed by the app bar.
  final VoidCallback? onToggle;

  /// Takes the panel's own width. False fills the parent, which is the narrow
  /// layout's panel.
  final bool docked;

  /// Draws the projects and their threads as a page of their own, with no
  /// places and no hosts: the phone's *Chats* tab.
  final bool projectsOnly;

  @override
  State<Sidebar> createState() => _SidebarState();
}

class _SidebarState extends State<Sidebar> {
  /// The projects whose threads are hidden. A project starts open: its work
  /// is what the sidebar is for.
  final _closed = <String>{};

  /// The projects whose earlier threads are shown. A project's earlier work
  /// starts closed: it is there to be found, not to be read.
  final _openEarlier = <String>{};

  @override
  Widget build(BuildContext context) {
    if (widget.place.kind == PlaceKind.settings) return _settings();
    final fixed = widget.nav.fixed;
    final tree = _tree();

    if (widget.projectsOnly) {
      return PageBody(
        title: 'Chats',
        large: MediaQuery.sizeOf(context).width < Layout.narrow,
        titleActions: [
          if (widget.onAddProject != null)
            TitleButton(
              Glyphs.folder,
              tooltip: 'Add a project',
              onTap: widget.onAddProject,
            ),
          if (widget.onNew != null)
            TitleButton(
              Glyphs.plus,
              tooltip: 'New',
              primary: true,
              onTap: widget.onNew,
            ),
        ],
        children: [
          if (widget.stateMessage case final message?) ...[
            message,
            const SizedBox(height: Space.s16),
          ],
          if (tree.isEmpty && widget.stateMessage == null)
            StateMessage.empty(
              message:
                  'No projects yet: a project appears here once a daemon '
                  'reports one.',
              action: widget.onAddProject == null
                  ? null
                  : StateAction('Add a project', onTap: widget.onAddProject!),
            ),
          for (final project in tree) ..._project(project),
        ],
      );
    }

    return NavPanel(
      expanded: widget.expanded,
      onToggle: widget.onToggle,
      docked: widget.docked,
      lead: widget.expanded ? _lead() : null,
      items: [
        for (final place
            in widget.expanded ? fixed.take(navAboveProjects) : fixed)
          _item(place),
      ],
      body: !widget.expanded
          ? const []
          : [
              Padding(
                // The label is inset as a row's content is; the plus ends at
                // the edge the search's plus does.
                padding: const EdgeInsets.fromLTRB(
                  Space.s4,
                  Space.s6,
                  0,
                  Space.s4,
                ),
                child: Row(
                  children: [
                    const Expanded(child: Label('Projects')),
                    if (widget.onAddProject != null)
                      IconBtn(
                        Glyphs.plus,
                        tooltip: 'Add a project',
                        onTap: widget.onAddProject,
                      ),
                  ],
                ),
              ),
              for (final project in tree) ..._project(project),
            ],
      foot: widget.expanded ? _foot(fixed) : null,
      footer: [
        if (widget.onOpenFleetInTui case final open?)
          NavPanelItem(
            icon: Glyphs.chevron_right_square,
            label: 'Open Fleet in TUI',
            onTap: open,
          ),
      ],
    );
  }

  /// The workspace name at the top of the labelled sidebar (Studio redesign
  /// D5). The search field below it comes with R7, which wires `⌘K`; the top
  /// bar carries the search until then.
  Widget _lead() {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s8, 0, Space.s8, Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s4,
              Space.s2,
              Space.s4,
              Space.s8,
            ),
            child: Text('Marshal', style: e.bodyStrong),
          ),
        ],
      ),
    );
  }

  /// The foot of the labelled sidebar (Studio redesign D5): Settings,
  /// Automations and Library in `small` `muted`, above the *Hosts* label and
  /// one row per host with its reachability.
  Widget _foot(List<NavPlace> fixed) {
    final now = widget.now ?? DateTime.now();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final place in fixed.skip(navAboveProjects)) _footPlace(place),
        const SizedBox(height: Space.s8),
        const Padding(
          padding: EdgeInsets.fromLTRB(
            Space.s12,
            Space.s4,
            Space.s12,
            Space.s4,
          ),
          child: Label('Hosts'),
        ),
        for (final host in widget.hosts) _hostRow(host, now),
      ],
    );
  }

  /// One of the foot's places: a small muted row, still opening the place it
  /// names.
  Widget _footPlace(NavPlace place) {
    final e = Ember.of(context);
    return Press(
      onTap: () => _open(Place(place.kind)),
      selected: place.active,
      builder: (context, state) => SizedBox(
        height: Sizes.row,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s4),
          child: Row(
            children: [
              Icon(
                _icon(place.kind),
                size: Sizes.iconInline,
                color: place.active ? e.accent : e.muted,
              ),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  place.label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(place.active ? e.fg : e.muted),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// One host at the foot (Studio redesign D5): its reachability dot, its
  /// name, and the reachability in words — muted when it is answering and
  /// `err` when it is not.
  Widget _hostRow(HostView host, DateTime now) {
    final e = Ember.of(context);
    final status = switch (host.reach.name) {
      'live' => Status.ready,
      'unreachable' || 'unauthorized' => Status.failed,
      _ => Status.idle,
    };
    final onHost = widget.onHost;
    final words = host.reachWords(now);
    return Press(
      onTap: onHost == null
          ? null
          : () => onHost(host.name == widget.host ? null : host.name),
      builder: (context, state) => SizedBox(
        height: Sizes.row,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s4),
          child: Row(
            children: [
              Dot(status, tooltip: words),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  host.name,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.body.tint(host.live ? e.fg : e.muted),
                ),
              ),
              const SizedBox(width: Space.s8),
              Flexible(
                child: Text(
                  words,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.caption.tint(host.live ? e.muted : e.err),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// The settings panel (F7 decision 7): the way back, the place's name, then
  /// the sections in the design's order, drawn by the same [NavPanel] as the
  /// app's places. A section is a place, so its row opens one through [_open]
  /// as every other row does — the shell's guard is asked with it, and the
  /// address follows.
  Widget _settings() {
    final open = sectionIndex(widget.place);
    return NavPanel(
      expanded: widget.expanded,
      onToggle: widget.onToggle,
      docked: widget.docked,
      back: widget.onLeaveSettings == null
          ? null
          : NavPanelItem(
              icon: Glyphs.chevron_left,
              label: 'Back',
              onTap: widget.onLeaveSettings!,
            ),
      heading: 'Settings',
      items: [
        for (final (index, kind) in SettingsSectionKind.values.indexed)
          NavPanelItem(
            icon: _sectionIcon(kind),
            label: kind.label,
            active: index == open,
            onTap: () => _open(
              Place(PlaceKind.settings, section: settingsSections[index]),
            ),
          ),
      ],
    );
  }

  /// The projects the tree shows: every project, or the chosen host's.
  List<NavProject> _tree() {
    final host = widget.host;
    if (host == null) return widget.nav.projects;
    return [
      for (final project in widget.nav.projects)
        if (project.current.any((thread) => thread.host == host) ||
            project.earlierThreads.any((thread) => thread.host == host))
          NavProject(
            id: project.id,
            name: project.name,
            current: [
              for (final thread in project.current)
                if (thread.host == host) thread,
            ],
            earlierThreads: [
              for (final thread in project.earlierThreads)
                if (thread.host == host) thread,
            ],
            active: project.active,
          ),
    ];
  }

  List<Widget> _project(NavProject project) {
    final open = !_closed.contains(project.id);
    final earlier = project.earlier > 0;
    final earlierOpen =
        _openEarlier.contains(project.id) ||
        project.earlierThreads.any(_isOpen);
    return [
      NavRow(
        label: project.name,
        selected: project.active,
        expanded: open,
        onToggle: () => setState(() {
          open ? _closed.add(project.id) : _closed.remove(project.id);
        }),
        onTap: () => _open(Place(PlaceKind.project, id: project.id)),
      ),
      if (open) ...[
        for (final thread in project.current)
          Padding(
            padding: const EdgeInsets.only(left: Space.s16),
            child: _threadRow(thread),
          ),
        if (earlier) ...[
          NavRow(
            label: 'Earlier',
            count: project.earlier,
            indent: true,
            expanded: earlierOpen,
            onToggle: () => _toggleEarlier(project.id),
            onTap: () => _toggleEarlier(project.id),
          ),
          if (earlierOpen)
            for (final thread in project.earlierThreads)
              Padding(
                padding: const EdgeInsets.only(left: Space.s32),
                child: _threadRow(thread),
              ),
        ],
      ],
    ];
  }

  /// One of a project's threads as the tree draws it: a thread opens itself.
  Widget _threadRow(model.ThreadRef thread) => ThreadRow(
    status: _status(thread.status),
    title: thread.title,
    kind: _kind(thread.kind),
    selected: _isOpen(thread),
    onTap: () =>
        _open(Place(PlaceKind.thread, host: thread.host, id: thread.id)),
  );

  /// Opens and closes a project's earlier threads. A group holding the open
  /// thread is drawn open whatever this set says: the row being read is
  /// always visible.
  void _toggleEarlier(String id) => setState(() {
    _openEarlier.contains(id) ? _openEarlier.remove(id) : _openEarlier.add(id);
  });

  bool _isOpen(model.ThreadRef thread) =>
      widget.place.kind == PlaceKind.thread &&
      widget.place.id == thread.id &&
      widget.place.host == thread.host;

  /// A fixed place as the panel's item: one icon and one label in both states,
  /// and the count the Needs you and Pull requests places carry.
  NavPanelItem _item(NavPlace row) => NavPanelItem(
    icon: _icon(row.kind),
    label: row.label,
    count: row.count,
    countTone: row.kind == PlaceKind.pulls ? Status.ready : Status.needsYou,
    active: row.active,
    onTap: () => _open(Place(row.kind)),
  );

  /// Opens [place]: what a row names is now what is open.
  void _open(Place place) => widget.onSelect(place);

  /// The mark each fixed place carries (§6: a kind is an icon and a tooltip,
  /// and a place is its icon here).
  static IconData _icon(PlaceKind kind) => switch (kind) {
    PlaceKind.floor => Glyphs.square_grid_2x2,
    PlaceKind.now => Glyphs.clock,
    PlaceKind.marshal => Glyphs.chat_bubble_2,
    PlaceKind.overview => Glyphs.gauge,
    PlaceKind.inbox => Glyphs.tray,
    PlaceKind.pulls => Glyphs.arrow_merge,
    PlaceKind.automations => Glyphs.bolt,
    PlaceKind.library => Glyphs.book,
    PlaceKind.settings => Glyphs.gear,
    // A plan run is reached by a link rather than by a fixed row, so this mark
    // is what such a row would carry if one were drawn (plan 3.1).
    PlaceKind.run => Glyphs.gauge,
    PlaceKind.project => Glyphs.folder,
    PlaceKind.thread => Glyphs.chat_bubble,
    PlaceKind.chats => Glyphs.chat_bubble,
    PlaceKind.more => Glyphs.ellipsis,
  };

  /// The mark each of Settings' sections carries.
  static IconData _sectionIcon(SettingsSectionKind kind) => switch (kind) {
    SettingsSectionKind.hosts => Glyphs.desktopcomputer,
    SettingsSectionKind.environments => Glyphs.cube,
    SettingsSectionKind.connections => Glyphs.link,
    SettingsSectionKind.models => Glyphs.sparkles,
    SettingsSectionKind.agents => Glyphs.person_2,
    SettingsSectionKind.secrets => Glyphs.lock,
    SettingsSectionKind.network => Glyphs.globe,
    SettingsSectionKind.usage => Glyphs.chart_bar,
    SettingsSectionKind.notifications => Glyphs.bell,
    SettingsSectionKind.access => Glyphs.shield,
    SettingsSectionKind.factory => Glyphs.hammer,
    SettingsSectionKind.audit => Glyphs.time,
    SettingsSectionKind.general => Glyphs.slider_horizontal_3,
  };

  static Status _status(model.ThreadStatus status) => switch (status) {
    model.ThreadStatus.needsYou => Status.needsYou,
    model.ThreadStatus.running => Status.running,
    model.ThreadStatus.ready => Status.ready,
    model.ThreadStatus.failed => Status.failed,
    model.ThreadStatus.idle => Status.idle,
  };

  static ThreadKind _kind(model.ThreadKind kind) => switch (kind) {
    model.ThreadKind.agent => ThreadKind.agent,
    model.ThreadKind.workItem => ThreadKind.workItem,
    model.ThreadKind.planRun => ThreadKind.planRun,
    model.ThreadKind.session => ThreadKind.session,
  };
}
