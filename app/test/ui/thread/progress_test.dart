import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart' as model;
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/turn_progress.dart' show slowModelWords;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

/// A transport no test here uses: every store is seeded or given its own
/// fetcher, so no request is sent and no socket is opened.
class _UnusedTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the progress test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the progress test does not open streams');
}

final _now = DateTime.utc(2026, 12, 10, 9, 30);

StackStore _emptyStore() => StackStore.seeded(
  const StackSnapshot(sessionID: 's-1', rev: 1, roots: [], nodes: []),
);

/// A store whose first read never answers: its session is starting.
StackStore _loadingStore(Completer<StackSnapshot> held) => StackStore(
  BridgeClient(_UnusedTransport()),
  's-1',
  fetcher: (_, _) => held.future,
);

Outgoing _out(String text, {bool steer = false, OutgoingState? state}) {
  final out = Outgoing(
    text: text,
    steer: steer,
    at: DateTime.utc(2026, 12, 10, 9, 29),
  );
  if (state != null) out.state = state;
  return out;
}

model.Ask _ask() => model.Ask(
  host: 'local',
  id: 'call-1',
  kind: model.AskKind.approval,
  thread: threadRef(),
  title: 'Approve shell.run?',
  body: 'go test ./...',
  actions: const [
    model.AskAction('Approve once', primary: true),
    model.AskAction('Deny'),
  ],
  since: DateTime.utc(2026, 12, 10, 9, 28),
  source: model.AskSource.fleet,
  scope: model.AskScope.everyone,
);

Future<void> _pumpTranscript(
  WidgetTester tester, {
  required StackStore store,
  required ThreadViewState view,
  bool running = false,
  bool withProgress = true,
  bool reduceMotion = false,
  List<model.Ask> asks = const [],
  Widget? tail,
  DateTime? now,
}) async {
  tester.view.physicalSize = const Size(900, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  if (reduceMotion) {
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  }
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Transcript(
        kind: TranscriptKind.chat,
        store: store,
        view: view,
        running: running,
        asks: asks,
        tail: tail,
        now: now ?? _now,
        progress: withProgress ? const TranscriptProgress() : null,
      ),
    ),
  );
  await tester.pump();
}

/// A turn with one prompt, ready to take another message.
StackSnapshot _turnSnapshot({List<WireNode> extra = const []}) => StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:old']),
    const WireNode(
      id: 'msg:old',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'earlier'),
    ),
    ...extra,
  ],
);

/// Adds the person's message [id] to the turn as a patch.
void _arrive(StackStore store, String id, String words, {bool steer = false}) {
  final turn = store.node('turn:1')!;
  store.onUpdate({
    'kind': 'stack_patch',
    'sessionID': 's-1',
    'baseRev': store.rev,
    'rev': store.rev + 1,
    'roots': store.roots,
    'upsert': [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: [...?turn.children, id],
      ).toJson(),
      WireNode(
        id: id,
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(
          role: 'user',
          contentType: steer ? 'steering' : 'plain',
          content: steer ? '$steeringEnvelope$words' : words,
          at: DateTime.now().millisecondsSinceEpoch,
        ),
      ).toJson(),
    ],
  });
}

