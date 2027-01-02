import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' as attention;
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_reading.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

final _now = DateTime.utc(2026, 12, 10, 9, 30, 12);
final _since = _now.subtract(const Duration(seconds: 12));

StackSnapshot _liveSnapshot({
  String text = 'The parser is the first stop.\nThe fixtures matter more.',
}) => StackSnapshot(
  sessionID: 's-think',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'think:live'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Check the parser.'),
    ),
    WireNode(
      id: 'think:live',
      kind: 'thinking',
      parent: 'turn:1',
      live: true,
      thinking: WireThinking(
        text: text,
        startedAt: _since.millisecondsSinceEpoch,
      ),
    ),
  ],
);

/// A turn whose thinking has finished, with [thoughts] on one step.
StackSnapshot _endedSnapshot({
  String thoughts = 'weighing the parser',
  int durationMs = 12000,
}) => StackSnapshot(
  sessionID: 's-think',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'final:1'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Check the parser.'),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Reading the parser',
        startedAt: 1000,
        thoughts: [WireThought(text: thoughts, durationMs: durationMs)],
      ),
    ),
    const WireNode(
      id: 'final:1',
      kind: 'final',
      parent: 'turn:1',
      message: WireMessage(role: 'assistant', content: 'Done.'),
    ),
  ],
);

/// A finished turn with two steps, each holding its own thoughts.
StackSnapshot _twoStepsSnapshot() => const StackSnapshot(
  sessionID: 's-think',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'step:2', 'final:1'],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Check the parser.'),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Reading the parser',
        startedAt: 1000,
        endedAt: 5000,
        thoughts: [
          WireThought(text: 'The first step thought.', durationMs: 4000),
        ],
      ),
    ),
    WireNode(
      id: 'step:2',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Checking the fixtures',
        startedAt: 5000,
        endedAt: 14000,
        thoughts: [
          WireThought(text: 'The second thought.', durationMs: 3000),
          WireThought(text: 'The third thought.', durationMs: 6000),
        ],
      ),
    ),
    WireNode(
      id: 'final:1',
      kind: 'final',
      parent: 'turn:1',
      message: WireMessage(role: 'assistant', content: 'Done.'),
    ),
  ],
);

void _patch(
  StackStore store, {
  List<WireNode> upsert = const [],
  List<String> remove = const [],
}) {
  store.onUpdate({
    'kind': 'stack_patch',
    'sessionID': 's-think',
    'baseRev': store.rev,
    'rev': store.rev + 1,
    'roots': store.roots,
    'upsert': [for (final node in upsert) node.toJson()],
    'remove': remove,
  });
}

Future<void> _pump(
  WidgetTester tester, {
  required StackStore store,
  required ThreadViewState view,
  bool running = true,
  TranscriptProgress? progress = const TranscriptProgress(),
  TranscriptKind kind = TranscriptKind.chat,
  Size size = const Size(900, 900),
  List<model.Ask> asks = const [],
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: kind,
        store: store,
        view: view,
        running: running,
        now: _now,
        progress: progress,
        asks: asks,
      ),
    ),
  );
  await tester.pump();
}

