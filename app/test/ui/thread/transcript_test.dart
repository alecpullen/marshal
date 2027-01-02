import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart' as asks_model;
import 'package:marshal_app/src/model/inbox_model.dart' as asks_model;
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_reading.dart'
    show stoppedByRestart;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../support/reading_fixtures.dart';
import 'support.dart';

/// A transport no test here uses: each injects the store's fetcher, so no
/// request is sent and no socket is opened.
class _UnusedTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the transcript test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the transcript test does not open streams');
}

void main() {
  testWidgets('switching layouts keeps expanded tool output and draft', (
    tester,
  ) async {
    final store = readingStore(inlineTranscriptSnapshot());
    final view = ThreadViewState()
      ..draft = 'Keep this draft'
      ..revealOpen('step:step:verify-retry');
    await tester.pumpWidget(
      EmberApp(
        home: Transcript(
          kind: TranscriptKind.chat,
          store: store,
          view: view,
          running: true,
          now: DateTime.utc(2026, 12, 10, 9, 30),
        ),
      ),
    );
    await tester.pump();
    expect(
      tester.widget<TurnPrompt>(find.byType(TurnPrompt).first).speaker,
      isNull,
    );
    expect(find.text('12s'), findsOneWidget);
    await tester.tap(find.text('queue/worker.go'));
    await tester.pump();
    expect(find.byType(OutputBlock), findsOneWidget);
    await tester.tap(find.text('Flat'));
    await tester.pump();
    expect(view.transcriptLayout, TranscriptLayout.flat);
    expect(view.draft, 'Keep this draft');
    expect(find.text('You'), findsWidgets);
    expect(find.byType(OutputBlock), findsOneWidget);
    expect(find.byType(RunningBar), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    view.dispose();
    store.dispose();
  });

  testWidgets('renders each node kind with the row for it', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: [
              'msg:user',
              'msg:agent',
              'step:1',
              'think:1',
              'run:1',
              'plan:1',
              'done:1',
              'rcpt:1',
            ],
          ),
          WireNode(
            id: 'msg:user',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Do the thing'),
          ),
          WireNode(
            id: 'msg:agent',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'Doing it now'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            step: WireStep(headline: 'Mapped the fixtures'),
          ),
          WireNode(
            id: 'think:1',
            kind: 'thinking',
            parent: 'turn:1',
            thinking: WireThinking(text: 'The parser is the first stop'),
          ),
          WireNode(
            id: 'run:1',
            kind: 'runEvent',
            parent: 'turn:1',
            runEvent: WireRunEvent(kind: 'review', title: 'Reviewed task 2'),
          ),
          WireNode(
            id: 'plan:1',
            kind: 'plan',
            parent: 'turn:1',
            plan: WirePlan(done: 1, total: 3, activeText: 'Write the rows'),
          ),
          WireNode(
            id: 'done:1',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'job',
              id: 'job-3',
              label: 'shell.run',
              outcome: 'done',
              summary: 'the suite passed',
            ),
          ),
          WireNode(
            id: 'rcpt:1',
            kind: 'receipt',
            parent: 'turn:1',
            receipt: WireReceipt(
              durationMs: 95000,
              tasks: 2,
              steps: 4,
              tools: 3,
              files: 2,
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    expect(find.byType(TurnPrompt), findsOneWidget);
    expect(find.text('Do the thing'), findsOneWidget);
    // The agent's reply is the only narration here: a run event and a finished
    // job are notices, and thinking has its own line, not the agent talking to
    // the person.
    expect(find.byType(Narration), findsOneWidget);
    expect(find.byType(Notice), findsNWidgets(2));
    expect(find.byType(ThoughtLine), findsOneWidget);
    expect(find.text('Doing it now'), findsOneWidget);
    expect(find.byType(StepHeader), findsOneWidget);
    expect(find.text('Mapped the fixtures'), findsOneWidget);
    expect(find.textContaining('shell.run'), findsOneWidget);
    expect(find.textContaining('4 steps'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a folded step hides its children', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    expect(find.text('internal/acp/stack.go'), findsNWidgets(3));

    view.toggleFold('step:1');
    await tester.pumpAndSettle();

    expect(find.text('internal/acp/stack.go'), findsNWidgets(2));
    expect(find.text('Step number 1 mapped the fixtures'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('Activity expands a group in place with exact calls and '
      'results', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1', 'tool:2'],
            step: WireStep(headline: 'Read two files'),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [
                WireCall(
                  callID: 'c1',
                  target: 'a.go',
                  summaryLine: '148 lines',
                ),
              ],
            ),
          ),
          WireNode(
            id: 'tool:2',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [
                WireCall(callID: 'c2', target: 'b.go', summaryLine: '96 lines'),
              ],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // Activity groups the two reads: a compact summary, not the exact calls.
    expect(find.byType(ToolRow), findsOneWidget);
    expect(find.text('b.go'), findsNothing);
    expect(find.textContaining('×2'), findsOneWidget);

    // Tap expands the group in place: its summary and exact calls with
    // their results.
    await tester.tap(find.textContaining('×2'));
    await tester.pumpAndSettle();
    expect(find.byType(ToolRow), findsNWidgets(3));
    expect(find.text('a.go'), findsNWidgets(2));
    expect(find.text('b.go'), findsOneWidget);
    expect(find.text('148 lines'), findsOneWidget);
    expect(find.text('96 lines'), findsOneWidget);
    // Chronology stays the recorded order: the first call above the second.
    expect(
      tester.getTopLeft(find.text('a.go').last).dy,
      lessThan(tester.getTopLeft(find.text('b.go')).dy),
    );

    // Detailed renders every call on its own as well.
    view.density = Density.full;
    await tester.pumpAndSettle();
    expect(find.byType(ToolRow), findsNWidgets(2));
    expect(find.text('a.go'), findsOneWidget);
    expect(find.text('b.go'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a steer is signed apart and drawn neutrally, not as failure', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'msg:2', 'msg:3'],
          ),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Do the thing'),
          ),
          WireNode(
            id: 'msg:2',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(
              role: 'user',
              content:
                  '[user steering, mid-turn]: stop and check the callers first',
              contentType: 'steering',
            ),
          ),
          WireNode(
            id: 'msg:3',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(
              role: 'assistant',
              content: 'Checking the callers',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // The user's own prompt and their steer are each signed, and the agent's
    // prose is a Narration.
    expect(find.byType(TurnPrompt), findsNWidgets(2));
    expect(find.text('You steered'), findsOneWidget);
    expect(find.text('stop and check the callers first'), findsOneWidget);
    expect(find.byType(Narration), findsOneWidget);
    // The steering is not a failure: no err-coloured text.
    final style = tester
        .widget<Text>(find.text('stop and check the callers first'))
        .style!;
    expect(
      style.color,
      isNot(Ember.of(tester.element(find.text('You steered'))).err),
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('a user interruption is drawn neutrally, not as a failure', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['done:1', 'done:2']),
          WireNode(
            id: 'done:1',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'turn',
              id: 'turn-1',
              label: 'Turn',
              outcome: 'cancelled',
              failed: true,
              stopCause: 'user',
              error: 'cancelled by user',
            ),
          ),
          WireNode(
            id: 'done:2',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'job',
              id: 'job-2',
              label: 'shell.run',
              outcome: 'failed',
              failed: true,
              error: 'the suite failed',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final notices = [
      for (final element in find.byType(Notice).evaluate())
        (element.widget as Notice).text,
    ];
    expect(notices.first.split('\n'), ['Turn interrupted']);
    expect(notices.last.split('\n'), ['shell.run failed', 'the suite failed']);

    store.dispose();
    view.dispose();
  });

  testWidgets('the compact child link opens the subagent', (tester) async {
    final opened = <int>[];
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1'],
            step: WireStep(headline: 'Fanned out'),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'agent.run',
              display: 'Subagent',
              verb: 'ran',
              subagentID: 7,
              calls: [WireCall(callID: 'c1', target: 'the scan')],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    unfold(store, view);
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          onOpenSubagent: opened.add,
        ),
      ),
    );
    await tester.pumpAndSettle();

    // A compact child link, not a generic Open card.
    expect(find.text('Open'), findsNothing);
    final tip = tester.widget<Tip>(
      find.ancestor(of: find.text('Subagent #7'), matching: find.byType(Tip)),
    );
    expect(tip.message, 'Open this subagent’s transcript');

    await tester.tap(find.text('Subagent #7'));
    await tester.pump();
    expect(opened, [7]);

    store.dispose();
    view.dispose();
  });

  testWidgets('a selected node stays visible across a mode change', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState()
      ..cursor = 'step:40'
      ..following = false;
    await pumpThread(tester, store: store, view: view);

    // Switching views scrolls the selected node into the window.
    view.density = Density.full;
    await tester.pumpAndSettle();
    expect(find.text('Step number 40 mapped the fixtures'), findsOneWidget);
    expect(tester.takeException(), isNull);

    view.density = Density.reading;
    await tester.pumpAndSettle();
    expect(find.text('Step number 40 mapped the fixtures'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a cursor inside a collapsed group expands it', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1', 'tool:2'],
            step: WireStep(headline: 'Read two files'),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c1', target: 'a.go')],
            ),
          ),
          WireNode(
            id: 'tool:2',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c2', target: 'b.go')],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..cursor = 'tool:2';
    await pumpThread(tester, store: store, view: view);

    // The cursor on a node inside the group expands the group in place.
    expect(find.byType(ToolRow), findsNWidgets(3));
    expect(find.text('b.go'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a lazily built list does not build every row at once', (
    tester,
  ) async {
    final store = fixtureStore(steps: 200);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    expect(flattenRows(store, view).length, 402);
    // A builder list draws what the window needs, not the whole transcript.
    expect(find.byType(StepHeader).evaluate().length, lessThan(60));

    store.dispose();
    view.dispose();
  });

  testWidgets('a long path and a long title stay readable in full', (
    tester,
  ) async {
    const project =
        '/home/u/projects/a-rather-long-repository-name/app/lib/src/ui/thread';
    const title =
        'Rework the transcript grouping so delegated work reads apart from '
        'the agent narrating its own steps, without losing the density '
        'controls the TUI already has';
    final store = fixtureStore();
    final view = ThreadViewState();
    final thread = model.ThreadRef(
      host: 'local',
      id: 'a-1',
      project: project,
      title: title,
      kind: model.ThreadKind.agent,
      status: model.ThreadStatus.running,
      headline: 'Removing the fixtures nobody reads',
      lastActive: DateTime.utc(2026, 11, 17, 4, 10),
    );
    await pumpThread(tester, store: store, view: view, thread: thread);

    // A narrow window elides both lines; the tooltip carries the whole of
    // each, so neither path nor title needs the header widened.
    tester.view.physicalSize = const Size(390, 700);
    await tester.pumpAndSettle();

    final tips = [
      for (final element in find.byType(Tip).evaluate())
        (element.widget as Tip).message,
    ];
    expect(
      tips.where((message) => message.startsWith(project)),
      isNotEmpty,
      reason: 'the identity line is not readable in full',
    );
    expect(tips, contains(title));

    // The tooltip exists because the line is elided: the header still draws
    // one line of each, so the full text is what the tooltip adds.
    final elided = tester.widgetList<Text>(
      find.descendant(of: find.byType(Tip), matching: find.byType(Text)),
    );
    expect(elided, hasLength(3));
    for (final text in elided) {
      expect(text.maxLines, 1);
      expect(text.overflow, TextOverflow.ellipsis);
    }
    expect(tester.takeException(), isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('a finished job is a notice with its error second', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['done:1', 'done:3', 'done:2'],
          ),
          WireNode(
            id: 'done:1',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'job',
              id: 'job-1',
              label: 'shell.run',
              outcome: 'done',
            ),
          ),
          // An error that is the empty string: not a failure, and no second
          // line to draw.
          WireNode(
            id: 'done:3',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'job',
              id: 'job-3',
              label: 'git.commit',
              outcome: 'done',
              error: '',
            ),
          ),
          WireNode(
            id: 'done:2',
            kind: 'completion',
            parent: 'turn:1',
            completion: WireCompletion(
              source: 'job',
              id: 'job-2',
              label: 'shell.run',
              outcome: 'failed',
              error: 'the suite failed at stack_test.go:41',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // A finished job is not the agent talking: it is a notice, one per job.
    expect(find.byType(Narration), findsNothing);
    expect(find.byType(Notice), findsNWidgets(3));
    // The label and the outcome lead the line.
    expect(find.text('shell.run done'), findsOneWidget);
    expect(find.text('shell.run failed'), findsOneWidget);
    // A failed one says why on the second line, folded, and one that
    // finished says nothing about failing at all.
    expect(find.textContaining('the suite failed'), findsNothing);
    final notices = [
      for (final element in find.byType(Notice).evaluate())
        (element.widget as Notice).text,
    ];
    expect(notices.last.split('\n'), [
      'shell.run failed',
      'the suite failed at stack_test.go:41',
    ]);
    expect(notices.first, 'shell.run done');
    // An error that is the empty string is not one: like a null, it leaves
    // the notice at its single line.
    expect(notices[1], 'git.commit done');

    await tester.tap(find.text('Details').last);
    await tester.pumpAndSettle();
    expect(find.textContaining('the suite failed'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a run event leads with its kind as a notice', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['run:1']),
          WireNode(
            id: 'run:1',
            kind: 'runEvent',
            parent: 'turn:1',
            runEvent: WireRunEvent(
              kind: 'review',
              title: 'Reviewed task 3',
              body: 'The reviewer read four files.',
              detail: 'task 3 of 4',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // A run event is not the agent narrating its steps: it is a notice.
    expect(find.byType(Narration), findsNothing);
    expect(find.byType(Notice), findsOneWidget);
    // The kind, led by a capital, is the notice's leading word, the title
    // stays beside it, and the detail follows the body in the order the
    // event holds them — folded, so one line is read, not four.
    final notice = tester.widget<Notice>(find.byType(Notice)).text;
    expect(notice.split('\n').first, 'Review · Reviewed task 3');
    expect(notice.split('\n').last, 'task 3 of 4');
    expect(find.text('Review · Reviewed task 3'), findsOneWidget);
    expect(find.textContaining('task 3 of 4'), findsNothing);
    // Body stays the full-density addition it was.
    expect(find.textContaining('The reviewer read four files.'), findsNothing);

    view.density = Density.full;
    await tester.pumpAndSettle();
    // At full density the row is exactly three lines, in the order the event
    // holds them: head, body, detail.
    expect(tester.widget<Notice>(find.byType(Notice)).text.split('\n'), [
      'Review · Reviewed task 3',
      'The reviewer read four files.',
      'task 3 of 4',
    ]);
    expect(find.textContaining('The reviewer read four files.'), findsNothing);

    // Details unfolds what the event went on to say, body first.
    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('The reviewer read four files.'),
      findsOneWidget,
    );
    expect(find.textContaining('task 3 of 4'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a run event with no title leads with its kind alone', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['run:1']),
          WireNode(
            id: 'run:1',
            kind: 'runEvent',
            parent: 'turn:1',
            runEvent: WireRunEvent(kind: 'compaction'),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // The kind is the whole head when the event names no title: a capital,
    // and no separator left dangling after it.
    final notice = tester.widget<Notice>(find.byType(Notice)).text;
    expect(notice, 'Compaction');
    expect(find.text('Compaction'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('thinking is a line that opens', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['think:1']),
          WireNode(
            id: 'think:1',
            kind: 'thinking',
            parent: 'turn:1',
            thinking: WireThinking(
              text:
                  'The parser is the first stop.\n'
                  'The fixtures it reads matter more than the rest.',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    // Thinking is not the agent's reply: it is one quiet line, and the rest
    // waits behind it.
    expect(find.byType(Narration), findsNothing);
    expect(find.byType(Notice), findsNothing);
    expect(find.byType(ThoughtLine), findsOneWidget);
    expect(find.text('Thought'), findsOneWidget);
    expect(
      find.textContaining('The fixtures it reads matter more'),
      findsNothing,
    );

    await tester.tap(find.text('Thought'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('The parser is the first stop.'),
      findsOneWidget,
    );
    expect(
      find.textContaining('The fixtures it reads matter more'),
      findsOneWidget,
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('a long message renders whole at full density', (tester) async {
    final long = [
      'The parser is the first stop, so the fixtures it reads matter more '
          'than the fixtures nobody uses any more.',
      for (var i = 0; i < 12; i++)
        'Paragraph $i keeps the message long without repeating a word.',
    ].join('\n\n');
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: long),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    tester.view.physicalSize = const Size(390, 700);
    await tester.pumpAndSettle();

    expect(find.textContaining('Paragraph 11 keeps'), findsOneWidget);
    expect(tester.takeException(), isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('a system message is a notice, not narration', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:user', 'msg:agent', 'msg:system'],
          ),
          WireNode(
            id: 'msg:user',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Do the thing'),
          ),
          WireNode(
            id: 'msg:agent',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'Doing it now'),
          ),
          WireNode(
            id: 'msg:system',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(
              role: 'system',
              content:
                  'Snapshot not recorded for acme-app (unrecorded).\n'
                  'No rollback snapshot was recorded.',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // The harness speaks in the notice's own voice, not the agent's, and the
    // loss of rollback protection stays visible on its first line.
    expect(find.byType(TurnPrompt), findsOneWidget);
    expect(find.byType(Narration), findsOneWidget);
    expect(find.byType(Notice), findsOneWidget);
    expect(find.textContaining('No rollback snapshot'), findsOneWidget);

    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Snapshot not recorded'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('the plan row counts while a task is active', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['plan:1', 'plan:2', 'plan:3'],
          ),
          WireNode(
            id: 'plan:1',
            kind: 'plan',
            parent: 'turn:1',
            plan: WirePlan(done: 1, total: 3, activeText: 'Write the rows'),
          ),
          WireNode(
            id: 'plan:2',
            kind: 'plan',
            parent: 'turn:1',
            plan: WirePlan(done: 3, total: 3),
          ),
          // A plan that named an empty active task: nothing to append, and no
          // separator left dangling after the count.
          WireNode(
            id: 'plan:3',
            kind: 'plan',
            parent: 'turn:1',
            plan: WirePlan(done: 2, total: 3, activeText: ''),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // The count leads whether or not a task is active: the active task is
    // what the plan is on, not a replacement for how far it has got. A plan
    // whose active text is empty is the count alone: the exact match below
    // fails on a separator left dangling after it.
    expect(find.text('1 of 3 · Write the rows'), findsOneWidget);
    expect(find.text('3 of 3'), findsOneWidget);
    expect(find.text('2 of 3'), findsOneWidget);
    expect(find.textContaining('done'), findsNothing);

    store.dispose();
    view.dispose();
  });

  testWidgets('the receipt stands apart', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState()..density = Density.full;
    // An ask with no step is pinned after the last row, so the receipt has a
    // row below it and the space under it is measured rather than assumed.
    await pumpThread(
      tester,
      store: store,
      view: view,
      asks: [
        asks_model.Ask(
          host: 'local',
          id: 'call-1',
          kind: asks_model.AskKind.approval,
          thread: threadRef(),
          title: 'Approve shell.run?',
          body: 'go test ./...',
          actions: [asks_model.AskAction('Approve once', primary: true)],
          since: DateTime.utc(2026, 11, 17, 4, 10),
          source: asks_model.AskSource.fleet,
          scope: asks_model.AskScope.everyone,
        ),
      ],
      now: DateTime.utc(2026, 11, 17, 4, 22),
    );

    // What is measured: from the turn's last tool row to the receipt's first
    // line, which is the previous row's gap plus the receipt's own space on
    // top (`Space.s4 + Space.s8`), and from the receipt's last line to the ask
    // under it, which is the receipt's own space below plus the gap its own
    // row carries (`Space.s12 + Space.s4`). So it does not sit against the
    // last thing the agent did, and what waits on the person does not sit
    // against it.
    final above = tester.getBottomLeft(find.byType(ToolRow).last).dy;
    final receipt = find.textContaining('4 steps');
    final receiptTop = tester.getTopLeft(receipt).dy;
    final receiptBottom = tester.getBottomLeft(receipt).dy;
    expect(receiptTop - above, Space.s4 + Space.s8);
    expect(
      tester.getTopLeft(find.byType(AskCard)).dy - receiptBottom,
      Space.s12 + Space.s4,
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('a session with no stack says it is unavailable', (tester) async {
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (sessionId, subagentId) async =>
          throw BridgeFailure(501, 'the agent has no stack'),
    );
    await store.refresh();
    expect(store.status, StackStatus.unsupported);

    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // Unknown access is said, not guessed: no transcript and no header claim
    // a session that is not there.
    expect(find.byType(Transcript), findsNothing);
    expect(find.textContaining('is unreachable'), findsOneWidget);
    expect(tester.takeException(), isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('z folds and unfolds the cursor activity group', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1', 'tool:2'],
            step: WireStep(headline: 'Read two files'),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c1', target: 'a.go')],
            ),
          ),
          WireNode(
            id: 'tool:2',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c2', target: 'b.go')],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..cursor = 'tool:1';
    await pumpThread(tester, store: store, view: view);
    expect(find.byType(ToolRow), findsNWidgets(3));

    // z collapses the group in place; z again unfolds it.
    await tester.sendKeyEvent(LogicalKeyboardKey.keyZ);
    await tester.pump();
    expect(view.groupExpanded('tool:1'), isFalse);
    expect(find.byType(ToolRow), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyZ);
    await tester.pump();
    expect(view.groupExpanded('tool:1'), isTrue);
    expect(find.byType(ToolRow), findsNWidgets(3));

    store.dispose();
    view.dispose();
  });

  testWidgets('tapping an exact call inspects its original node', (
    tester,
  ) async {
    final opened = <String>[];
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1', 'tool:2'],
            step: WireStep(headline: 'Read two files'),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c1', target: 'a.go')],
            ),
          ),
          WireNode(
            id: 'tool:2',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'file.read',
              display: 'Read file',
              verb: 'read',
              calls: [WireCall(callID: 'c2', target: 'b.go')],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..cursor = 'tool:1';
    await pumpThread(tester, store: store, view: view, onOpenNode: opened.add);

    // The exact calls are expanded in place, and a tap inspects the
    // original node ID, never a group key.
    await tester.tap(find.text('b.go'));
    await tester.pump();
    expect(opened, ['tool:2']);

    store.dispose();
    view.dispose();
  });

  testWidgets('the header control switches the mode at ThreadScreen', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // The header shows the view in force and switches it.
    expect(find.text('Reading'), findsOneWidget);
    await tester.tap(find.text('Reading'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Everything'));
    await tester.pumpAndSettle();

    expect(view.density, Density.full);
    expect(find.text('Everything'), findsOneWidget);
    // The Enter help string names the same two views.
    expect(
      threadKeys.firstWhere((entry) => entry.key == 'Enter').description,
      'Switch between Reading and Everything',
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('an accessory stays at its node and leaves copy and folding be', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1', 'step:2'],
          ),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Do the thing'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            step: WireStep(headline: 'Mapped the fixtures'),
          ),
          WireNode(
            id: 'step:2',
            kind: 'step',
            parent: 'turn:1',
            step: WireStep(headline: 'Read the parser'),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          accessory: (nodeId) =>
              nodeId == 'step:1' ? const Text('Card at step one') : null,
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The accessory is drawn once, above its own node and never elsewhere.
    expect(find.text('Card at step one'), findsOneWidget);
    final promptY = tester.getTopLeft(find.text('Do the thing')).dy;
    final cardY = tester.getTopLeft(find.text('Card at step one')).dy;
    final step1Y = tester.getTopLeft(find.text('Mapped the fixtures')).dy;
    expect(cardY, greaterThan(promptY));
    expect(cardY, lessThan(step1Y));

    // Copy is the store's plain projection: the accessory is never in it.
    expect(store.plainText('step:1'), 'Mapped the fixtures');
    expect(store.plainText('step:1'), isNot(contains('Card at step one')));

    // Folding the turn hides the step's row and its accessory together,
    // and unfolding brings back exactly one of each.
    view.toggleFold('turn:1');
    await tester.pumpAndSettle();
    expect(find.text('Card at step one'), findsNothing);
    expect(find.text('Mapped the fixtures'), findsNothing);
    view.toggleFold('turn:1');
    await tester.pumpAndSettle();
    expect(find.text('Card at step one'), findsOneWidget);
    expect(find.text('Mapped the fixtures'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('the last step’s words are read above the question', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'step:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Start the work'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            step: WireStep(
              headline: 'Reading the branches',
              label: '2 reads',
              rest: 'Found main and next.',
              startedAt: 1000,
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await pumpThread(
      tester,
      store: store,
      view: view,
      asks: [
        asks_model.Ask(
          host: 'local',
          id: 'q-1',
          kind: asks_model.AskKind.question,
          thread: threadRef(),
          title: 'Which branch?',
          body: '',
          actions: const [asks_model.AskAction('main')],
          questions: const [
            asks_model.AskQuestion(
              text: 'Which branch?',
              options: [asks_model.AskOption('main')],
            ),
          ],
          since: DateTime.utc(2026, 11, 17, 4, 10),
          source: asks_model.AskSource.fleet,
          scope: asks_model.AskScope.everyone,
        ),
      ],
      now: DateTime.utc(2026, 11, 17, 4, 22),
    );

    expect(find.textContaining('Found main and next.'), findsOneWidget);
    expect(find.text('Ended without an answer'), findsNothing);
    expect(
      tester.getTopLeft(find.textContaining('Found main and next.')).dy,
      lessThan(tester.getTopLeft(find.byType(AskCard)).dy),
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('a question arriving reopens the last step of a waiting thread', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'step:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Start the work'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            step: WireStep(
              headline: 'Reading the branches',
              label: '2 reads',
              rest: 'Found main and next.',
              startedAt: 1000,
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    final thread = threadRef(status: model.ThreadStatus.idle);
    await pumpThread(
      tester,
      store: store,
      view: view,
      thread: thread,
      now: DateTime.utc(2026, 11, 17, 4, 22),
    );
    expect(find.text('Ended without an answer'), findsOneWidget);

    // The same thread element, with the question arriving from the inbox
    // model after the thread already reads as not running.
    await pumpThread(
      tester,
      store: store,
      view: view,
      thread: thread,
      asks: [
        asks_model.Ask(
          host: 'local',
          id: 'q-1',
          kind: asks_model.AskKind.question,
          thread: threadRef(),
          title: 'Which branch?',
          body: '',
          actions: const [asks_model.AskAction('main')],
          questions: const [
            asks_model.AskQuestion(
              text: 'Which branch?',
              options: [asks_model.AskOption('main')],
            ),
          ],
          since: DateTime.utc(2026, 11, 17, 4, 10),
          source: asks_model.AskSource.fleet,
          scope: asks_model.AskScope.everyone,
        ),
      ],
      now: DateTime.utc(2026, 11, 17, 4, 22),
    );

    expect(find.textContaining('Found main and next.'), findsOneWidget);
    expect(find.text('Ended without an answer'), findsNothing);

    store.dispose();
    view.dispose();
  });

  testWidgets('a reason in place of the rows is read above a tall tail', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(400, 400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final store = StackStore.seeded(
      const StackSnapshot(sessionID: 's-1', rev: 1, roots: [], nodes: []),
    );
    final view = ThreadViewState();
    Widget screen(Widget? empty) => EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.coding,
        store: store,
        view: view,
        running: false,
        empty: empty,
        tail: const SizedBox(height: 700, child: Text('A tall tail')),
        restAtTail: empty == null,
      ),
    );

    await tester.pumpWidget(
      screen(
        StateMessage.error(
          message: 'This session belongs to someone else.',
          retry: StateAction('Try again', onTap: () {}),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The reason leads the list and is on screen, not scrolled out above the
    // tail.
    final reason = tester.getTopLeft(
      find.text('This session belongs to someone else.'),
    );
    expect(reason.dy, greaterThanOrEqualTo(0));
    expect(reason.dy, lessThan(400));

    store.dispose();
    view.dispose();
  });

  testWidgets('a reason arriving while resting at the tail rests at the top', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(400, 400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final store = StackStore.seeded(
      const StackSnapshot(sessionID: 's-1', rev: 1, roots: [], nodes: []),
    );
    final view = ThreadViewState();
    Widget screen(Widget? empty) => EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.coding,
        store: store,
        view: view,
        running: false,
        empty: empty,
        tail: const SizedBox(height: 700, child: Text('A tall tail')),
        restAtTail: empty == null,
      ),
    );

    // With no reason the tall tail is what the list rests at.
    await tester.pumpWidget(screen(null));
    await tester.pumpAndSettle();
    expect(find.text('A tall tail'), findsOneWidget);
    expect(find.text('This session belongs to someone else.'), findsNothing);

    // The reason arrives on the next frame: the list moves back to the top so
    // the words can be read.
    await tester.pumpWidget(
      screen(
        StateMessage.error(
          message: 'This session belongs to someone else.',
          retry: StateAction('Try again', onTap: () {}),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final reason = tester.getTopLeft(
      find.text('This session belongs to someone else.'),
    );
    expect(reason.dy, greaterThanOrEqualTo(0));
    expect(reason.dy, lessThan(400));

    store.dispose();
    view.dispose();
  });

  testWidgets('a failed open retried ends at the live end', (tester) async {
    tester.view.physicalSize = const Size(400, 400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var broken = true;
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async {
        if (broken) {
          throw BridgeFailure(
            403,
            '{"error":"This session belongs to someone else."}',
          );
        }
        return _tallSnapshot();
      },
    );
    await store.refresh();
    expect(store.status, StackStatus.error);
    final view = ThreadViewState();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          running: false,
          empty: StateMessage.error(
            message: 'This session belongs to someone else.',
            retry: StateAction('Try again', onTap: () {}),
          ),
          tail: const SizedBox(height: 700, child: Text('A tall tail')),
          restAtTail: false,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    // Try again opens the session: the recovered transcript arrives whole and
    // is followed to its live end, not left at its oldest turn.
    broken = false;
    await store.refresh();
    await tester.pumpAndSettle();
    expect(view.following, isTrue);
    final position = tester
        .state<ScrollableState>(find.byType(Scrollable).first)
        .position;
    expect(position.maxScrollExtent, greaterThan(0));
    expect(position.pixels, position.maxScrollExtent);

    store.dispose();
    view.dispose();
  });

  testWidgets('a working thread’s failed first open shows its reason', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(400, 400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async => throw BridgeFailure(
        403,
        '{"error":"This session belongs to someone else."}',
      ),
    );
    await store.refresh();
    expect(store.status, StackStatus.error);
    final view = ThreadViewState();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          running: true,
          empty: StateMessage.error(
            message: 'This session belongs to someone else.',
            retry: StateAction('Try again', onTap: () {}),
          ),
          tail: const SizedBox(height: 700, child: Text('A tall tail')),
          restAtTail: false,
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The reason is read at the top even though the thread still reads as
    // working.
    final reason = tester.getTopLeft(
      find.text('This session belongs to someone else.'),
    );
    expect(reason.dy, greaterThanOrEqualTo(0));
    expect(reason.dy, lessThan(400));

    store.dispose();
    view.dispose();
  });

  testWidgets('a reason on a short list stays in view when it grows', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(400, 400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async => throw BridgeFailure(
        403,
        '{"error":"This session belongs to someone else."}',
      ),
    );
    await store.refresh();
    final view = ThreadViewState();
    Widget screen(double tail) => EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.coding,
        store: store,
        view: view,
        running: false,
        empty: StateMessage.error(
          message: 'This session belongs to someone else.',
          retry: StateAction('Try again', onTap: () {}),
        ),
        tail: SizedBox(height: tail, child: const Text('A tail')),
        restAtTail: false,
      ),
    );

    // The reason arrives on a list too short to scroll: it still rests at the
    // top, so a later growth does not follow the tail past it.
    await tester.pumpWidget(screen(20));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    await tester.pumpWidget(screen(700));
    view.density = Density.full;
    await tester.pumpAndSettle();
    final reason = tester.getTopLeft(
      find.text('This session belongs to someone else.'),
    );
    expect(reason.dy, greaterThanOrEqualTo(0));
    expect(reason.dy, lessThan(400));

    store.dispose();
    view.dispose();
  });

  testWidgets('an agent opening keeps its bar and its message box', (
    tester,
  ) async {
    final held = Completer<StackSnapshot>();
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) => held.future,
    );
    final view = ThreadViewState();
    final controller = TextEditingController();
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: Composer(controller: controller, hint: 'Reply to the agent…'),
      onHold: (on) async {},
    );

    expect(find.text(threadRef().title), findsOneWidget);
    expect(find.byTooltip('More actions'), findsOneWidget);
    expect(find.byType(Composer), findsOneWidget);
    final shapes = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .where((m) => m.kind == StateKind.loading)
        .map((m) => m.shape);
    expect(shapes, contains(LoadingShape.conversation));

    store.dispose();
    view.dispose();
    controller.dispose();
  });

  testWidgets('nothing moves when the transcript arrives', (tester) async {
    for (final size in const [Size(1280, 900), Size(390, 844)]) {
      final held = Completer<StackSnapshot>();
      final store = StackStore(
        BridgeClient(_UnusedTransport()),
        's-1',
        fetcher: (_, _) => held.future,
      );
      final view = ThreadViewState();
      final controller = TextEditingController();
      await pumpThread(
        tester,
        store: store,
        view: view,
        composer: Composer(controller: controller, hint: 'Reply to the agent…'),
      );
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      await tester.pumpAndSettle();

      final titleBefore = tester.getTopLeft(find.text(threadRef().title).first);
      final composerBefore = tester.getTopLeft(find.byType(Composer));

      held.complete(transcriptFixture());
      await store.refresh();
      await tester.pumpAndSettle();

      expect(
        tester.getTopLeft(find.text(threadRef().title).first),
        titleBefore,
        reason: 'the title stays at $size',
      );
      expect(
        tester.getTopLeft(find.byType(Composer)),
        composerBefore,
        reason: 'the message box stays at $size',
      );

      store.dispose();
      view.dispose();
      controller.dispose();
    }
  });

  testWidgets('an ask shows while the transcript is read', (tester) async {
    final held = Completer<StackSnapshot>();
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) => held.future,
    );
    final view = ThreadViewState();
    await pumpThread(
      tester,
      store: store,
      view: view,
      asks: [
        asks_model.Ask(
          host: 'local',
          id: 'call-1',
          kind: asks_model.AskKind.approval,
          thread: threadRef(),
          title: 'Approve shell.run?',
          body: 'go test ./...',
          actions: [asks_model.AskAction('Approve once', primary: true)],
          since: DateTime.utc(2026, 11, 17, 4, 10),
          source: asks_model.AskSource.fleet,
          scope: asks_model.AskScope.everyone,
        ),
      ],
      now: DateTime.utc(2026, 11, 17, 4, 22),
    );

    expect(find.text('Approve shell.run?'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('a transcript that cannot be read keeps the title', (
    tester,
  ) async {
    final failed = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async => throw BridgeFailure(
        403,
        '{"error":"This session belongs to someone else."}',
      ),
    );
    await failed.refresh();
    final view = ThreadViewState();
    final controller = TextEditingController();
    await pumpThread(
      tester,
      store: failed,
      view: view,
      composer: Composer(controller: controller, hint: 'Reply to the agent…'),
    );

    expect(find.text(threadRef().title), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    // The refusal stands where the transcript would be: the bar and the
    // message box are the page's and stay.
    expect(find.byType(Composer), findsOneWidget);
    failed.dispose();
    view.dispose();

    final gone = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async =>
          throw BridgeFailure(404, '{"error":"no such session"}'),
      opener: () async {},
    );
    await gone.refresh();
    expect(gone.status, StackStatus.gone);
    final goneView = ThreadViewState();
    await pumpThread(tester, store: gone, view: goneView);

    expect(find.text(threadRef().title), findsOneWidget);
    expect(find.text('Reopen'), findsOneWidget);
    gone.dispose();
    goneView.dispose();
  });

  testWidgets('an expanded inspector keeps the refusal in reach', (
    tester,
  ) async {
    final failed = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) async => throw BridgeFailure(
        403,
        '{"error":"This session belongs to someone else."}',
      ),
    );
    await failed.refresh();
    final view = ThreadViewState();
    final controller = TextEditingController();
    final inspector = InspectorState(
      width: InspectorWidth.expanded,
      tab: InspectorTab.overview,
    );
    addTearDown(inspector.dispose);
    await pumpThread(
      tester,
      store: failed,
      view: view,
      composer: Composer(controller: controller, hint: 'Reply to the agent…'),
      inspector: inspector,
      width: 1400,
      height: 900,
    );

    expect(find.text(threadRef().title), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.text('No steps to outline yet.'), findsNothing);
    expect(find.byType(Composer), findsOneWidget);
    failed.dispose();
    view.dispose();
  });

  testWidgets('an expanded inspector waits for the outline with rows', (
    tester,
  ) async {
    final held = Completer<StackSnapshot>();
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (_, _) => held.future,
    );
    final view = ThreadViewState();
    final controller = TextEditingController();
    final inspector = InspectorState(
      width: InspectorWidth.expanded,
      tab: InspectorTab.overview,
    );
    addTearDown(inspector.dispose);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: Composer(controller: controller, hint: 'Reply to the agent…'),
      inspector: inspector,
      width: 1400,
      height: 900,
    );

    expect(find.text('No steps to outline yet.'), findsNothing);
    final shapes = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .where((m) => m.kind == StateKind.loading)
        .map((m) => m.shape);
    expect(shapes, contains(LoadingShape.rows));
    expect(find.byType(Composer), findsOneWidget);

    store.dispose();
    view.dispose();
    controller.dispose();
  });

  testWidgets('a message another page sent is drawn as waiting', (
    tester,
  ) async {
    final store = await _pumpWaiting(tester, waiting: ['Also check the phone']);
    expect(find.text('Also check the phone'), findsOneWidget);
    expect(
      find.text('The agent will read this after the current step'),
      findsOneWidget,
    );
    expect(find.byType(PendingMessage), findsOneWidget);
    store.dispose();
  });

  testWidgets('a message this page sent is drawn once', (tester) async {
    final store = await _pumpWaiting(
      tester,
      waiting: ['Also check the phone'],
      outgoing: [_outgoing('Also check the phone', steer: true)],
    );
    expect(find.text('Also check the phone'), findsOneWidget);
    expect(find.byType(PendingMessage), findsOneWidget);
    store.dispose();
  });

  testWidgets('two equal messages are drawn twice', (tester) async {
    final store = await _pumpWaiting(
      tester,
      waiting: ['Also check the phone', 'Also check the phone'],
      outgoing: [_outgoing('Also check the phone', steer: true)],
    );
    expect(find.text('Also check the phone'), findsNWidgets(2));
    expect(find.byType(PendingMessage), findsNWidgets(2));
    store.dispose();
  });

  testWidgets('a kept message in an idle session says when it is read', (
    tester,
  ) async {
    final store = await _pumpWaiting(
      tester,
      waiting: ['Also check the phone'],
      running: false,
    );
    expect(find.text('Also check the phone'), findsOneWidget);
    expect(find.text('Read with your next message'), findsOneWidget);
    store.dispose();
  });

  testWidgets('a waiting message leaves when the band stops carrying it', (
    tester,
  ) async {
    final store = await _pumpWaiting(tester, waiting: ['Also check the phone']);
    expect(find.text('Also check the phone'), findsOneWidget);

    store.onUpdate({
      'kind': 'stack_patch',
      'rev': 2,
      'baseRev': 1,
      'roots': const <String>[],
      'upsert': [
        {
          'id': 'band',
          'kind': 'band',
          'band': {'done': 0, 'total': 0},
        },
      ],
    });
    await tester.pump();

    expect(find.text('Also check the phone'), findsNothing);
    expect(find.byType(PendingMessage), findsNothing);
    store.dispose();
  });

  testWidgets('Run again sends the same words once', (tester) async {
    final sent = await _pumpRestart(tester);
    final button = tester.widget<Btn>(find.widgetWithText(Btn, 'Run again'));
    button.onTap!();
    button.onTap!();
    await tester.pump();
    expect(sent, ['Turn 1 request']);
    expect(find.text('Sending…'), findsOneWidget);
  });

  testWidgets('only the last turn offers it', (tester) async {
    final sent = await _pumpRestart(tester, turns: 2);
    expect(find.text(stoppedByRestart), findsNWidgets(2));
    expect(find.widgetWithText(Btn, 'Run again'), findsOneWidget);
    tester.widget<Btn>(find.widgetWithText(Btn, 'Run again')).onTap!();
    await tester.pump();
    expect(sent, ['Turn 2 request']);
  });

  testWidgets('no callback draws no button', (tester) async {
    await _pumpRestart(tester, callback: false);
    expect(find.text(stoppedByRestart), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Run again'), findsNothing);
  });
}

Outgoing _outgoing(String text, {bool steer = false}) =>
    Outgoing(text: text, steer: steer, at: DateTime.utc(2026, 12, 10, 9, 29));

/// A transcript with no rows, drawing the messages [waiting] as the band
/// carries them.
Future<StackStore> _pumpWaiting(
  WidgetTester tester, {
  List<String> waiting = const [],
  List<Outgoing> outgoing = const [],
  bool running = true,
}) async {
  final store = StackStore.seeded(
    StackSnapshot(
      sessionID: 's-1',
      rev: 1,
      roots: const [],
      nodes: [
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(done: 0, total: 0, waiting: waiting),
        ),
      ],
    ),
  );
  final view = ThreadViewState();
  for (final out in outgoing) {
    view.addOutgoing(out);
  }
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.chat,
        store: store,
        view: view,
        running: running,
        now: DateTime.utc(2026, 12, 10, 9, 30),
      ),
    ),
  );
  await tester.pump();
  return store;
}

/// One or more turns a restart stopped: each has a prompt and the harness's
/// note that the process went away, and no answer.
StackSnapshot _restartTranscript({int turns = 1}) {
  final nodes = <WireNode>[];
  final roots = <String>[];
  for (var i = 1; i <= turns; i++) {
    roots.add('turn:$i');
    nodes.add(
      WireNode(
        id: 'msg:$i',
        kind: 'message',
        parent: 'turn:$i',
        message: WireMessage(role: 'user', content: 'Turn $i request'),
      ),
    );
    nodes.add(
      WireNode(
        id: 'restart:$i',
        kind: 'message',
        parent: 'turn:$i',
        message: WireMessage(
          role: 'system',
          contentType: 'harness_notice',
          content: 'Restarting on a new build.',
        ),
      ),
    );
    nodes.add(
      WireNode(id: 'turn:$i', kind: 'turn', children: ['msg:$i', 'restart:$i']),
    );
  }
  return StackSnapshot(sessionID: 's-1', rev: 1, roots: roots, nodes: nodes);
}

/// A transcript whose last turn a restart stopped, with the callback the
/// *Run again* button posts to.
Future<List<String>> _pumpRestart(
  WidgetTester tester, {
  int turns = 1,
  bool callback = true,
}) async {
  final store = StackStore.seeded(_restartTranscript(turns: turns));
  final view = ThreadViewState();
  final sent = <String>[];
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.chat,
        store: store,
        view: view,
        running: false,
        now: DateTime.utc(2026, 12, 10, 9, 30),
        onRunAgain: callback ? sent.add : null,
      ),
    ),
  );
  await tester.pump();
  addTearDown(() {
    store.dispose();
    view.dispose();
  });
  return sent;
}

/// Several turns, taller than a phone-sized window, so a list at its live end
/// is scrolled rather than at the top.
StackSnapshot _tallSnapshot() {
  final nodes = <WireNode>[];
  final roots = <String>[];
  for (var i = 1; i <= 8; i++) {
    roots.add('turn:$i');
    nodes.add(
      WireNode(id: 'turn:$i', kind: 'turn', children: ['msg:$i', 'step:$i']),
    );
    nodes.add(
      WireNode(
        id: 'msg:$i',
        kind: 'message',
        parent: 'turn:$i',
        message: WireMessage(role: 'user', content: 'Turn $i question'),
      ),
    );
    nodes.add(
      WireNode(
        id: 'step:$i',
        kind: 'step',
        parent: 'turn:$i',
        step: WireStep(
          headline: 'Working on turn $i',
          label: '1 read',
          rest: 'What turn $i found.',
          startedAt: 1000 + i,
        ),
      ),
    );
  }
  return StackSnapshot(sessionID: 's-1', rev: 1, roots: roots, nodes: nodes);
}
