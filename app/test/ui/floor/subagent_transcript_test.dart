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

/// A worker's children, D5: a row opens the child's transcript in the same
/// popup the worker's transcript uses, and opening one is a read.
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
  Future<({ModelFixture fixture, List<(String, int)> asked})> pumpFloor(
    WidgetTester tester, {
    List<WorkerSubagent>? children,
    bool realClient = false,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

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
          name: 'local',
          projects: [project(projectRoot)],
          agents: [
            agent(
              id: 'ag-impl',
              project: projectRoot,
              status: AgentState.agentRunning,
              subagents: children ?? [child(id: 7, label: 'scout')],
            ),
          ],
          factoryItems: [item],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final box = inbox.InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(box.dispose);

    final asked = <(String, int)>[];
    StackStore build(ThreadRef thread, int subagentId) {
      if (realClient) {
        return StackStore(
          fixture.clientFor(thread.host),
          thread.id,
          subagentId: subagentId,
        );
      }
      return StackStore.seeded(
        StackSnapshot(
          sessionID: thread.id,
          rev: 1,
          roots: const [],
          nodes: const [],
        ),
      );
    }

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          store: fixture.store,
          inbox: box,
          factory: factory,
          readPreference: (key) => key == floorFoldedPreference
              ? floorFoldedValue(const {'rack': false, 'rack:parked': false})
              : null,
          threadStore: (thread) => StackStore.seeded(
            StackSnapshot(
              sessionID: thread.id,
              rev: 1,
              roots: const [],
              nodes: const [],
            ),
          ),
          subagentStore: (thread, subagentId) {
            asked.add((thread.id, subagentId));
            return build(thread, subagentId);
          },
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
    return (fixture: fixture, asked: asked);
  }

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
}
