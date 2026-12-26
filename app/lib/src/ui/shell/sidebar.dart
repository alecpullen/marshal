import '../../model/fleet_store.dart' show HostView;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/thread_ref.dart' as model;
import '../kit/kit.dart';
import '../shared/new_menu.dart';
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
    this.docked = true,
    this.projectsOnly = false,
    this.onNew,
    this.onNewThread,
    this.stateMessage,
    this.projectFilter,
    this.onProjectFilter,
    this.onOpenProjectPage,
    this.lanes = const {},
    this.column = false,
    this.closed,
    this.openEarlier,
    this.onWarm,
  });

  /// Reads a conversation's transcript ahead of its page (spec F5). Null reads
  /// none.
  final Future<void> Function(String host, String sessionId)? onWarm;

  /// The project Now and Work show alone, by name, or null for every one.
  final String? projectFilter;

  /// What pressing a project's row does: filters Now and Work to it, and a
  /// second press clears it (studio-work-layout S3).
  final void Function(String project)? onProjectFilter;

  /// Opens a project's own page from its row's menu.
  final void Function(Place place)? onOpenProjectPage;

  /// Each host's lanes in use, "3/4". A host with none here says how
  /// reachable it is instead.
  final Map<String, String> lanes;

  /// Draws the Conversations list: every project's threads, as a column
  /// beside the open one (S5).
  final bool column;

  /// Which projects are folded, and which show their earlier threads, when
  /// the caller keeps them across the pages the column is drawn beside.
  final Set<String>? closed;
  final Set<String>? openEarlier;

  /// What the fleet's state says, over *Agents*' projects (§7).
  final Widget? stateMessage;

  /// Starts new work, from the phone's *Agents* title row.
  final VoidCallback? onNew;

  /// The New control's *New thread*, left out when null.
  final VoidCallback? onNewThread;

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

  /// Takes the panel's own width. False fills the parent, which is the narrow
  /// layout's panel.
  final bool docked;

  /// Draws the projects and their threads as a page of their own, with no
  /// places and no hosts: the phone's *Agents* tab.
  final bool projectsOnly;

  @override
  State<Sidebar> createState() => _SidebarState();
}

class _SidebarState extends State<Sidebar> {
  /// The projects whose threads are hidden. A project starts open: its work
  /// is what the list is for.
  late final _closed = widget.closed ?? <String>{};

  /// The projects whose earlier threads are shown. A project's earlier work
  /// starts closed: it is there to be found, not to be read.
  late final _openEarlier = widget.openEarlier ?? <String>{};

