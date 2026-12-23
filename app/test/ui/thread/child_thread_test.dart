import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/child_panel.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart' show unfold;

/// A transport these tests never use: every store here is seeded or injects
/// its own fetcher, so no request is sent and no socket is opened.
class _UnusedTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the child thread test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the child thread test does not open streams');
}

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

  /// Two children of one parent, as the roster reports them: 7 is live and
  /// drillable, and 8 completed with a recorded report and no drill.
  StackSnapshot rosterSnapshot() => StackSnapshot(
    sessionID: 's-1',
    rev: 4,
    roots: const ['turn:1'],
    nodes: [
      const WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: ['tool:1', 'tool:2', 'completion:8'],
      ),
      const WireNode(
        id: 'tool:1',
        kind: 'tool',
        parent: 'turn:1',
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
      const WireNode(
        id: 'tool:2',
        kind: 'tool',
        parent: 'turn:1',
        tool: WireTool(
          name: 'agent.run',
          display: 'Subagent',
          verb: 'ran',
          subagentID: 8,
          calls: [
            WireCall(
              callID: 'c2',
              target: 'the docs sweep',
              summaryLine: 'started as subagent 8',
            ),
          ],
        ),
      ),
      const WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: 0,
          total: 0,
          children: [
            WireChildSummary(
              id: 7,
              status: 'running',
              label: 'Subagent',
              headline: 'Reading the callers',
              drillable: true,
            ),
            WireChildSummary(
              id: 8,
              status: 'done',
              label: 'Subagent',
              headline: 'Renamed the docs headings',
            ),
          ],
        ),
      ),
      const WireNode(
        id: 'completion:8',
        kind: 'completion',
        completion: WireCompletion(
          source: 'subagent',
          id: 'sub-8',
          subagentID: 8,
          label: 'Subagent',
          outcome: 'completed',
          report: 'Renamed the docs headings.',
        ),
      ),
    ],
  );

  /// One child that is running but not drillable, with no recorded report: a
  /// row with a status and nothing to open.
  StackSnapshot statusOnlySnapshot() => StackSnapshot(
    sessionID: 's-1',
    rev: 4,
    roots: const ['turn:1'],
    nodes: [
      const WireNode(id: 'turn:1', kind: 'turn', children: ['tool:9']),
      const WireNode(
        id: 'tool:9',
        kind: 'tool',
        parent: 'turn:1',
        tool: WireTool(
          name: 'agent.run',
          display: 'Subagent',
          verb: 'ran',
          subagentID: 9,
          calls: [
            WireCall(
              callID: 'c9',
              target: 'the lint sweep',
              summaryLine: 'started as subagent 9',
            ),
          ],
        ),
      ),
      const WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: 0,
          total: 0,
          children: [
            WireChildSummary(
              id: 9,
              status: 'running',
              label: 'Subagent',
              headline: 'Running the lint sweep',
            ),
          ],
        ),
      ),
    ],
  );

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
    final store = StackStore.seeded(parentSnapshot());
    final view = ThreadViewState();
    unfold(store, view);
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: store,
        view: view,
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

    // The field is labelled with what it does to whom: the child's ID and the
    // assignment its starting row carried (D3).
    expect(find.text('Steer #7 · the callers scan…'), findsOneWidget);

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

  testWidgets('a child is shown beside the parent, with its own plan and '
      'controls', (tester) async {
    final opened = <int>[];
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(parentSnapshot()),
        view: ThreadViewState(),
        onOpenSubagent: opened.add,
        side: ChildPanel(
          child: childModel(),
          thread: thread(),
          view: ThreadViewState(),
          onExpand: () {},
          onClose: () {},
        ),
        onCloseSubagent: () {},
      ),
    );

    // The parent's own conversation is still drawn beside the child: the row
    // that started it is in the parent's transcript.
    expect(find.textContaining('Fanned out to a subagent'), findsOneWidget);
    // The child's panel names it by ID and assignment, and its own store's
    // rows are drawn there.
    final panel = find.byType(ChildPanel);
    expect(panel, findsOneWidget);
    expect(
      find.descendant(of: panel, matching: find.text('#7 · the callers scan')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: panel, matching: find.text('Reading the callers')),
      findsOneWidget,
    );
    // Both controls name the child's ID and assignment, and neither is the
    // parent's: the parent's own composer is not in this screen at all.
    expect(find.text('Steer #7 · the callers scan…'), findsOneWidget);
    expect(find.text('Stop #7 · the callers scan'), findsOneWidget);
    expect(find.text('Steer Subagent…'), findsNothing);
    expect(
      find.byTooltip('Open #7 · the callers scan on its own page'),
      findsOneWidget,
    );
    expect(find.byTooltip('Close #7 · the callers scan'), findsOneWidget);

    // Escape closes the nearest layer: the child beside the parent, and the
    // parent's row that opens it is untouched.
    expect(opened, isEmpty);
  });

  testWidgets('Escape closes the child beside the parent first', (
    tester,
  ) async {
    var closed = 0;
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(parentSnapshot()),
        view: ThreadViewState(),
        onOpenSubagent: (_) {},
        side: ChildPanel(
          child: childModel(),
          thread: thread(),
          view: ThreadViewState(),
        ),
        onCloseSubagent: () => closed++,
      ),
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    expect(closed, 1, reason: 'Escape closes the child, not browse mode');
  });

  testWidgets('stop asks first, and the child is stopped only on a yes', (
    tester,
  ) async {
    var cancels = 0;
    final child = childModel(
      cancel: () async {
        cancels++;
        return const SubagentCancelResult(cancelled: true);
      },
    );
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: ChildPanel(
          child: child,
          thread: thread(),
          view: ThreadViewState(),
        ),
      ),
    );

    await tester.tap(find.text('Stop #7 · the callers scan'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    // The confirmation names the child the stop is about.
    expect(find.text('Stop #7 · the callers scan?'), findsOneWidget);
    expect(cancels, 0, reason: 'nothing is asked until the person confirms');

    await tester.tap(find.widgetWithText(Btn, 'Let it carry on'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 500));
    await tester.pump(const Duration(milliseconds: 500));

    expect(cancels, 0, reason: 'a cancel the person declined asks nothing');
    expect(find.text('Stop #7 · the callers scan?'), findsNothing);

    await tester.tap(find.text('Stop #7 · the callers scan'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.widgetWithText(Btn, 'Stop subagent').last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(cancels, 1);
    // The acknowledgement is not the end: the child is stopping, and the
    // stop control is gone because there is nothing left to ask.
    expect(find.text('Stopping'), findsOneWidget);
    expect(find.text('Stop #7 · the callers scan'), findsNothing);
  });

  testWidgets('a child completing mid-draft keeps the draft and says it '
      'finished', (tester) async {
    final parent = StackStore.seeded(parentSnapshot());
    final steered = <String>[];
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: StackStore.seeded(childSnapshot()),
      steer: (message, requestId) async {
        steered.add(message);
        return SubagentSteerResult(requestID: requestId, status: 'accepted');
      },
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: ChildPanel(
          child: child,
          thread: thread(),
          view: ThreadViewState(),
        ),
      ),
    );

    await tester.enterText(
      find.byType(EditableText),
      'check the callers test first',
    );
    await tester.pump();
    expect(find.text('check the callers test first'), findsOneWidget);

    // The child's completion arrives while the person is still typing: the
    // panel says it finished, and the words are neither sent to the child nor
    // handed to the parent's conversation.
    parent.onUpdate({
      'kind': 'stack_patch',
      'rev': 5,
      'baseRev': 4,
      'roots': ['turn:1'],
      'upsert': [
        const WireNode(
          id: 'turn:1',
          kind: 'turn',
          children: ['step:1', 'completion:1'],
        ).toJson(),
        const WireNode(
          id: 'completion:1',
          kind: 'completion',
          parent: 'turn:1',
          completion: WireCompletion(
            source: 'subagent',
            id: 'sub-7',
            subagentID: 7,
            label: 'Subagent',
            outcome: 'completed',
            report: 'Renamed the callers to sources.',
          ),
        ).toJson(),
      ],
    });
    await tester.pump();
    await tester.pump();

    expect(find.text('Finished'), findsOneWidget);
    // The field cannot take an instruction any more, and says why.
    expect(find.text('The subagent has finished.'), findsOneWidget);
    // The completion's recorded report is readable where there is no live
    // drill, and the draft went nowhere: no steer, and no stop offered.
    expect(find.text('Renamed the callers to sources.'), findsOneWidget);
    expect(find.text('check the callers test first'), findsOneWidget);
    expect(steered, isEmpty);
    expect(find.text('Stop #7 · the callers scan'), findsNothing);
  });

  testWidgets('a child read that recovers rebuilds the panel from its own '
      'store', (tester) async {
    final parent = StackStore.seeded(parentSnapshot());
    var reads = 0;
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      subagentId: 7,
      fetcher: (sessionId, subagentId) async {
        reads++;
        if (reads == 1) throw BridgeFailure(500, 'not ready yet');
        return childSnapshot();
      },
    );
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: store,
      steer: (message, requestId) async =>
          SubagentSteerResult(requestID: requestId, status: 'accepted'),
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
    await store.refresh();
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: ChildPanel(
          child: child,
          thread: thread(),
          view: ThreadViewState(),
        ),
      ),
    );

    // The first read failed: the panel says so where the rows would be.
    expect(
      find.text('The subagent’s transcript could not be read.'),
      findsOneWidget,
    );
    expect(find.text('Reading the callers'), findsNothing);

    // The child's own store answers without the parent's tree changing: the
    // panel rebuilds from that store, not from the next parent notification.
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();

    expect(reads, 2);
    expect(find.text('Reading the callers'), findsOneWidget);
    expect(
      find.text('The subagent’s transcript could not be read.'),
      findsNothing,
    );

    store.dispose();
    child.dispose();
    parent.dispose();
  });

  testWidgets('a child the bridge has no stack for says it is unavailable', (
    tester,
  ) async {
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      subagentId: 7,
      fetcher: (sessionId, subagentId) async =>
          throw BridgeFailure(501, 'the agent has no stack'),
    );
    await store.refresh();
    expect(store.status, StackStatus.unsupported);

    final parent = StackStore.seeded(parentSnapshot());
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: store,
      steer: (message, requestId) async =>
          SubagentSteerResult(requestID: requestId, status: 'accepted'),
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: ChildPanel(
          child: child,
          thread: thread(),
          view: ThreadViewState(),
        ),
      ),
    );

    // Missing evidence is said rather than drawn as an empty transcript, and
    // the child's own header and controls remain. The bridge answered (501),
    // so the panel does not claim the host is down.
    expect(find.byType(Transcript), findsNothing);
    expect(
      find.text('The subagent’s transcript is not available'),
      findsOneWidget,
    );
    expect(
      find.text('This bridge has no stack for this subagent.'),
      findsOneWidget,
    );
    expect(find.textContaining('is unreachable'), findsNothing);
    expect(find.text('#7 · the callers scan'), findsOneWidget);

    store.dispose();
    child.dispose();
    parent.dispose();
  });

  testWidgets('a failed child’s recorded failure is drawn in the panel', (
    tester,
  ) async {
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: ChildPanel(
          child: childModel(
            done: const WireCompletion(
              source: 'subagent',
              id: 'sub-7',
              subagentID: 7,
              label: 'Subagent',
              outcome: 'failed',
              failed: true,
              error: 'The callers scan exited 2.',
            ),
          ),
          thread: thread(),
          view: ThreadViewState(),
        ),
      ),
    );

    expect(find.text('Failed'), findsOneWidget);
    expect(find.text('The callers scan exited 2.'), findsOneWidget);
    expect(find.text('Stop #7 · the callers scan'), findsNothing);
  });

  testWidgets('a recorded report opens from the roster without a live drill', (
    tester,
  ) async {
    final opened = <int>[];
    await pump(
      tester,
      SizedBox(
        width: 400,
        height: 600,
        child: SessionOverviewPanel(
          overview: SessionOverview.fromStack(
            StackStore.seeded(rosterSnapshot()),
            thread: thread(),
          ),
          onOpenSubagent: opened.add,
        ),
      ),
    );

    // Child 8 completed with a recorded report and no drill: its report is
    // readable, so the row opens it.
    await tester.tap(find.text('#8'));
    await tester.pump();
    expect(opened, [8]);

    // Child 7 is live and drillable: it opens beside the parent too.
    await tester.tap(find.text('#7'));
    await tester.pump();
    expect(opened, [8, 7]);
  });

  testWidgets(
    'a child with neither a drill nor a report is a status-only row',
    (tester) async {
      var taps = 0;
      await pump(
        tester,
        SizedBox(
          width: 400,
          height: 600,
          child: SessionOverviewPanel(
            overview: SessionOverview.fromStack(
              StackStore.seeded(statusOnlySnapshot()),
              thread: thread(),
            ),
            onOpenSubagent: (_) => taps++,
          ),
        ),
      );

      // The row still names the child, its state and its assignment: only the
      // control is absent, because there is nothing to open.
      final panel = find.byType(SessionOverviewPanel);
      expect(
        find.descendant(of: panel, matching: find.text('#9')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: panel, matching: find.text('Running')),
        findsOneWidget,
      );
      await tester.tap(find.text('#9'));
      await tester.pump();
      expect(taps, 0, reason: 'a row with nothing to open takes no tap');
    },
  );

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

  testWidgets('cancelling a child leaves the parent turn and draft alone', (
    tester,
  ) async {
    var childCancels = 0;
    var parentCancels = 0;
    final parentView = ThreadViewState()..draft = 'Keep the coordinator draft';
    final parentComposer = ComposerModel(
      prompt: (text) async {},
      steer: (text) async {},
      cancel: () async => parentCancels++,
      setMode: (mode) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: parentView,
      running: true,
    );
    addTearDown(parentComposer.dispose);
    addTearDown(parentView.dispose);
    final child = childModel(
      cancel: () async {
        childCancels++;
        return const SubagentCancelResult(cancelled: true);
      },
    );
    await pump(
      tester,
      ThreadScreen(
        thread: thread(),
        store: StackStore.seeded(childSnapshot()),
        view: parentView,
        child: child,
        parentTitle: 'Clean up the fixtures',
        onBack: () {},
        onOpenSubagent: (_) {},
        composer: ThreadComposer(model: parentComposer, view: parentView),
      ),
    );

    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.text('Cancel subagent'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    // The child's cancel reached the child only: the coordinator's turn was
    // not cancelled and the coordinator's draft is retained.
    expect(childCancels, 1);
    expect(parentCancels, 0);
    expect(parentView.draft, 'Keep the coordinator draft');
    expect(find.text('Stopping'), findsOneWidget);
  });
}
