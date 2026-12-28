import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_store.dart';
import 'fleet_store.dart';
import 'floor_model.dart' show FloorOrderSummary;
import 'place.dart';
import 'rack_model.dart' show RackSlot;
import 'thread_ref.dart';
import 'work_item_model.dart' show isHistoricalItem, threadOfItem;

/// The fixed places that sit above the projects in the sidebar; the rest of
/// [NavModel.fixed] sits below them (Now, Work, Conversations, Pull requests,
/// Marshal and Library above the projects; Automations and Settings at the
/// foot — studio-work-layout S1).
const navAboveProjects = 6;

/// How old an idle thread must be to count as earlier (F2 Decisions): an
/// agent that is idle and was last active more than a day ago.
const earlierAfter = Duration(days: 1);

/// One fixed place as the sidebar draws it.
@immutable
class NavPlace {
  const NavPlace({
    required this.kind,
    required this.label,
    this.count,
    this.note,
    this.active = false,
  });

  /// Words the row says in place of [count]: "1 ready".
  final String? note;

  final PlaceKind kind;
  final String label;

  /// What the row shows beside its label: the Needs you queue's length. Null
  /// when there is nothing to say — an empty queue, no pull request waiting —
  /// so the row draws no count at all.
  final int? count;

  /// This place is where the person is.
  final bool active;

  @override
  bool operator ==(Object other) =>
      other is NavPlace &&
      other.kind == kind &&
      other.label == label &&
      other.count == count &&
      other.note == note &&
      other.active == active;

  @override
  int get hashCode => Object.hash(kind, label, count, note, active);

  @override
  String toString() =>
      'NavPlace(${kind.name}, "$label"'
      '${count == null ? '' : ', $count'}'
      '${note == null ? '' : ', $note'}'
      '${active ? ', active' : ''})';
}

/// One project row: the project's name, its current threads, and the threads
/// that have gone quiet, drawn as its "Earlier" row.
@immutable
class NavProject {
  const NavProject({
    required this.id,
    required this.name,
    required this.current,
    this.earlierThreads = const [],
    this.active = false,
    this.host,
    this.hosts = const [],
    this.openItems = 0,
    this.running = false,
  });

  /// How many work items it has open (studio-work-layout S3).
  final int openItems;

  /// Something of its is running now.
  final bool running;

  /// The project's id: its root, as both hosts and places name it.
  final String id;

  /// The host that owns this project, when the row names one (remote-studio
  /// F06).
  ///
  /// A row that groups one root across several hosts names none of them: which
  /// host a selection means is then the person's choice, never the model's
  /// guess. [hosts] is every host that lists it, so the caller can offer the
  /// host-qualified choices before it opens a surface that writes.
  final String? host;

  /// Every host that lists the project at [id], in the fleet's order.
  final List<String> hosts;

  /// The host-qualified key a selection, a new-work dialog and a bookmark
  /// carry: `host` and the project's root together (F06). Null for a row that
  /// groups several hosts, whose selection is a choice between [hosts].
  String? get key => host == null ? null : '$host/$id';

  /// The project's board: host-qualified when the row names one, and the board
  /// the fleet is asked about when it groups several.
  Place get board => Place.project(host: host, id: id);

  /// The project's conversation, host-qualified when the row names one.
  Place get conversation => Place.conversation(host: host, id: id);

  /// Whether the row names one repository's key: the host and the root, which
  /// is what a write and a bookmark have to carry.
  bool get qualified => host != null;

  /// What the row calls it: its directory's name.
  final String name;

  /// Its threads now, most recently active first.
  final List<ThreadRef> current;

  /// Its threads that are closed, or idle for more than a day, most recently
  /// active first.
  final List<ThreadRef> earlierThreads;

  /// How many earlier threads it has.
  int get earlier => earlierThreads.length;

  /// The project's own page is open. A project whose thread is open is not
  /// filled: the thread's row is where the person is, and one place is lit.
  final bool active;

  @override
  String toString() =>
      'NavProject($id, ${current.length} current, $earlier earlier)';
}

/// What the sidebar draws, computed from the place and the store (F2
/// decision 3). Everything here is pure: the same place and store give the
/// same model, in a test as on screen.
@immutable
class NavModel {
  const NavModel({required this.fixed, required this.projects});

  /// The fixed places in the design's order: the first
  /// [navAboveProjects] sit above the projects, the rest below.
  final List<NavPlace> fixed;

  /// Every project, in name order.
  final List<NavProject> projects;
}

