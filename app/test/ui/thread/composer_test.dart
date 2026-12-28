import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

/// A receipt for one send, in the state the bridge reported for it.
SendReceipt _receipt(String requestID, SendReceiptState state) => SendReceipt(
  sessionID: 's-1',
  operation: SendOperation.sendOperationPrompt,
  requestID: requestID,
  fingerprint: 'fp',
  state: state,
);

/// A composer whose daemon records the send: what the bridge answers is
/// [answer], and every request ID it was asked under is kept in [ids].
ComposerModel _recording(
  ThreadViewState view, {
  required Future<SendReply> Function(String text, String requestID) answer,
  required List<String> ids,
  String permissionMode = 'Ask',
}) => ComposerModel(
  prompt: (text) async {},
  steer: (text) async {},
  cancel: () async {},
  setMode: (mode) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  view: view,
  model: 'qwen3-coder',
  permissionMode: permissionMode,
  recordPrompt: (text, requestID) {
    ids.add(requestID);
    return answer(text, requestID);
  },
  recordsSends: () async => true,
  newRequestID: () => 'req-1',
);

/// A transport the connecting tests never use: their store has a fetch that
/// has not answered, and no stream is opened.
class _NoTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the composer test sends nothing');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the composer test opens no stream');
}

/// A composer whose routes only count what they were asked to do.
ComposerModel _model(
  ThreadViewState view, {
  bool running = false,
  String accessMode = 'act',
  bool readOnly = false,
  String? readOnlyReason,
  void Function()? onCancel,
  Future<void> Function(String text)? prompt,
  Future<void> Function(PromptRequest)? promptRequest,
  Future<void> Function(String text)? steer,
}) => ComposerModel(
  prompt: prompt ?? (text) async {},
  promptRequest: promptRequest,
  steer: steer ?? (text) async {},
  cancel: () async => onCancel?.call(),
  setMode: (mode) async {},
  access: () async =>
      AccessState(mode: accessMode, auto: false, system: false, revision: 1),
  view: view,
  running: running,
  readOnly: readOnly,
  readOnlyReason: readOnlyReason,
  model: 'qwen3-coder',
);

/// The Send button of the composer, as the kit drew it.
Btn _sendButton(WidgetTester tester) => tester.widget<Btn>(
  find.ancestor(of: find.text('Send'), matching: find.byType(Btn)),
);

/// The composer's own words, apart from the transcript's pending message.
Finder _receiptSays(String words) => find.descendant(
  of: find.byType(ThreadComposer),
  matching: find.text(words),
);

