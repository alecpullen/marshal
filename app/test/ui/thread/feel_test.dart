import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../support/kit.dart';
import 'support.dart';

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

ComposerModel _model(
  ThreadViewState view, {
  bool running = false,
  required List<String> sent,
  Future<void> Function(String text)? prompt,
}) => ComposerModel(
  prompt:
      prompt ??
      (text) async {
        sent.add(text);
      },
  steer: (text) async => sent.add(text),
  cancel: () async {},
  setMode: (mode) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  view: view,
  running: running,
);

/// The transcript and composer of one thread.
Future<(StackStore, ThreadViewState, ComposerModel, List<String>)> _thread(
  WidgetTester tester, {
  bool running = false,
  TranscriptLayout layout = TranscriptLayout.conversation,
  Future<void> Function(String text)? prompt,
  StackStore? store,
  int steps = 3,
}) async {
  final held = store ?? fixtureStore(steps: steps);
  final view = ThreadViewState()..transcriptLayout = layout;
  final sent = <String>[];
  final composer = _model(view, running: running, sent: sent, prompt: prompt);
  await pumpThread(
    tester,
    store: held,
    view: view,
    composer: ThreadComposer(model: composer, view: view),
  );
  addTearDown(held.dispose);
  addTearDown(view.dispose);
  return (held, view, composer, sent);
}

/// The agent's side holding one more message of the person's.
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

String _field(WidgetTester tester) =>
    tester.widget<EditableText>(find.byType(EditableText)).controller.text;

/// The bubbles saying [words].
Finder _bubble(String words) =>
    find.descendant(of: find.byType(TurnPrompt), matching: find.text(words));

Future<void> _type(WidgetTester tester, String words) async {
  await tester.enterText(find.byType(EditableText), words);
  await tester.pump();
}

Future<void> _press(
  WidgetTester tester,
  LogicalKeyboardKey key, {
  LogicalKeyboardKey? held,
}) async {
  if (held != null) await tester.sendKeyDownEvent(held);
  await tester.sendKeyEvent(key);
  if (held != null) await tester.sendKeyUpEvent(held);
  await tester.pump();
}

/// Flutter's tests run as a phone unless told otherwise.
final _desktop = TargetPlatformVariant.only(TargetPlatform.linux);

