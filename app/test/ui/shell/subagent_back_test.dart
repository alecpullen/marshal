import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

/// A subagent's Back goes to the conversation that started it (agent control,
/// decision 1 as amended): the parent thread's place, with the child's id
/// dropped, rather than a reveal of the starting row. The screen's own test
/// only sees its callback, so the destination is pinned here.
void main() {
  const root = '/home/u/marshal';
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  List<MethodCall> recordNavigation(WidgetTester tester) {
    final calls = <MethodCall>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );
    return calls;
  }

  /// The parent's tree with the finished `agent.run` row that started subagent
  /// 7, and the band card that makes the child live.
  StackSnapshot parentSnapshot() => const StackSnapshot(
    sessionID: 'a-1',
    rev: 4,
    roots: ['turn:9'],
    nodes: [
      WireNode(id: 'turn:9', kind: 'turn', children: ['tool:9']),
      WireNode(
        id: 'tool:9',
        kind: 'tool',
        parent: 'turn:9',
        tool: WireTool(
          name: 'agent.run',
          display: 'Subagent',
          verb: 'ran',
          subagentID: 7,
          calls: [
            WireCall(
              callID: 'c1',
              target: 'the callers scan',
              summaryLine: 'started as subagent 7',
            ),
          ],
        ),
      ),
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: 0,
          total: 0,
          entities: [
            WireBandEntity(
              ref: 'sub:7',
              label: '#7 Subagent',
              detail: 'Reading the callers',
            ),
          ],
        ),
      ),
    ],
  );

  StackSnapshot childSnapshot() => const StackSnapshot(
    sessionID: 'a-1',
    rev: 2,
    roots: ['msg:1'],
    nodes: [
      WireNode(
        id: 'msg:1',
        kind: 'message',
        message: WireMessage(
          role: 'assistant',
          content: 'Reading the callers.',
        ),
      ),
    ],
  );

  ChildThreadModel buildChild(
    model.ThreadRef thread,
    int subagentId,
    StackStore parent,
    StackStore child,
  ) => ChildThreadModel(
    sessionId: thread.id,
    subagentId: subagentId,
    parent: parent,
    store: child,
    steer: (_, _) async => throw UnimplementedError(),
    cancel: () async => throw UnimplementedError(),
  );

  testWidgets(
    'back from a subagent lands on the conversation that started it',
    (tester) async {
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final fixture = await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project(root)],
            agents: [
              agent(id: 'a-1', project: root, name: 'Clean up the fixtures'),
            ],
          ),
        ], now: now),
      );
      final f = fixture!;
      await tester.runAsync(() => f.refresh());
      final inboxModel = inbox.InboxModel(f.store, client: f.clientFor);
      addTearDown(inboxModel.dispose);

      final calls = recordNavigation(tester);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(
              store: f.store,
              inbox: inboxModel,
              threadStore: (_) => StackStore.seeded(parentSnapshot()),
              subagentStore: (_, _) => StackStore.seeded(childSnapshot()),
              childThreadFor: buildChild,
            ),
            initialPlace: const Place.floor(),
            startPage: StartPlace(
              Place.withSubagent(host: 'local', id: 'a-1', subagent: 7),
            ),
          ),
        ),
      );
      await settleIo(tester);
      calls.clear();

      await tester.tap(
        find.byTooltip('Back to the conversation that started this subagent'),
      );
      await settleIo(tester);

      final written = calls
          .where((call) => call.method == 'routeInformationUpdated')
          .toList();
      expect(
        written.last.arguments['uri'],
        formatPlace(const Place(PlaceKind.thread, host: 'local', id: 'a-1')),
      );
    },
  );
}