  /// What moves as threads and projects come and go.
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  Widget build(BuildContext context) {
    if (widget.place.kind == PlaceKind.settings) return _settings();
    final fixed = widget.nav.fixed;
    final tree = _tree();
    if (widget.column) return _column(tree);

    if (widget.projectsOnly) {
      return PageBody(
        title: 'Agents',
        large: MediaQuery.sizeOf(context).width < Layout.narrow,
        titleActions: [
          if (widget.onAddProject != null)
            TitleButton(
              Glyphs.folder,
              tooltip: 'Add a project',
              onTap: widget.onAddProject,
            ),
          // The shell's scope ends the row with New; alone, the page offers
          // what it was given.
          if (NewScope.maybeOf(context) == null &&
              (widget.onNew != null || widget.onNewThread != null))
            NewButton(
              phoneNewChoices(
                agentFirst: true,
                onThread: widget.onNewThread,
                onAgent: widget.onNew,
              ),
              large: true,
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
          ..._projects(tree),
        ],
      );
    }

    return NavPanel(
      expanded: widget.expanded,
      docked: widget.docked,
      items: [
        for (final place
            in widget.expanded ? fixed.take(navAboveProjects) : fixed)
          _item(place),
      ],
      body: !widget.expanded
          ? const []
          : [
              Padding(
                // The label is inset as a row's content is.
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
              for (final project in tree) _projectRow(project),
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

  /// One project (S3): its mark, its name and how many items it holds open.
  /// The row filters; the project's page and conversation are in its menu.
  Widget _projectRow(NavProject project) {
    final selected = widget.projectFilter == project.name || project.active;
    final conversation = Place(PlaceKind.project, id: project.id);
    final filter = widget.onProjectFilter;
    final openPage = widget.onOpenProjectPage;
    return NavRow(
      label: project.name,
      mark: project.running ? Status.running : Status.idle,
      count: project.openItems == 0 ? null : project.openItems,
      selected: selected,
      onTap: filter == null
          ? () => _open(conversation)
          : () => filter(project.name),
      menuTooltip: 'More actions for ${project.name}',
      menu: [
        if (openPage != null)
          MenuChoice(
            'Project page',
            'Its board and settings',
            onSelect: () => openPage(project.board),
          ),
        MenuChoice(
          'Agent',
          'Open this project’s last agent, or start one',
          onSelect: () => _open(conversation),
        ),
      ],
    );
  }

  /// The Conversations column (S5): every project with its threads.
  Widget _column(List<NavProject> tree) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      ListHeader(
        leading: const Label('Projects'),
        actions: [
          if (widget.onAddProject != null)
            IconBtn(
              Glyphs.folder,
              tooltip: 'Add a project',
              onTap: widget.onAddProject,
            ),
        ],
      ),
      Expanded(
        child: ListView(
          key: const PageStorageKey<String>('conversations'),
          padding: const EdgeInsets.fromLTRB(Space.s8, 0, Space.s8, Space.s16),
          children: [
            ?widget.stateMessage,
            if (tree.isEmpty && widget.stateMessage == null)
              StateMessage.empty(
                message:
                    'No projects yet: a project appears here once a daemon '
                    'reports one.',
                action: widget.onAddProject == null
                    ? null
                    : StateAction('Add a project', onTap: widget.onAddProject!),
              ),
            ..._projects(tree),
          ],
        ),
      ),
    ],
  );

  /// The foot of the labelled sidebar: one row per host (S4), then
  /// Automations and Settings.
  Widget _foot(List<NavPlace> fixed) {
    final now = widget.now ?? DateTime.now();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Padding(
          padding: EdgeInsets.fromLTRB(Space.s4, Space.s4, Space.s4, Space.s4),
          child: Label('Hosts'),
        ),
        for (final host in widget.hosts) _hostRow(host, now),
        const SizedBox(height: Space.s8),
        for (final place in fixed.skip(navAboveProjects))
          NavRow(
            label: place.label,
            icon: _icon(place.kind),
            selected: place.active,
            onTap: () => _open(Place(place.kind)),
          ),
      ],
    );
  }

  /// One host at the foot (S4): its dot, its name, and its lanes in use —
  /// or, when that is not known, its reachability in words.
  Widget _hostRow(HostView host, DateTime now) {
    final e = Ember.of(context);
    final status = switch (host.reach.name) {
      'live' => Status.ready,
      'unreachable' || 'unauthorized' => Status.failed,
      _ => Status.idle,
    };
    final down = status == Status.failed;
    final onHost = widget.onHost;
    final words = host.reachWords(now);
    final lanes = host.live ? widget.lanes[host.name] : null;
    final selected = widget.host == host.name;
    return Press(
      onTap: onHost == null ? null : () => onHost(selected ? null : host.name),
      selected: selected,
      builder: (context, state) => SizedBox(
        height: Sizes.row,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s4),
          child: Row(
            children: [
              SizedBox(
                width: Sizes.control,
                child: Center(child: Dot(status, tooltip: words)),
              ),
              const SizedBox(width: Space.s4),
              Expanded(
                child: Text(
                  host.name,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: (selected ? e.bodyStrong : e.body).tint(
                    down ? e.err : (host.live ? e.fg : e.muted),
                  ),
                ),
              ),
              const SizedBox(width: Space.s8),
              // The name gives way first: a count or a duration cut short
              // says nothing.
              ConstrainedBox(
                constraints: const BoxConstraints(
                  maxWidth: Layout.sidebarLabelled / 2,
                ),
                child: Text(
                  lanes ?? words,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: lanes != null
                      ? e.monoSmall.tint(e.muted)
                      : e.caption.tint(down ? e.err : e.muted),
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
            openItems: project.openItems,
            running: project.running,
          ),
    ];
  }

  /// The tree of projects and their threads, as the column and the phone's
  /// page draw it.
  List<Widget> _projects(List<NavProject> tree) => _changes.draw(
    context,
    [for (final project in tree) _project(project)],
    scope: widget.host,
    still: widget.stateMessage != null,
    lazy: true,
  );

  MotionGroup _project(NavProject project) {
    final open = !_closed.contains(project.id);
    final earlierOpen =
        _openEarlier.contains(project.id) ||
        project.earlierThreads.any(_isOpen);
    MotionRow thread(model.ThreadRef thread, double indent) => MotionRow(
      (thread.host, thread.id),
      Padding(
        padding: EdgeInsets.only(left: indent),
        child: _threadRow(thread),
      ),
    );
    return MotionGroup(
      project.id,
      open: open,
      heading: NavRow(
        label: project.name,
        selected: project.active,
        expanded: open,
        onToggle: () => setState(() {
          open ? _closed.add(project.id) : _closed.remove(project.id);
        }),
        onTap: () => _open(Place(PlaceKind.project, id: project.id)),
      ),
      items: [
        if (widget.column &&
            widget.place.kind == PlaceKind.project &&
            widget.place.conversation &&
            widget.place.id == project.id)
          const MotionRow(
            'new-agent',
            Padding(
              padding: EdgeInsets.only(left: Space.s16),
              child: TalkRow(
                title: 'New agent',
                line: 'Not started',
                selected: true,
              ),
            ),
          ),
        for (final each in project.current) thread(each, Space.s16),
        if (project.earlier > 0)
          MotionGroup(
            'earlier',
            open: earlierOpen,
            heading: NavRow(
              label: 'Earlier',
              count: project.earlier,
              indent: true,
              expanded: earlierOpen,
              onToggle: () => _toggleEarlier(project.id),
              onTap: () => _toggleEarlier(project.id),
            ),
            items: [
              for (final each in project.earlierThreads)
                thread(each, Space.s32),
            ],
          ),
      ],
    );
  }

  /// One of a project's threads as the tree draws it: a thread opens itself.
  Widget _threadRow(model.ThreadRef thread) => ThreadRow(
    status: _status(thread.status),
    title: thread.title,
    kind: _kind(thread.kind),
    selected: _isOpen(thread),
    onIntent: widget.onWarm == null
        ? null
        : () => widget.onWarm!(thread.host, thread.id),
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
    icon: row.kind == PlaceKind.marshal ? null : _icon(row.kind),
    draw: row.kind == PlaceKind.marshal ? MarshalIcon.draw : null,
    label: row.label,
    count: row.count,
    note: row.note,
    countTone: switch (row.kind) {
      PlaceKind.pulls => Status.ready,
      // Work's count is how many it holds, not something that waits.
      PlaceKind.floor => null,
      _ => Status.needsYou,
    },
    active: row.active,
    onTap: () => _open(Place(row.kind)),
  );

  /// Opens [place]: what a row names is now what is open.
  void _open(Place place) => widget.onSelect(place);

  /// The mark each fixed place carries (§6: a kind is an icon and a tooltip,
  /// and a place is its icon here).
  static IconData _icon(PlaceKind kind) => switch (kind) {
    PlaceKind.floor => Glyphs.text_justifyleft,
    PlaceKind.now => Glyphs.clock,
    // The sidebar draws Marshal's own M (see [_item]); this is for a row
    // that asks for an icon.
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
    SettingsSectionKind.inference => Glyphs.gauge,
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