/// What the sidebar's search found, in the order it is drawn and Enter
/// takes: places, then threads, then projects.
@immutable
class NavSearch {
  const NavSearch({
    this.places = const [],
    this.threads = const [],
    this.projects = const [],
  });

  /// The fixed places whose label holds the query.
  final List<NavPlace> places;

  /// The threads whose title holds it: a project's current threads first, then
  /// its earlier ones, in the tree's own order.
  final List<ThreadRef> threads;

  /// The projects whose name holds it.
  final List<NavProject> projects;

  /// Nothing matched, so the sidebar says so.
  bool get isEmpty => places.isEmpty && threads.isEmpty && projects.isEmpty;
}

/// The places, threads and projects of [fixed] and [projects] whose name or
/// title holds every word of [query], ignoring case. A thread is searched
/// whether it is current or earlier.
///
/// A blank query finds nothing: while nothing is typed the sidebar draws its
/// tree, never an empty result.
NavSearch searchNav(
  List<NavPlace> fixed,
  List<NavProject> projects,
  String query,
) {
  final words = [
    for (final word in query.toLowerCase().split(RegExp(r'\s+')))
      if (word.isNotEmpty) word,
  ];
  if (words.isEmpty) return const NavSearch();

  bool matches(String text) {
    final lower = text.toLowerCase();
    // The query's words narrow the result: "cache reads" finds what says both
    // and not what says one.
    return words.every(lower.contains);
  }

  return NavSearch(
    places: List.unmodifiable([
      for (final place in fixed)
        if (matches(place.label)) place,
    ]),
    // The tree's order, project by project, and a project's current threads
    // before the ones under its "Earlier".
    threads: List.unmodifiable([
      for (final project in projects)
        for (final thread in [...project.current, ...project.earlierThreads])
          if (matches(thread.title)) thread,
    ]),
    projects: List.unmodifiable([
      for (final project in projects)
        if (matches(project.name)) project,
    ]),
  );
}

/// What the bar's work-item search found: the orders and the worker agents
/// whose code, title, project, host or role hold every word of the query.
@immutable
class WorkSearch {
  const WorkSearch({this.items = const [], this.workers = const []});

  /// The work orders a page knows, matched by code, title, project or host.
  final List<FloorOrderSummary> items;

  /// The worker agents the rack knows, matched by role, host, detail or slot.
  final List<RackSlot> workers;

  /// Nothing matched, so the search says so.
  bool get isEmpty => items.isEmpty && workers.isEmpty;
}

/// The orders and workers whose text holds every word of [query], ignoring
/// case. A blank query finds nothing.
WorkSearch searchWork(
  List<FloorOrderSummary> orders,
  List<RackSlot> workers,
  String query,
) {
  final words = [
    for (final word in query.toLowerCase().split(RegExp(r'\s+')))
      if (word.isNotEmpty) word,
  ];
  if (words.isEmpty) return const WorkSearch();

  bool matches(Iterable<String> texts) {
    final fields = [for (final text in texts) text.toLowerCase()];
    return words.every((word) => fields.any((field) => field.contains(word)));
  }

  return WorkSearch(
    items: List.unmodifiable([
      for (final order in orders)
        if (matches([
          order.code,
          order.item.title,
          order.projectName,
          order.host,
        ]))
          order,
    ]),
    workers: List.unmodifiable([
      for (final slot in workers)
        if (matches([
          slot.role,
          slot.host,
          slot.detail,
          slot.slotCode,
          slot.summary,
          slot.agentId,
        ]))
          slot,
    ]),
  );
}

/// Whether [thread] belongs under a project's "Earlier".
///
/// A closed session is earlier whatever its age: it is stored rather than
/// running, and a row nobody can open again must not crowd the tree.
bool isEarlier(ThreadRef thread, DateTime now) =>
    thread.closed ||
    (thread.status == ThreadStatus.idle &&
        now.difference(thread.lastActive) > earlierAfter);

