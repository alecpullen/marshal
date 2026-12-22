import 'package:flutter/services.dart' show LogicalKeyboardKey;

import '../../model/fleet_store.dart' show HostView;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/thread_ref.dart' as model;
import '../kit/kit.dart';
import '../kit/press.dart';
import '../settings/settings_place.dart';

/// The Studio's navigation (design-system.md §5, Navigation): one [NavPanel],
/// slim or expanded. Every fixed place is an item of it, once, with its icon
/// and its label; expanded, the host switcher, the search field, the projects
/// with their threads and the foot's *Open Fleet in TUI* follow them. In
/// Settings the items are its sections under a Back row (F7 decision 7), drawn
/// by the same panel at the same width, padding, row height and selection.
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
    this.onNew,
    this.onOpenFleetInTui,
    this.onLeaveSettings,
    this.now,
    this.expanded = true,
    this.onToggle,
    this.docked = true,
    this.searchFocus,
  });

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

  /// The place-level New (F9 B3): the plus beside the search field. Null leaves
  /// it out — there is no project to start work in.
  final VoidCallback? onNew;

  /// Copies the fleet command for the selected host.
  final VoidCallback? onOpenFleetInTui;

  /// Leaves Settings for the place it was opened from: the Back row above the
  /// sections while Settings is open (F7 decision 7).
  final VoidCallback? onLeaveSettings;

  /// What a host's age is measured against.
  final DateTime? now;

  /// Drawn with labels, the host switcher, search and tree; false draws the
  /// slim, icons-only panel.
  final bool expanded;

  /// Collapses or expands the panel. Null leaves the toggle out: the narrow
  /// layout's panel is opened and closed by the app bar.
  final VoidCallback? onToggle;

  /// Takes the panel's own width. False fills the parent, which is the narrow
  /// layout's panel.
  final bool docked;

  /// The node the search field's keyboard belongs to, when the shell holds one
  /// so `⌘K` can reach it from anywhere. Null leaves the field its own.
  final FocusNode? searchFocus;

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

  /// What is typed in the search field. While it holds something, the sidebar
  /// draws what the search finds in place of its tree.
  final _query = TextEditingController();

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (widget.place.kind == PlaceKind.settings) return _settings();
    final fixed = widget.nav.fixed;
    final tree = _tree();
    final found = _query.text.trim().isEmpty
        ? null
        : searchNav(fixed, tree, _query.text);

    return NavPanel(
      expanded: widget.expanded,
      onToggle: widget.onToggle,
      docked: widget.docked,
      lead: widget.expanded ? _lead(fixed, tree) : null,
      items: [
        for (final place
            in widget.expanded ? fixed.take(navAboveProjects) : fixed)
          _item(place),
      ],
      body: !widget.expanded
          ? const []
          : found != null
          ? _results(found)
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

  /// The workspace name and the search field with the plus beside it
  /// (Studio redesign D5).
  ///
  /// The search finds by title: what is typed narrows the tree to the places,
  /// threads and projects whose words it holds, and Enter opens the first of
  /// them. The plus beside it starts work, the way a page header's New does
  /// (F9 B3).
  Widget _lead(List<NavPlace> fixed, List<NavProject> tree) {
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
          Row(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              Expanded(
                child: Tip(
                  message: 'Find a thread, project or place (⌘K)',
                  child: CallbackShortcuts(
                    // Escape is the field's own: it empties the search and
                    // lets the keyboard go, so the tree's shortcuts work
                    // again.
                    bindings: {
                      const SingleActivator(LogicalKeyboardKey.escape): _escape,
                    },
                    child: Field.search(
                      controller: _query,
                      hint: 'Search threads and places',
                      focusNode: widget.searchFocus,
                      onChanged: (_) => setState(() {}),
                      onSubmitted: (text) =>
                          _openFirst(searchNav(fixed, tree, text)),
                    ),
                  ),
                ),
              ),
              if (widget.onNew != null) ...[
                const SizedBox(width: Space.s8),
                IconBtn(Glyphs.plus, tooltip: 'New', onTap: widget.onNew),
              ],
            ],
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

  /// What the search found, drawn in place of the tree: places, then threads,
  /// then projects, and a group with nothing in it is not drawn at all. The
  /// fixed places stay where they are above it, so a place found here is also
  /// the row it names.
  List<Widget> _results(NavSearch found) {
    if (found.isEmpty) {
      final e = Ember.of(context);
      return [
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s4),
          child: Text(
            'Nothing is called “${_query.text.trim()}”',
            style: e.small.tint(e.muted),
          ),
        ),
      ];
    }
    return [
      if (found.places.isNotEmpty) ...[
        const _GroupLabel('Places'),
        for (final place in found.places) _row(place),
      ],
      if (found.threads.isNotEmpty) ...[
        const _GroupLabel('Threads'),
        for (final thread in found.threads) _threadRow(thread),
      ],
      if (found.projects.isNotEmpty) ...[
        const _GroupLabel('Projects'),
        for (final project in found.projects) _projectRow(project),
      ],
    ];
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

  Widget _row(NavPlace row) => NavRow(
    label: row.label,
    icon: _icon(row.kind),
    count: row.count,
    selected: row.active,
    onTap: () => _open(Place(row.kind)),
  );

  /// A project the search found: its folder and its name, opening its page.
  Widget _projectRow(NavProject project) => NavRow(
    label: project.name,
    icon: Glyphs.folder,
    selected: project.active,
    onTap: () => _open(Place(PlaceKind.project, id: project.id)),
  );

  /// Opens [place], and clears the search: what was found is now what is open.
  void _open(Place place) {
    widget.onSelect(place);
    if (_query.text.isNotEmpty) _clear();
  }

  /// Enter: the first entry the search draws — a place, else a thread, else a
  /// project — opens, and the field goes back to empty.
  void _openFirst(NavSearch found) {
    if (found.places.isNotEmpty) {
      _open(Place(found.places.first.kind));
    } else if (found.threads.isNotEmpty) {
      final first = found.threads.first;
      _open(Place(PlaceKind.thread, host: first.host, id: first.id));
    } else if (found.projects.isNotEmpty) {
      _open(Place(PlaceKind.project, id: found.projects.first.id));
    } else {
      // Nothing was found to open: the field still empties, so the tree the
      // person was looking for is one keystroke away.
      _clear();
    }
  }

  /// Empties the field, so the sidebar draws its tree again.
  void _clear() {
    _query.clear();
    setState(() {});
  }

  /// Escape empties the search and lets go of the keyboard, so the tree's own
  /// shortcuts work again: the field is the only thing Escape is bound to.
  void _escape() {
    _clear();
    FocusScope.of(context).unfocus();
  }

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

/// The label above one group of search results, spaced as the tree's own
/// `Projects` label is.
class _GroupLabel extends StatelessWidget {
  const _GroupLabel(this.text);

  final String text;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(Space.s4, Space.s6, Space.s4, Space.s4),
    child: Label(text),
  );
}
