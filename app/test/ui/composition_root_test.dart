import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/main.dart'
    show readMarshalTargets, studioHostsModel, studioMarshalModel, studioMemory;
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/host.dart'
    show HostKind, HostRegistry, HostSpec;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/client/url_hosts.dart' show UrlHosts;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/nav_model.dart' show searchWork;
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/selection.dart' show ProjectMemory;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/ui/marshal/reference_picker.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';
import 'package:marshal_app/src/ui/shell/keys.dart';
import 'package:marshal_app/src/ui/shell/search_popover.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import '../model/support.dart';
import '../support/fake_bridge.dart';
import '../support/fake_services.dart';

/// A transport that answers nothing: the settings proof asks which reader the
/// composition root wired, not what a daemon says through it.
class _DeadTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the wiring proof sends nothing');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the wiring proof opens no stream');
}

/// The composition root's four wirings (remote Studio plans 2.2, 3.2 and 4.4):
/// each plan shipped a tested model with no production call site, so these
/// tests drive the real screens through the factories `main.dart` builds them
/// with — not through a model a test wired for itself.
void main() {
  final now = DateTime.utc(2026, 11, 17, 4);

  /// Lets the real round trips run: a pump advances the widget-side futures,
  /// and the delay gives the in-process bridges their time.
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  /// One host as the fixture serves it, with the sessions its index lists.
  Future<ModelFixture> fixtureWithSession(
    WidgetTester tester, {
    String root = '/home/u/marshal',
  }) async {
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project(root)],
          agents: [agent(id: 'a-1', project: root)],
        ),
      ]),
    ))!;
    fixture.serve(
      'local',
      '/api/sessions/all',
      contract.SessionIndex(
        projects: [
          contract.ProjectSessions(
            root: root,
            sessions: const [
              contract.SessionRow(
                sessionID: 'sess_1',
                title: 'Fix the login bug',
                updatedAt: 1763300000000,
                messageCount: 3,
                open: true,
                viewers: 0,
                busy: false,
              ),
            ],
          ),
        ],
      ).toJson(),
    );
    await tester.runAsync(() => fixture.refresh());
    return fixture;
  }

  /// The daemon's record of where the operator was last: a session in this
  /// project, kept for a device that has never opened it.
  Map<String, Object?> operatorState({String root = '/home/u/marshal'}) => {
    'daemon': 'local',
    'drafts': const [],
    'dismissals': const [],
    'destinations': [
      {
        'daemon': 'local',
        'kind': 'session',
        'id': 'sess_1',
        'project': root,
        'title': 'Fix the login bug',
        'at': '2026-11-17T03:00:00.000Z',
      },
    ],
  };

  /// The Studio over one host, with the memory and composer `main.dart` builds.
  Widget studio(
    ModelFixture fixture, {
    required ProjectMemory memory,
    Place place = const Place.conversation(),
    FactoryStore? factory,
    FloorSeenModel? seen,
  }) {
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);
    return EmberApp(
      brightness: Brightness.light,
      home: Studio(
        services: fakeServices(
          store: fixture.store,
          inbox: inbox,
          factory: factory,
          memory: memory,
          seen: seen,
          newWorkFor: (host, root) => NewWorkModel.forProject(
            project(root),
            fixture.clientFor(host),
            host: host,
          ),
          threadStore: (thread) => StackStore.seeded(
            contract.StackSnapshot(
              sessionID: thread.id,
              rev: 0,
              roots: const [],
              nodes: const [],
            ),
          ),
        ),
        initialPlace: place,
      ),
    );
  }

  test('Settings \u203a Hosts is given the daemon\u2019s host document by the '
      'composition root', () {
    // The panel used to render only the fleet's rows, because nothing passed
    // the daemon's own host document to the model. The document is what says
    // why a host is not carrying traffic, since when it was enrolled, and what
    // preview links this device can open (plan 2, task 2). What the panel draws
    // from it is held by test/ui/settings_hosts_test.dart; this is the reader.
    final registry = HostRegistry(discovery: () async => const <HostSpec>[]);
    addTearDown(registry.dispose);
    final store = FleetStore(registry);
    addTearDown(store.dispose);
    final client = BridgeClient(_DeadTransport());

    final model = studioHostsModel(
      store: store,
      registry: registry,
      client: client,
      // The address store is this device's own (native apps D1); a test with
      // no device keeps none, which is what the composition root does for a
      // build without preferences.
      urlHosts: UrlHosts(null),
    );
    expect(
      model.hosts,
      isNotNull,
      reason: 'the composition root passes the daemon\u2019s host document',
    );
    expect(
      model.hosts,
      equals(client.hosts),
      reason: 'and it is the daemon\u2019s own read, not another',
    );
  });

  testWidgets('a fresh device is offered Continue, and lands on the shared '
      'place', (tester) async {
    // Nothing on this device remembers a project: the shell used to open the
    // one project it found. Now the daemon's own record is offered first, and
    // taking it opens the thread the person was reading (plan 3, task 2).
    final fixture = await fixtureWithSession(tester);
    fixture.serve('local', '/api/operator/state', operatorState());

    final memory = studioMemory(hosts: fixture.registry, store: fixture.store);

    await tester.pumpWidget(studio(fixture, memory: memory));
    await settle(tester);

    expect(
      find.textContaining('Continue: Fix the login bug'),
      findsOneWidget,
      reason: 'the daemon’s destination is offered on a fresh device',
    );

    await tester.tap(find.textContaining('Continue: Fix the login bug'));
    await settle(tester);

    expect(
      find.byType(ThreadScreen),
      findsOneWidget,
      reason: 'Continue opens the thread the daemon remembered',
    );
    expect(find.text('Fix the login bug'), findsWidgets);
  });

  testWidgets('a daemon that answers nothing leaves the entry as it was', (
    tester,
  ) async {
    // Degrading quietly: no operator route and no recorded place. The entry is
    // what it was before the record existed, so an older daemon loses nothing.
    final fixture = await fixtureWithSession(tester);
    fixture.serve('local', '/api/operator/state', const {
      'daemon': 'local',
      'drafts': [],
      'dismissals': [],
      'destinations': [],
    });

    final memory = studioMemory(hosts: fixture.registry, store: fixture.store);

    await tester.pumpWidget(studio(fixture, memory: memory));
    await settle(tester);

    expect(find.textContaining('Continue:'), findsNothing);
  });

  testWidgets('the marshal catalogue reaches the model, and the picker '
      'appears', (tester) async {
    // One task may name projects on more than one daemon (plan 4, task 4).
    // The catalogue is read through the composition root's own reader, which
    // is what `marshalFor` hands the model.
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(name: 'local', projects: [project('/srv/alpha')]),
        FixtureHost(
          name: 'box',
          kind: HostKind.server,
          projects: [project('/srv/beta')],
        ),
      ]),
    ))!;
    fixture.serve('local', '/api/projects', [
      contract.ProjectStatus(
        root: '/srv/alpha',
        available: true,
        trust: contract.TrustState.trustTrusted,
        isolation: 'available',
        mcpProjectID: 'p-alpha',
      ).toJson(),
    ]);
    fixture.serve('box', '/api/projects', [
      contract.ProjectStatus(
        root: '/srv/beta',
        available: true,
        trust: contract.TrustState.trustTrusted,
        isolation: 'available',
        mcpProjectID: 'p-beta',
      ).toJson(),
    ]);
    fixture.serve(
      'box',
      '/api/daemon',
      contract.DaemonInfo(
        version: '1.0.0',
        profile: 'local',
        pid: 1,
        startedAt: 0,
        socket: '/tmp/box.sock',
        instanceID: 'box-1',
        projects: const [],
        pinned: const [],
        children: const [],
        hosts: const [],
      ).toJson(),
    );
    await tester.runAsync(() => fixture.refresh());

    final targets = (await tester.runAsync(
      () => readMarshalTargets(fixture.registry, serving: 'local'),
    ))!;
    expect(
      targets.map((target) => '${target.host}/${target.projectId}'),
      containsAll(<String>['/p-alpha', 'box-1/p-beta']),
      reason: 'the reader names each project by the daemon that owns it',
    );

    final model = studioMarshalModel(hosts: fixture.registry, host: 'local');
    addTearDown(model.dispose);
    model.openPrimary(
      MarshalTask(
        id: 'primary',
        sessionId: 'coord-1',
        title: 'Marshal',
        state: MarshalTaskState.open,
        updatedAt: now,
      ),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Builder(
          builder: (context) => Btn(
            'Attach',
            onTap: () => attachMarshalReference(context, model: model),
          ),
        ),
      ),
    );
    await tester.runAsync(() => model.readTargets());
    expect(model.offersTargets, isTrue);
    expect(model.availableTargets, hasLength(2));

    // The conversation is this host's, so its picker names this host's project
    // and leaves the other daemon's out.
    await tester.tap(find.text('Attach'));
    await tester.pump();
    await tester.pump();
    expect(find.text('alpha'), findsOneWidget);
    expect(find.text('beta'), findsNothing);
  });

  testWidgets('opening a thread posts its destination to the daemon', (
    tester,
  ) async {
    // The device's own memory already opened it on a reload; this is the copy
    // that follows the person to a second device (plan 3, task 2).
    tester.view.physicalSize = const Size(600, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await fixtureWithSession(tester);
    fixture.serve('local', '/api/operator/state', operatorState());
    fixture.bridges['local']!.reply(
      'PUT',
      '/api/operator/destinations',
      FakeReply(200, body: jsonEncode({'destinations': []})),
    );

    final memory = studioMemory(hosts: fixture.registry, store: fixture.store);

    await tester.pumpWidget(
      studio(
        fixture,
        memory: memory,
        place: const Place(PlaceKind.thread, host: 'local', id: 'sess_1'),
      ),
    );
    await settle(tester);

    // Opening the thread is a navigation, and the shell remembers a
    // destination there: the row opens the place it is already showing, which
    // is the place it records. A phone keeps the threads under Chats, and a
    // thread is pushed over it, so Back is how a person reaches the row.
    await tester.tap(find.byTooltip('Back'));
    await settle(tester);
    if (find
        .widgetWithText(ThreadRow, 'Fix the login bug')
        .evaluate()
        .isEmpty) {
      await tester.tap(find.widgetWithText(NavRow, 'Earlier'));
      // The group opens over `Motion.base`.
      await tester.pumpAndSettle();
    }
    await tester.tap(find.widgetWithText(ThreadRow, 'Fix the login bug'));
    await settle(tester);

    final posted = fixture
        .requests('local')
        .where(
          (request) =>
              request.method == 'PUT' &&
              request.uri.startsWith('/api/operator/destinations'),
        )
        .toList();
    expect(
      posted,
      isNotEmpty,
      reason: 'opening a thread posts where the person is',
    );
    final body = jsonDecode(posted.last.body) as Map<String, dynamic>;
    expect(body['id'], 'sess_1');
    expect(body['project'], '/home/u/marshal');
    expect(body['daemon'], 'local');
  });

  testWidgets('the Studio bar searches the work items the daemon lists', (
    tester,
  ) async {
    // The composition root hands the Studio its work items and workers, so the
    // bar's search finds work from every place. The items come from the host's
    // factory list, not from the Floor place (plan, task 7).
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          factoryItems: [factoryItem(id: 'wo-1', title: 'Cache the reads')],
        ),
      ]),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final memory = studioMemory(hosts: fixture.registry, store: fixture.store);

    await tester.pumpWidget(studio(fixture, memory: memory, factory: factory));
    await settle(tester);

    Actions.invoke(
      tester.element(find.byType(Sidebar).first),
      const FocusSearchIntent(),
    );
    await tester.pump();
    await tester.pump();
    final popover = tester.widget<SearchPopover>(find.byType(SearchPopover));
    final found = searchWork(popover.workItems, popover.workers, 'cache');
    expect(found.items, hasLength(1));
    expect(found.items.single.code, 'WO-1');
  });

  testWidgets(
    'the Floor place receives the composition root\u2019s seen model',
    (tester) async {
      // The composition root hands the Floor the one seen model, built over this
      // device's store (spec B.5): the Floor place's screen carries that model,
      // and its stamp was read from `floor.seen`.
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final fixture = (await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/marshal')],
            factoryItems: [factoryItem(id: 'wo-1', title: 'Cache the reads')],
          ),
        ]),
      ))!;
      await tester.runAsync(() => fixture.refresh());
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await tester.runAsync(() => factory.refresh('local'));
      final memory = studioMemory(
        hosts: fixture.registry,
        store: fixture.store,
      );

      // A store whose `floor.seen` holds an old stamp for the item, so the
      // Floor's first look latches a mark from it.
      final stored = <String, String>{
        floorSeenKey: jsonEncode({
          jsonEncode(['local', 'wo-1']): jsonEncode({
            's': 'old',
            'at': DateTime.now()
                .subtract(const Duration(minutes: 3))
                .toIso8601String(),
          }),
        }),
      };
      final seen = FloorSeenModel(
        read: (key) => stored[key],
        write: (key, value) => stored[key] = value,
      );
      addTearDown(seen.dispose);

      await tester.pumpWidget(
        studio(
          fixture,
          memory: memory,
          factory: factory,
          place: const Place.floor(),
          seen: seen,
        ),
      );
      await settle(tester);

      final floor = tester.widget<FloorScreen>(find.byType(FloorScreen));
      expect(floor.seen, isNotNull);
      expect(
        floor.seen!.movedFor('local', 'wo-1'),
        isNotNull,
        reason: 'the stamp in floor.seen marked the item',
      );
    },
  );
}
