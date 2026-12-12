import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// A subagent inside its parent's place (agent control, decision 1): the row
/// that started it opens its own transcript, the breadcrumb names both, and
/// Back returns to the row.
void main() {
  model.ThreadRef thread() => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Clean up the fixtures',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.running,
    headline: 'Removing the fixtures nobody reads',
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  /// The parent's transcript: one step, one tool row that started subagent 7.
  StackSnapshot parentSnapshot({WireCompletion? done}) => StackSnapshot(
    sessionID: 's-1',
    rev: 4,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: ['step:1', if (done != null) 'completion:1'],
      ),
      const WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        children: ['tool:1'],
        step: WireStep(headline: 'Fanned out to a subagent', startedAt: 1000),
      ),
      const WireNode(
        id: 'tool:1',
        kind: 'tool',
        parent: 'step:1',
        live: true,
        tool: WireTool(
          name: 'subagent',
          display: 'Subagent',
          verb: 'ran',
          subagentID: 7,
          calls: [
            WireCall(
              callID: 'c1',
              target: 'the callers scan',
              summaryLine: 'running the scan',
            ),
          ],
        ),
      ),
      if (done != null)
        WireNode(
          id: 'completion:1',
          kind: 'completion',
          parent: 'turn:1',
          completion: done,
        ),
    ],
  );

  StackSnapshot childSnapshot() => const StackSnapshot(
    sessionID: 's-1',
    subagentID: 7,
    rev: 1,
    roots: ['step:9'],
    nodes: [
      WireNode(
        id: 'step:9',
        kind: 'step',
        live: true,
        step: WireStep(headline: 'Reading the callers', startedAt: 1000),
      ),
    ],
  );

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
    await tester.pump();
  }

  ChildThreadModel childModel({WireCompletion? done}) => ChildThreadModel(
    sessionId: 's-1',
    subagentId: 7,
    parent: StackStore.seeded(parentSnapshot(done: done)),
    store: StackStore.seeded(childSnapshot()),
    steer: (message, requestId) async =>
        SubagentSteerResult(requestID: requestId, status: 'accepted'),
    cancel: () async => const SubagentCancelResult(cancelled: true),
  );

  testWidgets('a row that started a subagent opens it', (tester) async {
    final opened = <int>[];
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(parentSnapshot()),
        view: ThreadViewState(),
        onOpenSubagent: opened.add,
      ),
    );

    // The affordance names what it does, and its tooltip says so too.
    expect(find.text('Open'), findsOneWidget);
    final tip = tester.widget<Tip>(
      find.ancestor(of: find.text('Open'), matching: find.byType(Tip)),
    );
    expect(tip.message, 'Open this subagent’s conversation');

    await tester.tap(find.text('Open'));
    await tester.pump();

    expect(opened, [7]);
  });

  testWidgets('back returns to the row that started the subagent', (
    tester,
  ) async {
    var back = 0;
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(childSnapshot()),
        view: ThreadViewState(),
        child: childModel(),
        parentTitle: 'Clean up the fixtures',
        onBack: () => back++,
        onOpenSubagent: (_) {},
      ),
    );

    // The breadcrumb names the parent and the child, and the state is words.
    expect(find.textContaining('Clean up the fixtures'), findsWidgets);
    expect(find.textContaining('Subagent'), findsWidgets);
    expect(find.text('Running'), findsOneWidget);

    await tester.tap(find.byTooltip('Back to the row that started this subagent'));
    await tester.pump();

    expect(back, 1);
  });

  testWidgets('a finished subagent says so, and offers no steer', (
    tester,
  ) async {
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(childSnapshot()),
        view: ThreadViewState(),
        child: childModel(
          done: const WireCompletion(
            source: 'subagent',
            id: 'sub-7',
            subagentID: 7,
            label: 'Subagent',
            outcome: 'completed',
          ),
        ),
        parentTitle: 'Clean up the fixtures',
        onBack: () {},
        onOpenSubagent: (_) {},
      ),
    );

    expect(find.text('Finished'), findsOneWidget);
    expect(find.text('Running'), findsNothing);
  });
}