/// The sidebar for [place], from what [store] holds.
///
/// The places read Now, Work, Agents, Pull requests, Marshal and
/// Library, with Automations and Settings at the foot (studio-work-layout S1).
///
/// [needsYou] is how many entries Now's *Needs you* holds, which its row
/// counts.
///
/// [pullsReady] is how many pull requests wait for review: the Pull requests
/// row carries it (F5 decision 14), and the row is no longer planned — the
/// place exists.
///
/// [factory] is the work items, when the app holds them: they appear under
/// their project, and the agents that work them are left out of the agent rows
/// (F6 decision 13).
///
/// [groupProjects] is presentation only (remote-studio F06): a row's identity
/// is the host that owns it and the project's root, and grouping one root
/// across hosts into a single row is the sidebar's choice about how to draw
/// them. With it off — the default — one root listed by two daemons is two
/// rows, each naming the host that owns it; with it on, they are one row that
/// names every host and chooses none of them, so a selection is a choice the
/// person makes.
NavModel buildNavModel(
  Place place,
  FleetStore store, {
  int pullsReady = 0,
  FactoryStore? factory,
  bool groupProjects = false,
  int? needsYou,
}) {
  final now = store.now;
  // Now's own count of what needs the person, when the caller has it: the
  // fleet's queue alone knows nothing of work items.
  final inboxCount = needsYou ?? store.inbox().length;
  // Work's open count, and each project's, from the items the store holds.
  final openByProject = <(String, String), int>{};
  for (final host in store.hosts) {
    for (final item
        in factory?.items(host: host.name) ?? const <FactoryItem>[]) {
      if (isHistoricalItem(item)) continue;
      final thread = threadOfItem(host.name, item);
      final key = (host.name, thread.project);
      openByProject[key] = (openByProject[key] ?? 0) + 1;
    }
  }
  final openItems = openByProject.values.fold(0, (a, b) => a + b);
  final fixed = [
    NavPlace(
      kind: PlaceKind.now,
      label: _label(PlaceKind.now),
      count: _countOrNull(inboxCount),
      active: place.kind == PlaceKind.now,
    ),
    NavPlace(
      kind: PlaceKind.floor,
      label: _label(PlaceKind.floor),
      count: _countOrNull(openItems),
      active: place.kind == PlaceKind.floor,
    ),
    // Agents holds every project's threads (S5): a thread's own place
    // lights it, as the list beside the thread is that place's.
    // The threads with Marshal are what a person opens the Studio to have, so
    // they come before the agents (marshal-threads mockups).
    NavPlace(
      kind: PlaceKind.marshal,
      label: _label(PlaceKind.marshal),
      active: place.kind == PlaceKind.marshal,
    ),
    NavPlace(
      kind: PlaceKind.chats,
      label: 'Agents',
      active: place.kind == PlaceKind.chats || place.kind == PlaceKind.thread,
    ),
    NavPlace(
      kind: PlaceKind.pulls,
      label: _label(PlaceKind.pulls),
      count: _countOrNull(pullsReady),
      note: pullsReady > 0 ? '$pullsReady ready' : null,
      active: place.kind == PlaceKind.pulls,
    ),
    for (final kind in const [
      PlaceKind.library,
      PlaceKind.automations,
      PlaceKind.settings,
    ])
      NavPlace(kind: kind, label: _label(kind), active: place.kind == kind),
  ];

  // A factory worker is not an independent agent (F6 decision 13): every agent
  // that is a worker of any item, current or historical, is left out here and
  // reached through the item's thread instead.
  final workerIds = factory?.workerAgentIds ?? const <String>{};
  final byProject = <String, _ProjectBuilder>{};

  /// The row [host]'s project [root] belongs in: its own when rows carry their
  /// owner, and the root's when grouping draws several hosts as one.
  _ProjectBuilder rowFor(String host, String root) => byProject.putIfAbsent(
    groupProjects ? root : '$host\u0000$root',
    () => _ProjectBuilder(root, host: groupProjects ? null : host),
  );

  for (final host in store.hosts) {
    final name = host.name;
    final items = [
      for (final item in factory?.items(host: name) ?? const <FactoryItem>[])
        threadOfItem(
          name,
          item,
          held: factory?.isHeld(name, item.id) ?? false,
          hold: factory?.holdOf(name, item.id),
        ),
    ];
    final sessions = [
      for (final hosted in store.sessions(host: name))
        threadOfSession(hosted.host, hosted.root, hosted.row),
    ];
    final threadsByProject = <String, List<ThreadRef>>{};
    for (final thread in [
      for (final agent in store.agents(host: name))
        if (!workerIds.contains(agent.id)) threadFor(name, agent),
      ...items,
      ...sessions,
    ]) {
      (threadsByProject[thread.project] ??= []).add(thread);
    }
    final grouped = <String>{};
    for (final project in store.projects(host: name)) {
      grouped.add(project.root);
      rowFor(
        name,
        project.root,
      ).add(threadsByProject[project.root] ?? const [], name);
    }
    // A work item or a session whose project the host has not listed still
    // belongs to it: a thread nothing shows is work nobody can find.
    for (final thread in [...items, ...sessions]) {
      if (grouped.contains(thread.project)) continue;
      rowFor(name, thread.project).add([thread], name);
    }
  }

  final projects =
      [
        for (final builder in byProject.values)
          builder.build(place, now, openByProject),
      ]..sort((a, b) {
        final byName = a.name.toLowerCase().compareTo(b.name.toLowerCase());
        if (byName != 0) return byName;
        // Two hosts listing one root are two rows when they are not grouped,
        // so the host settles the order as the id does.
        final byHost = (a.host ?? '').compareTo(b.host ?? '');
        return byHost != 0 ? byHost : a.id.compareTo(b.id);
      });

  return NavModel(fixed: List.unmodifiable(fixed), projects: projects);
}

