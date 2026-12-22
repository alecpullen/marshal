import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide AskKind;
import 'package:marshal_app/src/ui/marshal/supervisor_overview.dart';

import '../model/support.dart';
import '../support/fake_bridge.dart';

/// The supervisor's Overview (supervisor design D2, plan 05-panel task 1):
/// Needs you grouped by urgency and counted once per distinct request, the
/// Factory totals and lanes, Marshal's work, and the hosts in scope, each
/// with its source limits and a recovery control. An answer posts through
/// [InboxModel.answer] only for an exact supported ask whose current
/// options and person-only rules allow it; every other row opens its source.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  SupervisorAttention attentionOf({
    String key = 'ask|local|local||a-1|approval',
    MarshalEntryKind kind = MarshalEntryKind.ask,
    String text = 'Approve the push',
    Duration age = const Duration(minutes: 2),
    String host = 'local',
    String instance = 'local',
    String projectId = 'p-alpha',
    String projectRoot = '/home/u/alpha',
    String sourceKind = 'agent',
    String sourceId = 'a-1',
    Place? place = const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
  }) => SupervisorAttention(
    key: key,
    kind: kind,
    text: text,
    age: age,
    host: host,
    instance: instance,
    projectId: projectId,
    projectRoot: projectRoot,
    sourceKind: sourceKind,
    sourceId: sourceId,
    place: place,
  );

  SupervisorSnapshot snapshotOf({
    List<SupervisorAttention> attention = const [],
    List<SupervisorSource> sources = const [],
    List<SupervisorHost> hosts = const [],
    List<SupervisorAssignment> assignments = const [],
    List<MarshalScopeEntry> unresolved = const [],
    SupervisorFactoryTotals totals = const SupervisorFactoryTotals(
      running: 0,
      queued: 0,
      waiting: 0,
      blocked: 0,
      inReview: 0,
    ),
    SupervisorCapacity capacity = const SupervisorCapacity(
      occupied: 0,
      known: 0,
      hostWide: false,
      owners: [],
    ),
    bool allClear = false,
    bool partial = false,
    bool limited = false,
    bool cachedOnly = false,
    Duration? age = Duration.zero,
    DateTime? assignmentsAt,
    String? assignmentsFailure,
    String? readFailure,
  }) => SupervisorSnapshot(
    scope: MarshalScope(
      servingHost: 'local',
      servingInstance: 'd-1',
      kind: MarshalScopeKind.task,
      taskId: 't-1',
      hostLocal: false,
      entries: const [],
      unresolved: unresolved,
    ),
    observedAt: now,
    readAt: now,
    age: age,
    attention: List.unmodifiable(attention),
    sources: List.unmodifiable(sources),
    hosts: List.unmodifiable(hosts),
    assignments: List.unmodifiable(assignments),
    assignmentsAt: assignmentsAt,
    assignmentsFailure: assignmentsFailure,
    totals: totals,
    capacity: capacity,
    allClear: allClear,
    partial: partial,
    limited: limited,
    cachedOnly: cachedOnly,
    readFailure: readFailure,
  );

  /// The exact attention key the supervisor derives for [ask] on [instance]:
  /// the key [SupervisorOverview] matches against to answer in place.
  String attentionKey(Ask ask, {String instance = 'd-1'}) =>
      'ask|$instance|${ask.key}|${ask.kind.name}';

  PendingRequest approval() => const PendingRequest(
    kind: PendingKind.pendingApproval,
    id: 'tc-1',
    params: {'command': 'git push', 'reason': 'The branch is ready'},
  );

  PendingRequest question() => const PendingRequest(
    kind: PendingKind.pendingQuestion,
    id: 'q-1',
    params: {
      'questions': [
        {
          'question': 'Which branch?',
          'options': [
            {'label': 'main', 'value': 'main'},
            {'label': 'next', 'value': 'release/next'},
          ],
        },
      ],
    },
  );

  /// Lets an answer's real round trip run: a pump advances the widget-side
  /// futures, and the delay gives the fake bridge's socket its time.
  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  /// The fake bridge over one host with one parked request, refreshed.
  Future<({ModelFixture fixture, FakeBridge bridge})> parked(
    WidgetTester tester,
    PendingRequest pending,
    AgentState agentStatus,
  ) async {
    final fixture = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-1',
              project: '/home/u/alpha',
              status: agentStatus,
              pending: pending,
              lastActive: now.subtract(const Duration(minutes: 2)),
            ),
          ],
          queue: const [
            InboxItem(
              kind: InboxItemKind.inboxItemAgent,
              agentID: 'a-1',
              at: '2026-11-17T11:58:00Z',
            ),
          ],
        ),
      ], now: now),
    );
    await tester.runAsync(() => fixture!.refresh());
    return (fixture: fixture!, bridge: fixture.bridges['local']!);
  }

  testWidgets('one question shows its current options and posts the one '
      'chosen', (tester) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final env = await parked(
      tester,
      question(),
      AgentState.agentAwaitingQuestion,
    );
    final inbox = InboxModel(env.fixture.store, client: env.fixture.clientFor);
    addTearDown(inbox.dispose);
    final ask = inbox.asks.single;
    expect(ask.kind, AskKind.question);

    final snapshot = snapshotOf(
      attention: [
        attentionOf(
          key: attentionKey(ask, instance: 'local'),
          text: ask.title,
          sourceKind: 'ask',
          sourceId: ask.id,
          place: const Place.inbox(),
        ),
      ],
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshot,
          host: 'local',
          now: now,
          inbox: inbox,
        ),
      ),
    );
    await tester.pump();

    // The ask's current options, from the inbox the answer posts through.
    expect(find.text('Which branch?'), findsOneWidget);
    expect(find.text('main'), findsOneWidget);
    expect(find.text('next'), findsOneWidget);

    env.bridge.reply('POST', '/api/questions/q-1', const FakeReply(200));
    await tester.tap(find.text('next'));
    await settleIo(tester);

    final posted = env.bridge.requests.lastWhere((r) => r.method == 'POST');
    expect(posted.uri, '/api/questions/q-1');
    // The option's own wire value, not its label.
    expect(
      posted.body,
      '{"answers":[{"question":"Which branch?","answer":"release/next"}]}',
    );
  });

  testWidgets('one approval answers through the inbox and decrements only '
      'after acknowledgement', (tester) async {
    tester.view.physicalSize = const Size(1280, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final env = await parked(
      tester,
      approval(),
      AgentState.agentAwaitingApproval,
    );
    final factory = FactoryStore(env.fixture.registry, now: () => now);
    addTearDown(factory.dispose);
    final inbox = InboxModel(
      env.fixture.store,
      client: env.fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);
    final pullsStore = PullsStore(env.fixture.registry, env.fixture.store);
    addTearDown(pullsStore.dispose);
    final pulls = PullsModel(pullsStore, client: env.fixture.clientFor);
    addTearDown(pulls.dispose);

    // The scoped supervisor derives the snapshot over the same stores, so the
    // overview reads the attention it derives, not one invented here.
    final model = MarshalModel.seeded(host: 'local', now: () => now);
    addTearDown(model.dispose);
    final supervisor = MarshalSupervisor(
      model: model,
      factory: factory,
      fleet: env.fixture.store,
      inbox: inbox,
      pulls: pulls,
      queues: const [],
      identityOf: (host) async => MarshalDaemonIdentity('d-1'),
      bindings: () => const [
        MarshalBinding(
          host: 'local',
          projectId: 'p-alpha',
          projectRoot: '/home/u/alpha',
        ),
      ],
      selectedHosts: () => const ['local'],
      now: env.fixture.clock.now,
    );
    addTearDown(supervisor.dispose);
    supervisor.start();
    await tester.runAsync(
      () => eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
        reason: 'the supervisor derived the entry snapshot',
      ),
    );
    expect(supervisor.snapshot!.scope.kind, MarshalScopeKind.entry);
    expect(supervisor.snapshot!.attention, hasLength(1));

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: AnimatedBuilder(
          animation: supervisor,
          builder: (context, _) => SupervisorOverview(
            snapshot: supervisor.snapshot,
            host: 'local',
            now: now,
            inbox: inbox,
            onOpen: (_) {},
          ),
        ),
      ),
    );
    await tester.pump();

    // One approval group: its actions, from the inbox's exact ask.
    expect(find.text('Approve once'), findsOneWidget);
    expect(find.text('Deny'), findsOneWidget);

    env.bridge.reply('POST', '/api/permissions/tc-1', const FakeReply(200));
    await tester.tap(find.text('Approve once'));
    await settleIo(tester);

    final posted = env.bridge.requests.lastWhere((r) => r.method == 'POST');
    expect(posted.uri, '/api/permissions/tc-1');
    expect(posted.body, '{"approved":true}');

    // The posted answer is still sending, not yet acknowledged: the ask still
    // counts, and the overview has not decremented it.
    expect(inbox.asks, hasLength(1));
    expect(inbox.asks.single.state, AskState.sending);
    final label = tester
        .widgetList<Label>(find.byType(Label))
        .firstWhere((each) => each.text == 'Needs you');
    expect(label.count, 1);

    // The stream's receipt removes the ask, and the supervisor derives the
    // snapshot again: only now does the count drop.
    await tester.runAsync(() async {
      env.fixture.serve('local', '/api/agents', [
        agent(
          id: 'a-1',
          project: '/home/u/alpha',
          status: AgentState.agentRunning,
          lastActive: now,
        ).toJson(),
      ]);
      env.fixture.serve('local', '/api/inbox', {
        'groups': {
          'needsYou': <String>[],
          'running': ['a-1'],
          'ready': <String>[],
          'earlier': <String>[],
        },
        'queue': <Object>[],
      });
      await env.fixture.refresh();
      await eventually(
        () => supervisor.snapshot?.attention.isEmpty ?? false,
        reason: 'the supervisor derived the acknowledged read',
      );
    });
    await tester.pump();

    expect(inbox.asks, isEmpty);
    expect(find.text('Approve once'), findsNothing);
    final after = tester
        .widgetList<Label>(find.byType(Label))
        .firstWhere((each) => each.text == 'Needs you');
    expect(after.count, 0);
  });

  testWidgets('a refused answer shows the bridge’s words and keeps the ask', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final env = await parked(
      tester,
      approval(),
      AgentState.agentAwaitingApproval,
    );
    final inbox = InboxModel(env.fixture.store, client: env.fixture.clientFor);
    addTearDown(inbox.dispose);
    final ask = inbox.asks.single;
    final snapshot = snapshotOf(
      attention: [
        attentionOf(
          key: attentionKey(ask, instance: 'local'),
          text: ask.title,
          sourceKind: 'ask',
          sourceId: ask.id,
          place: const Place.inbox(),
        ),
      ],
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: AnimatedBuilder(
          animation: inbox,
          builder: (context, _) => SupervisorOverview(
            snapshot: snapshot,
            host: 'local',
            now: now,
            inbox: inbox,
          ),
        ),
      ),
    );
    await tester.pump();

    env.bridge.reply(
      'POST',
      '/api/permissions/tc-1',
      const FakeReply(500, body: '{"error":"the tool call is gone"}'),
    );
    await tester.tap(find.text('Approve once'));
    await settleIo(tester);

    // The refusal is the bridge's own words, the ask stays, and its same
    // actions are how it is tried again.
    expect(find.textContaining('the tool call is gone'), findsWidgets);
    expect(find.text('Try again'), findsOneWidget);
    expect(inbox.asks, hasLength(1));
    expect(inbox.asks.single.state, AskState.failed);
  });

  testWidgets('a person-only decision opens its source instead of answering', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(
              id: 'w-1',
              state: 'needs_input',
              decision: FactoryDecision.fromJson({
                'id': 'decision-1',
                'kind': 'question',
                'question': 'Which inspection does the inspector show?',
                'reason': 'the plan names both',
                'effectId': 'effect-1',
                'createdAt': '2026-11-17T11:00:00Z',
              }),
            ),
          ],
        ),
      ], now: now),
    );
    final factory = FactoryStore(fixture!.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);
    final ask = inbox.asks.singleWhere((a) => a.kind == AskKind.decision);
    expect(ask.answeredInThread, isTrue);

    final snapshot = snapshotOf(
      attention: [
        attentionOf(
          key: attentionKey(ask, instance: 'local'),
          kind: MarshalEntryKind.decision,
          text: ask.title,
          sourceKind: 'factory',
          sourceId: ask.id,
          place: const Place(PlaceKind.thread, host: 'local', id: 'w-1'),
        ),
      ],
    );
    Place? opened;
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshot,
          host: 'local',
          now: now,
          inbox: inbox,
          onOpen: (place) => opened = place,
        ),
      ),
    );
    await tester.pump();

    // It is not answered from the list: the row opens the item instead.
    expect(
      find.text('Which inspection does the inspector show?'),
      findsOneWidget,
    );
    expect(find.text('Deny'), findsNothing);
    await tester.tap(find.text('Which inspection does the inspector show?'));
    expect(opened, const Place(PlaceKind.thread, host: 'local', id: 'w-1'));
  });

  testWidgets('one blocked order, 5 of 8 lanes and one distinct request', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final row = attentionOf();
    Place? opened;
    final snapshot = snapshotOf(
      attention: [row, row],
      totals: const SupervisorFactoryTotals(
        running: 4,
        queued: 3,
        waiting: 2,
        blocked: 1,
        inReview: 5,
      ),
      capacity: const SupervisorCapacity(
        occupied: 5,
        known: 8,
        hostWide: false,
        owners: [
          SupervisorLanes(
            host: 'local',
            instance: 'd-1',
            occupied: 4,
            known: 5,
            read: true,
          ),
          SupervisorLanes(
            host: 'box',
            instance: 'd-2',
            occupied: 1,
            known: 3,
            read: true,
          ),
        ],
      ),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshot,
          host: 'local',
          now: now,
          onOpen: (place) => opened = place,
        ),
      ),
    );
    await tester.pump();

    // One request read twice is counted once.
    expect(find.text('Approve the push'), findsOneWidget);
    final label = tester
        .widgetList<Label>(find.byType(Label))
        .firstWhere((each) => each.text == 'Needs you');
    expect(label.count, 1);
    expect(find.text('Approve the push'), findsOneWidget);

    // The totals, by the Floor's own definitions, with the blocked subset.
    for (final name in const [
      'Running',
      'Queued',
      'Waiting on checks',
      'Blocked',
      'In review',
    ]) {
      expect(find.text(name), findsOneWidget);
    }
    expect(find.text('4'), findsOneWidget);
    expect(find.text('3'), findsOneWidget);
    expect(find.text('2'), findsOneWidget);
    // One is the blocked total and one is the Needs you label's own count.
    expect(find.text('1'), findsNWidgets(2));
    expect(find.text('5'), findsOneWidget);

    // The occupied lanes against the known ones, with each host's breakdown.
    expect(find.text('5 of 8 lanes held'), findsOneWidget);
    expect(find.text('4 of 5 lanes held'), findsOneWidget);
    expect(find.text('1 of 3 lanes held'), findsOneWidget);

    await tester.tap(find.text('Approve the push'));
    expect(opened, const Place(PlaceKind.thread, host: 'local', id: 'a-1'));
  });

  testWidgets('a refused source, an unknown host and cached-only data never '
      'say all clear', (tester) async {
    tester.view.physicalSize = const Size(1280, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    var reads = 0;
    final snapshot = snapshotOf(
      age: const Duration(minutes: 5),
      cachedOnly: true,
      sources: const [
        SupervisorSource(
          instance: 'd-1',
          source: MarshalSource(
            freshness: MarshalFreshness.unauthorized,
            reason: 'The token was refused',
            projectId: 'p-alpha',
            host: 'local',
          ),
        ),
      ],
      unresolved: const [
        MarshalScopeEntry(
          instance: '',
          host: 'ghost',
          projectId: 'p-gamma',
          reason: 'The host did not answer',
        ),
      ],
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshot,
          host: 'local',
          now: now,
          onRetry: () => reads++,
        ),
      ),
    );
    await tester.pump();

    // The read is cached only: its age is shown, and it is never an all-clear.
    expect(find.text('Read 5m ago'), findsOneWidget);
    expect(find.text('Nothing needs you across this scope.'), findsNothing);
    expect(find.textContaining('could not be refreshed'), findsWidgets);

    // The refused source and the unknown host are named with their own words.
    expect(find.textContaining('Reading it was refused'), findsWidgets);
    expect(
      find.textContaining('ghost · p-gamma: The host did not answer'),
      findsWidgets,
    );

    // Each section keeps a recovery control.
    await tester.tap(find.text('Read again').first);
    expect(reads, 1);
  });

  testWidgets('only a complete fresh read says nothing needs you', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    // A read whose own answer is all clear but which is partial: not all clear.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshotOf(allClear: true, partial: true),
          host: 'local',
          now: now,
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Nothing needs you across this scope.'), findsNothing);
    expect(
      find.textContaining('Nothing to show from what could be read'),
      findsOneWidget,
    );

    // A complete, fresh read with nothing waiting may say it.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshotOf(allClear: true),
          host: 'local',
          now: now,
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Nothing needs you across this scope.'), findsOneWidget);
    expect(find.text('Read just now'), findsOneWidget);
  });

  testWidgets('the reserved current-task slot renders above the sections', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshotOf(),
          host: 'local',
          now: now,
          current: const Text('Current plan'),
        ),
      ),
    );
    await tester.pump();
    expect(
      tester.getTopLeft(find.text('Current plan')).dy,
      lessThan(tester.getTopLeft(find.text('Needs you')).dy),
      reason: 'the reserved slot sits above every section',
    );
  });

  testWidgets('the compact strip counts distinct attention and lanes held', (
    tester,
  ) async {
    final row = attentionOf();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorStrip(
          snapshot: snapshotOf(
            attention: [row, row],
            capacity: const SupervisorCapacity(
              occupied: 5,
              known: 8,
              hostWide: false,
              owners: [],
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('1 needs you'), findsOneWidget);
    expect(find.text('5 of 8 lanes held'), findsOneWidget);
  });

  test(
    'an entry scope reads its stores without inventing a task read',
    () async {
      var asked = <String>[];
      final registry = HostRegistry(discovery: () async => const []);
      final fleet = FleetStore(registry, now: () => now);
      addTearDown(fleet.dispose);
      final factory = FactoryStore(registry, now: () => now);
      addTearDown(factory.dispose);
      final inbox = InboxModel(
        fleet,
        client: (_) => throw StateError('no host is read here'),
      );
      addTearDown(inbox.dispose);
      final pullsStore = PullsStore(registry, fleet);
      addTearDown(pullsStore.dispose);
      final pulls = PullsModel(
        pullsStore,
        client: (_) => throw StateError('no host is read here'),
      );
      addTearDown(pulls.dispose);
      final model = MarshalModel(
        host: 'local',
        tasks: () async => const CoordinatorTaskList(tasks: []),
        attention: (id) async {
          asked.add(id);
          throw StateError('a task read was invented for "$id"');
        },
        create: (_) async => throw StateError('creates nothing'),
        now: () => now,
      );
      addTearDown(model.dispose);
      final supervisor = MarshalSupervisor(
        model: model,
        factory: factory,
        fleet: fleet,
        inbox: inbox,
        pulls: pulls,
        queues: const [],
        identityOf: (host) async =>
            MarshalDaemonIdentity.unproven('not proven'),
        bindings: () => const [],
        now: () => now,
      );
      addTearDown(supervisor.dispose);
      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );

      // No task exists: the scope is the entry, its authorized data is what the
      // stores hold, and no attention read names a task nobody opened.
      expect(supervisor.snapshot!.scope.kind, MarshalScopeKind.entry);
      expect(supervisor.failure, isNull);
      expect(asked, isEmpty);
      await model.refresh();
      expect(asked, isEmpty, reason: 'no task id was invented for a read');
    },
  );

  test('a supervisor reads bindings, hosts and queues added after its first '
      'snapshot', () async {
    var bindings = <MarshalBinding>[];
    var hosts = <String>[];
    var queues = <SupervisorQueue>[];
    final registry = HostRegistry(discovery: () async => const []);
    final fleet = FleetStore(registry, now: () => now);
    addTearDown(fleet.dispose);
    final factory = FactoryStore(registry, now: () => now);
    addTearDown(factory.dispose);
    final inbox = InboxModel(
      fleet,
      client: (_) => throw StateError('no host is read here'),
    );
    addTearDown(inbox.dispose);
    final pullsStore = PullsStore(registry, fleet);
    addTearDown(pullsStore.dispose);
    final pulls = PullsModel(
      pullsStore,
      client: (_) => throw StateError('no host is read here'),
    );
    addTearDown(pulls.dispose);
    final model = MarshalModel.seeded(host: 'local', now: () => now);
    addTearDown(model.dispose);
    final supervisor = MarshalSupervisor(
      model: model,
      factory: factory,
      fleet: fleet,
      inbox: inbox,
      pulls: pulls,
      queues: const [],
      queuesFor: () => queues,
      identityOf: (host) async => MarshalDaemonIdentity('d-$host'),
      bindings: () => bindings,
      selectedHosts: () => hosts,
      now: () => now,
    );
    addTearDown(supervisor.dispose);
    supervisor.start();
    await eventually(() => supervisor.snapshot != null && !supervisor.loading);
    expect(supervisor.snapshot!.scope.entries, isEmpty);
    expect(supervisor.snapshot!.capacity.owners, isEmpty);

    bindings = const [
      MarshalBinding(
        host: 'local',
        projectId: 'p-alpha',
        projectRoot: '/home/u/alpha',
      ),
    ];
    hosts = const ['local'];
    final queue = QueueModel(registry, factory, host: 'local', now: () => now);
    addTearDown(queue.dispose);
    queues = [SupervisorQueue(host: 'local', queue: queue)];
    await supervisor.refresh();
    await eventually(
      () =>
          supervisor.snapshot?.scope.entries.length == 1 &&
          supervisor.snapshot?.capacity.owners.length == 1,
    );
    expect(supervisor.snapshot!.scope.kind, MarshalScopeKind.entry);
    expect(supervisor.snapshot!.scope.entries.single.projectId, 'p-alpha');
    expect(supervisor.snapshot!.capacity.owners.single.host, 'local');
  });

  testWidgets(
    'the current-task slot reads the open task’s plan and investigative '
    'agents',
    (tester) async {
      final store = StackStore.seeded(
        const StackSnapshot(
          sessionID: 's-1',
          rev: 1,
          roots: ['band'],
          nodes: [
            WireNode(
              id: 'band',
              kind: 'band',
              band: WireBand(
                done: 0,
                total: 0,
                tasks: [
                  WireTask(content: 'Wire the slot', status: 'in_progress'),
                  WireTask(content: 'Second step', status: 'pending'),
                  WireTask(content: 'Third step', status: 'pending'),
                ],
                children: [
                  WireChildSummary(
                    id: 4,
                    status: 'running',
                    label: 'Inspect the fixture',
                    drillable: true,
                  ),
                ],
              ),
            ),
          ],
        ),
      );
      addTearDown(store.dispose);
      final task = MarshalTask(
        id: 't-1',
        sessionId: 's-1',
        title: 'Task t-1',
        state: MarshalTaskState.open,
        updatedAt: now,
      );
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SupervisorOverview(
            snapshot: snapshotOf(),
            host: 'local',
            now: now,
            current: SupervisorCurrentTask(store: store, task: task),
          ),
        ),
      );
      await tester.pump();
      expect(find.textContaining('Wire the slot'), findsOneWidget);
      expect(find.text('Inspect the fixture'), findsOneWidget);
      expect(find.textContaining('Subagent #4'), findsOneWidget);

      // Completed work is reopened from the slot rather than shown unasked.
      final stopped = MarshalTask(
        id: 't-1',
        sessionId: 's-1',
        title: 'Task t-1',
        state: MarshalTaskState.stopped,
        updatedAt: now,
      );
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SupervisorCurrentTask(store: store, task: stopped),
        ),
      );
      await tester.pump();
      expect(find.text('Reopen completed work'), findsOneWidget);
      expect(find.textContaining('Wire the slot'), findsNothing);
      await tester.tap(find.text('Reopen completed work'));
      await tester.pump();
      expect(find.textContaining('Wire the slot'), findsOneWidget);
    },
  );

  // ── Separate coordinator activity from managed production (plan 09 task 1) ──
  //
  // The current-task slot consumes the shared SessionOverview and WorkPlan: one
  // of four coordinator tasks complete, two investigators and five unrelated
  // workers, no plan, a stale plan with live agents, an explicit clear, a
  // completed plan, a host switch and a terminal task, each with its own
  // independent counts, and the panel still working on an old daemon.

  StackStore bandStore({
    List<WireTask>? tasks,
    List<WireChildSummary>? children,
    List<WireBandEntity>? entities,
    int done = 0,
    int total = 0,
    String? active,
    bool stale = false,
    int? staleAgeMs,
  }) => StackStore.seeded(
    StackSnapshot(
      sessionID: 's-1',
      rev: 1,
      roots: const ['band'],
      nodes: [
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(
            done: done,
            total: total,
            active: active,
            stale: stale,
            staleAgeMs: staleAgeMs,
            tasks: tasks,
            children: children,
            entities: entities,
          ),
        ),
      ],
    ),
  );

  MarshalTask openTask({String id = 't-1'}) => MarshalTask(
    id: id,
    sessionId: 's-1',
    title: 'Task $id',
    state: MarshalTaskState.open,
    updatedAt: now,
  );

  testWidgets('one of four coordinator tasks complete, drawn by the shared '
      'work plan', (tester) async {
    tester.view.physicalSize = const Size(1280, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = bandStore(
      tasks: const [
        WireTask(content: 'Write the plan', status: 'completed'),
        WireTask(content: 'Wire the slot', status: 'in_progress'),
        WireTask(content: 'Test it', status: 'pending'),
        WireTask(content: 'Review it', status: 'pending'),
      ],
    );
    addTearDown(store.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: store, task: openTask()),
      ),
    );
    await tester.pump();

    // The shared WorkPlan counts only completed steps, and draws the active
    // step with its own ordinal rather than the coordinator's message.
    expect(find.text('1 of 4 done'), findsOneWidget);
    expect(find.text('Wire the slot'), findsOneWidget);
    expect(find.text('Write the plan'), findsOneWidget);
    final plan = tester
        .widgetList<Label>(find.byType(Label))
        .firstWhere((each) => each.text == 'Current plan');
    expect(plan.count, 4);
  });

  testWidgets('two investigators and five unrelated workers keep their own '
      'counts', (tester) async {
    tester.view.physicalSize = const Size(1280, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = bandStore(
      tasks: const [WireTask(content: 'Wire the slot', status: 'in_progress')],
      children: const [
        WireChildSummary(
          id: 4,
          status: 'running',
          label: 'Inspect the fixture',
          headline: 'Reading the callers',
          drillable: true,
        ),
        WireChildSummary(
          id: 5,
          status: 'failed',
          label: 'Check the schema',
          drillable: false,
        ),
      ],
    );
    addTearDown(store.dispose);
    final snapshot = snapshotOf(
      totals: const SupervisorFactoryTotals(
        running: 5,
        queued: 0,
        waiting: 0,
        blocked: 0,
        inReview: 0,
      ),
      capacity: const SupervisorCapacity(
        occupied: 5,
        known: 8,
        hostWide: false,
        owners: [],
      ),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorOverview(
          snapshot: snapshot,
          host: 'local',
          now: now,
          current: SupervisorCurrentTask(store: store, task: openTask()),
        ),
      ),
    );
    await tester.pump();

    // Two investigators, never seven: the five Factory workers are lanes of
    // their own, not children of the coordinator.
    final investigators = tester
        .widgetList<Label>(find.byType(Label))
        .firstWhere((each) => each.text == 'Investigative agents');
    expect(investigators.count, 2);
    expect(find.textContaining('Subagent #4'), findsOneWidget);
    expect(find.textContaining('Subagent #5'), findsOneWidget);
    expect(find.textContaining('Subagent #6'), findsNothing);

    // The Factory totals and lanes stay their own counts.
    expect(find.text('5'), findsOneWidget);
    expect(find.text('5 of 8 lanes held'), findsOneWidget);
  });

  testWidgets('no plan still lists the investigators, and an explicit clear '
      'drops a stale plan', (tester) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final noPlan = bandStore(
      children: const [
        WireChildSummary(
          id: 4,
          status: 'running',
          label: 'Inspect the fixture',
          drillable: true,
        ),
      ],
    );
    addTearDown(noPlan.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: noPlan, task: openTask()),
      ),
    );
    await tester.pump();
    expect(find.text('Current plan'), findsNothing);
    expect(find.text('Investigative agents'), findsOneWidget);
    expect(find.textContaining('Subagent #4'), findsOneWidget);

    // An explicit empty task list is the agent saying the list is cleared:
    // the stale counts from before it go with it.
    final cleared = bandStore(
      done: 2,
      total: 2,
      stale: true,
      staleAgeMs: 60000,
      tasks: const [],
      children: const [
        WireChildSummary(
          id: 4,
          status: 'running',
          label: 'Inspect the fixture',
          drillable: true,
        ),
      ],
    );
    addTearDown(cleared.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: cleared, task: openTask()),
      ),
    );
    await tester.pump();
    expect(find.text('Current plan'), findsNothing);
    expect(find.textContaining('Stale plan'), findsNothing);
    expect(find.text('Inspect the fixture'), findsOneWidget);
  });

  testWidgets('a stale plan with live agents keeps both signals', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = bandStore(
      tasks: const [WireTask(content: 'Wire the slot', status: 'pending')],
      stale: true,
      staleAgeMs: 120000,
      children: const [
        WireChildSummary(
          id: 4,
          status: 'running',
          label: 'Inspect the fixture',
          drillable: true,
        ),
      ],
    );
    addTearDown(store.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: store, task: openTask()),
      ),
    );
    await tester.pump();

    // The stale signal is the plan's own maintenance signal, and the child
    // still reports being live.
    expect(find.text('Stale plan · 2m'), findsOneWidget);
    expect(find.textContaining('Subagent #4 · Running'), findsOneWidget);
  });

  testWidgets('a missing band falls back to the summary and legacy cards', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: ['band'],
        nodes: [
          WireNode(
            id: 'band',
            kind: 'band',
            band: WireBand(
              done: 1,
              total: 2,
              active: 'Summary step',
              entities: [
                WireBandEntity(
                  ref: 'sub:6',
                  label: 'Legacy inspector',
                  detail: 'Reading the old rows',
                ),
              ],
            ),
          ),
        ],
      ),
    );
    addTearDown(store.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: store, task: openTask()),
      ),
    );
    await tester.pump();

    // Without a task list the summary stands: its counts and current label,
    // with no invented rows.
    expect(find.text('1 of 2 done'), findsOneWidget);
    expect(find.text('Summary step'), findsOneWidget);
    // A legacy running card is still a child, with its actual status.
    expect(find.textContaining('Subagent #6 · Running'), findsOneWidget);
  });

  testWidgets('a completed plan collapses behind a reopen link', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = bandStore(
      tasks: const [
        WireTask(content: 'Step one', status: 'completed'),
        WireTask(content: 'Step two', status: 'completed'),
        WireTask(content: 'Step three', status: 'completed'),
      ],
    );
    addTearDown(store.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: store, task: openTask()),
      ),
    );
    await tester.pump();

    expect(find.text('Current plan'), findsNothing);
    expect(find.text('Reopen completed work'), findsOneWidget);
    await tester.tap(find.text('Reopen completed work'));
    await tester.pump();
    expect(find.text('Current plan'), findsOneWidget);
    expect(find.text('3 of 3 done'), findsOneWidget);
    expect(find.text('Hide completed work'), findsOneWidget);
  });

  testWidgets('a terminal task folds, and switching task resets a reopen', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final first = bandStore(
      tasks: const [WireTask(content: 'Wire the slot', status: 'in_progress')],
    );
    addTearDown(first.dispose);
    final stopped = MarshalTask(
      id: 't-1',
      sessionId: 's-1',
      title: 'Task t-1',
      state: MarshalTaskState.stopped,
      updatedAt: now,
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: first, task: stopped),
      ),
    );
    await tester.pump();
    expect(find.text('Reopen completed work'), findsOneWidget);
    await tester.tap(find.text('Reopen completed work'));
    await tester.pump();
    expect(find.textContaining('Wire the slot'), findsOneWidget);

    // Another task never inherits the person's reopen of this one.
    final second = bandStore(
      tasks: const [WireTask(content: 'Other step', status: 'in_progress')],
    );
    addTearDown(second.dispose);
    final other = MarshalTask(
      id: 't-2',
      sessionId: 's-2',
      title: 'Task t-2',
      state: MarshalTaskState.stopped,
      updatedAt: now,
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(store: second, task: other),
      ),
    );
    await tester.pump();
    expect(find.text('Reopen completed work'), findsOneWidget);
    expect(find.textContaining('Other step'), findsNothing);
  });

  testWidgets('an investigative child opens only when the roster names it '
      'drillable', (tester) async {
    tester.view.physicalSize = const Size(1280, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final store = bandStore(
      children: const [
        WireChildSummary(
          id: 4,
          status: 'running',
          label: 'Inspect the fixture',
          drillable: true,
        ),
        WireChildSummary(id: 5, status: 'running', label: 'Plain child'),
      ],
    );
    addTearDown(store.dispose);
    final opened = <int>[];
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SupervisorCurrentTask(
          store: store,
          task: openTask(),
          onOpenChild: opened.add,
        ),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('Plain child'));
    await tester.pump();
    expect(opened, isEmpty, reason: 'a non-drillable child is a plain fact');
    await tester.tap(find.text('Inspect the fixture'));
    await tester.pump();
    expect(opened, [4]);
  });
}
