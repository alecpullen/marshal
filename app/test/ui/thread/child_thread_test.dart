import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// A subagent inside its parent's place (agent control, decision 1 as amended):
/// the row that started it opens its own transcript, the breadcrumb names both,
/// and Back returns to the conversation that started the subagent.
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

  /// The parent's transcript: one step and the finished `agent.run` row that
  /// started subagent 7, plus — while [live] — the band's running card for it.
  /// The row cannot say the child is working: the call returned when the child
  /// started, and the band is the agent's own list of what is still running.
  StackSnapshot parentSnapshot({WireCompletion? done, bool live = true}) =>
      StackSnapshot(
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
            step: WireStep(
              headline: 'Fanned out to a subagent',
              startedAt: 1000,
            ),
          ),
          const WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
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
              entities: live
                  ? const [
                      WireBandEntity(
                        ref: 'sub:7',
                        label: '#7 Subagent',
                        detail: 'Reading the callers',
                      ),
                    ]
                  : null,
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

  ChildThreadModel childModel({
    WireCompletion? done,
    Future<SubagentSteerResult> Function(String, String)? steer,
    Future<SubagentCancelResult> Function()? cancel,
  }) => ChildThreadModel(
    sessionId: 's-1',
    subagentId: 7,
    parent: StackStore.seeded(parentSnapshot(done: done)),
    store: StackStore.seeded(childSnapshot()),
    steer:
        steer ??
        (message, requestId) async =>
            SubagentSteerResult(requestID: requestId, status: 'accepted'),
    cancel: cancel ?? () async => const SubagentCancelResult(cancelled: true),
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

    // A compact child link names the child, and its tooltip says what it
    // does; it is never the generic Open card.
    expect(find.text('Open'), findsNothing);
    expect(find.text('Subagent #7'), findsOneWidget);
    final tip = tester.widget<Tip>(
      find.ancestor(of: find.text('Subagent #7'), matching: find.byType(Tip)),
    );
    expect(tip.message, 'Open this subagent’s conversation');

    await tester.tap(find.text('Subagent #7'));
    await tester.pump();

    expect(opened, [7]);
  });

  testWidgets('back returns to the conversation that started the subagent', (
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

    // The tooltip names what Back does: the conversation that started the
    // subagent, not the row itself (agent control, decision 1 as amended), and
    // the screen hands the move to its caller.
    await tester.tap(
      find.byTooltip('Back to the conversation that started this subagent'),
    );
    await tester.pump();

    expect(back, 1);
  });

  testWidgets('a finished subagent offers neither', (tester) async {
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

  testWidgets('a steer is queued, not done', (tester) async {
    final steered = <String>[];
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(childSnapshot()),
        view: ThreadViewState(),
        child: childModel(
          steer: (message, requestId) async {
            steered.add(message);
            return SubagentSteerResult(
              requestID: requestId,
              status: 'accepted',
            );
          },
        ),
        parentTitle: 'Clean up the fixtures',
        onBack: () {},
        onOpenSubagent: (_) {},
      ),
    );

    // The field is labelled with what it does to whom.
    expect(find.text('Steer Subagent…'), findsOneWidget);

    await tester.enterText(
      find.byType(EditableText),
      'check the callers test first',
    );
    await tester.tap(find.text('Send'));
    await tester.pump();
    await tester.pump();

    expect(steered, ['check the callers test first']);
    // An acceptance is a queue, not a completion.
    expect(find.text('Queued for the subagent'), findsOneWidget);
  });

  testWidgets('a finished subagent’s composer says why it cannot be steered', (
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

    expect(find.text('The subagent has finished.'), findsWidgets);
    expect(find.byType(EditableText), findsNothing);
  });

  testWidgets('cancel shows stopping until the completion', (tester) async {
    var cancels = 0;
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(childSnapshot()),
        view: ThreadViewState(),
        child: childModel(
          cancel: () async {
            cancels++;
            return const SubagentCancelResult(cancelled: true);
          },
        ),
        parentTitle: 'Clean up the fixtures',
        onBack: () {},
        onOpenSubagent: (_) {},
      ),
    );

    await tester.tap(find.byTooltip('More actions'));
    // The transcript's live row animates, so the tree never settles: fixed
    // pumps let the menu open and the choice be taken.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Cancel subagent'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(cancels, 1);
    // The acknowledgement is not the end: the child is stopping until its own
    // completion names it.
    expect(find.text('Stopping'), findsOneWidget);
  });

  testWidgets('a child’s overview shows its own status, not its parent’s', (
    tester,
  ) async {
    final parent = model.ThreadRef(
      host: 'local',
      id: 'a-1',
      project: '/home/u/marshal',
      title: 'Clean up the fixtures',
      kind: model.ThreadKind.session,
      status: model.ThreadStatus.idle,
      headline: 'A terminal is attached',
      lastActive: DateTime.utc(2026, 11, 17, 4, 10),
    );
    await pump(
      tester,
      ThreadScreen(
        thread: parent,
        store: StackStore.seeded(childSnapshot()),
        view: ThreadViewState(),
        inspector: InspectorState(tab: InspectorTab.overview),
        child: childModel(),
        parentTitle: 'Clean up the fixtures',
        onBack: () {},
        onOpenSubagent: (_) {},
      ),
    );

    final panel = find.byType(SessionOverviewPanel);
    expect(panel, findsOneWidget);
    // The child's own Running status is shown in the Session facts.
    expect(
      find.descendant(of: panel, matching: find.text('Running')),
      findsOneWidget,
    );
    // The parent's Idle status and attached headline are never borrowed.
    expect(
      find.descendant(of: panel, matching: find.text('Idle')),
      findsNothing,
    );
    expect(
      find.descendant(of: panel, matching: find.text('Attached')),
      findsNothing,
    );
    expect(
      find.descendant(of: panel, matching: find.text('A terminal is attached')),
      findsNothing,
    );
  });
}