/// A count as a row draws it: zero is nothing to wait on, so it is no count
/// at all rather than a `0` beside the label (design-system.md §2: faint never
/// carries information).
int? _countOrNull(int count) => count == 0 ? null : count;

/// What each fixed place is called. The place the code calls the inbox is
/// called Needs you on screen: its kind, its route and `Place.inbox()` keep
/// their names, and only the visible words say Needs you.
String _label(PlaceKind kind) => switch (kind) {
  PlaceKind.floor => 'Work',
  PlaceKind.now => 'Now',
  PlaceKind.overview => 'Overview',
  PlaceKind.inbox => 'Needs you',
  PlaceKind.pulls => 'Pull requests',
  // Marshal is the destination's own name: it is the conversation's
  // recipient, and the design doc names it in primary navigation.
  PlaceKind.marshal => 'Marshal',
  // A plan run is a thread a person reads, so the sidebar's word for it is the
  // thread's own (plan 3.1). It is not a fixed place: it is reached by a link,
  // and the row it lights is the project's.
  PlaceKind.run => 'Plan run',
  PlaceKind.review => 'Review',
  PlaceKind.project => 'Project',
  PlaceKind.thread => 'Agent',
  PlaceKind.automations => 'Automations',
  PlaceKind.library => 'Library',
  PlaceKind.settings => 'Settings',
  PlaceKind.chats => 'Agents',
  PlaceKind.more => 'More',
};

/// Gathers one project's threads from every host it lives on before it is
/// sorted.
///
/// [host] is the one host the row names, or null when the row groups one root
/// across several hosts (remote-studio F06): grouping is presentation, so the
/// hosts it merged are kept either way.
class _ProjectBuilder {
  _ProjectBuilder(this.root, {this.host});

  final String root;
  final String? host;
  final _threads = <ThreadRef>[];
  final _hosts = <String>[];

  void add(Iterable<ThreadRef> threads, String host) {
    if (!_hosts.contains(host)) _hosts.add(host);
    _threads.addAll(threads);
  }

  NavProject build(
    Place place,
    DateTime now,
    Map<(String, String), int> openItems,
  ) {
    final current = [
      for (final thread in _threads)
        if (!isEarlier(thread, now)) thread,
    ]..sort(_mostRecentFirst);
    final earlier = [
      for (final thread in _threads)
        if (isEarlier(thread, now)) thread,
    ]..sort(_mostRecentFirst);
    // The project's own row is lit when the place names it — whichever host
    // named it, because the place a person is looking at is the project they
    // chose, not the daemon behind it.
    final active =
        place.kind == PlaceKind.project &&
        place.id == root &&
        (place.host == null || host == null || place.host == host);
    return NavProject(
      id: root,
      name: projectName(root),
      current: List.unmodifiable(current),
      earlierThreads: List.unmodifiable(earlier),
      active: active,
      host: host,
      hosts: List.unmodifiable(_hosts),
      openItems: _hosts.fold(
        0,
        (n, each) => n + (openItems[(each, root)] ?? 0),
      ),
      running: _threads.any((thread) => thread.status == ThreadStatus.running),
    );
  }

  /// The order both of a project's lists are drawn in: most recently active
  /// first, and by id when two tie.
  static int _mostRecentFirst(ThreadRef a, ThreadRef b) {
    final byTime = b.lastActive.compareTo(a.lastActive);
    return byTime != 0 ? byTime : a.id.compareTo(b.id);
  }
}

/// What a project's row calls it: its directory's name.
///
/// `/home/alec/marshal` is `marshal`; a root with no name of its own — `/`,
/// `//` or an empty one — is named as the filesystem's root, so the row is
/// never blank.
String projectName(String root) {
  final parts = [
    for (final part in root.split('/'))
      if (part.isNotEmpty) part,
  ];
  return parts.isEmpty ? '/' : parts.last;
}
