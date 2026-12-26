import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../../support/talk_screens.dart';
import 'support.dart';

/// A transport the fixture stores never reach: they read through their own
/// seams.
class _Unused implements Transport {
  @override
  Future<Response> send(Request request) async => throw StateError('unused');

  @override
  Stream<String> lines(Request request) => throw StateError('unused');
}

/// A session stream that says nothing.
class _Silent extends EventStream {
  _Silent() : super(_Unused(), '/api/events');

  final _state = ValueNotifier<StreamState>(StreamState.connecting);

  @override
  Stream<StreamEvent> get events => const Stream.empty();

  @override
  Stream<void> get gaps => const Stream.empty();

  @override
  ValueListenable<StreamState> get state => _state;

  @override
  void start() {}

  @override
  void stop() {}
}

const _savedWords = 'Clean up the test fixtures nobody uses any more.';
const _liveWords = 'I have read the callers and removed them.';

/// The tree the saved transcript answers with: the prompt.
StackSnapshot _savedTree() => const StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: _savedWords),
    ),
  ],
);

/// The tree the live session answers with: the same prompt and a reply.
StackSnapshot _liveTree() => const StackSnapshot(
  sessionID: 's-1',
  rev: 3,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'msg:2']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: _savedWords),
    ),
    WireNode(
      id: 'msg:2',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'assistant', content: _liveWords),
    ),
  ],
);

/// A store showing a saved transcript while its session opens. With [failOpen]
/// the opener refuses with the bridge's words; otherwise the opener waits
/// until [connect] is called.
class _Reconnect {
  _Reconnect({this.failOpen = false, this.gone = false, StackSnapshot? saved})
    : saved = saved ?? _savedTree() {
    final tree = this.saved;
    store = StackStore(
      BridgeClient(_Unused()),
      's-1',
      events: _Silent.new,
      saved: () async =>
          SavedTranscript(sessionID: 's-1', state: savedState, stack: tree),
      opener: () async {
        opens++;
        if (failOpen) {
          throw BridgeFailure(
            403,
            '{"error":"This session belongs to someone else."}',
          );
        }
        await opened.future;
      },
      fetcher: (_, _) async {
        if (gone) throw BridgeFailure(404, '{"error":"closed"}');
        return live;
      },
    );
  }

  final bool failOpen;
  final bool gone;
  String savedState = 'saved';
  StackSnapshot saved;
  StackSnapshot live = _liveTree();
  final opened = Completer<void>();
  late final StackStore store;
  int opens = 0;

  /// Answers the opener and lets the live transcript arrive.
  Future<void> connect(WidgetTester tester) async {
    opened.complete();
    await settle(tester);
  }
}

/// Lets the store's reads answer and the page redraw.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump(const Duration(milliseconds: 10));
  }
}

ComposerModel _model(ThreadViewState view, List<String> sent) => ComposerModel(
  prompt: (text) async => sent.add(text),
  steer: (text) async => sent.add(text),
  cancel: () async {},
  setMode: (mode) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  view: view,
  running: false,
);

/// The day the page's clock reads: thirteen hours after the thread's last
/// message, so the line says "Saved 13h ago".
final _now = DateTime.utc(2026, 11, 17, 17, 10);

/// Pumps an agent's page over [store], with the composer the place gives it.
Future<(ThreadViewState, List<String>)> _pumpAgent(
  WidgetTester tester,
  StackStore store, {
  double width = 900,
}) async {
  final view = ThreadViewState();
  final sent = <String>[];
  store.start();
  await pumpThread(
    tester,
    store: store,
    view: view,
    now: _now,
    width: width,
    composer: ThreadComposer(
      model: _model(view, sent),
      view: view,
      connection: store,
    ),
  );
  // The saved rows arrive after the page was pumped, so the folds are opened
  // once they are held.
  unfold(store, view);
  await tester.pumpAndSettle();
  addTearDown(view.dispose);
  return (view, sent);
}

/// Pumps a Marshal thread over [store], with a thread whose last message is
/// thirteen hours old.
Future<void> _pumpTalk(
  WidgetTester tester,
  StackStore store, {
  double width = 900,
}) async {
  final threads = [
    talkThread(
      't-1',
      'Export to CSV',
      ThreadState.threadIdle,
      'Waiting for you',
      age: const Duration(hours: 13),
      session: 's-1',
    ),
    ...talkThreads.skip(1),
  ];
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: SizedBox(
        width: width,
        height: 800,
        child: TalkPage(
          desk: talkDesk(threads: threads),
          host: 'local',
          id: 't-1',
          now: talkNow,
          asks: const <inbox.Ask>[],
          storeFor: (_) => store,
          onOpen: (_) {},
        ),
      ),
    ),
  );
  await settle(tester);
}