void main() {
  for (final layout in TranscriptLayout.values) {
    testWidgets('a sent message is there in the next frame, and the field is '
        'empty (${layout.name})', (tester) async {
      final gate = Completer<void>();
      final (store, view, _, _) = await _thread(
        tester,
        layout: layout,
        prompt: (_) => gate.future,
        steps: 30,
      );
      await _type(tester, 'tidy the fixtures');
      await tester.tap(find.text('Send'));
      await tester.pump();

      expect(_bubble('tidy the fixtures'), findsOneWidget);
      expect(_field(tester), '');
      expect(view.draft, 'tidy the fixtures', reason: 'kept until answered');
      expect(view.following, isTrue);
      expect(find.text('Sending'), findsOneWidget);
      await tester.pump(const Duration(seconds: 1));
      expect(find.text('Sending'), findsOneWidget);

      gate.complete();
      await tester.pumpAndSettle();
      expect(find.text('Sending'), findsNothing);
      expect(view.draft, '');
      final top = tester.getTopLeft(_bubble('tidy the fixtures'));

      // The real one takes its place, in the same place. The words under it
      // then close, which is the small change the settled mark makes.
      _arrive(store, 'msg:2', 'tidy the fixtures');
      await tester.pumpAndSettle();
      expect(_bubble('tidy the fixtures'), findsOneWidget);
      expect(view.outgoing, isEmpty);
      expect(
        tester.getTopLeft(_bubble('tidy the fixtures')).dy,
        moreOrLessEquals(top.dy, epsilon: 20),
      );
    });
  }

  testWidgets('a refused send keeps the words and says why', (tester) async {
    final (_, view, _, _) = await _thread(
      tester,
      prompt: (_) async => throw Exception('the bridge went away'),
    );
    await _type(tester, 'tidy the fixtures');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    expect(_bubble('tidy the fixtures'), findsOneWidget);
    expect(find.textContaining('Not sent.'), findsOneWidget);
    expect(_field(tester), 'tidy the fixtures');
    expect(view.draft, 'tidy the fixtures');

    await tester.tap(find.text('Dismiss'));
    await tester.pumpAndSettle();
    expect(_bubble('tidy the fixtures'), findsNothing);
    expect(_field(tester), 'tidy the fixtures');
  });

  testWidgets('words typed while a message is on its way are not lost', (
    tester,
  ) async {
    final gate = Completer<void>();
    final (_, view, _, _) = await _thread(tester, prompt: (_) => gate.future);
    await _type(tester, 'go on');
    await tester.tap(find.text('Send'));
    await tester.pump();
    // The same words again, typed by hand.
    await _type(tester, 'go');
    await _type(tester, 'go on');
    gate.complete();
    await tester.pumpAndSettle();
    expect(view.draft, 'go on');
    expect(_field(tester), 'go on');
  });

  testWidgets('two equal messages are two, and an earlier equal one is '
      'neither', (tester) async {
    final (store, view, _, sent) = await _thread(tester, running: true);
    _arrive(store, 'msg:old', 'go on');
    await tester.pumpAndSettle();
    for (var i = 0; i < 2; i++) {
      await _type(tester, 'go on');
      await tester.tap(find.text('Steer'));
      await tester.pumpAndSettle();
    }
    expect(sent, ['go on', 'go on']);
    expect(view.outgoing, hasLength(2));
    expect(_bubble('go on'), findsNWidgets(3));
    expect(
      find.text('Clean up the fixtures will read this after the current step'),
      findsNWidgets(2),
    );

    _arrive(store, 'msg:2', 'go on', steer: true);
    await tester.pumpAndSettle();
    expect(view.outgoing, hasLength(1));
    expect(_bubble('go on'), findsNWidgets(3));

    _arrive(store, 'msg:3', 'go on', steer: true);
    await tester.pumpAndSettle();
    expect(view.outgoing, isEmpty);
    expect(_bubble('go on'), findsNWidgets(3));
    expect(
      find.text('Clean up the fixtures will read this after the current step'),
      findsNothing,
    );
  });

  testWidgets('a send the daemon did not confirm is taken back when it shows '
      'up', (tester) async {
    final view = ThreadViewState();
    final store = fixtureStore();
    final composer = ComposerModel(
      prompt: (_) async {},
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
      recordPrompt: (_, _) async => throw Exception('timed out'),
      recordsSends: () async => true,
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    await _type(tester, 'tidy the fixtures');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Not confirmed.'), findsOneWidget);

    _arrive(store, 'msg:2', 'tidy the fixtures');
    await tester.pumpAndSettle();
    expect(_bubble('tidy the fixtures'), findsOneWidget);
    expect(find.textContaining('Not confirmed.'), findsNothing);
    store.dispose();
    view.dispose();
  });

  testWidgets('Enter sends, and Shift+Enter is left to the field', (
    tester,
  ) async {
    final (_, _, _, sent) = await _thread(tester);
    await tester.tap(find.byType(EditableText));
    await _press(tester, LogicalKeyboardKey.enter);
    expect(sent, isEmpty, reason: 'nothing to send');

    await _type(tester, 'one');
    await _press(
      tester,
      LogicalKeyboardKey.enter,
      held: LogicalKeyboardKey.shiftLeft,
    );
    expect(sent, isEmpty);
    expect(_field(tester), 'one');

    await _press(tester, LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(sent, ['one']);
    expect(_field(tester), '');
  }, variant: _desktop);

  testWidgets('Send says which keys send, on a wide window only', (
    tester,
  ) async {
    const words = 'Enter to send, Shift+Enter for a new line';
    final (_, _, _, _) = await _thread(tester);
    // Send says why it is off until there are words to send.
    expect(find.byTooltip('Type a message first'), findsOneWidget);
    await _type(tester, 'one');
    expect(find.byTooltip(words), findsOneWidget);
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpAndSettle();
    expect(find.byTooltip(words), findsNothing);
  }, variant: _desktop);

  testWidgets('the numpad, Ctrl and Cmd send too', (tester) async {
    final (_, _, composer, sent) = await _thread(tester);
    await tester.tap(find.byType(EditableText));
    for (final (key, held) in [
      (LogicalKeyboardKey.numpadEnter, null),
      (LogicalKeyboardKey.enter, LogicalKeyboardKey.controlLeft),
      (LogicalKeyboardKey.enter, LogicalKeyboardKey.metaLeft),
    ]) {
      composer.setRunning(false);
      await _type(tester, 'go');
      await _press(tester, key, held: held);
      await tester.pumpAndSettle();
    }
    expect(sent, ['go', 'go', 'go']);
  }, variant: _desktop);

  testWidgets('Enter belongs to an input method that is composing', (
    tester,
  ) async {
    final (_, _, _, sent) = await _thread(tester);
    await tester.showKeyboard(find.byType(EditableText));
    tester.testTextInput.updateEditingValue(
      const TextEditingValue(
        text: 'nihon',
        selection: TextSelection.collapsed(offset: 5),
        composing: TextRange(start: 0, end: 5),
      ),
    );
    await tester.pump();
    await _press(tester, LogicalKeyboardKey.enter);
    expect(sent, isEmpty);
    expect(_field(tester), 'nihon');
  }, variant: _desktop);

  testWidgets('Enter picks a suggestion while the menu is open', (
    tester,
  ) async {
    final (_, _, composer, sent) = await _thread(tester);
    composer.setFiles(() => ['internal/acp/stack.go']);
    await tester.tap(find.byType(EditableText));
    await _type(tester, '@stack');
    expect(composer.suggestions, isNotNull);
    await _press(tester, LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(sent, isEmpty);
    expect(composer.mentions, ['internal/acp/stack.go']);
  }, variant: _desktop);

  testWidgets('on a phone Return is a new line, and Send sends', (
    tester,
  ) async {
    final (_, _, _, sent) = await _thread(tester);
    await tester.tap(find.byType(EditableText));
    await _type(tester, 'one');
    await _press(tester, LogicalKeyboardKey.enter);
    expect(sent, isEmpty);
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(sent, ['one']);
  });

  testWidgets('the steer envelope is gone from every place', (tester) async {
    for (final layout in TranscriptLayout.values) {
      final (store, _, _, _) = await _thread(
        tester,
        running: true,
        layout: layout,
      );
      _arrive(store, 'msg:2', 'check the callers', steer: true);
      await tester.pumpAndSettle();

      expect(find.text('check the callers'), findsOneWidget);
      expect(find.textContaining('mid-turn'), findsNothing);
      expect(find.text('You steered'), findsOneWidget);
      expect(store.plainText('msg:2'), 'check the callers');
      expect(transcriptMatches(store, 'mid-turn'), isEmpty);
      expect(transcriptMatches(store, 'callers'), ['msg:2']);
      await tester.pumpWidget(const SizedBox.shrink());
    }
  });

  test('only a steer loses the envelope, and only at its start', () {
    WireNode said(String id, String type, String content) => WireNode(
      id: id,
      kind: 'message',
      message: WireMessage(role: 'user', contentType: type, content: content),
    );
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['a', 'b'],
        nodes: [
          said('a', 'plain', '${steeringEnvelope}typed by hand'),
          said('b', 'steering', 'quoting $steeringEnvelope here'),
        ],
      ),
    );
    expect(store.plainText('a'), '${steeringEnvelope}typed by hand');
    expect(store.plainText('b'), 'quoting $steeringEnvelope here');
    store.dispose();
  });

  test('a transcript opened again shows what it showed, marked old', () async {
    final cache = StackCache();
    final gate = Completer<StackSnapshot>();
    var reads = 0;
    StackStore open() => StackStore(
      BridgeClient(_Unused()),
      's-1',
      cache: cache,
      fetcher: (_, _) =>
          reads++ == 0 ? Future.value(transcriptFixture()) : gate.future,
      events: _Silent.new,
    );
    final first = open()..start();
    await Future<void>.delayed(Duration.zero);
    first.dispose();

    final again = open()..start();
    expect(again.status, StackStatus.ready);
    expect(again.node('msg:1'), isNotNull);
    expect(again.keptSince, isNotNull);
    gate.complete(transcriptFixture(steps: 4));
    await Future<void>.delayed(Duration.zero);
    expect(again.keptSince, isNull);
    expect(again.node('step:4'), isNotNull);
    again.dispose();
  });

  testWidgets('typing redraws nothing in the transcript', (tester) async {
    final (_, view, _, _) = await _thread(tester);
    final before = view.readingRevision;
    await _type(tester, 'a word or two');
    expect(view.readingRevision, before);
  });

  testWidgets('a long transcript opens at its end without building the rest, '
      'and every row is still reachable', (tester) async {
    final (store, view, _, _) = await _thread(
      tester,
      layout: TranscriptLayout.flat,
      running: true,
      steps: 400,
    );
    Finder step(int i) => find.text('Step number $i mapped the fixtures');
    expect(find.byType(CustomScrollView), findsOneWidget);
    expect(step(400), findsOneWidget);
    expect(
      find.byType(StepHeader, skipOffstage: false).evaluate().length,
      lessThan(100),
    );

    final position = tester
        .state<ScrollableState>(
          find
              .descendant(
                of: find.byType(CustomScrollView),
                matching: find.byType(Scrollable),
              )
              .first,
        )
        .position;
    view.following = false;
    position.jumpTo(position.minScrollExtent);
    for (var i = 0; i < 10; i++) {
      await tester.pump();
      position.jumpTo(position.minScrollExtent);
    }
    await tester.pumpAndSettle();
    expect(
      find.text('Clean up the test fixtures nobody uses any more.'),
      findsOneWidget,
    );
    expect(step(1), findsOneWidget);

    // Reading far up, a new message moves nothing.
    final reading = tester.getTopLeft(step(1)).dy;
    _arrive(store, 'msg:2', 'go on', steer: true);
    await tester.pumpAndSettle();
    expect(tester.getTopLeft(step(1)).dy, moreOrLessEquals(reading));

    await tester.tap(find.textContaining('Jump to live'));
    await tester.pumpAndSettle();
    expect(find.text('go on'), findsOneWidget);
  });

  testWidgets('find reaches a row the long list has not built', (tester) async {
    final (_, view, _, _) = await _thread(
      tester,
      layout: TranscriptLayout.flat,
      running: true,
      steps: 400,
    );
    view
      ..openFind()
      ..findQuery = 'Step number 7 mapped';
    await tester.pump();
    view.nextMatch();
    await tester.pumpAndSettle();
    expect(find.text('Step number 7 mapped the fixtures'), findsOneWidget);
  });

  testWidgets('a failed message the screen already shows is not drawn twice', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()
      ..addOutgoing(
        Outgoing(text: 'go on', steer: false, at: DateTime(2026))
          ..state = OutgoingState.failed
          ..why = 'Not sent.',
      );
    await pumpKit(
      tester,
      Transcript(
        store: store,
        view: view,
        kind: TranscriptKind.chat,
        unsentText: 'go on',
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byType(PendingMessage), findsNothing);
    store.dispose();
    view.dispose();
  });

  testWidgets('a failed send says why once', (tester) async {
    await _thread(
      tester,
      prompt: (_) async => throw Exception('the bridge went away'),
    );
    await _type(tester, 'tidy the fixtures');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(find.textContaining('the bridge went away'), findsOneWidget);

    // Put away, it is not said again under the field.
    await tester.tap(find.text('Dismiss'));
    await tester.pumpAndSettle();
    expect(find.textContaining('the bridge went away'), findsNothing);
  });

  testWidgets('a refused message can be sent again once the field holds '
      'something else', (tester) async {
    final gate = Completer<void>();
    final posted = <String>[];
    final (_, view, _, _) = await _thread(
      tester,
      prompt: (text) async {
        posted.add(text);
        if (posted.length == 1) {
          await gate.future;
          throw Exception('the bridge went away');
        }
      },
    );
    await _type(tester, 'first');
    await tester.tap(find.text('Send'));
    await tester.pump();
    await _type(tester, 'second');
    gate.complete();
    await tester.pumpAndSettle();

    expect(_field(tester), 'second');
    expect(_bubble('first'), findsOneWidget);
    await tester.tap(find.text('Send again'));
    await tester.pumpAndSettle();
    expect(posted, ['first', 'first']);
    expect(_field(tester), 'second');
    expect(view.outgoing.single.failed, isFalse);
    expect(find.text('Send again'), findsNothing);
  });

  testWidgets('a failed message still in the field is sent by Send, not '
      'from its bubble', (tester) async {
    await _thread(
      tester,
      prompt: (_) async => throw Exception('the bridge went away'),
    );
    await _type(tester, 'first');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(find.text('Send again'), findsNothing);
    await _type(tester, 'second');
    expect(find.text('Send again'), findsOneWidget);
  });

  testWidgets('Send again keeps the request ID the message was posted '
      'under', (tester) async {
    final posted = <(String, String)>[];
    final view = ThreadViewState();
    final composer = ComposerModel(
      prompt: (_) async {},
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
      recordsSends: () async => true,
      recordPrompt: (text, id) async {
        posted.add((text, id));
        return posted.length == 1
            ? const SendReply(code: sendCodeTurnInFlight, message: 'busy')
            : const SendReply();
      },
      receipt: (_, _) async => null,
    );
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    view.draft = 'first';
    await composer.send('first');
    view.draft = 'second';
    await view.outgoing.single.again!();

    expect(posted, hasLength(2));
    expect(posted[1], posted[0]);
    expect(view.draft, 'second');
    expect(view.outgoing.single.failed, isFalse);
  });
}