void main() {
  testWidgets('thinking shows its latest lines and its time', (tester) async {
    final store = StackStore.seeded(
      _liveSnapshot(
        text:
            'The parser is the first stop.\n'
            'The fixtures it reads matter more.\n'
            'and the latest line says so.',
      ),
    );
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);

    expect(find.text('Thinking'), findsOneWidget);
    expect(find.text('12s'), findsOneWidget);
    expect(find.byType(ThinkingPeek), findsOneWidget);
    expect(find.textContaining('the latest line says so.'), findsOneWidget);
    // The live thinking is drawn once, by the status line.
    expect(find.byType(StatusLine), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('nothing above moves as lines pass', (tester) async {
    final store = StackStore.seeded(_liveSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);
    final before = tester.getTopLeft(find.text('Check the parser.'));

    for (var i = 0; i < 10; i++) {
      _patch(
        store,
        upsert: [
          WireNode(
            id: 'think:live',
            kind: 'thinking',
            parent: 'turn:1',
            live: true,
            thinking: WireThinking(
              text: [
                'The parser is the first stop.',
                'The fixtures it reads matter more.',
                for (var line = 0; line <= i; line++) 'Line $line passes by.',
              ].join('\n'),
              startedAt: _since.millisecondsSinceEpoch,
            ),
          ),
        ],
      );
      await tester.pump();
      final top = tester.getTopLeft(find.text('Check the parser.'));
      expect(top.dy, moreOrLessEquals(before.dy, epsilon: 1), reason: 'x=$i');
    }

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('opening it stops following and keeps what arrives', (
    tester,
  ) async {
    final store = StackStore.seeded(_liveSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);
    expect(view.following, isTrue);
    expect(
      tester.widget<ThinkingPeek>(find.byType(ThinkingPeek)).open,
      isFalse,
    );

    await tester.tap(find.byType(ThinkingPeek));
    await tester.pump();
    expect(view.following, isFalse);
    expect(view.openChoice(liveThoughtKey), isTrue);
    expect(tester.widget<ThinkingPeek>(find.byType(ThinkingPeek)).open, isTrue);

    _patch(
      store,
      upsert: [
        WireNode(
          id: 'think:live',
          kind: 'thinking',
          parent: 'turn:1',
          live: true,
          thinking: WireThinking(
            text: 'The first line.\nAnd what arrived after it opened.',
            startedAt: _since.millisecondsSinceEpoch,
          ),
        ),
      ],
    );
    await tester.pump();
    expect(tester.widget<ThinkingPeek>(find.byType(ThinkingPeek)).open, isTrue);
    expect(find.textContaining('what arrived after it opened'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('when it ends, one line says how long', (tester) async {
    final store = StackStore.seeded(_liveSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);
    expect(find.text('Thinking'), findsOneWidget);

    _patch(
      store,
      remove: const ['think:live'],
      upsert: [
        const WireNode(
          id: 'turn:1',
          kind: 'turn',
          children: ['msg:1', 'step:1'],
        ),
        const WireNode(
          id: 'step:1',
          kind: 'step',
          parent: 'turn:1',
          step: WireStep(
            headline: 'Reading the parser',
            startedAt: 1000,
            thoughts: [
              WireThought(text: 'weighing the parser', durationMs: 12000),
            ],
          ),
        ),
      ],
    );
    await tester.pump();

    expect(find.byType(ThinkingPeek), findsNothing);
    expect(find.text('Thinking'), findsNothing);
    expect(find.text('Thought for 12s'), findsOneWidget);
    expect(find.byType(ThoughtLine), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('the next thought starts folded', (tester) async {
    final store = StackStore.seeded(_liveSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);

    await tester.tap(find.byType(ThinkingPeek));
    await tester.pump();
    expect(view.openChoice(liveThoughtKey), isTrue);

    // The live thought ends.
    _patch(
      store,
      remove: const ['think:live'],
      upsert: [
        const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
      ],
    );
    await tester.pump();
    expect(view.openChoice(liveThoughtKey), isNull);

    // The next one begins.
    _patch(
      store,
      upsert: [
        const WireNode(
          id: 'turn:1',
          kind: 'turn',
          children: ['msg:1', 'think:live'],
        ),
        WireNode(
          id: 'think:live',
          kind: 'thinking',
          parent: 'turn:1',
          live: true,
          thinking: WireThinking(
            text: 'A new thought.',
            startedAt: _since.millisecondsSinceEpoch,
          ),
        ),
      ],
    );
    await tester.pump();
    expect(find.byType(ThinkingPeek), findsOneWidget);
    expect(
      tester.widget<ThinkingPeek>(find.byType(ThinkingPeek)).open,
      isFalse,
    );

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a finished turn keeps its thoughts inside its work', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _endedSnapshot(thoughts: 'weighing the parser\nand its fixtures'),
    );
    final view = ThreadViewState();
    await _pump(
      tester,
      store: store,
      view: view,
      running: false,
      progress: null,
    );
    expect(find.text('Thought for 12s'), findsNothing);

    view.setOpen(workKey('turn:1'), true);
    await tester.pump();
    expect(find.text('Thought for 12s'), findsOneWidget);
    expect(find.textContaining('weighing the parser'), findsOneWidget);
    expect(find.textContaining('and its fixtures'), findsNothing);

    await tester.tap(find.text('Thought for 12s'));
    await tester.pumpAndSettle();
    // Open, the thought is shown under its own line.
    expect(find.textContaining('and its fixtures'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('everything shows each step its own thoughts', (tester) async {
    final store = StackStore.seeded(_twoStepsSnapshot());
    final view = ThreadViewState()..density = Density.full;
    await _pump(
      tester,
      store: store,
      view: view,
      running: false,
      progress: null,
    );
    expect(find.byType(ThoughtLine), findsNWidgets(2));
    expect(find.text('Thought for 4s'), findsOneWidget);
    expect(find.text('Thought 2 times · 9s'), findsOneWidget);
    expect(find.textContaining('The second thought.'), findsNothing);

    await tester.tap(find.text('Thought 2 times · 9s'));
    await tester.pumpAndSettle();
    expect(find.text('The second thought.'), findsOneWidget);
    expect(find.text('The third thought.'), findsOneWidget);
    expect(find.text('3s'), findsOneWidget);
    expect(find.text('6s'), findsOneWidget);
    // The other step's thoughts stay closed.
    expect(find.textContaining('The first step thought.'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a worker’s transcript shows live thinking as its last row', (
    tester,
  ) async {
    final store = StackStore.seeded(_liveSnapshot());
    final view = ThreadViewState();
    await _pump(
      tester,
      store: store,
      view: view,
      kind: TranscriptKind.worker,
      progress: null,
    );
    expect(find.byType(ThinkingPeek), findsOneWidget);
    expect(find.byType(StatusLine), findsOneWidget);
    expect(find.text('Thinking'), findsOneWidget);
    final prompt = tester.getTopLeft(find.text('Check the parser.'));
    final thinking = tester.getTopLeft(find.byType(ThinkingPeek));
    expect(thinking.dy, greaterThan(prompt.dy));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('find opens the thought that holds the word', (tester) async {
    final store = StackStore.seeded(
      _endedSnapshot(
        thoughts: 'A first line.\nThe needle word sits in a thought.',
      ),
    );
    final view = ThreadViewState();
    await _pump(
      tester,
      store: store,
      view: view,
      running: false,
      progress: null,
    );
    expect(find.textContaining('The needle word'), findsNothing);

    view
      ..openFind()
      ..findQuery = 'needle';
    await tester.pumpAndSettle();
    view.nextMatch();
    await tester.pumpAndSettle();
    expect(find.textContaining('The needle word'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('an agent that shares no thinking has no line for it', (
    tester,
  ) async {
    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-think',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Check the parser.'),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);
    expect(find.text('Thinking'), findsNothing);
    expect(find.byType(ThinkingPeek), findsNothing);
    expect(find.byType(ThoughtLine), findsNothing);
    expect(find.text('Waiting for the model'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('an ask on a step with thoughts is pinned once', (tester) async {
    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-think',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1'],
            live: true,
          ),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Check the parser.'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            step: WireStep(
              headline: 'Reading the parser',
              startedAt: 1000,
              thoughts: [
                WireThought(text: 'weighing the parser', durationMs: 4000),
              ],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await _pump(
      tester,
      store: store,
      view: view,
      asks: [
        model.Ask(
          host: 'local',
          id: 'call-1',
          kind: model.AskKind.approval,
          thread: threadRef(),
          title: 'Approve shell.run?',
          body: 'go test ./...',
          actions: [const model.AskAction('Approve once', primary: true)],
          since: _since,
          source: attention.AskSource.fleet,
          scope: attention.AskScope.everyone,
          step: '1',
        ),
      ],
    );

    // The thoughts line shares step:1 with the current row; the ask is pinned
    // to the step's own row only.
    expect(find.byType(ThoughtLine), findsOneWidget);
    expect(find.byType(AskCard), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('in Everything a folded thought copies only its preview', (
    tester,
  ) async {
    String? clipboard;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final store = StackStore.seeded(
      _endedSnapshot(thoughts: 'weighing the parser\nand its fixtures'),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    expect(find.textContaining('weighing the parser'), findsOneWidget);

    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyA);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyC);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();

    // Folded, the drawn preview line is copied; what is behind the chevron is
    // not.
    expect(clipboard, contains('Thought for 12s'));
    expect(clipboard, contains('weighing the parser'));
    expect(clipboard, isNot(contains('and its fixtures')));

    await tester.tap(find.text('Thought for 12s'));
    await tester.pumpAndSettle();
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyA);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyC);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();

    expect(clipboard, contains('weighing the parser'));
    expect(clipboard, contains('and its fixtures'));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('in Everything a finished thought node copies its preview', (
    tester,
  ) async {
    String? clipboard;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    Future<void> copyAll() async {
      await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyA);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
      await tester.pump();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyC);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
      await tester.pump();
    }

    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-think',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(id: 'turn:1', kind: 'turn', children: ['think:1']),
          WireNode(
            id: 'think:1',
            kind: 'thinking',
            parent: 'turn:1',
            thinking: WireThinking(
              text:
                  'The parser is the first stop.\n'
                  'The fixtures it reads matter more than the rest.',
              durationMs: 12000,
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    expect(find.textContaining('The parser is the first stop'), findsOneWidget);

    await copyAll();
    expect(clipboard, contains('Thought for 12s'));
    expect(clipboard, contains('The parser is the first stop'));
    expect(clipboard, isNot(contains('The fixtures it reads matter more')));

    await tester.tap(find.text('Thought for 12s'));
    await tester.pumpAndSettle();
    await copyAll();
    expect(clipboard, contains('The fixtures it reads matter more'));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('everything shows a headless step its thoughts beside its '
      'calls', (tester) async {
    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-think',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1', 'final:1'],
          ),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Check the parser.'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            children: ['tool:1'],
            step: WireStep(
              headline: '',
              startedAt: 1000,
              thoughts: [
                WireThought(text: 'weighing the parser', durationMs: 4000),
              ],
            ),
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
            id: 'final:1',
            kind: 'final',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'Done.'),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);
    // The step has no headline of its own, but its thoughts still draw beside
    // the calls that happened with them.
    expect(find.byType(ThoughtLine), findsOneWidget);
    expect(find.text('Thought for 4s'), findsOneWidget);
    expect(find.textContaining('weighing the parser'), findsOneWidget);
    expect(find.textContaining('a.go'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a card at a step is drawn once, above the step', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-think',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1'],
            live: true,
          ),
          const WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Check the parser.'),
          ),
          const WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            step: WireStep(
              headline: 'Reading the parser',
              startedAt: 1000,
              thoughts: [
                WireThought(text: 'weighing the parser', durationMs: 4000),
              ],
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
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
          kind: TranscriptKind.chat,
          store: store,
          view: view,
          running: true,
          now: _now,
          progress: const TranscriptProgress(),
          accessory: (nodeId) =>
              nodeId == 'step:1' ? const Text('Card at step one') : null,
        ),
      ),
    );
    await tester.pump();
    expect(find.byType(ThoughtLine), findsOneWidget);
    expect(find.text('Card at step one'), findsOneWidget);
    final cardY = tester.getTopLeft(find.text('Card at step one')).dy;
    final stepY = tester.getTopLeft(find.text('Reading the parser')).dy;
    expect(cardY, lessThan(stepY));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('several thoughts copy their own times when open', (
    tester,
  ) async {
    String? clipboard;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final store = StackStore.seeded(_twoStepsSnapshot());
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view, now: _now);
    await tester.tap(find.text('Thought 3 times · 13s'));
    await tester.pumpAndSettle();

    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyA);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyC);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();

    // The copied text carries the times the open line draws under each
    // thought, in step with _HighlightPainter's paragraphs.
    expect(clipboard, contains('Thought 3 times · 13s'));
    expect(clipboard, contains('4s\nThe first step thought.'));
    expect(clipboard, contains('6s\nThe third thought.'));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });
}
