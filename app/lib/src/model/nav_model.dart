import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_store.dart';
import 'fleet_store.dart';
import 'place.dart';
import 'thread_ref.dart';
import 'work_item_model.dart' show threadOfItem;

/// The fixed places that sit above the projects in the sidebar; the rest of
/// [NavModel.fixed] sits below them (Factory floor, Marshal, Overview, Needs you
/// and Pull requests above the tree; Automations, Library and Settings at its
/// foot).
const navAboveProjects = 5;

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
    this.active = false,
  });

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
      other.active == active;

  @override
  int get hashCode => Object.hash(kind, label, count, active);

  @override
  String toString() =>
      'NavPlace(${kind.name}, "$label"'
      '${count == null ? '' : ', $count'}'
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
  });

  /// The project's id: its root, as both hosts and places name it.
  final String id;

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

  /// The six fixed places in the design's order: the first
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
/// [pullsReady] is how many pull requests wait for review: the Pull requests
/// row carries it (F5 decision 14), and the row is no longer planned — the
/// place exists.
///
/// [factory] is the work items, when the app holds them: they appear under
/// their project, and the agents that work them are left out of the agent rows
/// (F6 decision 13).
NavModel buildNavModel(
  Place place,
  FleetStore store, {
  int pullsReady = 0,
  FactoryStore? factory,
}) {
  final now = store.now;
  final inboxCount = store.inbox().length;
  final fixed = [
    NavPlace(
      kind: PlaceKind.floor,
      label: _label(PlaceKind.floor),
      active: place.kind == PlaceKind.floor,
    ),
    // Marshal is the cross-project conversation the operator opens Studio to
    // have, and the fleet screens it reads sit beside it.
    NavPlace(
      kind: PlaceKind.marshal,
      label: _label(PlaceKind.marshal),
      active: place.kind == PlaceKind.marshal,
    ),
    NavPlace(
      kind: PlaceKind.overview,
      label: 'Overview',
      active: place.kind == PlaceKind.overview,
    ),
    NavPlace(
      kind: PlaceKind.inbox,
      label: 'Needs you',
      count: _countOrNull(inboxCount),
      active: place.kind == PlaceKind.inbox,
    ),
    NavPlace(
      kind: PlaceKind.pulls,
      label: _label(PlaceKind.pulls),
      count: _countOrNull(pullsReady),
      active: place.kind == PlaceKind.pulls,
    ),
    for (final kind in const [
      PlaceKind.automations,
      PlaceKind.library,
      PlaceKind.settings,
    ])
      NavPlace(kind: kind, label: _label(kind), active: place.kind == kind),
  ];

  // A project live on two hosts is one row: the app is one fleet, and each
  // thread carries the host it belongs to.
  //
  // A factory worker is not an independent agent (F6 decision 13): every agent
  // that is a worker of any item, current or historical, is left out here and
  // reached through the item's thread instead.
  final workerIds = factory?.workerAgentIds ?? const <String>{};
  final byProject = <String, _ProjectBuilder>{};
  for (final host in store.hosts) {
    final items = [
      for (final item
          in factory?.items(host: host.name) ?? const <FactoryItem>[])
        threadOfItem(host.name, item),
    ];
    final sessions = [
      for (final hosted in store.sessions(host: host.name))
        threadOfSession(hosted.host, hosted.root, hosted.row),
    ];
    final threads = [
      for (final agent in store.agents(host: host.name))
        if (!workerIds.contains(agent.id)) threadFor(host.name, agent),
      ...items,
      ...sessions,
    ];
    final grouped = <String>{};
    for (final project in store.projects(host: host.name)) {
      grouped.add(project.root);
      byProject
          .putIfAbsent(project.root, () => _ProjectBuilder(project.root))
          .add(threads.where((thread) => thread.project == project.root));
    }
    // A work item or a session whose project the host has not listed still
    // belongs to it: a thread nothing shows is work nobody can find.
    for (final thread in [...items, ...sessions]) {
      if (grouped.contains(thread.project)) continue;
      byProject
          .putIfAbsent(thread.project, () => _ProjectBuilder(thread.project))
          .add([thread]);
    }
  }

  final projects =
      [for (final builder in byProject.values) builder.build(place, now)]
        ..sort((a, b) {
          final byName = a.name.toLowerCase().compareTo(b.name.toLowerCase());
          return byName != 0 ? byName : a.id.compareTo(b.id);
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
  PlaceKind.floor => 'Factory floor',
  PlaceKind.overview => 'Overview',
  PlaceKind.inbox => 'Needs you',
  PlaceKind.pulls => 'Pull requests',
  // Marshal is the destination's own name: it is the conversation's
  // recipient, and the design doc names it in primary navigation.
  PlaceKind.marshal => 'Marshal',
  PlaceKind.project => 'Project',
  PlaceKind.thread => 'Thread',
  PlaceKind.automations => 'Automations',
  PlaceKind.library => 'Library',
  PlaceKind.settings => 'Settings',
};

/// Gathers one project's threads from every host before it is sorted.
class _ProjectBuilder {
  _ProjectBuilder(this.root);

  final String root;
  final _threads = <ThreadRef>[];

  void add(Iterable<ThreadRef> threads) => _threads.addAll(threads);

  NavProject build(Place place, DateTime now) {
    final current = [
      for (final thread in _threads)
        if (!isEarlier(thread, now)) thread,
    ]..sort(_mostRecentFirst);
    final earlier = [
      for (final thread in _threads)
        if (isEarlier(thread, now)) thread,
    ]..sort(_mostRecentFirst);
    final active = place.kind == PlaceKind.project && place.id == root;
    return NavProject(
      id: root,
      name: projectName(root),
      current: List.unmodifiable(current),
      earlierThreads: List.unmodifiable(earlier),
      active: active,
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
