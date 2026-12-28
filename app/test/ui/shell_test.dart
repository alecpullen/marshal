import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue;

import 'dart:async';

import 'package:flutter/services.dart'
    show LogicalKeyboardKey, SystemChannels, TextInputAction;
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/host.dart'
    show HostKind, HostReach, HostRegistry;
import 'package:marshal_app/src/model/fleet_store.dart'
    show FleetStore, HostView;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/general_model.dart';
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart' show Density;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_factory_view.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/nav_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/model/route_translation.dart' show StartPlace;
import 'package:marshal_app/src/model/overview_model.dart'
    show FleetAudit, FleetUsage;
import 'package:marshal_app/src/model/selection.dart'
    show ProjectMemory, SharedPlace, SharedPlaces;
import 'package:marshal_app/src/model/place_host.dart'
    show OwnerRead, readOwner;
import 'package:marshal_app/src/ui/factory/run_screen.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/sections/unsaved_guard.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';
import 'package:marshal_app/src/ui/shell/host_switcher.dart';
import 'package:marshal_app/src/ui/shell/placeholder.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/shell/keys.dart' show FocusSearchIntent;
import 'package:marshal_app/src/ui/shell/search_popover.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/floor_model.dart'
    show FloorOrderSummary, buildFloorModel;
import 'package:marshal_app/src/model/rack_model.dart' show RackSlot;
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;

import '../model/support.dart';
import '../support/fake_bridge.dart';
import '../support/kit.dart';
import '../support/screens.dart';
import '../support/fake_services.dart';
import '../support/studio_app.dart';

/// The shell's rules (F2 decision 1 and §4): a row opens its place, the
/// narrow layout reaches the same navigation through the app bar, a place a
/// later phase brings says so, and a host that is away is listed with the
/// time it was last seen.
/// The session a thread place opens: one row of the fleet's index, with the
/// title the thread is called by.
SessionRow _sessionRow({bool open = true}) => SessionRow(
  sessionID: 'sess_1',
  title: 'Fix the login bug',
  updatedAt: 1763300000000,
  messageCount: 3,
  open: open,
  viewers: 0,
  busy: false,
);

/// One host listing [_sessionRow], read through the real client: the shell's
/// session place resolves against the fleet's index, not against a fixture it
/// is handed. A closed row is the project's earlier work.
Future<ModelFixture> _fixtureListingSession(
  WidgetTester tester, {
  bool open = true,
}) async {
  final fixture = (await tester.runAsync(
    () => ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal')],
        // One agent keeps the shell from reading the host as unreachable: the
        // session's own place does not depend on it.
        agents: [agent(id: 'a-1', project: '/home/u/marshal')],
      ),
    ]),
  ))!;
  fixture.serve(
    'local',
    '/api/sessions/all',
    SessionIndex(
      projects: [
        ProjectSessions(
          root: '/home/u/marshal',
          sessions: [_sessionRow(open: open)],
        ),
      ],
    ),
  );
  await tester.runAsync(() => fixture.refresh());
  return fixture;
}

/// A store that already holds a transcript with nothing in it: the session
/// thread's chrome is what the test reads.
StackStore _emptyStore(String sessionId) => StackStore.seeded(
  StackSnapshot(sessionID: sessionId, rev: 0, roots: const [], nodes: const []),
);

/// A session stream that never connects: its transport fails at once and its
/// backoff never comes due, so the test leaves no timer pending.
EventStream _quietStream() => EventStream(
  _DeadTransport(),
  '/api/events',
  wait: (_) => Completer<void>().future,
  jitter: 0,
);

class _DeadTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the shell test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the shell test does not open streams');
}

/// The plan readings as a transport: `GET /api/models/usage` answers with one
/// provider's week window, inside the plan until [hot] is set and at 94% after,
/// and Claude agent's two windows below it.
class _UsageTransport implements Transport {
  bool hot = false;

  @override
  Future<Response> send(Request request) async => Response(
    status: 200,
    body:
        '{"providers":['
        '{"provider":"chatgpt","plan":"plus",'
        '"windows":[{"label":"week","used":${hot ? 0.94 : 0.4}}],'
        '"observedAt":"2026-12-13T08:00:00Z","source":"response",'
        '"ageSeconds":30},'
        '{"provider":"agent:claude","plan":"pro",'
        '"windows":[{"label":"5 hours","used":0.2},'
        '{"label":"week","used":0.1}],'
        '"observedAt":"2026-12-13T08:00:00Z","source":"poll"}'
        ']}',
  );

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// Lets the Studio's real round trips run: a pump advances the widget-side
/// futures and the delay gives the in-process bridges their time. The fleet
/// store follows a live stream and a clock, so nothing ever settles on its own.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 30)),
    );
  }
  await tester.pump();
}

typedef _ShellRowId = (String host, String itemId);

/// The attention list's rows, by host and item: the Floor shows who has each
/// item's next move now that the assembly line's bays and cards have left it
/// (floor-attention D1).
List<_ShellRowId> _shellRows(WidgetTester tester) {
  final list = tester.widget<FloorList>(find.byType(FloorList));
  return [
    for (final group in list.groups)
      for (final row in group.rows) (row.order.host, row.order.item.id),
  ];
}

/// Another of Work's views, from the bar's switch: its tabs, or where the bar
/// is tight the one button that names the view on screen.
Future<void> _showView(WidgetTester tester, String label) async {
  // A frame for the page to hand the bar its parts.
  await tester.pump();
  await tester.pump();
  final factory =
      label == 'Queue' || label == 'Timeline' || label == 'Factory view';
  if (factory) {
    if (find.text('Factory view').evaluate().isNotEmpty) {
      await tester.tap(find.text('Factory view').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
    }
    return;
  }
  // Back to the list: tap the path's Work, or the Factory view button again.
  if (find.text('Work').evaluate().isNotEmpty) {
    await tester.tap(find.text('Work').last);
    await tester.pump();
    return;
  }
  await tester.tap(find.text('Factory view').last);
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 350));
}

Future<void> openQueue(WidgetTester tester) => _showView(tester, 'Queue');

Future<void> showItems(WidgetTester tester) => _showView(tester, 'Items');

Future<void> _sendQuietDelta(WidgetTester tester, ModelFixture fixture) async {
  fixture.delta('local', {
    'kind': 'activity',
    'sessionId': 'not-a-worker',
    'activity': 'unrelated',
  });
  await settle(tester);
}

/// A Studio over a five-station factory floor, with one order in each bay.
Future<({ModelFixture fixture, Studio studio, FactoryStore factory})>
_pumpQuietStudio(
  WidgetTester tester, {
  StartPlace? startPage,
  bool routed = false,
  List<FactoryItem>? factoryItems,
  Map<String, FactoryItemStatus> factoryStatuses = const {},
  Map<String, String> keptPreferences = const {},
}) async {
  tester.view.physicalSize = const Size(1440, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);

  final fixture = (await tester.runAsync(
    () => ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [agent(id: 'a-1')],
        factoryStatuses: factoryStatuses,
        factoryItems:
            factoryItems ??
            [
              factoryItem(id: 'wo-plan', title: 'Plan order', state: 'draft'),
              factoryItem(
                id: 'wo-impl',
                title: 'Implement order',
                state: 'implementing',
              ),
              factoryItem(
                id: 'wo-check',
                title: 'Checks order',
                state: 'checking',
              ),
              factoryItem(
                id: 'wo-rev',
                title: 'Review order',
                state: 'reviewing',
              ),
              factoryItem(id: 'wo-ready', title: 'Ready order', state: 'ready'),
            ],
      ),
    ], now: DateTime.utc(2026, 11, 17, 12)),
  ))!;
  await tester.runAsync(() => fixture.refresh());
  final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
  addTearDown(factory.dispose);
  await tester.runAsync(() => factory.refresh('local'));
  final asks = inbox.InboxModel(fixture.store, client: fixture.clientFor);
  addTearDown(asks.dispose);
  final services = fakeServices(
    store: fixture.store,
    inbox: asks,
    factory: factory,
    // Pinned, so the item is the docked panel these tests follow
    // (floor-attention D6).
    readPreference: (key) => switch (key) {
      floorPinnedPreference => 'true',
      floorFoldedPreference => floorFoldedValue(const {
        'workers': false,
        'rack': false,
        'rack:parked': false,
      }),
      _ => keptPreferences[key],
    },
  );
  final studio = Studio(
    services: services,
    initialPlace: const Place.floor(),
    startPage: startPage,
  );

  await tester.pumpWidget(
    routed
        ? studioRouted(
            services: services,
            initialPlace: const Place.floor(),
            startPage: startPage,
          )
        : EmberApp(brightness: Brightness.light, home: studio),
  );
  await settle(tester);
  await tester.runAsync(() async {
    await eventually(
      () => fixture.requests('local').any((r) => r.uri == '/api/events'),
    );
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
  });
  await tester.pump();
  return (fixture: fixture, studio: studio, factory: factory);
}

/// The session thread's place, pumped through the Studio: the only widget that
/// resolves a thread place to a session (F2 decision 1).
Future<void> _pumpSessionPlace(
  WidgetTester tester,
  ModelFixture fixture, {
  required StackStore Function(String sessionId) storeFor,
  Density density = Density.reading,
}) async {
  final inbox = InboxModel(fixture.store, client: fixture.clientFor);
  addTearDown(inbox.dispose);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Studio(
        services: fakeServices(
          store: fixture.store,
          inbox: inbox,
          density: density,
          threadStore: (thread) => storeFor(thread.id),
        ),
        initialPlace: const Place(
          PlaceKind.thread,
          host: 'local',
          id: 'sess_1',
        ),
      ),
    ),
  );
  // The fleet's read and the place's own store settle over two frames.
  await tester.pump();
  await tester.pump();
}

/// The shell's rules (F2 decision 1 and §4): a row opens its place, the
/// narrow layout reaches the same navigation through the app bar, a place a
/// later phase brings says so, and a host that is away is listed with the
/// time it was last seen.

/// A run digest as an agent reports one: one task in flight and a question the
/// run stopped on, so the place has a next action to offer.
Map<String, Object?> runDigest({
  String planName = 'Ship the login fix',
  String question = 'Merge the change?',
}) => {
  'active': true,
  'planName': planName,
  'totalTasks': 1,
  'doneTasks': 0,
  'currentTask': 1,
  'phase': 'implement',
  'fixRound': 0,
  'maxFixRounds': 3,
  'tokensUsed': 0,
  'tokensMax': 0,
  'finished': false,
  'succeeded': false,
  'tasks': [
    {
      'n': 1,
      'title': 'Read the item',
      'dependsOn': <int>[],
      'status': 'running',
      'fixRounds': 0,
      'stages': <Object?>[],
    },
  ],
  'gate': {'taskN': 1, 'question': question},
};

/// A fresh window at [place]: no memory of the window that opened the work,
/// and the app's own seams — the read that finds a typed id, and the screens
/// the work opens.
Future<inbox.InboxModel> _pumpFreshWindow(
  WidgetTester tester,
  ModelFixture fixture,
  Place place, {
  Future<OwnerRead> Function(String host)? ownerFor,
  Future<void> Function(String host, String agentID, String answer)?
  answerRunFor,
  StackStore Function(model.ThreadRef thread)? threadStore,
}) async {
  final box = inbox.InboxModel(fixture.store, client: fixture.clientFor);
  addTearDown(box.dispose);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Studio(
        services: fakeServices(
          store: fixture.store,
          inbox: box,
          // The app's own read: one host's answer for the id a link named, with
          // a refusal and a silence kept apart from absence.
          ownerFor: (host, place) async =>
              await ownerFor?.call(host) ??
              readOwner(fixture.clientFor(host), place),
          answerRunFor: answerRunFor,
          threadStore: threadStore,
        ),
        initialPlace: place,
      ),
    ),
  );
  await settle(tester);
  return box;
}