void main() {
  testWidgets('idle: a reply field with Send and no Stop', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    expect(find.text('Reply to the agent…'), findsOneWidget);
    expect(find.text('Send'), findsOneWidget);
    expect(find.text('Stop'), findsNothing);
    expect(find.text('qwen3-coder'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('the composer is as wide as the reading column', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    // A wide window: the composer is the transcript's width, centred under it,
    // rather than spanning the page edge to edge.
    tester.view.physicalSize = const Size(1440, 900);
    await tester.pumpAndSettle();

    final field = tester.getRect(find.byType(Composer));
    final transcript = tester.getRect(find.byType(Transcript));
    expect(field.width, Layout.reading);
    expect(field.center.dx, moreOrLessEquals(transcript.center.dx));

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('running: Steer and Stop, and Stop cancels', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    var cancels = 0;
    final composer = _model(view, running: true, onCancel: () => cancels++);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    expect(find.text('Steer the agent…'), findsOneWidget);
    expect(find.text('Steer'), findsOneWidget);
    expect(find.text('Send'), findsNothing);

    await tester.tap(find.text('Stop'));
    await tester.pumpAndSettle();
    expect(cancels, 1);

    // Cancelling is a request: until the session reports the turn ended, the
    // composer keeps Steer and Stop and says what it is waiting for.
    expect(composer.running, isTrue);
    expect(composer.cancellationRequested, isTrue);
    expect(find.text('Steer'), findsOneWidget);
    expect(find.text('Stop'), findsOneWidget);
    expect(find.text('Send'), findsNothing);
    expect(
      find.text('Cancellation requested; waiting for it to stop.'),
      findsOneWidget,
    );

    // The session's own report is what confirms the stop.
    composer.setRunning(false);
    await tester.pumpAndSettle();
    expect(composer.cancellationRequested, isFalse);
    expect(
      find.text('Cancellation requested; waiting for it to stop.'),
      findsNothing,
    );
    expect(find.text('Stop'), findsNothing);
    expect(find.text('Send'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a read-only session is one line saying why', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    // Read-only is the session's own grant, not its mode: ask mode can still be
    // prompted, so the model is told it is read-only here.
    final readOnly = _model(
      view,
      readOnly: true,
      readOnlyReason:
          'This session is read-only: it can be read but not '
          'driven.',
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: readOnly, view: view),
    );

    expect(find.textContaining('read-only'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('Send'), findsNothing);

    store.dispose();
    view.dispose();
    readOnly.dispose();
  });

  testWidgets('the draft survives a rebuild, because it is the thread\'s', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..draft = 'half a thought';
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    expect(find.text('half a thought'), findsOneWidget);

    // Rebuilding the screen keeps the draft: the field reads it from the
    // thread, not from a widget's local state.
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    expect(find.text('half a thought'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('the recipient is named above the field', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      // A coordinator thread names Marshal here; a project thread names its
      // own agent. Either way the name sits above the field.
      composer: ThreadComposer(
        model: composer,
        view: view,
        recipient: 'Marshal',
      ),
    );

    expect(find.text('Marshal'), findsOneWidget);
    // It reads above the field: a person checking the address before typing
    // finds it before the hint, not after the buttons.
    expect(
      tester.getRect(find.text('Marshal')).bottom,
      lessThanOrEqualTo(tester.getRect(find.byType(Composer)).top),
    );

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a host that names no recipient draws no line', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    // Nothing between the transcript and the field: a blank line would be a
    // label for nothing.
    expect(find.text('Marshal'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a failed send keeps the text and posts nothing twice', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    var prompts = 0;
    final composer = _model(
      view,
      prompt: (text) async {
        prompts++;
        throw Exception('the bridge went away');
      },
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'tidy the fixtures');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    // One attempt, refused. The composer says why, does not claim a turn
    // started, and the text is still in the field.
    expect(prompts, 1);
    expect(composer.running, isFalse);
    expect(composer.failure, isNotNull);
    // Once, under the message the transcript keeps.
    expect(find.textContaining('the bridge went away'), findsOneWidget);
    expect(find.textContaining('Not sent.'), findsOneWidget);
    expect(view.draft, 'tidy the fixtures');
    expect(find.text('tidy the fixtures'), findsNWidgets(2));

    // Nothing resends it: an uncertain request stays unsent until the user
    // sends again.
    await tester.pump(const Duration(seconds: 5));
    await tester.pumpAndSettle();
    expect(prompts, 1);
    expect(view.draft, 'tidy the fixtures');

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a phone-sized viewport with a keyboard keeps Send reachable', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    // A phone-sized window with an on-screen keyboard open: the keyboard takes
    // the bottom 300 logical pixels, and the composer pads itself by that.
    tester.view.physicalSize = const Size(390, 600);
    tester.view.viewInsets = const FakeViewPadding(bottom: 300);
    await tester.pumpAndSettle();

    expect(tester.takeException(), isNull);
    // Both stand in the part of the window the keyboard leaves visible.
    expect(tester.getRect(find.byType(EditableText)).bottom, lessThan(300));
    expect(tester.getRect(find.text('Send')).bottom, lessThan(300));

    await tester.enterText(find.byType(EditableText), 'on my phone');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    // The tap landed: the route took the draft, so it is no longer unsent.
    expect(view.draft, isEmpty);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a submission is never an acknowledgement', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final reply = Completer<SendReply>();
    final composer = _recording(
      view,
      ids: [],
      answer: (text, requestID) => reply.future,
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'tidy the fixtures');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pump();

    // The field took the tap and the daemon has not answered: the composer
    // says the send is on its way and never that it arrived.
    expect(find.text('Sending…'), findsOneWidget);
    expect(_receiptSays('Sent'), findsNothing);
    expect(find.text('Delivered'), findsNothing);

    reply.complete(
      SendReply(receipt: _receipt('req-1', SendReceiptState.sendAccepted)),
    );
    await tester.pumpAndSettle();

    // The bridge admitted it, and has not reported it reached the runtime.
    expect(composer.sendDelivered, isFalse);
    expect(_receiptSays('Sent'), findsOneWidget);
    expect(find.text('Delivered'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a dispatched receipt reads Delivered, never before the answer', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _recording(
      view,
      ids: [],
      answer: (text, requestID) async => SendReply(
        receipt: _receipt(requestID, SendReceiptState.sendDispatched),
      ),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'tidy the fixtures');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    expect(composer.sendDelivered, isTrue);
    expect(find.text('Delivered'), findsOneWidget);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a composer with no receipt route draws no receipt line', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'tidy the fixtures');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    // A daemon older than receipts records nothing: no queue, no receipt,
    // and no standing that nobody answered.
    expect(composer.draftReceipt, isNull);
    expect(view.pendingSend, isNull);
    expect(find.textContaining('Queued'), findsNothing);
    expect(_receiptSays('Sent'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a lost answer leaves a retry that resolves under its own ID', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final ids = <String>[];
    var attempts = 0;
    final composer = _recording(
      view,
      ids: ids,
      answer: (text, requestID) async {
        attempts++;
        if (attempts == 1) throw Exception('the bridge went away');
        return SendReply(
          receipt: _receipt(requestID, SendReceiptState.sendAccepted),
        );
      },
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'one more thing');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    // Nobody can prove what became of the send, so the composer says so,
    // keeps the draft and offers the retry the receipt makes safe.
    expect(find.text('Delivery unknown'), findsOneWidget);
    expect(composer.canRetrySafely, isTrue);
    expect(view.draft, 'one more thing');

    await composer.retry();
    await tester.pumpAndSettle();

    // The retry resolved the send already made rather than making a second
    // one, so both attempts name one request ID.
    expect(ids, ['req-1', 'req-1']);
    expect(_receiptSays('Sent'), findsOneWidget);
    expect(view.draft, isEmpty);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('the mode chip names the permission mode the model reports', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _recording(
      view,
      ids: [],
      permissionMode: 'Act',
      answer: (text, requestID) async => SendReply(
        receipt: _receipt(requestID, SendReceiptState.sendAccepted),
      ),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    expect(find.text('Act'), findsOneWidget);
    expect(find.text('Ask'), findsNothing);

    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a running steer is queued with its receipt on the coordinator', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final steered = <String>[];
    final composer = ComposerModel(
      prompt: (text) async => throw StateError('a running turn is steered'),
      steer: (text) async => throw StateError('the recorded steer is used'),
      cancel: () async {},
      setMode: (mode) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
      running: true,
      host: 'local',
      recordSteer: (text, requestID) async {
        steered.add('$text|$requestID');
        return SendReply(
          queuedID: 'q-1',
          receipt: _receipt(requestID, SendReceiptState.sendAccepted),
        );
      },
      recordsSends: () async => true,
      newRequestID: () => 'req-1',
    );
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.enterText(find.byType(EditableText), 'check the queue first');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Steer'));
    await tester.pumpAndSettle();

    // The steer was recorded against the coordinator session under its own
    // request ID, and the receipt names the host that queued it.
    expect(steered, ['check the queue first|req-1']);
    expect(find.text('Queued on local'), findsOneWidget);

    store.dispose();
  });

  testWidgets('typing works and sending waits while connecting', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final sent = <String>[];
    final held = Completer<StackSnapshot>();
    final connection = StackStore(
      BridgeClient(_NoTransport()),
      's-1',
      fetcher: (_, _) => held.future,
    );
    final composer = _model(
      view,
      running: true,
      steer: (text) async => sent.add(text),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(
        model: composer,
        view: view,
        connection: connection,
      ),
    );

    await tester.enterText(find.byType(EditableText), 'hello');
    await tester.pumpAndSettle();
    expect(view.draft, 'hello');
    expect(find.text('Stop'), findsNothing);

    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(sent, isEmpty);
    expect(view.draft, 'hello');

    held.complete(transcriptFixture());
    await connection.refresh();
    await tester.pumpAndSettle();
    expect(connection.status, StackStatus.ready);
    expect(connection.connecting, isFalse);
    await tester.showKeyboard(find.byType(EditableText));
    await tester.pumpAndSettle();
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(sent, ['hello']);

    connection.dispose();
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('choosing from an empty menu does not send while connecting', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final sent = <String>[];
    final connection = StackStore(
      BridgeClient(_NoTransport()),
      's-1',
      fetcher: (_, _) => Completer<StackSnapshot>().future,
    );
    final composer = ComposerModel(
      prompt: (text) async => sent.add(text),
      steer: (text) async => sent.add(text),
      cancel: () async {},
      setMode: (mode) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
      model: 'qwen3-coder',
      commands: () async => throw StateError('the command list failed'),
      runCommand: (name, args) async => const CommandResult(text: 'unused'),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(
        model: composer,
        view: view,
        connection: connection,
      ),
    );

    await tester.enterText(find.byType(EditableText), '/');
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(sent, isEmpty);
    expect(view.draft, '/');

    connection.dispose();
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('Send is off with nothing to send', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    expect(_sendButton(tester).onTap, isNull);
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('an attachment alone can be sent', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final sent = <PromptRequest>[];
    final composer = _model(
      view,
      promptRequest: (request) async => sent.add(request),
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    expect(_sendButton(tester).onTap, isNull);
    composer.attach('notes.txt', Uint8List.fromList([104, 105]));
    await tester.pump();
    expect(_sendButton(tester).onTap, isNotNull);
    await tester.tap(find.text('Send'));
    await tester.pump();
    expect(sent, hasLength(1));
    // The bridge refuses a prompt whose text is empty: the chips carry a
    // sentence, and the attachment travels beside it.
    expect(sent.single.text, isNotEmpty);
    expect(
      sent.single.text,
      ComposerModel.chipWords(attachments: 1, mentions: 0),
    );
    expect(sent.single.attachments!.single.name, 'notes.txt');
    expect(composer.attachments, isEmpty);
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a steer with only an attachment has nothing to send', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view, running: true);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    composer.attach('notes.txt', Uint8List.fromList([104, 105]));
    await tester.pump();
    // A steer carries text alone, so its chips wait for the next prompt.
    final steer = tester.widget<Btn>(
      find.ancestor(of: find.text('Steer'), matching: find.byType(Btn)),
    );
    expect(steer.onTap, isNull);
    await tester.enterText(find.byType(EditableText), 'also check the cache');
    await tester.pump();
    final ready = tester.widget<Btn>(
      find.ancestor(of: find.text('Steer'), matching: find.byType(Btn)),
    );
    expect(ready.onTap, isNotNull);
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('a reference block alone can be sent', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final sent = <String>[];
    final composer = _model(view, prompt: (text) async => sent.add(text));
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(
        model: composer,
        view: view,
        referenceBlock: () => 'the picked backlog',
      ),
    );
    expect(_sendButton(tester).onTap, isNotNull);
    await tester.tap(find.text('Send'));
    await tester.pump();
    expect(sent.single, contains('the picked backlog'));
    store.dispose();
    view.dispose();
    composer.dispose();
  });

  testWidgets('Send turns on with the first letter', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    final composer = _model(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );
    expect(_sendButton(tester).onTap, isNull);
    await tester.enterText(find.byType(EditableText), 'a');
    await tester.pump();
    expect(_sendButton(tester).onTap, isNotNull);
    await tester.enterText(find.byType(EditableText), '   ');
    await tester.pump();
    expect(_sendButton(tester).onTap, isNull);
    store.dispose();
    view.dispose();
    composer.dispose();
  });
}