void main() {
  testWidgets('sending is said at once and sent once it was taken', (
    tester,
  ) async {
    final store = _emptyStore();
    final view = ThreadViewState();
    final out = _out('go on', state: OutgoingState.sending);
    view.addOutgoing(out);
    await _pumpTranscript(tester, store: store, view: view);
    expect(find.text('Sending'), findsOneWidget);
    expect(find.text('Sent'), findsNothing);

    out.state = OutgoingState.sent;
    view.outgoingChanged();
    await tester.pump();
    expect(find.text('Sent'), findsOneWidget);
    expect(find.byIcon(Glyphs.checkmark), findsWidgets);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('the mark closes when the message arrives, and the prompt '
      'does not move', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    view.addOutgoing(_out('tidy the fixtures', state: OutgoingState.sent));
    await _pumpTranscript(tester, store: store, view: view, running: true);
    await tester.pump(const Duration(milliseconds: 300));
    await tester.pump();
    final before = tester.getTopLeft(find.text('tidy the fixtures'));

    _arrive(store, 'msg:new', 'tidy the fixtures');
    await tester.pump();
    expect(find.text('Sent'), findsOneWidget);
    final top = tester.getTopLeft(find.text('tidy the fixtures'));
    expect(top.dy, moreOrLessEquals(before.dy, epsilon: 1));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    await tester.pump();
    expect(find.text('Sent'), findsNothing);
    // The words closed and the prompt did not move.
    expect(
      tester.getTopLeft(find.text('tidy the fixtures')).dy,
      moreOrLessEquals(before.dy, epsilon: 1),
    );
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a lost connection says so with no time and a still dot', (
    tester,
  ) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState()
      ..addOutgoing(_out('go on', state: OutgoingState.sent));
    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.chat,
          store: store,
          view: view,
          running: true,
          now: DateTime.utc(2026, 12, 10, 9, 30, 0),
          progress: const TranscriptProgress(connected: false),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Reconnecting. Marshal keeps working'), findsOneWidget);
    final line = tester.widget<StatusLine>(find.byType(StatusLine));
    expect(line.tone, StatusLineTone.off);
    expect(line.since, isNull);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a lost connection keeps the running call’s row', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:old', 'step:1'],
          ),
          const WireNode(
            id: 'msg:old',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'earlier'),
          ),
          const WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            children: ['tool:1'],
            step: WireStep(headline: 'Looking', startedAt: 1000),
          ),
          const WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              running: WireRunning(
                callID: 'c-1',
                subject: 'go test ./web',
                output: 'ok',
                startedAt: 5000,
              ),
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.chat,
          store: store,
          view: view,
          running: true,
          now: DateTime.utc(2026, 12, 10, 9, 30, 0),
          progress: const TranscriptProgress(connected: false),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Reconnecting. Marshal keeps working'), findsOneWidget);
    // The status line does not name the call while reconnecting, so the
    // call's own row stays where it was rather than vanishing.
    expect(find.byType(LiveRow), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a never-folded running call is named once', (tester) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:old', 'step:1'],
          ),
          const WireNode(
            id: 'msg:old',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'earlier'),
          ),
          const WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            children: ['tool:1'],
            step: WireStep(headline: 'Cleaning', startedAt: 1000),
          ),
          const WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              calls: [
                WireCall(
                  callID: 'c-1',
                  target: 'rm -rf build',
                  risk: 'destructive',
                ),
              ],
              running: WireRunning(
                callID: 'c-1',
                subject: 'rm -rf build',
                startedAt: 5000,
              ),
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    await _pumpTranscript(tester, store: store, view: view, running: true);
    // The destructive call keeps its row, but its live line is left to the
    // status line, so the call is named once.
    expect(find.text('Run rm -rf build'), findsOneWidget);
    expect(find.byType(LiveRow), findsNothing);
    expect(find.byType(StatusLine), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('in the Everything density the running call is said once', (
    tester,
  ) async {
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            children: const ['tool:1'],
            step: const WireStep(headline: 'Looking', startedAt: 1000),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: const WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              running: WireRunning(
                callID: 'c-1',
                subject: 'go test ./web',
                output: 'ok',
                startedAt: 5000,
              ),
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState()..density = Density.full;
    await _pumpTranscript(tester, store: store, view: view, running: true);
    expect(find.byType(StatusLine), findsOneWidget);
    expect(find.byType(LiveRow), findsNothing);
    expect(
      find.descendant(
        of: find.byType(StatusLine),
        matching: find.text('Run go test ./web'),
      ),
      findsOneWidget,
    );
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('there is a status line from sent until the answer', (
    tester,
  ) async {
    Future<void> expectLine(
      StackStore store,
      ThreadViewState view, {
      required bool running,
      String? words,
    }) async {
      await _pumpTranscript(tester, store: store, view: view, running: running);
      expect(find.byType(StatusLine), findsOneWidget);
      if (words != null) {
        expect(
          find.descendant(
            of: find.byType(StatusLine),
            matching: find.text(words),
          ),
          findsOneWidget,
        );
      }
    }

    // Taken, before the session has answered: the agent is starting.
    final starting = _loadingStore(Completer<StackSnapshot>());
    final startingView = ThreadViewState()
      ..addOutgoing(_out('go on', state: OutgoingState.sent));
    await expectLine(
      starting,
      startingView,
      running: false,
      words: 'Starting the agent',
    );

    // The session is in, and nothing runs yet: waiting for the model.
    final waiting = StackStore.seeded(_turnSnapshot());
    final waitingView = ThreadViewState()
      ..addOutgoing(_out('go on', state: OutgoingState.sent));
    await expectLine(
      waiting,
      waitingView,
      running: false,
      words: 'Waiting for the model',
    );

    // The agent shares its thinking.
    final thinking = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:old', 'think:live'],
          ),
          WireNode(
            id: 'msg:old',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'earlier'),
          ),
          WireNode(
            id: 'think:live',
            kind: 'thinking',
            thinking: WireThinking(text: 'weighing it', startedAt: 1000),
          ),
        ],
      ),
    );
    final thinkingView = ThreadViewState();
    await expectLine(thinking, thinkingView, running: true, words: 'Thinking');

    // A call runs.
    final callStore = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(id: 'turn:1', kind: 'turn', children: ['step:1']),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            children: const ['tool:1'],
            step: const WireStep(headline: 'Looking', startedAt: 1000),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: const WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              running: WireRunning(
                callID: 'c-1',
                subject: 'go test ./web',
                output: 'ok',
                startedAt: 5000,
              ),
            ),
          ),
        ],
      ),
    );
    final callView = ThreadViewState();
    await expectLine(
      callStore,
      callView,
      running: true,
      words: 'Run go test ./web',
    );

    // The answer is in: nothing left to say.
    final answered = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:old', 'final:1'],
          ),
          const WireNode(
            id: 'msg:old',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'earlier'),
          ),
          const WireNode(
            id: 'final:1',
            kind: 'final',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'Done.'),
          ),
        ],
      ),
    );
    final answeredView = ThreadViewState();
    await _pumpTranscript(
      tester,
      store: answered,
      view: answeredView,
      running: false,
    );
    expect(find.byType(StatusLine), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    starting.dispose();
    waiting.dispose();
    thinking.dispose();
    callStore.dispose();
    answered.dispose();
    startingView.dispose();
    waitingView.dispose();
    thinkingView.dispose();
    callView.dispose();
    answeredView.dispose();
  });

  testWidgets('the status line comes after the cards', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    await _pumpTranscript(
      tester,
      store: store,
      view: view,
      running: true,
      tail: const Text('the card'),
    );
    expect(find.byType(StatusLine), findsOneWidget);
    final card = tester.getTopLeft(find.text('the card')).dy;
    final line = tester.getTopLeft(find.byType(StatusLine)).dy;
    expect(line, greaterThan(card));
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a question hides it', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    await _pumpTranscript(
      tester,
      store: store,
      view: view,
      running: true,
      asks: [_ask()],
    );
    expect(find.byType(StatusLine), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a steer says who will read it, then read', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    view.addOutgoing(
      _out('look first', steer: true, state: OutgoingState.sent),
    );
    await _pumpTranscript(tester, store: store, view: view, running: true);
    expect(
      find.text('Marshal will read this after the current step'),
      findsOneWidget,
    );

    _arrive(store, 'msg:steer', 'look first', steer: true);
    await tester.pump();
    expect(find.text('Read'), findsOneWidget);
    expect(find.byIcon(Glyphs.checkmark), findsWidgets);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    await tester.pump();
    expect(find.text('Read'), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a wait of thirty seconds says so', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    final out = _out('go on', state: OutgoingState.sent);
    view.addOutgoing(out);
    await _pumpTranscript(
      tester,
      store: store,
      view: view,
      now: DateTime.utc(2026, 12, 10, 9, 30, 0),
    );
    expect(find.text('Waiting for the model'), findsOneWidget);

    final later = ThreadViewState();
    later.addOutgoing(out);
    await _pumpTranscript(
      tester,
      store: store,
      view: later,
      now: DateTime.utc(2026, 12, 10, 9, 30, 31),
    );
    expect(find.text(slowModelWords), findsOneWidget);
    expect(
      tester.widget<StatusLine>(find.byType(StatusLine)).tone,
      StatusLineTone.quiet,
    );
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
    later.dispose();
  });

  testWidgets('rows present at the first load do not arrive', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    await _pumpTranscript(tester, store: store, view: view, running: true);
    expect(find.byType(Arrive), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a row that comes while reading earlier ones does not arrive', (
    tester,
  ) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState()..following = false;
    await _pumpTranscript(tester, store: store, view: view, running: true);
    _arrive(store, 'msg:new', 'something new');
    await tester.pump();
    expect(find.byType(Arrive), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a transcript without a message box draws no status line', (
    tester,
  ) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    await _pumpTranscript(
      tester,
      store: store,
      view: view,
      running: true,
      withProgress: false,
    );
    expect(find.byType(StatusLine), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('under Reduce Motion nothing animates', (tester) async {
    final store = StackStore.seeded(_turnSnapshot());
    final view = ThreadViewState();
    await _pumpTranscript(
      tester,
      store: store,
      view: view,
      running: true,
      reduceMotion: true,
    );
    _arrive(store, 'msg:new', 'something new');
    await tester.pump();
    expect(find.text('something new'), findsOneWidget);
    expect(tester.hasRunningAnimations, isFalse);
    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });
}