void main() {
  /// The shell with a recorder for the place it opened.
  (Widget, List<Place>) shellAt(
    Place place, {
    StateKind? state,
    VoidCallback? onNew,
    VoidCallback? onAddProject,
    UnsavedGuard? unsaved,
    HostPlaceBuilder? settingsFor,
    FocusNode? searchFocus,
    List<FloorOrderSummary> workItems = const [],
    List<RackSlot> workers = const [],
    void Function(String host, String itemID)? onOpenWorkItem,
    bool expanded = false,
  }) {
    final opened = <Place>[];
    final nav = shellNavFor(place);
    return (
      Shell(
        nav: nav,
        hosts: shellHosts,
        place: place,
        state: state,
        now: shellNow,
        onRetry: () {},
        onSelect: opened.add,
        onNew: onNew,
        onAddProject: onAddProject,
        onLeaveSettings: () {},
        initiallyExpanded: expanded,
        unsaved: unsaved,
        settingsFor: settingsFor,
        searchFocus: searchFocus,
        workItems: workItems,
        workers: workers,
        onOpenWorkItem: onOpenWorkItem,
        content: (_) => plannedPlace(place, nav),
      ),
      opened,
    );
  }

  /// The standalone Sidebar widget for sidebar-specific unit tests.
  (Widget, List<Place>) sidebarAt(
    Place place, {
    VoidCallback? onAddProject,
    bool column = false,
  }) {
    final opened = <Place>[];
    final nav = shellNavFor(place);
    return (
      SizedBox(
        width: Layout.sidebarLabelled,
        child: Sidebar(
          nav: nav,
          hosts: shellHosts,
          place: place,
          now: shellNow,
          onSelect: opened.add,
          onAddProject: onAddProject,
          column: column,
        ),
      ),
      opened,
    );
  }

  /// The top line's switcher: the one above the place, drawn after the
  /// sidebar's.
  Finder topSwitcher() => find.byType(HostSwitcher).last;

  /// The shell at a per-host place, its three builders recording the host each
  /// was asked for, and the guard it consults when a test gives it one.
  (Widget, List<String>) hostShellAt(Place place, {UnsavedGuard? unsaved}) {
    final recorded = <String>[];
    final nav = shellNavFor(place);
    Widget? build(String host, int section, StateKind? state) {
      recorded.add(host);
      return Text('${placeTitle(place, nav)} at $host');
    }

    return (
      Shell(
        nav: nav,
        hosts: shellHosts,
        place: place,
        now: shellNow,
        onSelect: (_) {},
        unsaved: unsaved,
        automationsFor: build,
        libraryFor: build,
        settingsFor: build,
        content: (_) => plannedPlace(place, nav),
      ),
      recorded,
    );
  }

  /// Opens the top line's switcher and picks the host called [name].
  Future<void> chooseHost(WidgetTester tester, String name) async {
    await tester.tap(
      find.descendant(of: topSwitcher(), matching: find.byType(Btn)),
    );
    // The popover has no animation, but it builds over two frames.
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text(name));
    await tester.pump();
  }

  test('a queue a live host does not serve is unavailable, not an error', () {
    // A live bridge with no queue route answers 404: the host is here, the
    // queue is not offered, which is what unavailable says.
    expect(
      queueFailureState(reach: 'live', unavailable: true),
      StateKind.unavailable,
    );
    expect(
      queueFailureState(reach: 'live', unavailable: false),
      StateKind.error,
      reason: 'a live host that answered something else is an error',
    );
    // The causes the mapping already knew are unchanged.
    expect(
      queueFailureState(reach: 'unreachable', unavailable: false),
      StateKind.unavailable,
    );
    expect(
      queueFailureState(reach: 'unauthorized', unavailable: false),
      StateKind.unauthorized,
      reason: 'signing in is the answer to a refusal, not reachability',
    );
  });

  testWidgets('the settings builder receives the switcher\'s host', (
    tester,
  ) async {
    final (shell, recorded) = hostShellAt(const Place(PlaceKind.settings));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    // The switcher's scope is All hosts until a host is chosen, and under it
    // the place reads the first host that answers.
    expect(recorded.last, 'local');
    expect(find.text('Settings at local'), findsOneWidget);

    await chooseHost(tester, 'studio');

    expect(recorded.last, 'studio');
    expect(find.text('Settings at studio'), findsOneWidget);
  });

  testWidgets('the switcher moves a place that pins its host', (tester) async {
    // A place the Overview's setup card (or a composer's "Set up a model")
    // opened names the host whose provider is missing, and reads it ahead of
    // the switcher. Choosing another host there must move the page, or the
    // switcher would name a host the page ignores until the person left it.
    final (shell, opened) = shellAt(
      const Place(PlaceKind.settings, section: 'connections', host: 'studio'),
      settingsFor: (host, section, state) => Text('Connections at $host'),
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );
    expect(find.text('Connections at studio'), findsOneWidget);

    await chooseHost(tester, 'local');

    // The shell asks for the same place on the host that was chosen; the
    // parent is what rebuilds the page from it.
    expect(opened.last.host, 'local');
    expect(opened.last.section, 'connections');
    expect(opened.last.kind, PlaceKind.settings);
  });

  testWidgets('the switcher leaves a place that names no host alone', (
    tester,
  ) async {
    // A place that pins no host reads the scope, so the switcher narrows what
    // it shows without rewriting the address: the page is the same place.
    final (shell, opened) = shellAt(
      const Place(PlaceKind.settings, section: 'connections'),
      settingsFor: (host, section, state) => Text('Connections at $host'),
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await chooseHost(tester, 'studio');

    expect(opened, isEmpty);
    expect(find.text('Connections at studio'), findsOneWidget);
  });

  testWidgets('under all hosts the builder receives the first live host', (
    tester,
  ) async {
    final (shell, recorded) = hostShellAt(const Place(PlaceKind.library));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(
      find.descendant(
        of: find.byType(HostSwitcher).first,
        matching: find.text('local'),
      ),
      findsOneWidget,
    );
    // `shellHosts` lists an unreachable `studio` first and a live `local`
    // second: All hosts reaches past it to the host that is answering.
    expect(recorded, isNotEmpty);
    expect(
      recorded.every((host) => host == 'local'),
      isTrue,
      reason: '$recorded',
    );
  });

  testWidgets('a per-host place shows the switcher naming its host', (
    tester,
  ) async {
    final (shell, recording) = hostShellAt(const Place(PlaceKind.automations));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await chooseHost(tester, 'studio');

    expect(tester.widget<HostSwitcher>(topSwitcher()).selected, 'studio');
    expect(
      find.descendant(of: topSwitcher(), matching: find.text('studio')),
      findsOneWidget,
    );
    expect(recording.last, 'studio');
    expect(find.text('Automations at studio'), findsOneWidget);
  });

  testWidgets('changing the scope over an unsaved edit asks first', (
    tester,
  ) async {
    // A section holding an edit: the host changing under it would lose what
    // was typed, so the switcher asks as the sidebar does.
    final edits = HostsModel.fixture(shellHosts)
      ..edit(shellHosts.first)
      ..change(shellHosts.first);
    final guard = UnsavedGuard()..watch(edits);
    final (shell, recorded) = hostShellAt(
      const Place(PlaceKind.settings),
      unsaved: guard,
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );
    expect(recorded.last, 'local');

    await chooseHost(tester, 'studio');
    await tester.pump();

    expect(find.text('Leave without saving?'), findsOneWidget);
    expect(recorded.contains('studio'), isFalse);

    await tester.tap(find.text('Discard the edit'));
    await tester.pump();
    await tester.pump();

    expect(recorded.last, 'studio');
    expect(edits.hasUnsavedEdits, isFalse);
    expect(find.text('Settings at studio'), findsOneWidget);
  });

  testWidgets('a per-host place keeps its switcher below 760', (tester) async {
    // The top line is drawn in the content area, which the narrow layout
    // fills: it must sit under the app bar, name its host, and not overflow.
    tester.view.physicalSize = const Size(390, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, recorded) = hostShellAt(const Place(PlaceKind.automations));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );
    await tester.pump();

    // The sidebar is behind the app bar's button, so the one switcher on
    // screen is the place's own top line.
    expect(find.byType(HostSwitcher), findsOneWidget);
    expect(
      find.descendant(of: topSwitcher(), matching: find.text('local')),
      findsOneWidget,
    );
    expect(recorded.last, 'local');
    expect(find.text('Automations at local'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('in Settings the sidebar lists its sections in order', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(const Place(PlaceKind.settings), expanded: true);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    // Settings' sidebar is its sections in the design's order (F7 decision
    // 7), under the row that leaves the place. Agents is external agents plan
    // 2's section, beside Models; Factory is the queue's own (queue spec §8);
    // Audit is who-did-what plan 3's. The sections added after the design's
    // ten sit last, so the design's keep their order and their addresses.
    final labels = [
      for (final row in tester.widgetList<NavRow>(
        find.descendant(
          of: find.byType(Sidebar),
          matching: find.byType(NavRow),
        ),
      ))
        row.label,
    ];
    expect(labels.first, 'Back');
    expect(labels.skip(1), [
      'Hosts',
      'Environments',
      'Connections',
      'Models and routing',
      'Inference',
      'External agents',
      'Secrets',
      'Network',
      'Notifications',
      'Access',
      'General',
      'Factory',
      'Audit',
    ]);
  });

  testWidgets('a section opens through the guard', (tester) async {
    // A section holding an edit: opening another would lose what was typed, so
    // a section row asks the one guard every way out of a place asks.
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final edits = HostsModel.fixture(shellHosts)
      ..edit(shellHosts.first)
      ..change(shellHosts.first);
    final guard = UnsavedGuard()..watch(edits);
    final (shell, opened) = shellAt(
      const Place(PlaceKind.settings),
      unsaved: guard,
      expanded: true,
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await tester.tap(find.text('Secrets'));
    await tester.pump();

    expect(find.text('Leave without saving?'), findsOneWidget);
    expect(opened, isEmpty, reason: 'nothing opens until the person says so');

    await tester.tap(find.text('Discard the edit'));
    await tester.pump();
    await tester.pump();

    expect(opened, [const Place(PlaceKind.settings, section: 'secrets')]);
  });

  testWidgets('Settings draws no list of its own', (tester) async {
    // The sidebar is Settings' list, so the page beside it draws the open
    // section alone: one column of section rows, never two (F2).
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(
      const Place(PlaceKind.settings, section: 'secrets'),
      expanded: true,
      settingsFor: (host, section, state) => SettingsPlace(
        preferences: GeneralPreferences(),
        index: section,
        sections: {
          SettingsSectionKind.hosts: (state) => const Text('Hosts page'),
          SettingsSectionKind.secrets: (state) => const Text('Secrets page'),
        },
      ),
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );
    await tester.pump();

    expect(find.text('Secrets page'), findsOneWidget);
    expect(find.text('Hosts page'), findsNothing);
    expect(
      find.descendant(
        of: find.byType(SettingsPlace),
        matching: find.byType(NavRow),
      ),
      findsNothing,
      reason: 'the sections are the sidebar, not the page',
    );
    // And the sidebar fills the section that is open.
    expect(
      tester
          .widgetList<NavRow>(
            find.descendant(
              of: find.byType(Sidebar),
              matching: find.byType(NavRow),
            ),
          )
          .where((row) => row.selected)
          .map((row) => row.label),
      ['Secrets'],
    );
  });

  testWidgets('Back returns to the place before Settings', (tester) async {
    // Settings is a place like any other, so its Back row leaves it for the
    // place the person came from (F2), here Now, the place the Studio
    // opened at.
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = FleetStore(HostRegistry(discovery: () async => []));
    addTearDown(store.dispose);
    final asks = InboxModel(
      store,
      client: (host) => throw StateError('no host answers'),
    );
    addTearDown(asks.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: store, inbox: asks),
          initialPlace: const Place.now(),
        ),
      ),
    );
    await tester.pump();

    // The wide window boots with the labelled sidebar, so Settings is a word.
    await tester.tap(find.text('Settings'));
    await tester.pump();
    // Entering Settings expands the panel, so the way out is its labelled
    // first row.
    expect(find.text('Back'), findsOneWidget);

    await tester.tap(find.text('Back'));
    await tester.pump();

    expect(find.text('Back'), findsNothing);
    expect(
      tester
          .widget<NavPanel>(find.byType(NavPanel))
          .items
          .where((item) => item.active)
          .map((item) => item.label),
      ['Now'],
    );

    // Back returns wherever the person came from, not only where the Studio
    // opened: from Pull requests, it goes back to Pull requests.
    // Settings left the panel expanded, so its rows are labelled.
    Finder row(String label) =>
        find.descendant(of: find.byType(NavPanel), matching: find.text(label));
    await tester.tap(row('Pull requests'));
    await tester.pump();
    await tester.tap(row('Settings'));
    await tester.pump();
    await tester.tap(row('Back'));
    await tester.pump();

    expect(
      tester
          .widget<NavPanel>(find.byType(NavPanel))
          .items
          .where((item) => item.active)
          .map((item) => item.label),
      ['Pull requests'],
    );
  });

  testWidgets('selecting a rail item changes the place', (tester) async {
    final (shell, opened) = shellAt(const Place.floor());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await tester.tap(find.byTooltip('Pull requests'));
    await tester.pump();

    expect(opened, [const Place(PlaceKind.pulls)]);
  });

  testWidgets('a thread row opens its thread', (tester) async {
    final (sidebar, opened) = sidebarAt(const Place.overview(), column: true);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: sidebar),
    );

    await tester.tap(find.text('Reliable session recovery'));
    await tester.pump();

    expect(opened, [const Place(PlaceKind.thread, host: 'local', id: 'a-1')]);
  });

  testWidgets('Earlier opens its threads and a thread opens', (tester) async {
    final (sidebar, opened) = sidebarAt(const Place.overview(), column: true);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: sidebar),
    );

    // The earlier threads start closed: a project shows the work in flight.
    expect(find.text('Retire the old bridge'), findsNothing);

    await tester.tap(find.text('Earlier'));
    // The group opens over `Motion.base`. A running thread's dot pulses on,
    // so the frames are pumped rather than settled.
    await tester.pump();
    await tester.pump(Motion.base);

    await tester.tap(find.text('Retire the old bridge'));
    await tester.pump();

    expect(opened, [const Place(PlaceKind.thread, host: 'local', id: 'a-4')]);
  });

  testWidgets('an open earlier thread shows its group open', (tester) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    // The place is one of the project's earlier threads: its group is drawn
    // open without a tap, so the row being read is always visible in the
    // navigation panel.
    final fixture = await _fixtureListingSession(tester, open: false);
    await _pumpSessionPlace(tester, fixture, storeFor: _emptyStore);

    final earlier = tester
        .widgetList<NavRow>(find.byType(NavRow))
        .firstWhere((row) => row.label == 'Earlier');
    expect(earlier.expanded, isTrue);
    expect(earlier.count, 1);

    final row = tester.widget<ThreadRow>(
      find.widgetWithText(ThreadRow, 'Fix the login bug'),
    );
    expect(row.selected, isTrue);
  });

  testWidgets('a chosen host keeps its own earlier threads', (tester) async {
    // The host scope filters the earlier rows as it filters the current ones,
    // and a project whose only work on that host is earlier still has a row.
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    model.ThreadRef thread(String host, String id, String title) =>
        model.ThreadRef(
          host: host,
          id: id,
          project: '/home/u/alpha',
          title: title,
          kind: model.ThreadKind.agent,
          status: model.ThreadStatus.idle,
          headline: '',
          lastActive: shellNow,
        );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Sidebar(
          nav: NavModel(
            fixed: shellNavFor(const Place.overview()).fixed,
            projects: [
              NavProject(
                id: '/home/u/alpha',
                name: 'alpha',
                current: [
                  thread('local', 'a-1', 'Local work'),
                  thread('studio', 's-1', 'Studio work'),
                ],
                earlierThreads: [
                  thread('local', 'a-2', 'Local and quiet'),
                  thread('studio', 's-2', 'Studio and quiet'),
                ],
              ),
              NavProject(
                id: '/srv/beta',
                name: 'beta',
                current: [thread('local', 'b-1', 'Beta work')],
                earlierThreads: [thread('studio', 's-3', 'Beta and quiet')],
              ),
            ],
          ),
          hosts: shellHosts,
          place: const Place.overview(),
          host: 'studio',
          now: shellNow,
          column: true,
          onSelect: (_) {},
        ),
      ),
    );

    // The chosen host's project whose only threads there are earlier is
    // still listed, and every Earlier count is that host's alone.
    expect(find.text('alpha'), findsOneWidget);
    expect(find.text('beta'), findsOneWidget);
    expect(find.text('Studio work'), findsOneWidget);
    expect(find.text('Local work'), findsNothing);
    final rows = tester
        .widgetList<NavRow>(find.byType(NavRow))
        .where((row) => row.label == 'Earlier')
        .toList();
    expect([for (final row in rows) row.count], [1, 1]);

    await tester.tap(find.text('Earlier').first);
    await tester.pump();

    expect(find.text('Studio and quiet'), findsOneWidget);
    expect(find.text('Local and quiet'), findsNothing);

    await tester.tap(find.text('Earlier').last);
    await tester.pump();

    expect(find.text('Beta and quiet'), findsOneWidget);
  });

  testWidgets('below 760 the tab bar stands in for the sidebar', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(390, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, opened) = shellAt(const Place.overview());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(find.byType(Sidebar), findsNothing);
    await tester.tap(
      find.descendant(
        of: find.byType(TabBarBottom),
        matching: find.text('Marshal'),
      ),
    );
    await tester.pump();
    expect(opened, [const Place.marshal()]);
  });

  testWidgets('planned places say so', (tester) async {
    final (shell, _) = shellAt(const Place(PlaceKind.settings));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    final planned = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .where((message) => message.kind == StateKind.planned);
    expect(planned, isNotEmpty);
    expect(find.text('Settings'), findsWidgets);
    expect(
      find.text('Settings open once a host is connected.'),
      findsOneWidget,
    );
  });

  testWidgets('a thread no host lists says so, not that a phase brings it', (
    tester,
  ) async {
    // A stale bookmark, or a legacy `#runs/<id>` for a thread that has since
    // gone: the thread screen shipped in F3, so promising it would be a lie.
    final (shell, _) = shellAt(
      const Place(PlaceKind.thread, host: 'local', id: 'gone'),
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(
      find.textContaining('No host in this fleet lists that agent'),
      findsOneWidget,
    );
    expect(find.textContaining('arrives in F3'), findsNothing);
  });

  testWidgets('a hostless thread link finds the host that lists it', (
    tester,
  ) async {
    // A link written for the one-bridge Studio names no host; the thread it
    // names is still shown, with its own title.
    final (shell, _) = shellAt(const Place(PlaceKind.thread, id: 'a-1'));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(find.text('Reliable session recovery'), findsWidgets);
    expect(find.textContaining('once its host is connected'), findsOneWidget);
    expect(find.textContaining('No host in this fleet'), findsNothing);
    expect(find.textContaining('arrives in F3'), findsNothing);
  });

  testWidgets('a place with no host to read says so in plain words', (
    tester,
  ) async {
    for (final kind in [
      PlaceKind.automations,
      PlaceKind.library,
      PlaceKind.pulls,
    ]) {
      final (shell, _) = shellAt(Place(kind));
      await tester.pumpWidget(
        EmberApp(brightness: Brightness.light, home: shell),
      );
      await tester.pump();
      // The previous place slides out for `Motion.base` after a switch.
      await tester.pump(const Duration(milliseconds: 300));

      expect(find.textContaining('once a host is connected.'), findsOneWidget);
      for (final jargon in ['is built', 'bridge', 'phase']) {
        expect(find.textContaining(jargon), findsNothing);
      }
    }
  });

  testWidgets('an unreachable host is listed with its age', (tester) async {
    final (sidebar, _) = sidebarAt(const Place.overview());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: sidebar),
    );

    // The hosts sit at the foot of the labelled sidebar with their
    // reachability, so no host switcher needs opening first (D5).
    expect(find.text('Hosts'), findsOneWidget);
    expect(find.text('studio'), findsOneWidget);
    expect(find.text('unreachable 4m'), findsOneWidget);
    // The host that is answering says so, in the same words.
    expect(find.text('live'), findsOneWidget);
  });

  testWidgets('the wide layout draws one slim panel and no app bar', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(const Place.floor());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    expect(find.byTooltip('Expand the navigation'), findsOneWidget);
    for (final tip in [
      'Now',
      'Work',
      'Marshal',
      'Pull requests',
      'Automations',
      'Library',
      'Settings',
      'Open Fleet in TUI',
    ]) {
      // The bar's tray says Needs you too, so the panel's own row is looked
      // for inside the sidebar.
      expect(
        find.descendant(
          of: find.byType(Sidebar),
          matching: find.byTooltip(tip),
        ),
        findsOneWidget,
        reason: tip,
      );
    }
    expect(find.text('Projects'), findsNothing);
  });

  testWidgets('between narrow and medium the sidebar is the rail', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(800, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(const Place.floor());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    // It is the rail: no toggle offers a labelled panel and no label draws.
    expect(find.byTooltip('Expand the navigation'), findsNothing);
    expect(find.text('Projects'), findsNothing);
  });

  for (final width in [390.0, 1440.0]) {
    testWidgets('the shared navigation shows projects and work at $width', (
      tester,
    ) async {
      tester.view.physicalSize = Size(width, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final (shell, opened) = shellAt(const Place.floor());
      await tester.pumpWidget(
        EmberApp(brightness: Brightness.light, home: shell),
      );

      final narrow = width < Layout.narrow;
      if (!narrow) {
        await tester.tap(find.byTooltip('Expand the navigation'));
        await tester.pump();
      } else {
        // A phone keeps the projects and their threads under Chats.
        await tester.pumpWidget(
          EmberApp(
            brightness: Brightness.light,
            home: shellAt(const Place(PlaceKind.chats)).$1,
          ),
        );
      }
      final sidebar = find.byType(Sidebar);
      Finder row(String name) =>
          find.descendant(of: sidebar, matching: find.text(name));

      if (!narrow) {
        for (final name in [
          'Now',
          'Agents',
          'Projects',
          'Automations',
          'Library',
          'Open Fleet in TUI',
        ]) {
          expect(row(name), findsOneWidget);
        }
        // The workspace name is the bar's: the sidebar says `Marshal` once.
        expect(row('Marshal'), findsOneWidget);
      }
      if (narrow) {
        final running = find.widgetWithText(
          ThreadRow,
          'Reliable session recovery',
        );
        expect(tester.widget<ThreadRow>(running).status, Status.running);
        await tester.tap(running);
      } else {
        await tester.tap(row('Agents'));
      }
      await tester.pump();
      if (!narrow) {
        expect(opened, [const Place(PlaceKind.chats)]);
        expect(
          tester.getSize(find.byType(NavPanel)).width,
          Layout.sidebarLabelled,
        );
        await tester.tap(find.byTooltip('Collapse the navigation'));
        await tester.pump();
        expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
        expect(row('Projects'), findsNothing);
      }
    });
  }

  testWidgets('More is reachable to its end on a short phone', (tester) async {
    tester.view.physicalSize = const Size(390, 430);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, opened) = shellAt(const Place(PlaceKind.more));
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await tester.ensureVisible(find.text('Open Fleet in TUI'));
    await tester.ensureVisible(find.text('Library'));
    await tester.pump();
    await tester.tap(find.text('Library'));
    await tester.pump();

    expect(opened, [const Place(PlaceKind.library)]);
  });

  /// `/`'s intent: the search opens as a sheet on a wide window too, where the
  /// bar no longer draws one.
  Future<void> openSearch(WidgetTester tester) async {
    Actions.invoke(
      tester.element(find.byType(Sidebar).first),
      const FocusSearchIntent(),
    );
    await tester.pump();
    await tester.pump();
  }

  /// The popover's list, inside the search.
  Finder popoverRows() => find.descendant(
    of: find.byType(SearchPopover),
    matching: find.byType(Text),
  );

  testWidgets('typing the bar search lists what matches', (tester) async {
    // The labelled sidebar at or above `Layout.medium` (Studio redesign D8):
    // the tree's `Projects` label is drawn there beside the popover.
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(const Place.overview(), expanded: true);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'recover');
    await tester.pump();

    // What matches is listed: the thread whose title holds the word, with no
    // other thread or project of the tree's under it.
    final rows = tester.widgetList<Text>(popoverRows()).map((t) => t.data);
    expect(rows, contains('Reliable session recovery'));
    expect(rows, isNot(contains('Web studio contract')));
    expect(rows, isNot(contains('Bump the gate')));

    // The tree is still where it is: the search is a popover over the bar.
    expect(find.text('Projects'), findsOneWidget);
  });

  testWidgets('Enter opens the first match', (tester) async {
    final (shell, opened) = shellAt(const Place.overview());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'studio');
    await tester.pump();
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();

    // A thread is the first thing found: Enter opens it.
    expect(opened, [const Place(PlaceKind.thread, host: 'local', id: 'a-2')]);

    // And the search is put away, its query with it.
    await tester.pumpAndSettle();
    expect(find.byType(SearchPopover), findsNothing);
  });

  testWidgets('Escape empties the search and lets the keyboard go', (
    tester,
  ) async {
    // The labelled sidebar at or above `Layout.medium` (Studio redesign D8):
    // the tree's `Projects` label is drawn there beside the popover.
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, opened) = shellAt(const Place.overview(), expanded: true);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'recover');
    await tester.pump();
    expect(
      tester.widgetList<Text>(popoverRows()).map((t) => t.data),
      contains('Reliable session recovery'),
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    // The search is put away, and nothing was opened.
    await tester.pumpAndSettle();
    expect(opened, isEmpty);
    expect(find.byType(SearchPopover), findsNothing);
    expect(find.text('Projects'), findsOneWidget);
  });

  testWidgets('nothing matching says so', (tester) async {
    final (shell, _) = shellAt(const Place.overview());
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'zzz');
    await tester.pump();

    // One line, in the words of the thing searched for.
    expect(find.text('Nothing is called “zzz”'), findsOneWidget);
    expect(
      tester.widgetList<Text>(popoverRows()).map((t) => t.data),
      isNot(contains('Reliable session recovery')),
    );
  });

  testWidgets('the narrow bar has New and the search, and no drawer', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(600, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final (shell, _) = shellAt(const Place.overview(), onNew: () {});
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    // The compact bar draws the shell's chrome: the search icon and the page's
    // New beside its title. The Now tab stands for the needs-you tray.
    expect(find.byType(TopBar), findsOneWidget);
    expect(tester.widget<TopBar>(find.byType(TopBar)).compact, isTrue);
    expect(find.byTooltip('Projects and agents'), findsNothing);
    expect(find.byTooltip('Search'), findsOneWidget);
    expect(find.byTooltip('Needs you'), findsNothing);
    expect(find.byType(NewButton), findsOneWidget);
    // Icons alone share the title's row: no second row for one `+`.
    expect(find.byType(Wrap), findsNothing);
  });

  testWidgets(
    'the one search field and New are the bar\'s, not the sidebar\'s',
    (tester) async {
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final (shell, _) = shellAt(
        const Place.overview(),
        onNew: () {},
        expanded: true,
      );
      await tester.pumpWidget(
        EmberApp(brightness: Brightness.light, home: shell),
      );

      expect(find.byType(SearchPopover), findsNothing);
      expect(find.byType(SearchButton), findsOneWidget);
      expect(
        find.descendant(
          of: find.byType(StudioBar),
          matching: find.byType(SearchButton),
        ),
        findsOneWidget,
      );
      for (final widget in [SearchButton, Field, IconBtn]) {
        expect(
          find.descendant(
            of: find.byType(Sidebar),
            matching: widget == IconBtn
                ? find.byType(SplitBtn)
                : find.byType(widget),
          ),
          findsNothing,
        );
      }
      expect(
        find.descendant(
          of: find.byType(StudioBar),
          matching: find.byType(SplitBtn),
        ),
        findsOneWidget,
      );
    },
  );

  testWidgets('a work item or worker found in the bar opens it', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final opened = <(String, String)>[];
    final (shell, _) = shellAt(
      const Place.overview(),
      workItems: [
        FloorOrderSummary(
          host: 'studio-box',
          item: factoryItem(id: 'wo-1', title: 'Cache the reads'),
          code: 'WO-101',
          projectName: 'alpha',
          stage: Stage.implement,
          status: model.ThreadStatus.running,
          doneSteps: 0,
          totalSteps: 0,
          progressLabel: '',
          summaryLabel: '',
          summaryStatus: model.ThreadStatus.running,
          dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
        ),
      ],
      workers: const [
        RackSlot(
          slotCode: 'S01',
          host: 'studio-box',
          role: 'Reviewer',
          detail: 'Item',
          status: model.ThreadStatus.running,
          agentId: 'ag-2',
          itemId: 'wo-2',
        ),
      ],
      onOpenWorkItem: (host, item) => opened.add((host, item)),
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    // A part of the code, so the field's own text is not the row it finds.
    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'WO-10');
    await tester.pump();
    await tester.tap(
      find.descendant(
        of: find.byType(SearchPopover),
        matching: find.text('WO-101'),
      ),
    );
    await tester.pump();
    expect(opened, [('studio-box', 'wo-1')]);

    await openSearch(tester);
    await tester.enterText(find.byType(Field), 'reviewer');
    await tester.pump();
    await tester.tap(find.text('Work items'));
    await tester.pump();
    await tester.tap(
      find.descendant(
        of: find.byType(SearchPopover),
        matching: find.text('Reviewer'),
      ),
    );
    await tester.pump();
    expect(opened.last, ('studio-box', 'wo-2'));
  });

  testWidgets('/ opens the search in Settings, ready to type', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final focus = FocusNode();
    addTearDown(focus.dispose);
    final (shell, _) = shellAt(
      const Place(PlaceKind.settings),
      searchFocus: focus,
    );
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: shell),
    );

    expect(focus.hasFocus, isFalse);
    // Settings no longer refuses the intent.
    await openSearch(tester);
    expect(focus.hasFocus, isTrue);
  });

  testWidgets('the Studio hands the bar its store’s work, and opens a hit', (
    tester,
  ) async {
    // The composition root hands the Studio's shell the store's work items and
    // workers, and a work-item result opens the Floor's own item (plan, task 7).
    final wired = await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      factoryItems: [
        factoryItem(
          id: 'wo-1',
          title: 'Cache the reads',
          project: '/home/u/alpha',
          workers: [factoryWorker(agentId: 'a-1')],
        ),
      ],
    );
    final shell = tester.widget<Shell>(find.byType(Shell));
    expect(shell.workItems.map((order) => order.item.id), contains('wo-1'));
    expect(shell.workers, isNotEmpty);
    expect(wired.studio, isNotNull);

    shell.onOpenWorkItem!('local', 'wo-1');
    await tester.pump();

    final floor = tester.widget<FloorScreen>(find.byType(FloorScreen));
    expect(floor.model.selectedOrder?.item.id, 'wo-1');
  });

  testWidgets('a Floor inside the Shell draws one bar with the shell chrome', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    const place = Place.floor();
    final nav = shellNavFor(place);
    final floor = buildFloorModel(
      items: const [],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      now: shellNow,
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: nav,
          hosts: shellHosts,
          place: place,
          now: shellNow,
          onSelect: (_) {},
          onNew: () {},
          content: (_) => FloorScreen(
            model: floor,
            now: shellNow,
            onNewWorkOrder: () {},
            onAttachTui: (_) {},
          ),
        ),
      ),
    );
    await tester.pump();

    await tester.pump();

    // One bar above the whole window, and no second one over the Floor.
    expect(find.byType(StudioBar), findsOneWidget);
    expect(find.byType(TopBar), findsNothing);
    final bar = tester.widget<StudioBar>(find.byType(StudioBar));
    expect(bar.data.title, 'Work');
    expect(tester.getTopLeft(find.byType(StudioBar)), Offset.zero);
    expect(tester.getSize(find.byType(StudioBar)).width, 1200);
  });

  testWidgets('one row is filled for the open thread', (tester) async {
    const place = Place(PlaceKind.thread, host: 'local', id: 'a-1');
    // The fill is the open place alone: the thread's row, never its project's.
    final fixture = shellNavFor(place);
    final nav = NavModel(
      fixed: fixture.fixed,
      projects: [
        for (final project in fixture.projects)
          NavProject(
            id: project.id,
            name: project.name,
            current: project.current,
            earlierThreads: project.earlierThreads,
          ),
      ],
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SizedBox(
          width: Layout.sidebar,
          child: Sidebar(
            nav: nav,
            hosts: shellHosts,
            place: place,
            now: shellNow,
            column: true,
            onSelect: (_) {},
          ),
        ),
      ),
    );

    final fill = tokens().selected;
    final filled = [
      for (final box in tester.widgetList<DecoratedBox>(
        find.descendant(
          of: find.byType(Sidebar),
          matching: find.byType(DecoratedBox),
        ),
      ))
        if (box.decoration is BoxDecoration &&
            (box.decoration as BoxDecoration).color == fill)
          box,
    ];
    expect(filled, hasLength(1));

    // And the row it fills is the thread's: no `NavRow` is selected, because
    // the project whose thread is open is not where the person is.
    final rows = tester.widgetList<NavRow>(find.byType(NavRow));
    expect(rows.where((row) => row.selected), isEmpty);
    expect(
      tester
          .widgetList<ThreadRow>(find.byType(ThreadRow))
          .where((row) => row.selected),
      hasLength(1),
    );
  });

  testWidgets('the sidebar rows share one edge', (tester) async {
    final (sidebar, _) = sidebarAt(const Place.overview(), onAddProject: () {});
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: sidebar),
    );

    double left(Finder finder) => tester.getTopLeft(finder).dx;

    // One inset for everything the sidebar draws: a place's row starts at the
    // panel's edge, and the workspace name and the `Projects` label sit at the
    // inset a row's own content has.
    expect(find.byType(HostSwitcher), findsNothing);
    final edge = left(find.byType(NavRow).first);
    expect(left(find.text('Projects')), edge + Space.s4);
    expect(find.byTooltip('Add a project'), findsOneWidget);
  });

  testWidgets('the gauge names a nearly full provider and opens the panel', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    final asks = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(asks.dispose);

    // The readings the fake bridge does not serve: one provider's week window,
    // inside the plan at first and at 94% after.
    final usage = _UsageTransport();
    final plans = ProviderUsageModel(
      clientFor: (_) => BridgeClient(usage),
      allHosts: () => const ['local'],
      now: () => DateTime.utc(2026, 12, 13, 8),
    );
    addTearDown(plans.dispose);

    final inference = InferenceModel(
      usage: plans,
      healthFor: (_) => null,
      projectsFor: (_) => const [],
      clientFor: (_) => null,
      hosts: () => const ['local'],
      now: () => DateTime.utc(2026, 12, 13, 8),
    );
    addTearDown(inference.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: asks,
            plans: plans,
            inference: inference,
          ),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    await settle(tester);

    // Inside the plan the bar names nobody.
    expect(find.byType(GaugeButton), findsOneWidget);
    expect(find.text('Chatgpt 94%'), findsNothing);

    // The reading arrives after the place is drawn: no navigation and no other
    // store's event is needed to see the button say so.
    usage.hot = true;
    await tester.runAsync(() => plans.read());
    await tester.pump();
    expect(find.text('Chatgpt 94%'), findsOneWidget);

    // Tapping the button opens the panel, listing the providers' windows.
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle(const Duration(milliseconds: 100));
    expect(find.text('Chatgpt'), findsOneWidget);
    expect(find.text('Claude agent'), findsOneWidget);
    expect(find.text('Week'), findsNWidgets(2));
    expect(find.text('All usage'), findsOneWidget);
    expect(find.text('Change the order'), findsOneWidget);
  });

  testWidgets(
    'Studio defaults to FloorScreen and Rail TUI copies command with notice',
    (tester) async {
      tester.view.physicalSize = const Size(1000, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final clipboard = <String>[];
      final messenger = tester.binding.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
        if (call.method == 'Clipboard.setData') {
          final args = call.arguments as Map<dynamic, dynamic>;
          clipboard.add(args['text'] as String);
        }
        return null;
      });
      addTearDown(
        () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
      );

      final store = FleetStore(HostRegistry(discovery: () async => []));
      addTearDown(store.dispose);
      final asks = InboxModel(
        store,
        client: (host) => throw StateError('no host answers'),
      );
      addTearDown(asks.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(store: store, inbox: asks),
            initialPlace: const Place.floor(),
          ),
        ),
      );
      await tester.pump();

      expect(find.byType(FloorScreen), findsOneWidget);
      expect(find.byType(NavPanel), findsOneWidget);

      await tester.tap(find.byTooltip('Open Fleet in TUI'));
      await tester.pump();

      expect(clipboard, ['marshal fleet']);
      expect(find.text('Copied for TUI: marshal fleet'), findsOneWidget);

      await tester.tap(find.byTooltip('Dismiss'));
      await tester.pump();
      expect(find.text('Copied for TUI: marshal fleet'), findsNothing);
    },
  );

  testWidgets('New starts work in the first project', (tester) async {
    tester.view.physicalSize = const Size(600, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          // One thread, so the fleet draws its places rather than the state of
          // a fleet with nothing in it: New opens the project's conversation
          // inside the content area.
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project('/home/u/marshal'),
              fixture.clientFor('local'),
              host: 'local',
            ),
          ),
          initialPlace: const Place(PlaceKind.chats),
        ),
      ),
    );
    // The fleet store has a live stream and a clock, so nothing ever settles:
    // the Studio's own tests pump explicitly (test/ui/f2_flow_test).
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();

    await tester.tap(find.byTooltip('New'));
    await tester.pump();
    await tester.tap(find.text('New agent'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(find.text('Start a coding agent'), findsOneWidget);
  });

  testWidgets(
    'a project on two hosts offers both choices, and the chosen host gets the write',
    (tester) async {
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final started = await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/srv/alpha')],
            agents: [agent(id: 'a-1', project: '/srv/alpha')],
          ),
          FixtureHost(
            name: 'studio',
            kind: HostKind.server,
            projects: [project('/srv/alpha')],
            agents: [agent(id: 's-1', project: '/srv/alpha')],
          ),
        ], now: DateTime.utc(2026, 11, 17, 12)),
      );
      final fixture = started!;
      for (final bridge in fixture.bridges.values) {
        bridge
          ..reply(
            'GET',
            '/api/prompts/recent',
            const FakeReply(200, body: '{"prompts":[]}'),
          )
          ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'))
          ..reply(
            'POST',
            '/api/agents',
            const FakeReply(200, body: '{"agentId":"a-2"}'),
          );
      }
      await tester.runAsync(() => fixture.refresh());
      final inboxModel = inbox.InboxModel(
        fixture.store,
        client: fixture.clientFor,
      );
      addTearDown(inboxModel.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(
              store: fixture.store,
              inbox: inboxModel,
              newWorkFor: (host, root) => NewWorkModel.forProject(
                project(root),
                fixture.clientFor(host),
                host: host,
              ),
            ),
            initialPlace: const Place.conversation(id: '/srv/alpha'),
          ),
        ),
      );
      await settle(tester);

      // Both daemons list one root, so the link — which names no host — offers
      // the two host-qualified choices, and no composer (which writes) is drawn
      // before the person chooses (remote-studio F06).
      expect(find.text('alpha on local'), findsOneWidget);
      expect(find.text('alpha on studio'), findsOneWidget);
      expect(find.byType(ProjectComposer), findsNothing);

      await tester.tap(find.text('alpha on studio'));
      await tester.pump(const Duration(milliseconds: 400));
      await settle(tester);

      // The composer it opens is the studio daemon's: the write it makes lands
      // on that host's client and nowhere else.
      await tester.enterText(
        // The last field is the composer's: the bar's search comes first.
        find
            .descendant(
              of: find.byType(ProjectComposer),
              matching: find.byType(EditableText),
            )
            .last,
        'Fix the login redirect',
      );
      await tester.pump();
      await tester.tap(find.byTooltip('Send'));
      await settle(tester);

      List<String> writes(String host) => [
        for (final request in fixture.bridges[host]!.requests)
          if (request.method == 'POST') request.uri,
      ];
      expect(writes('studio'), contains('/api/agents'));
      expect(writes('local'), isEmpty);
    },
  );

  group('the fleet state (§7)', () {
    HostView host(String name, HostReach reach) => HostView(
      name: name,
      kind: HostKind.local,
      reach: reach,
      lastContact: shellNow,
    );

    StateKind? kindFor(List<HostView> hosts, {bool anyAgents = false}) =>
        fleetStateKind(
          read: true,
          failed: false,
          anyAgents: anyAgents,
          hosts: hosts,
        );

    test('a proxy refusal is unauthorized, never unreachable', () {
      expect(
        kindFor([host('local', HostReach.unauthorized)]),
        StateKind.unauthorized,
        reason:
            'a page the proxy refused must say so: reporting it as '
            'unreachability sends the reader to look at the wrong thing',
      );
    });

    test('a host nothing answers on is unavailable', () {
      expect(
        kindFor([host('local', HostReach.unreachable)]),
        StateKind.unavailable,
      );
    });

    test('a refusal explains a fleet of refusals better than a silence', () {
      expect(
        kindFor([
          host('local', HostReach.unreachable),
          host('studio', HostReach.unauthorized),
        ]),
        StateKind.unauthorized,
      );
    });

    test('a fleet still showing agents is stale, not a state page', () {
      expect(
        kindFor([
          host('local', HostReach.live),
          host('studio', HostReach.unauthorized),
        ], anyAgents: true),
        StateKind.stale,
      );
    });

    test('a fleet with nothing to show and no answers is empty or error', () {
      expect(kindFor([]), StateKind.empty);
      expect(
        fleetStateKind(read: true, failed: true, anyAgents: false, hosts: []),
        StateKind.error,
      );
      expect(
        fleetStateKind(
          read: false,
          failed: false,
          anyAgents: false,
          hosts: [host('local', HostReach.live)],
        ),
        StateKind.loading,
      );
    });
  });

  group('the Floor state (§7)', () {
    HostView host(HostReach reach) => HostView(
      name: 'local',
      kind: HostKind.local,
      reach: reach,
      lastContact: shellNow,
    );

    Future<(FactoryStore, List<HostView>)> factoryOver({
      required bool loadFirst,
      required bool failNow,
    }) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      if (loadFirst) await factory.refresh('local');
      if (failNow) {
        fixture.bridges['local']!.reply(
          'GET',
          '/api/factory/items',
          const FakeReply(
            502,
            headers: {'content-type': 'application/json'},
            body: '{"error":"the daemon is not answering"}',
          ),
        );
        await factory.refresh('local');
      }
      return (factory, [host(HostReach.live)]);
    }

    test(
      'a first read that failed is one error, never empty or stale',
      () async {
        final (factory, hosts) = await factoryOver(
          loadFirst: false,
          failNow: true,
        );
        final (state, detail) = floorStateKind(
          fleet: null,
          fleetFailure: null,
          factory: factory,
          hosts: hosts,
          hasOrders: false,
        );
        expect(state, StateKind.error);
        expect(detail, 'the daemon is not answering');
      },
    );

    test(
      'even a fleet that reads as stale gives a first failure as an error',
      () async {
        final (factory, hosts) = await factoryOver(
          loadFirst: false,
          failNow: true,
        );
        final (state, _) = floorStateKind(
          fleet: StateKind.stale,
          fleetFailure: null,
          factory: factory,
          hosts: hosts,
          hasOrders: false,
        );
        expect(state, StateKind.error);
      },
    );

    test(
      'a refresh that failed over orders keeps them, marked stale',
      () async {
        final (factory, hosts) = await factoryOver(
          loadFirst: true,
          failNow: true,
        );
        expect(factory.byId('local', 'item-1'), isNotNull);
        final (state, detail) = floorStateKind(
          fleet: null,
          fleetFailure: null,
          factory: factory,
          hosts: hosts,
          hasOrders: true,
        );
        expect(state, StateKind.stale);
        expect(detail, 'the daemon is not answering');
      },
    );

    test('a read that worked draws the floor as it is', () async {
      final (factory, hosts) = await factoryOver(
        loadFirst: true,
        failNow: false,
      );
      expect(
        floorStateKind(
          fleet: null,
          fleetFailure: null,
          factory: factory,
          hosts: hosts,
          hasOrders: true,
        ),
        (null, null),
      );
    });
  });

  testWidgets('a session\'s thread place opens the session thread', (
    tester,
  ) async {
    // The session's id is not an agent's: the place resolves through the
    // fleet's index, which lists the sessions the bridge holds (P7).
    final fixture = await _fixtureListingSession(tester);
    await _pumpSessionPlace(tester, fixture, storeFor: _emptyStore);

    final screen = find.byType(ThreadScreen);
    expect(screen, findsOneWidget, reason: 'a session is a thread of its own');
    // The title is the bar's, which draws it a frame after the page.
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(StudioBar),
        matching: find.text('Fix the login bug'),
      ),
      findsWidgets,
      reason: 'the session is called by its own title',
    );
    expect(
      find.descendant(
        of: find.byType(StudioBar),
        matching: find.textContaining('Other agent'),
      ),
      findsWidgets,
      reason: 'the header names the thread\'s kind',
    );
  });

  testWidgets('a planning thread is found after a reload', (tester) async {
    // A planning thread is one of the fleet's agents (external agents plan 5),
    // so a Studio that never started it — the page a reload leaves — still
    // names its place, and opens it as an agent's thread.
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [
            agent(
              id: 'a-7',
              project: '/home/u/marshal',
              name: 'Plan the login redirect',
              planning: true,
            ),
          ],
        ),
      ]),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            threadStore: (thread) => _emptyStore(thread.id),
          ),
          initialPlace: const Place(PlaceKind.thread, host: 'local', id: 'a-7'),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();

    final screen = find.byType(ThreadScreen);
    expect(screen, findsOneWidget, reason: 'the fleet alone names the thread');
    // The title is the bar's, which draws it a frame after the page.
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(StudioBar),
        matching: find.text('Plan the login redirect'),
      ),
      findsWidgets,
      reason: "the thread is called by the agent's own name",
    );
  });

  testWidgets('a thread opens at the chosen density', (tester) async {
    // Finding 4: Settings' General section chose what a transcript starts as,
    // so every thread the Studio opens begins at it. A thread's own switch is
    // the only thing that overrides it, and it overrides it for that thread
    // alone.
    final fixture = await _fixtureListingSession(tester);
    await _pumpSessionPlace(
      tester,
      fixture,
      storeFor: _emptyStore,
      density: Density.full,
    );

    final screen = tester.widget<ThreadScreen>(find.byType(ThreadScreen));
    expect(screen.view.density, Density.full);
  });

  testWidgets('a gone session offers reopen', (tester) async {
    // The session was closed while idle: the bridge answers the snapshot with
    // a 404, so the thread screen offers to open it again (P7 decisions 5–7).
    final fixture = await _fixtureListingSession(tester);
    var opens = 0;
    final store = StackStore(
      fixture.clientFor('local'),
      'sess_1',
      fetcher: (sessionId, subagentId) async =>
          throw BridgeFailure(404, '{"error":"no such session"}'),
      events: _quietStream,
      opener: () async {
        opens++;
      },
    );

    await _pumpSessionPlace(tester, fixture, storeFor: (_) => store);
    // The open, the fetch and the store's notification take more than the two
    // frames the place itself needs.
    await tester.pump();
    await tester.pump();
    expect(store.status, StackStatus.gone);
    expect(opens, 1, reason: 'the place opened the session before reading it');

    // The screen reads its store when it builds, and the store answered after
    // those frames: one more build of the same place draws its answer.
    await _pumpSessionPlace(tester, fixture, storeFor: (_) => store);

    expect(find.text('This agent was closed while idle.'), findsOneWidget);
    expect(find.text('Reopen'), findsOneWidget);

    await tester.tap(find.text('Reopen'));
    await tester.pump();
    await tester.pump();

    expect(opens, 2, reason: 'Reopen opens the session again');
  });

  // The fresh-window cases (plan 3.1). A person opens a link on a device that
  // never had this work open: a plan run is not in any fleet list, and a
  // session the fleet lists is closed. What each place shows — the screen, its
  // journal and a next action that works — is the subject here.
  testWidgets('a fresh window opens a plan run and answers its question', (
    tester,
  ) async {
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ]),
    ))!;
    // The run list carries the digest; the agent's own row is not a thread the
    // place could resolve from, so the run's id and digest are all there is.
    fixture.serve('local', '/api/runs', [
      {
        'agentId': 'a-1',
        'name': 'Fix the login bug',
        'project': '/home/u/marshal',
        'run': runDigest(),
        'at': 1763352000000,
      },
    ]);
    fixture.bridges['local']!.reply(
      'POST',
      '/api/runs/a-1/answer',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: '{}',
      ),
    );
    await tester.runAsync(() => fixture.refresh());

    await _pumpFreshWindow(
      tester,
      fixture,
      const Place.run(id: 'a-1'),
      answerRunFor: (host, agentID, answer) =>
          fixture.clientFor(host).answerRun(agentID, answer),
    );

    expect(find.byType(RunScreen), findsOneWidget);
    expect(find.text('Ship the login fix'), findsWidgets);
    expect(find.text('Merge the change?'), findsOneWidget);

    // The next action works: answering the question posts to the run's route.
    await tester.tap(find.text('Answer'));
    await tester.pump();
    await tester.pump();
    await tester.enterText(find.byType(EditableText).last, 'Merge it');
    await tester.pump();
    await tester.tap(find.text('Answer').last);
    await settle(tester);

    expect(
      fixture
          .requests('local')
          .where((r) => r.method == 'POST' && r.uri == '/api/runs/a-1/answer'),
      hasLength(1),
    );
  });

  testWidgets('a fresh window opens a closed session and reopens it', (
    tester,
  ) async {
    // The fleet lists the session and says it is closed: nothing about it is
    // in a window that never opened it.
    final fixture = await _fixtureListingSession(tester, open: false);
    var opens = 0;
    final store = StackStore(
      fixture.clientFor('local'),
      'sess_1',
      fetcher: (sessionId, subagentId) async =>
          throw BridgeFailure(404, '{"error":"no such session"}'),
      events: _quietStream,
      opener: () async {
        opens++;
      },
    );

    await _pumpFreshWindow(
      tester,
      fixture,
      const Place(PlaceKind.thread, host: 'local', id: 'sess_1'),
      threadStore: (_) => store,
    );
    // The place opens the session, reads it, and draws the store's answer.
    await tester.pump();
    await tester.pump();
    await _pumpFreshWindow(
      tester,
      fixture,
      const Place(PlaceKind.thread, host: 'local', id: 'sess_1'),
      threadStore: (_) => store,
    );

    expect(find.text('This agent was closed while idle.'), findsOneWidget);

    await tester.tap(find.text('Reopen'));
    await tester.pump();
    await tester.pump();

    expect(opens, greaterThan(1), reason: 'the closed session reopened');
  });

  testWidgets('a fresh window says the owner is away, not that work is gone', (
    tester,
  ) async {
    // The host holding it does not answer. "No host lists that run" would be a
    // lie about work this window simply could not read.
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ]),
    ))!;
    await tester.runAsync(() => fixture.refresh());

    await _pumpFreshWindow(
      tester,
      fixture,
      const Place.run(id: 'r-1'),
      ownerFor: (_) async => const OwnerRead.unreachable(),
    );

    expect(find.textContaining('is unreachable'), findsOneWidget);
    expect(find.textContaining('No host in this fleet lists'), findsNothing);
    expect(find.byType(RunScreen), findsNothing);
  });

  testWidgets(
    'Settings sidebar omits thread search and duplicate host switcher',
    (tester) async {
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final (shell, _) = hostShellAt(const Place(PlaceKind.settings));
      await tester.pumpWidget(
        EmberApp(brightness: Brightness.light, home: shell),
      );
      await tester.pump();

      final sidebar = find.byType(Sidebar);
      expect(sidebar, findsOneWidget);
      expect(
        find.descendant(of: sidebar, matching: find.byType(HostSwitcher)),
        findsNothing,
      );
      expect(
        find.descendant(of: sidebar, matching: find.byType(Field)),
        findsNothing,
      );
      // The search is the bar's now, above the content, on every place.
      expect(
        find.descendant(
          of: sidebar,
          matching: find.text('Search places and work'),
        ),
        findsNothing,
      );
      // The content area's own host switcher remains intact.
      expect(find.byType(HostSwitcher), findsOneWidget);
    },
  );

  testWidgets(
    'Copied for TUI banner stays visible past 5s and dismisses at 6s',
    (tester) async {
      tester.view.physicalSize = const Size(1000, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final messenger = tester.binding.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
        return null;
      });
      addTearDown(
        () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
      );

      final store = FleetStore(HostRegistry(discovery: () async => []));
      addTearDown(store.dispose);
      final asks = InboxModel(
        store,
        client: (host) => throw StateError('no host answers'),
      );
      addTearDown(asks.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(store: store, inbox: asks),
            initialPlace: const Place.floor(),
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.byTooltip('Open Fleet in TUI'));
      await tester.pump();
      expect(find.text('Copied for TUI: marshal fleet'), findsOneWidget);

      await tester.pump(const Duration(seconds: 5));
      expect(find.text('Copied for TUI: marshal fleet'), findsOneWidget);

      await tester.pump(const Duration(seconds: 1));
      expect(find.text('Copied for TUI: marshal fleet'), findsNothing);
    },
  );

  testWidgets(
    'Factory floor waits for orders but renders before optional reads',
    (tester) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final fixture = (await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            factoryItems: [factoryItem(title: 'First factory order')],
          ),
        ]),
      ))!;
      final factory = FactoryStore(fixture.registry);
      addTearDown(factory.dispose);
      final asks = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(asks.dispose);
      final discovery = Completer<void>();
      final audit = Completer<FleetAudit>();
      final recent = Completer<List<SharedPlace>>();
      final usage = <String, Completer<FleetUsage>>{};
      var readRecent = false;
      var readAudit = false;

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(
              store: fixture.store,
              factory: factory,
              inbox: asks,
              read: () => discovery.future,
              memory: ProjectMemory(
                shared: SharedPlaces(
                  read: () {
                    readRecent = true;
                    return recent.future;
                  },
                  remember: (_) async {},
                ),
              ),
              readAudit: (_) {
                readAudit = true;
                return audit.future;
              },
              readUsage: (_, {by = 'project'}) =>
                  (usage[by] = Completer<FleetUsage>()).future,
            ),
            initialPlace: const Place.floor(),
          ),
        ),
      );
      FloorScreen floor() =>
          tester.widget<FloorScreen>(find.byType(FloorScreen));
      expect(floor().state, StateKind.loading);
      expect(readRecent, isFalse);
      expect(readAudit, isFalse);
      expect(usage, isEmpty);

      discovery.complete();
      await tester.pump();
      expect(floor().state, StateKind.loading);
      expect(
        find.text('No active work items on the factory floor.'),
        findsNothing,
      );
      expect(readRecent, isTrue);
      expect(readAudit, isTrue);
      expect(usage.keys, unorderedEquals(['project', 'day', 'role']));

      await tester.runAsync(() => factory.refresh('local'));
      await tester.pump();
      expect(floor().state, isNull);
      expect(find.text('First factory order'), findsWidgets);
      expect(recent.isCompleted, isFalse);
      expect(audit.isCompleted, isFalse);

      recent.complete([]);
      audit.complete(const FleetAudit());
      for (final MapEntry(:key, :value) in usage.entries) {
        value.complete(FleetUsage(by: key));
      }
      await tester.pump();
    },
  );

  testWidgets('New work item on Factory floor opens New work item modal', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project(root),
              fixture.clientFor(host),
              host: host,
            ),
          ),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();

    await tester.tap(find.text('New work item'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(find.byType(Sheet), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('New work item'),
      ),
      findsOneWidget,
    );
    expect(find.text('Work item brief'), findsOneWidget);
    expect(find.text('Review plan'), findsOneWidget);
    expect(find.text('Start a coding agent'), findsNothing);
    expect(find.byTooltip('Send'), findsNothing);
  });

  group('Floor popup transcript modal', () {
    Future<({ModelFixture fixture, FactoryStore factory, InboxModel inbox})>
    pumpFloorStudio(
      WidgetTester tester, {
      List<String>? clipboard,
      bool parked = false,
      List<FactoryEffect> effects = const [],
      ParkedTranscriptStore Function(String host, String agentId)?
      parkedTranscriptFor,
      List<String>? sessionReads,
    }) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      if (clipboard != null) {
        final messenger = tester.binding.defaultBinaryMessenger;
        messenger.setMockMethodCallHandler(SystemChannels.platform, (
          call,
        ) async {
          if (call.method == 'Clipboard.setData') {
            final args = call.arguments as Map<dynamic, dynamic>;
            clipboard.add(args['text'] as String);
          }
          return null;
        });
        addTearDown(
          () =>
              messenger.setMockMethodCallHandler(SystemChannels.platform, null),
        );
      }

      final item = factoryItem(
        id: 'wo-impl',
        title: 'Factory floor live modal',
        state: 'implementing',
        project: '/home/u/marshal',
        workers: [
          factoryWorker(
            agentId: 'ag-impl',
            sessionId: 'sess-impl',
            role: 'implementer',
            parked: parked,
          ),
        ],
        effects: effects,
      );
      final started = await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/marshal')],
            agents: [agent(id: 'a-1', project: '/home/u/marshal')],
            factoryItems: [item],
          ),
        ], now: DateTime.utc(2026, 11, 17, 12)),
      );
      final fixture = started!;
      await tester.runAsync(() => fixture.refresh());
      final factoryStore = FactoryStore(
        fixture.registry,
        now: fixture.clock.now,
      );
      addTearDown(factoryStore.dispose);
      await tester.runAsync(() => factoryStore.refresh('local'));

      final inboxModel = inbox.InboxModel(
        fixture.store,
        client: fixture.clientFor,
      );
      addTearDown(inboxModel.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(
              store: fixture.store,
              inbox: inboxModel,
              factory: factoryStore,
              readPreference: (key) => switch (key) {
                floorFoldedPreference => floorFoldedValue(const {
                  'workers': false,
                  'rack': false,
                  'rack:parked': false,
                }),
                // Pinned, so the item is the docked panel these tests are about
                // (floor-attention D6).
                floorPinnedPreference => 'true',
                _ => null,
              },
              threadStore: (thread) {
                sessionReads?.add(thread.id);
                return _emptyStore(thread.id);
              },
              parkedTranscriptFor: parkedTranscriptFor,
            ),
            initialPlace: const Place.floor(),
          ),
        ),
      );
      for (var i = 0; i < 6; i++) {
        await tester.pump();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
      }
      await tester.pump();

      return (fixture: fixture, factory: factoryStore, inbox: inboxModel);
    }

    testWidgets(
      'clicking worker slot in WorkerRack opens popup transcript modal with Copy TUI cmd',
      (tester) async {
        final clipboard = <String>[];
        await pumpFloorStudio(tester, clipboard: clipboard);

        await tester.tap(
          find.descendant(
            of: find.byType(WorkerRack),
            matching: find.text('Implementer'),
          ),
        );
        await tester.pump();

        expect(find.byType(Sheet), findsOneWidget);
        expect(find.byType(Transcript), findsOneWidget);
        expect(find.text('Copy TUI cmd'), findsOneWidget);
        expect(find.byType(FloorScreen), findsOneWidget);

        await tester.tap(find.text('Copy TUI cmd'));
        await tester.pump();

        expect(clipboard, ['marshal attach ag-impl']);
        expect(
          find.text('Copied for TUI: marshal attach ag-impl'),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'a parked worker opens its stored transcript, marked parked, and never follows its session',
      (tester) async {
        final sessionReads = <String>[];
        final asked = <String>[];
        await pumpFloorStudio(
          tester,
          parked: true,
          sessionReads: sessionReads,
          parkedTranscriptFor: (host, agentId) {
            asked.add('$host/$agentId');
            return ParkedTranscriptStore.preset(
              status: ParkedTranscriptStatus.ready,
              snapshot: StackSnapshot(
                sessionID: 'sess-impl',
                rev: 1,
                roots: const [],
                nodes: const [],
              ),
              readAt: DateTime.utc(2026, 11, 17, 11, 56),
            );
          },
        );

        await tester.tap(
          find.descendant(
            of: find.byType(WorkerRack),
            matching: find.text('Implementer'),
          ),
        );
        await tester.pump();

        expect(find.byType(Sheet), findsOneWidget);
        expect(find.text('Parked · not live'), findsOneWidget);
        expect(find.byType(Transcript), findsOneWidget);
        expect(asked, ['local/ag-impl']);
        expect(sessionReads, isEmpty);
      },
    );

    testWidgets(
      'a parked worker whose transcript cannot be read says so, not an error page',
      (tester) async {
        final sessionReads = <String>[];
        await pumpFloorStudio(
          tester,
          parked: true,
          sessionReads: sessionReads,
          parkedTranscriptFor: (host, agentId) => ParkedTranscriptStore(
            () async => FactoryWorkerTranscript(
              agentID: agentId,
              state: 'unavailable',
              reason: 'The worker ran in a container.',
            ),
          ),
        );

        await tester.tap(
          find.descendant(
            of: find.byType(WorkerRack),
            matching: find.text('Implementer'),
          ),
        );
        await tester.pump();
        await tester.pump();

        expect(
          find.text('The saved transcript is not available'),
          findsOneWidget,
        );
        expect(
          find.textContaining('The worker ran in a container.'),
          findsOneWidget,
        );
        expect(find.byType(Transcript), findsNothing);
        expect(sessionReads, isEmpty);
      },
    );

    testWidgets('a worker the route calls running opens its live one', (
      tester,
    ) async {
      final sessionReads = <String>[];
      var asked = 0;
      await pumpFloorStudio(
        tester,
        sessionReads: sessionReads,
        parkedTranscriptFor: (host, agentId) {
          asked++;
          return ParkedTranscriptStore(
            () async =>
                FactoryWorkerTranscript(agentID: agentId, state: 'live'),
          );
        },
      );

      await tester.tap(
        find.descendant(
          of: find.byType(WorkerRack),
          matching: find.text('Implementer'),
        ),
      );
      await tester.pump();
      await tester.pump();

      expect(find.byType(Transcript), findsNothing);
      expect(find.text('Starting'), findsOneWidget);
      expect(find.text('Start an agent'), findsNothing);
      expect(find.text('Parked · not live'), findsNothing);
      expect(find.text('Copy TUI cmd'), findsOneWidget);
      expect(asked, 1);
      expect(sessionReads, isNotEmpty);
    });

    testWidgets(
      'a worker the record calls finished but the route calls live shows '
      'the live body',
      (tester) async {
        final sessionReads = <String>[];
        var asked = 0;
        await pumpFloorStudio(
          tester,
          effects: [
            factoryEffect(
              'spawn',
              id: 'effect-implementer',
              status: 'completed',
            ),
          ],
          sessionReads: sessionReads,
          parkedTranscriptFor: (host, agentId) {
            asked++;
            return ParkedTranscriptStore(
              () async =>
                  FactoryWorkerTranscript(agentID: agentId, state: 'live'),
            );
          },
        );

        await tester.tap(
          find.descendant(
            of: find.byType(WorkerRack),
            matching: find.text('Implementer'),
          ),
        );
        await tester.pump();
        await tester.pump();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 30)),
        );
        await tester.pump();

        expect(asked, 1);
        expect(find.text('This worker has not said anything.'), findsOneWidget);
        expect(find.text('Parked · not live'), findsNothing);
        expect(sessionReads, isNotEmpty);
      },
    );

    testWidgets(
      'a resumed worker\u2019s status words say running, and its session is '
      'read',
      (tester) async {
        final sessionReads = <String>[];
        await pumpFloorStudio(
          tester,
          effects: [
            factoryEffect(
              'spawn',
              id: 'effect-implementer',
              status: 'completed',
            ),
            factoryEffect('park', id: 'effect-park', status: 'completed'),
            factoryEffect('resume', id: 'effect-resume', status: 'completed'),
            factoryEffect(
              'implement',
              id: 'effect-working',
              status: 'dispatched',
            ),
          ],
          sessionReads: sessionReads,
        );

        await tester.tap(
          find.descendant(
            of: find.byType(WorkerRack),
            matching: find.text('Implementer'),
          ),
        );
        await tester.pump();

        // The status word is Running, from the step the worker resumed into,
        // not ready from the spawn that completed long ago.
        expect(
          find.descendant(
            of: find.byType(Sheet),
            matching: find.byWidgetPredicate(
              (widget) =>
                  widget is Dot &&
                  widget.status == Status.running &&
                  widget.tooltip == Status.running.word,
            ),
          ),
          findsWidgets,
        );
        expect(find.byType(Transcript), findsOneWidget);
        expect(find.text('Parked · not live'), findsNothing);
        expect(sessionReads, isNotEmpty);
      },
    );
  });

  testWidgets('opening an item writes the link without pushing history', (
    tester,
  ) async {
    final calls = <({String method, Object? arguments})>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      calls.add((method: call.method, arguments: call.arguments));
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );

    // The address is the router's, so the screen is pumped under it
    // (architecture.md §3).
    await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      routed: true,
    );
    calls.clear();

    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Plan order'),
      ),
    );
    await tester.pump();

    // floor-attention D10: the open item is in the address, and it replaces the
    // Floor's entry rather than stacking on it.
    final written = calls
        .where((call) => call.method == 'routeInformationUpdated')
        .toList();
    expect(written, hasLength(1), reason: '$calls');
    final arguments = written.single.arguments! as Map<Object?, Object?>;
    expect(arguments['uri'], '/work/local/wo-plan');
    expect(
      arguments['replace'],
      isTrue,
      reason: 'Back leaves the Floor rather than closing the item',
    );
  });

  testWidgets('an old timeline link opens Factory view', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: StartPlace(Place.work(view: 'timeline')),
    );
    await tester.pump();
    expect(find.byType(FloorFactoryView), findsOneWidget);
    expect(find.text('What waits for what'), findsOneWidget);
  });

  testWidgets('an old queue link opens the list', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: StartPlace(Place.work(view: 'queue')),
    );
    await tester.pump();
    expect(find.byType(FloorList), findsOneWidget);
    expect(find.byType(FloorFactoryView), findsNothing);
  });

  testWidgets('an old timeline link followed while Work is mounted opens '
      'Factory view without a build error', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      routed: true,
    );
    expect(find.byType(FloorList), findsOneWidget);

    // Following `/work?view=timeline` while the list is already on screen is
    // the path Back and a notification take; the shell rewrites the address to
    // the canonical `?view=factory`, which must not dirty it mid-build.
    final router = GoRouter.of(tester.element(find.byType(FloorList)));
    router.go('/work?view=timeline');
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(tester.takeException(), isNull);
    expect(find.byType(FloorFactoryView), findsOneWidget);
    expect(find.byType(FloorList), findsNothing);
  });

  testWidgets('a saved grouping changes nothing', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      keptPreferences: const {
        'floor.grouping': 'stage',
        'floor.grouping.stage': 'stage',
      },
    );
    final list = tester.widget<FloorList>(find.byType(FloorList));
    expect(list.groups, isNotEmpty);
    // The list is always cut by who has the next move: no stage or programme
    // group, and no control naming one.
    for (final group in list.groups) {
      expect(group.key, isNot(startsWith('stage:')));
      expect(group.key, isNot(startsWith('programme:')));
    }
    expect(find.text('Stage'), findsNothing);
    expect(find.text('Programme'), findsNothing);
    expect(find.text('Waiting on'), findsNothing);
  });

  testWidgets('the Work path leads back from Factory view', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: StartPlace(Place.work(view: 'factory')),
      routed: true,
    );
    expect(find.byType(FloorFactoryView), findsOneWidget);
    // The bar's path is `Work / Factory view`.
    final work = find.text('Work');
    expect(work, findsWidgets);
    await tester.tap(work.last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(find.byType(FloorList), findsOneWidget);
    expect(find.byType(FloorFactoryView), findsNothing);
  });

  testWidgets('opening Factory view reads the timelines and closing it stops '
      'them', (tester) async {
    final result = await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
    );
    final fixture = result.fixture;
    int implReads() => fixture
        .requests('local')
        .where((r) => r.uri.contains('/items/wo-impl/timeline'))
        .length;
    // The list reads no item timelines for a queued item.
    expect(implReads(), 0);

    await tester.tap(find.text('Factory view').last);
    await settle(tester);
    expect(find.byType(FloorFactoryView), findsOneWidget);
    expect(
      implReads(),
      greaterThan(0),
      reason: 'Factory view reads the timelines it draws',
    );

    // Leaving stops the reads: the factory no longer polls the timeline
    // selection the page installed.
    await tester.tap(find.text('Work').last);
    await settle(tester);
    expect(find.byType(FloorList), findsOneWidget);
    final afterClose = implReads();
    await tester.runAsync(() => result.factory.refresh('local'));
    await settle(tester);
    expect(
      implReads(),
      afterClose,
      reason: 'no timeline reads once Factory view closes',
    );
  });

  testWidgets('Factory view opened by its address reads the timelines once '
      'the items load', (tester) async {
    final result = await _pumpQuietStudio(
      tester,
      startPage: StartPlace(Place.work(view: 'factory')),
    );
    await settle(tester);
    final implReads = result.fixture
        .requests('local')
        .where((r) => r.uri.contains('/items/wo-impl/timeline'))
        .length;
    expect(find.byType(FloorFactoryView), findsOneWidget);
    expect(
      implReads,
      greaterThan(0),
      reason: 'Factory view reads the timelines it draws once its items load',
    );
  });

  testWidgets('choosing a range reads from that range', (tester) async {
    final result = await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
    );
    final fixture = result.fixture;
    await tester.tap(find.text('Factory view').last);
    await settle(tester);
    await tester.tap(find.text('3 d'));
    await settle(tester);
    final reads = fixture
        .requests('local')
        .where((r) => r.uri.contains('/items/wo-impl/timeline'))
        .toList();
    expect(reads, isNotEmpty);
    final since = Uri.parse(reads.last.uri).queryParameters['since'];
    expect(since, isNotNull);
    final age = fixture.clock.now().difference(DateTime.parse(since!));
    expect(
      age.inHours,
      closeTo(72, 1),
      reason: 'the 3 d range is read as three days before now',
    );
  });

  testWidgets('an item selected on Work is kept through the Queue', (
    tester,
  ) async {
    final written = <String>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      if (call.method == 'routeInformationUpdated') {
        final arguments = call.arguments as Map<Object?, Object?>;
        written.add(arguments['uri']! as String);
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );
    await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      routed: true,
    );

    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Plan order'),
      ),
    );
    await tester.pump();
    expect(written.last, '/work/local/wo-plan');

    // Moving to the Queue keeps the item, and closing it keeps the Queue.
    await openQueue(tester);
    expect(written.last, '/work/local/wo-plan?view=factory');
    expect(find.byType(FloorFactoryView), findsOneWidget);

    await showItems(tester);
    expect(written.last, '/work/local/wo-plan');
    expect(find.byType(WorkItemScreen), findsOneWidget);
  });

  testWidgets('Resume on a paused item on Work posts resume through the '
      'shell wiring', (tester) async {
    final paused = factoryItem(
      id: 'wo-paused',
      title: 'Paused for the freeze',
      state: 'stopped',
    );
    final wired = await _pumpQuietStudio(
      tester,
      startPage: const StartPlace(Place.floor()),
      factoryItems: [paused],
      factoryStatuses: {
        'wo-paused': FactoryItemStatus(
          itemID: 'wo-paused',
          waitingSince: '2026-11-17T09:00:00Z',
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '',
          actions: const ['resume', 'close'],
        ),
      },
    );
    wired.fixture.servePost(
      'local',
      '/api/factory/items/wo-paused/commands',
      factoryItem(id: 'wo-paused', title: 'Paused for the freeze').toJson(),
    );

    // The item is listed under Paused (folded by default, so open it).
    expect(find.text('Paused'), findsWidgets);
    await tester.tap(find.text('Paused').first);
    await tester.pump();
    expect(find.text('Paused for the freeze'), findsWidgets);
    await tester.tap(find.text('Resume').first);
    await settle(tester);

    final posts = wired.fixture
        .requests('local')
        .where(
          (r) =>
              r.method == 'POST' &&
              r.uri == '/api/factory/items/wo-paused/commands',
        );
    expect(posts, hasLength(1));
    expect(posts.single.body, contains('"kind":"resume"'));
  });

  testWidgets('a link to a missing item says so', (tester) async {
    await _pumpQuietStudio(
      tester,
      startPage: StartPlace(Place.floorWithItem('local', 'wo-gone')),
    );
    // The item a notification named is not on this host any more: one line
    // says so, and the Floor opens with nothing selected (D10).
    expect(
      find.text('That work item is no longer on this host'),
      findsOneWidget,
    );
    expect(find.byType(FloorItemView), findsNothing);
  });

  testWidgets('shell notification keeps the quiet rows', (tester) async {
    final wired = await _pumpQuietStudio(tester);
    final fixture = wired.fixture;
    final studio = wired.studio;

    Future<void> repump(Brightness brightness) async {
      await tester.pumpWidget(EmberApp(brightness: brightness, home: studio));
      await tester.pump();
    }

    /// The list holds one row per work item, and no item twice: two daemons can
    /// hold work whose ids read the same, so the host is part of the identity.
    void expectOneRowPerItem() {
      final ids = _shellRows(tester);
      expect(ids, hasLength(5));
      expect(ids.toSet(), hasLength(5));
    }

    void expectHolds(Set<_ShellRowId> before) =>
        expect(_shellRows(tester).toSet(), before);

    void expectCurrentSelection({bool beside = true}) {
      final floor = tester.widget<FloorScreen>(find.byType(FloorScreen));
      final selected = floor.model.selectedOrder?.item.id;
      expect(selected, isNotNull);
      expect(
        _shellRows(tester).where((row) => row.$2 == selected),
        hasLength(1),
      );
      if (beside) {
        expect(
          tester.widget<WorkItemScreen>(find.byType(WorkItemScreen)).item.id,
          selected,
        );
      }
    }

    expectOneRowPerItem();
    expectCurrentSelection();
    final beforeNotice = _shellRows(tester).toSet();

    await _sendQuietDelta(tester, fixture);

    // The frame said nothing about this floor: its rows are the ones it had.
    expectHolds(beforeNotice);
    expectOneRowPerItem();
    expectCurrentSelection();

    final beforeQueue = _shellRows(tester).toSet();
    // List, Timeline, Queue (floor-attention D1).
    await openQueue(tester);
    expect(find.byType(FloorFactoryView), findsOneWidget);
    await showItems(tester);

    expectHolds(beforeQueue);
    expectOneRowPerItem();
    expectCurrentSelection();

    final beforeTheme = _shellRows(tester).toSet();
    await repump(Brightness.dark);
    expectHolds(beforeTheme);
    expectOneRowPerItem();
    expectCurrentSelection();

    tester.view.physicalSize = const Size(600, 900);
    await repump(Brightness.dark);
    expectHolds(beforeTheme);
    // A phone draws Work under its large title; no page is beside it.
    expect(find.byType(TopBar), findsNothing);
    expect(find.byType(WorkItemScreen), findsNothing);
    expectOneRowPerItem();
    expectCurrentSelection(beside: false);
  });

  testWidgets('a stale mark comes and goes over the same page', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final builds = <int>[];
    StateKind? state;
    late StateSetter rebuild;
    const place = Place.overview();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: StatefulBuilder(
          builder: (context, setState) {
            rebuild = setState;
            return Shell(
              nav: shellNavFor(place),
              hosts: shellHosts,
              place: place,
              state: state,
              now: shellNow,
              onSelect: (_) {},
              content: (_) => _BuildProbe(builds),
            );
          },
        ),
      ),
    );
    await tester.pump();
    expect(builds, hasLength(1));
    expect(find.textContaining('The fleet has not answered'), findsNothing);

    rebuild(() => state = StateKind.stale);
    await tester.pump();
    expect(builds, hasLength(1), reason: 'the mark does not rebuild the page');
    expect(find.textContaining('The fleet has not answered'), findsOneWidget);

    rebuild(() => state = null);
    await tester.pump();
    expect(builds, hasLength(1), reason: 'the mark leaving does not either');
    expect(find.textContaining('The fleet has not answered'), findsNothing);
  });

  testWidgets('a notice comes and goes over the same page', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final builds = <int>[];
    String? notice;
    late StateSetter rebuild;
    const place = Place.overview();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: StatefulBuilder(
          builder: (context, setState) {
            rebuild = setState;
            return Shell(
              nav: shellNavFor(place),
              hosts: shellHosts,
              place: place,
              notice: notice,
              now: shellNow,
              onSelect: (_) {},
              onDismissNotice: () {},
              content: (_) => _BuildProbe(builds),
            );
          },
        ),
      ),
    );
    await tester.pump();
    expect(builds, hasLength(1));

    rebuild(() => notice = 'That link names nothing this build knows.');
    await tester.pump();
    expect(
      builds,
      hasLength(1),
      reason: 'the notice does not rebuild the page',
    );
    expect(
      find.text('That link names nothing this build knows.'),
      findsOneWidget,
    );

    rebuild(() => notice = null);
    await tester.pump();
    expect(builds, hasLength(1), reason: 'the notice leaving does not either');
    expect(
      find.text('That link names nothing this build knows.'),
      findsNothing,
    );
  });
}

/// A place that counts how often it is built, so a test can say whether a
/// mark or notice over it built it again.
class _BuildProbe extends StatefulWidget {
  const _BuildProbe(this.builds);

  final List<int> builds;

  @override
  State<_BuildProbe> createState() => _BuildProbeState();
}

class _BuildProbeState extends State<_BuildProbe> {
  @override
  void initState() {
    super.initState();
    widget.builds.add(0);
  }

  @override
  Widget build(BuildContext context) => const Text('probe page');
}
