import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

import 'package:marshal_app/src/model/place.dart';

/// A worker's children, D5: a row opens the child's transcript in the same
/// popup the worker's transcript uses, and opening one is a read.
/// The running dot of the modal's own status line, which stays still.
final _runningDot = find.byWidgetPredicate(
  (widget) =>
      widget is Dot &&
      widget.status == Status.running &&
      widget.tooltip == Status.running.word &&
      !widget.pulse,
);

void main() {
  const projectRoot = '/home/u/marshal';

  /// One child as a session reports it.
  WorkerSubagent child({
    required int id,
    required String label,
    String status = 'running',
    bool drillable = true,
  }) => WorkerSubagent.fromJson({
    'id': id,
    'label': label,
    'status': status,
    'drillable': drillable,
  });

  /// The Floor with one implementing worker that reports [children], and the
  /// child store the popup is handed. With [realClient] the store is the app's
  /// own: the fake bridge behind the fixture answers it, so the requests a read
  /// makes can be inspected.
  ///
  /// [parent] is the retained stack the worker's own popup shows: the plan and
  /// the child roster its own overview draws. [childStack] is the stack a child
  /// popup reads, by the child's own id. [host] names the fixture host, so
  /// two hosts can share every id a worker and its children carry.
  Future<
    ({
      ModelFixture fixture,
      FactoryStore factory,
      List<(String, int)> asked,
      List<(String, String, int)> asks,
    })
  >
  pumpFloor(
    WidgetTester tester, {
    List<WorkerSubagent>? children,
    bool realClient = false,
    bool fleetWorker = true,
    String host = 'local',
    StackSnapshot Function(String sessionID)? parent,
    StackSnapshot Function(String sessionID, int subagentId)? childStack,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // A popup an earlier case left open is a route of the last tree's
    // navigator: a fresh tree replaces it, so the next tap is not blocked by
    // a sheet from the case before.
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump();

    StackSnapshot empty(String sessionID, [int subagentId = 0]) =>
        StackSnapshot(
          sessionID: sessionID,
          subagentID: subagentId == 0 ? null : subagentId,
          rev: 1,
          roots: const [],
          nodes: const [],
        );

    final item = factoryItem(
      id: 'wo-impl',
      title: 'Factory floor children',
      state: 'implementing',
      project: projectRoot,
      workers: [
        factoryWorker(
          agentId: 'ag-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
        ),
      ],
    );
    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: host,
          projects: [project(projectRoot)],
          agents: [
            // With [fleetWorker] the fleet lists the worker itself, so its
            // own status is what the popup reads; without one the worker is
            // the item's alone, so the item's stage is the only status it
            // has.
            fleetWorker
                ? agent(
                    id: 'ag-impl',
                    project: projectRoot,
                    status: AgentState.agentRunning,
                    subagents: children ?? [child(id: 7, label: 'scout')],
                  )
                : agent(id: 'a-1', project: projectRoot),
          ],
          factoryItems: [item],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh(host));
    final box = inbox.InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(box.dispose);

    final asked = <(String, int)>[];
    final asks = <(String, String, int)>[];
    StackStore build(ThreadRef thread, int subagentId) {
      if (realClient) {
        return StackStore(
          fixture.clientFor(thread.host),
          thread.id,
          subagentId: subagentId,
        );
      }
      return StackStore.seeded(
        childStack?.call(thread.id, subagentId) ?? empty(thread.id, subagentId),
      );
    }

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: box,
            factory: factory,
            readPreference: (key) => key == floorFoldedPreference
                ? floorFoldedValue(const {
                    'workers': false,
                    'rack': false,
                    'rack:parked': false,
                  })
                : null,
            threadStore: (thread) =>
                StackStore.seeded(parent?.call(thread.id) ?? empty(thread.id)),
            subagentStore: (thread, subagentId) {
              asked.add((thread.id, subagentId));
              asks.add((thread.host, thread.id, subagentId));
              return build(thread, subagentId);
            },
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
    return (fixture: fixture, factory: factory, asked: asked, asks: asks);
  }

  /// The retained stack of a worker whose own overview the popup draws: a
  /// nine-step plan at step 8 and the child roster [childIds] names.
  StackSnapshot parentStack(
    String sessionID, {
    List<int> childIds = const [7],
  }) {
    final tasks = [
      for (var i = 1; i <= 9; i++)
        WireTask(
          id: 't$i',
          content: 'Step $i',
          status: i <= 7
              ? 'completed'
              : i == 8
              ? 'in_progress'
              : 'pending',
        ),
    ];
    return StackSnapshot(
      sessionID: sessionID,
      rev: 1,
      roots: const ['turn:1'],
      nodes: [
        const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'band']),
        const WireNode(
          id: 'msg:1',
          kind: 'message',
          parent: 'turn:1',
          message: WireMessage(
            role: 'agent',
            content: 'The worker’s last words.',
          ),
        ),
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(
            done: 7,
            total: 9,
            tasks: tasks,
            children: [
              for (final id in childIds)
                WireChildSummary(
                  id: id,
                  status: 'running',
                  label: 'scout',
                  drillable: true,
                ),
            ],
          ),
        ),
      ],
    );
  }

  /// The stack a child popup reads: its own band with a one-step plan.
  StackSnapshot childPlan(String sessionID, int subagentId) => StackSnapshot(
    sessionID: sessionID,
    subagentID: subagentId,
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      const WireNode(id: 'turn:1', kind: 'turn', children: ['band']),
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: 0,
          total: 1,
          tasks: [
            WireTask(
              id: 'c1',
              content: 'Read the callers for the child',
              status: 'in_progress',
            ),
          ],
        ),
      ),
    ],
  );

  /// Opens the card's children line, then the row that names [label].
  Future<void> openChild(WidgetTester tester, String line, String label) async {
    await tester.tap(
      find.descendant(of: find.byType(WorkerRack), matching: find.text(line)),
    );
    await tester.pump();
    await tester.tap(
      find.descendant(of: find.byType(WorkerRack), matching: find.text(label)),
    );
    await tester.pump();
  }

  testWidgets('tapping a child row opens the popup, read with that child id', (
    tester,
  ) async {
    final pumped = await pumpFloor(tester);
    await openChild(tester, '1 subagent: 1 running', 'scout');

    // The popup is titled by the worker's role and the child's label, and it is
    // the same sheet a worker's own transcript uses.
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Implementer · scout'), findsOneWidget);
    // The stack was asked for with the child's id on the worker's own session.
    expect(pumped.asked, [('ag-impl', 7)]);
    // The worker's own copy-TUI command stays: the child has no session of its
    // own to attach to.
    expect(find.text('Copy TUI cmd'), findsOneWidget);
  });

  testWidgets('a row whose transcript is not kept opens nothing', (
    tester,
  ) async {
    final pumped = await pumpFloor(
      tester,
      children: [child(id: 7, label: 'scout', drillable: false)],
    );
    await openChild(tester, '1 subagent: 1 running', 'scout');

    expect(find.byType(Sheet), findsNothing);
    expect(pumped.asked, isEmpty);
  });

  testWidgets('opening a child starts and resumes nothing on the worker', (
    tester,
  ) async {
    // The real client, as the app wires it: a child read goes through the
    // session's own stack route with the child's id, and never through a route
    // that could start or resume the worker.
    final pumped = await pumpFloor(tester, realClient: true);
    await openChild(tester, '1 subagent: 1 running', 'scout');
    for (var i = 0; i < 4; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }

    final requests = pumped.fixture.bridges['local']!.requests;
    expect(
      requests.any(
        (r) =>
            r.uri.startsWith('/api/sessions/ag-impl/stack') &&
            r.uri.contains('subagent=7'),
      ),
      isTrue,
      reason:
          'the child stack was not read: ${[for (final r in requests) r.uri]}',
    );
    final starts = [
      for (final r in requests)
        if (r.uri.contains('/load') ||
            r.uri.contains('/prompt') ||
            r.uri.contains('/steer') ||
            r.uri.contains('/resume') ||
            r.uri.contains('/start') ||
            (r.method == 'POST' && r.uri.startsWith('/api/agents')))
          '${r.method} ${r.uri}',
    ];
    expect(starts, isEmpty, reason: 'opening a child resumed the worker');
  });

  testWidgets('the worker popup draws its own plan and child roster', (
    tester,
  ) async {
    final pumped = await pumpFloor(
      tester,
      parent: (sessionID) => parentStack(sessionID),
    );
    // The worker's own transcript opens from its slot in the rack.
    await tester.tap(
      find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Implementer'),
      ),
    );
    await tester.pump();
    await tester.pump();

    expect(find.byType(Sheet), findsOneWidget);
    // The worker's title and host are preserved in the popup.
    expect(find.text('Agent ag-impl'), findsOneWidget);
    expect(find.text('local · ag-impl'), findsOneWidget);
    // Its plan is the compact four-row window around the active step, and
    // its children are the roster the worker reports.
    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('7 of 9 done'), findsOneWidget);
    expect(find.text('Step 6'), findsOneWidget);
    expect(find.text('Step 7'), findsOneWidget);
    expect(find.text('Step 8'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);
    expect(find.text('Step 5'), findsNothing);
    expect(find.text('In progress'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'View all 9 steps'), findsOneWidget);
    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('scout'), findsOneWidget);
    expect(find.text('#7'), findsOneWidget);
    // The shared transcript is under the overview, and the modal's own
    // actions are kept.
    expect(find.text('The worker’s last words.'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Close'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Open full page'), findsOneWidget);
    expect(pumped.asked, isEmpty, reason: 'no child was opened');
  });

  testWidgets('a child opened from the rack selects the same id as from its '
      'parent roster', (tester) async {
    // The rack's child row opens the child's popup, read with id 7, and the
    // popup draws the child's own plan from that stack.
    final rack = await pumpFloor(tester, childStack: childPlan);
    await openChild(tester, '1 subagent: 1 running', 'scout');
    expect(find.text('Implementer · scout'), findsOneWidget);
    expect(find.text('Read the callers for the child'), findsOneWidget);
    expect(find.text('0 of 1 done'), findsOneWidget);
    expect(rack.asked, [('ag-impl', 7)]);

    // The parent's own roster in the worker's popup opens the same child, and
    // selects the same id: neither binds a child by label or position.
    final roster = await pumpFloor(
      tester,
      parent: (sessionID) => parentStack(sessionID),
      childStack: childPlan,
    );
    await tester.tap(
      find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Implementer'),
      ),
    );
    await tester.pump();
    await tester.pump();
    final modal = find.byType(Sheet);
    final scout = find.descendant(of: modal, matching: find.text('scout'));
    // The roster sits under the compact plan in the popup's own scroll box:
    // scroll it into view, as a person would.
    await tester.ensureVisible(scout);
    await tester.pump();
    await tester.tap(scout);
    await tester.pump();

    // The child's popup is the same sheet a worker's child uses, and the
    // stack was asked for the same id the rack selected.
    expect(find.text('Implementer · scout'), findsOneWidget);
    expect(find.text('Read the callers for the child'), findsOneWidget);
    expect(roster.asked, [('ag-impl', 7)]);
    expect(roster.asked, rack.asked);
  });

  testWidgets('two hosts sharing an id select their own host\'s child', (
    tester,
  ) async {
    final local = await pumpFloor(tester);
    await openChild(tester, '1 subagent: 1 running', 'scout');
    expect(local.asks, [('local', 'ag-impl', 7)]);

    final strix = await pumpFloor(tester, host: 'strix');
    await openChild(tester, '1 subagent: 1 running', 'scout');
    expect(
      strix.asks,
      [('strix', 'ag-impl', 7)],
      reason:
          'the child is read on its own host, never another host with '
          'the same id',
    );
  });

  testWidgets('a worker finishing with the modal open stops saying it runs', (
    tester,
  ) async {
    // The worker is the item's alone: its stage is the only status it has, so
    // the item finishing is the worker finishing.
    final pumped = await pumpFloor(
      tester,
      fleetWorker: false,
      parent: (sessionID) => parentStack(sessionID),
    );
    await tester.tap(
      find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Implementer'),
      ),
    );
    await tester.pump();
    await tester.pump();
    final modal = find.byType(Sheet);
    expect(modal, findsOneWidget);
    expect(find.descendant(of: modal, matching: _runningDot), findsOneWidget);
    expect(find.text('Work plan'), findsOneWidget);

    // The work finished: the item left the implementing stage.
    final finished = factoryItem(
      id: 'wo-impl',
      title: 'Factory floor children',
      state: 'ready',
      version: 2,
      project: projectRoot,
      workers: [
        factoryWorker(
          agentId: 'ag-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
        ),
      ],
    );
    pumped.fixture.serve('local', '/api/factory/items', {
      'items': [factorySummaryJson(finished)],
    });
    pumped.fixture.serve('local', '/api/factory/items/wo-impl', {
      'item': finished.toJson(),
    });
    await tester.runAsync(() => pumped.factory.refresh('local'));
    await tester.runAsync(
      () => eventually(
        () => pumped.factory.byId('local', 'wo-impl')?.version == 2,
      ),
    );
    await tester.pump();
    await tester.pump();

    expect(find.byType(Sheet), findsOneWidget);
    expect(
      find.descendant(of: modal, matching: _runningDot),
      findsNothing,
      reason: 'the modal read the worker again',
    );
    // Its recorded plan and words stay drawn after it finishes.
    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('The worker’s last words.'), findsOneWidget);
  });
}