Future<void> _enter(WidgetTester tester, String text) async {
  await tester.enterText(find.byType(EditableText), text);
  await tester.pump();
}

Future<void> _pressEnter(WidgetTester tester) async {
  await tester.sendKeyEvent(LogicalKeyboardKey.enter);
  await tester.pump();
}

void main() {
  final desktop = TargetPlatformVariant.only(TargetPlatform.linux);

  testWidgets('saved messages show with the line above the box', (
    tester,
  ) async {
    final r = _Reconnect();
    final (_, sent) = await _pumpAgent(tester, r.store);

    expect(find.text(_savedWords), findsOneWidget);
    expect(find.text('Reconnecting… You can start typing.'), findsOneWidget);
    expect(find.text('Saved 13h ago'), findsOneWidget);

    await _enter(tester, 'draft while opening');
    expect(find.text('draft while opening'), findsOneWidget);
    await _pressEnter(tester);
    expect(sent, isEmpty, reason: 'nothing is sent before the open');
  }, variant: desktop);

  testWidgets(
    'saved messages show with the line above the box (a Marshal thread)',
    (tester) async {
      final r = _Reconnect(saved: talkWaitingTranscript);
      r.live = talkWaitingTranscript;
      await _pumpTalk(tester, r.store);

      expect(find.text('I want to export the report to CSV.'), findsOneWidget);
      expect(find.text('Reconnecting… You can start typing.'), findsOneWidget);
      expect(find.text('Saved 13h ago'), findsOneWidget);
    },
    variant: desktop,
  );

  testWidgets('the line goes when it is connected', (tester) async {
    final r = _Reconnect();
    final (_, sent) = await _pumpAgent(tester, r.store);

    await _enter(tester, 'draft while opening');
    await r.connect(tester);

    expect(
      find.text('Reconnecting… You can start typing.'),
      findsNothing,
      reason: 'the session is open',
    );
    expect(find.text('Saved 13h ago'), findsNothing);
    expect(find.text('draft while opening'), findsOneWidget);
    expect(find.text(_liveWords), findsOneWidget);

    await _pressEnter(tester);
    expect(sent, ['draft while opening']);
  }, variant: desktop);

  testWidgets('a failed opening keeps the messages', (tester) async {
    final r = _Reconnect(failOpen: true);
    final (_, _) = await _pumpAgent(tester, r.store);

    expect(find.text('This session belongs to someone else.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.text(_savedWords), findsOneWidget);
    expect(r.opens, 1);

    await tester.tap(find.text('Try again'));
    await settle(tester);
    expect(r.opens, 2, reason: 'Try again opens the session again');
    expect(find.text('This session belongs to someone else.'), findsOneWidget);
    expect(find.text(_savedWords), findsOneWidget);
  });

  testWidgets('a saved tree the bridge no longer holds offers Reopen', (
    tester,
  ) async {
    final r = _Reconnect(gone: true);
    await _pumpAgent(tester, r.store);
    await r.connect(tester);

    expect(find.text('This agent was closed while idle.'), findsOneWidget);
    expect(find.text('Reopen'), findsOneWidget);
    expect(find.text(_savedWords), findsOneWidget, reason: 'the messages stay');
  });

  testWidgets('the messages do not move when the live ones arrive', (
    tester,
  ) async {
    final r = _Reconnect(saved: _liveTree());
    r.live = _liveTree();
    await _pumpAgent(tester, r.store);
    expect(find.text(_savedWords), findsOneWidget);
    final before = tester.getRect(find.text(_savedWords));

    await r.connect(tester);
    expect(find.text('Reconnecting… You can start typing.'), findsNothing);
    expect(find.text(_liveWords), findsOneWidget);
    final after = tester.getRect(find.text(_savedWords));

    expect(after, before, reason: 'the same rows stay where they were');
  });

  testWidgets('the line fits a phone at large text', (tester) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    final r = _Reconnect();
    await _pumpAgent(tester, r.store, width: 390);
    expect(tester.takeException(), isNull);
    expect(find.text('Reconnecting… You can start typing.'), findsOneWidget);

    final talk = _Reconnect(saved: talkWaitingTranscript);
    talk.live = talkWaitingTranscript;
    await _pumpTalk(tester, talk.store, width: 390);
    expect(tester.takeException(), isNull);
    expect(find.text('Reconnecting… You can start typing.'), findsOneWidget);
  });
}
