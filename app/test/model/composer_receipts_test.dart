import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

/// The routes a recording composer posts, with the request IDs it named.
///
/// It is a fake of the receipt seam rather than of the socket, so a test drives
/// every outcome the bridge can answer — accepted, replayed, refused, unknown,
/// conflicting — with no transport (model/README.md).
class _Ledger {
  _Ledger();

  /// The prompts the bridge was asked to record, as (text, request ID).
  final prompts = <List<String>>[];
  final steers = <List<String>>[];

  /// The receipts the bridge holds, by (operation, request ID).
  final held = <String, SendReceipt>{};

  /// Whether the daemon advertises receipt support.
  bool receipts = true;

  /// Whether the plain routes ran instead.
  final plainPrompts = <String>[];
  final plainSteers = <String>[];

  /// The answer [recordPrompt]/[recordSteer] give. Null takes [held].
  SendReply Function(String text, String requestID)? answer;

  /// The receipt [lookup] gives, or null for "no record of it".
  SendReceipt? Function(SendOperation operation, String requestID)? looked;

  /// Whether the request routes throw instead of answering.
  Object? failure;

  /// Whether the daemon advertises receipts, as the client probes it.
  Future<bool> recordsSends() async => receipts;

  Future<SendReply> recordPrompt(String text, String requestID) async {
    prompts.add([text, requestID]);
    if (failure != null) throw failure!;
    if (answer != null) return answer!(text, requestID);
    return SendReply(
      receipt: _receipt(SendOperation.sendOperationPrompt, requestID),
    );
  }

  Future<SendReply> recordSteer(String text, String requestID) async {
    steers.add([text, requestID]);
    if (failure != null) throw failure!;
    if (answer != null) return answer!(text, requestID);
    return SendReply(
      receipt: _receipt(SendOperation.sendOperationSteer, requestID),
    );
  }

  Future<SendReceipt?> lookup(SendOperation operation, String requestID) async {
    lookups++;
    return looked?.call(operation, requestID) ??
        held['${operation.wire}/$requestID'];
  }

  /// The whole prompts the bridge was asked to record, as (request, ID).
  final recordedRequests = <(PromptRequest, String)>[];

  /// The whole prompts sent through the plain route.
  final sentRequests = <PromptRequest>[];

  Future<void> promptRequest(PromptRequest request) async {
    sentRequests.add(request);
    // The older daemon's plain route answers this one, so its text is what a
    // test watching the plain log sees.
    plainPrompts.add(request.text);
  }

  Future<SendReply> recordPromptRequest(
    PromptRequest request,
    String requestID,
  ) async {
    recordedRequests.add((request, requestID));
    // The same log a text-only record fills, so a test that only watches what
    // the bridge was asked to record sees either route.
    prompts.add([request.text, requestID]);
    if (failure != null) throw failure!;
    if (answer != null) return answer!(request.text, requestID);
    return SendReply(
      receipt: _receipt(SendOperation.sendOperationPrompt, requestID),
    );
  }

  /// How many times the bridge was asked what became of a send.
  int lookups = 0;

  /// A receipt for one send, as the given state.
  SendReceipt receipt(
    SendOperation operation,
    String requestID,
    SendReceiptState state, {
    String? reason,
  }) => SendReceipt(
    sessionID: 's-1',
    operation: operation,
    requestID: requestID,
    fingerprint: 'fp',
    state: state,
    reason: reason,
  );

  SendReceipt _receipt(SendOperation operation, String requestID) =>
      held['${operation.wire}/$requestID'] ??
      receipt(operation, requestID, SendReceiptState.sendAccepted);

  ComposerModel model(
    ThreadViewState view, {
    bool running = false,
    bool withReceipts = true,
    String Function()? newRequestID,
    String host = '',
    Iterable<String> Function()? files,
    List<CommandInfo> commands = const [],
  }) {
    var seq = 0;
    return ComposerModel(
      prompt: (text) async => plainPrompts.add(text),
      steer: (text) async => plainSteers.add(text),
      cancel: () async {},
      setMode: (mode) async {},
      access: () async =>
          AccessState(mode: 'act', auto: false, system: false, revision: 1),
      view: view,
      running: running,
      host: host,
      commands: () async => CommandList(commands: commands),
      promptRequest: promptRequest,
      recordPrompt: withReceipts ? recordPrompt : null,
      recordPromptRequest: withReceipts ? recordPromptRequest : null,
      recordSteer: withReceipts ? recordSteer : null,
      receipt: withReceipts ? lookup : null,
      recordsSends: withReceipts ? recordsSends : null,
      newRequestID: newRequestID ?? () => 'req-${++seq}',
      files: files,
    );
  }
}

/// A daemon that holds one session's send and answers nothing else: the routes
/// [ComposerModel.forSession] needs to build a production composer, with the
/// held answer a drain gives (`web/bridge/intake.go`).
///
/// It stands in for the socket because the composition root's part in a
/// receipt is the host it hands the composer, and only the real factory
/// carries that host through.
class _HeldBridge implements Transport {
  @override
  Future<Response> send(Request request) async {
    switch ('${request.method} ${request.path}') {
      case 'GET /api/daemon':
        return Response(
          status: 200,
          body: jsonEncode({
            'version': 'dev',
            'profile': 'default',
            'pid': 1,
            'startedAt': 0,
            'socket': '/tmp/strix.sock',
            'capabilities': const [sendReceiptCapability],
            'projects': const [],
            'pinned': const [],
            'children': const [],
            'hosts': const [],
          }),
        );
      case 'GET /api/operator/state':
        return Response(
          status: 200,
          body: jsonEncode({
            'daemon': 'strix',
            'drafts': const [],
            'dismissals': const [],
            'destinations': const [],
          }),
        );
      case 'POST /api/sessions/s-1/prompt':
        return Response(
          status: 200,
          body: jsonEncode({
            'status': 'held',
            'pendingId': 'hold-1',
            'drainId': 'drain-9',
          }),
        );
    }
    return const Response(status: 404, body: '{}');
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A daemon whose forward died, or whose alias now reaches another daemon: the
/// send route answers a bare failure, with no receipt and no code saying what
/// became of the payload.
///
/// It is a [Transport] because "there is no code" is the whole case, and only
/// the real client's answer shape can show whether the composer read it as an
/// acceptance.
class _GatewayBridge implements Transport {
  _GatewayBridge(this.status);

  /// The status the send route answers with.
  final int status;

  @override
  Future<Response> send(Request request) async {
    switch ('${request.method} ${request.path}') {
      case 'GET /api/daemon':
        return Response(
          status: 200,
          body: jsonEncode({
            'version': 'dev',
            'profile': 'default',
            'pid': 1,
            'startedAt': 0,
            'socket': '/tmp/strix.sock',
            'capabilities': const [sendReceiptCapability],
            'projects': const [],
            'pinned': const [],
            'children': const [],
            'hosts': const [],
          }),
        );
      case 'GET /api/operator/state':
        return Response(
          status: 200,
          body: jsonEncode({
            'daemon': 'strix',
            'drafts': const [],
            'dismissals': const [],
            'destinations': const [],
          }),
        );
      case 'POST /api/sessions/s-1/prompt':
        // What a stopped forward or a repointed alias says: prose, no code.
        return Response(
          status: status,
          body: jsonEncode({'error': 'upstream connect error'}),
        );
    }
    return const Response(status: 404, body: '{}');
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

void main() {
  late ThreadViewState view;
  late _Ledger ledger;

  setUp(() {
    view = ThreadViewState();
    ledger = _Ledger();
  });

  tearDown(() => view.dispose());

  test('an accepted prompt clears the draft and reports acceptance', () async {
    final model = ledger.model(view);
    view.draft = 'fix the login bug';

    await model.send('fix the login bug');

    expect(ledger.prompts, hasLength(1));
    expect(ledger.prompts.single[0], 'fix the login bug');
    expect(view.draft, isEmpty, reason: 'the bridge holds it now');
    expect(view.pendingSend?.standing, SendStanding.accepted);
    expect(model.running, isTrue);
    model.dispose();
  });

  test('the request ID is kept with the draft before the attempt', () async {
    // The route itself is where the ID must already exist: the record has to
    // survive an answer that never arrives.
    String? seenInRoute;
    final model = ComposerModel(
      prompt: (text) async {},
      steer: (text) async {},
      cancel: () async {},
      setMode: (mode) async {},
      access: () async =>
          AccessState(mode: 'act', auto: false, system: false, revision: 1),
      view: view,
      recordPrompt: (text, requestID) async {
        seenInRoute = view.pendingSend?.requestID;
        return SendReply(
          receipt: ledger.receipt(
            SendOperation.sendOperationPrompt,
            requestID,
            SendReceiptState.sendAccepted,
          ),
        );
      },
      recordSteer: (text, requestID) async =>
          throw StateError('a steer was posted on an idle session'),
      recordsSends: () async => true,
      newRequestID: () => 'req-before',
    );
    await model.send('hello');

    expect(seenInRoute, 'req-before');
    expect(view.pendingSend?.requestID, 'req-before');
    model.dispose();
  });

  test('a replay reads differently from a first acceptance', () async {
    final model = ledger.model(view);
    ledger.answer = (text, requestID) => SendReply(
      replayed: true,
      receipt: ledger.receipt(
        SendOperation.sendOperationPrompt,
        requestID,
        SendReceiptState.sendCompleted,
      ),
    );

    await model.send('run the tests');

    expect(view.pendingSend?.standing, SendStanding.replayed);
    expect(
      SendStanding.replayed.words,
      isNot(SendStanding.accepted.words),
      reason: 'acceptance and replay must be visually distinct',
    );
    model.dispose();
  });

  test('an unproved outcome keeps the draft and says so', () async {
    final model = ledger.model(view);
    ledger.answer = (text, requestID) => SendReply(
      code: sendCodeOutcomeUnknown,
      message: 'the bridge cannot prove what became of this send',
      receipt: ledger.receipt(
        SendOperation.sendOperationPrompt,
        requestID,
        SendReceiptState.sendUnknown,
        reason: 'the bridge restarted while this send was in flight',
      ),
    );
    view.draft = 'fix it';

    await model.send('fix it');

    expect(view.draft, 'fix it', reason: 'the draft is still the operator’s');
    expect(view.pendingSend?.standing, SendStanding.unknown);
    expect(model.failure, isNotNull);
    expect(
      SendStanding.unknown.words,
      isNot(SendStanding.accepted.words),
      reason: 'an unproved send must not read as delivered',
    );
    model.dispose();
  });

  test('a lost answer keeps the ID so a retry resolves it', () async {
    final model = ledger.model(view);
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'fix it';

    await model.send('fix it');

    expect(view.draft, 'fix it');
    expect(view.pendingSend?.requestID, 'req-1');
    expect(view.pendingSend?.standing, SendStanding.unknown);
    expect(model.canRetrySafely, isTrue);

    // The retry reuses the ID: the bridge resolves the send already made.
    ledger.failure = null;
    ledger.answer = (text, requestID) => SendReply(
      replayed: true,
      receipt: ledger.receipt(
        SendOperation.sendOperationPrompt,
        requestID,
        SendReceiptState.sendCompleted,
      ),
    );
    await model.retry();

    expect(ledger.prompts.map((p) => p[1]), ['req-1', 'req-1']);
    expect(view.pendingSend?.standing, SendStanding.replayed);
    expect(view.draft, isEmpty);
    model.dispose();
  });

  test('a retry posts the whole request the ID was admitted with', () async {
    final model = ledger.model(view, files: () => const ['lib/main.dart']);
    model.attach(
      'notes.txt',
      Uint8List.fromList(utf8.encode('cold starts only')),
    );
    view.draft = 'tidy @';
    model.draftChanged('tidy @');
    await model.chooseSuggestion(0);
    expect(model.mentions, ['lib/main.dart']);

    // The first attempt loses its answer, so the send stays pending with the
    // payload it named.
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'tidy this';
    await model.send('tidy this');
    expect(view.pendingSend?.standing, SendStanding.unknown);
    expect(model.attachments, hasLength(1));

    ledger.failure = null;
    await model.retry();

    // The retry posts the same payload, not the text alone: a retry that
    // dropped the mention and the attachment would start a turn without them
    // and then clear their chips as though they had been sent.
    final (request, _) = ledger.recordedRequests.last;
    expect(request.text, 'tidy this');
    expect(
      [for (final link in request.links ?? const []) link.path],
      ['lib/main.dart'],
    );
    expect(request.attachments!.single.name, 'notes.txt');
    expect(model.mentions, isEmpty);
    expect(model.attachments, isEmpty);
    model.dispose();
  });

  test('a retried prompt command clears the line it was asked with', () async {
    final model = ledger.model(
      view,
      commands: const [
        CommandInfo(
          name: 'review',
          description: 'Review',
          kind: 'prompt',
          promptBody: 'Review the working diff against main.',
        ),
      ],
    );
    view.draft = '/review main';

    // The first attempt loses its answer, so the send stays pending.
    ledger.failure = BridgeFailure(502, 'connection lost');
    await model.send('/review main');
    expect(view.pendingSend?.standing, SendStanding.unknown);

    ledger.failure = null;
    await model.retry();

    // The body is what was sent; the slash line is what the field showed, and
    // it is the line the retry's answer clears.
    expect(
      ledger.recordedRequests.last.$1.text,
      'Review the working diff against main.\n\nmain',
    );
    expect(view.draft, isEmpty);
    model.dispose();
  });

  test('a conflicting second send keeps the draft', () async {
    final model = ledger.model(view);
    ledger.answer = (text, requestID) => SendReply(
      code: sendCodeRequestConflict,
      message: 'this request id was already admitted with different text',
    );
    view.draft = 'a different text';

    await model.send('a different text');

    expect(view.draft, 'a different text');
    expect(view.pendingSend?.standing, SendStanding.conflict);
    expect(SendStanding.conflict.words, isNot(SendStanding.accepted.words));
    model.dispose();
  });

  test('a refused send keeps the draft and says why', () async {
    final model = ledger.model(view);
    ledger.answer = (text, requestID) => SendReply(
      code: sendCodeRefused,
      message: 'the agent had no turn to steer',
      receipt: ledger.receipt(
        SendOperation.sendOperationPrompt,
        requestID,
        SendReceiptState.sendRefused,
        reason: 'the agent had no turn to steer',
      ),
    );
    view.draft = 'actually, use the store';

    await model.send('actually, use the store');

    expect(view.draft, 'actually, use the store');
    expect(view.pendingSend?.standing, SendStanding.refused);
    expect(model.failure, contains('no turn to steer'));
    model.dispose();
  });

  test('a steer is recorded under its own operation', () async {
    final model = ledger.model(view, running: true);

    await model.send('focus on tests');

    expect(ledger.prompts, isEmpty);
    expect(ledger.steers.single[0], 'focus on tests');
    expect(
      ledger.steers.single[1],
      'req-1',
      reason: 'a steer is recorded like any other send',
    );
    model.dispose();
  });

  test('an older daemon sends the way it always did', () async {
    final model = ledger.model(view, withReceipts: true);
    ledger.receipts = false;
    view.draft = 'hello';

    await model.send('hello');

    expect(ledger.prompts, isEmpty, reason: 'no request ID was recorded');
    expect(ledger.plainPrompts, ['hello']);
    expect(view.draft, isEmpty);
    expect(
      model.canRetrySafely,
      isFalse,
      reason: 'a daemon that keeps no receipts cannot promise a safe retry',
    );
    model.dispose();
  });

  test('reconcile settles a send whose answer was lost', () async {
    final model = ledger.model(view);
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'run the tests';
    await model.send('run the tests');
    expect(view.pendingSend?.standing, SendStanding.unknown);

    // The reconnect finds the bridge had admitted it after all.
    ledger.looked = (operation, requestID) =>
        ledger.receipt(operation, requestID, SendReceiptState.sendCompleted);
    await model.reconcile();

    expect(view.pendingSend?.standing, SendStanding.accepted);
    expect(view.draft, isEmpty, reason: 'the bridge had already run it');
    expect(model.running, isTrue);
    model.dispose();
  });

  test('reconcile keeps the draft when the bridge cannot prove it', () async {
    final model = ledger.model(view);
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'run the tests';
    await model.send('run the tests');

    ledger.looked = (operation, requestID) => ledger.receipt(
      operation,
      requestID,
      SendReceiptState.sendUnknown,
      reason: 'restarted mid-flight',
    );
    await model.reconcile();

    expect(view.draft, 'run the tests');
    expect(view.pendingSend?.standing, SendStanding.unknown);
    model.dispose();
  });

  test('reconcile reports a send the bridge never admitted', () async {
    final model = ledger.model(view);
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'run the tests';
    await model.send('run the tests');

    ledger.looked = (operation, requestID) => null;
    await model.reconcile();

    expect(view.pendingSend?.standing, SendStanding.refused);
    expect(view.draft, 'run the tests', reason: 'the operator may send it');
    model.dispose();
  });

  test('a draft and its pending send belong to the thread', () async {
    final first = ledger.model(view);
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'half a thought';
    await first.send('half a thought');
    first.dispose();

    // A reconnect builds a new composer over the same thread's state, and asks
    // the bridge what became of the send it finds there.
    final second = ledger.model(view);
    await pumpEventQueue();
    expect(view.pendingSend?.requestID, 'req-1');
    expect(second.canRetrySafely, isTrue);
    second.dispose();
  });

  test('every standing reads as its own words', () {
    final words = SendStanding.values.map((s) => s.words).toSet();
    expect(
      words,
      hasLength(SendStanding.values.length),
      reason: 'no two standings may read alike to the operator',
    );
  });

  // ---- A daemon that is updating (durable restart, plan 6 task 3) --------

  test('a draft a drain refused is kept, and is still editable', () async {
    final model = ledger.model(view, host: 'strix');
    ledger.answer = (text, requestID) =>
        const SendReply(code: sendCodeDraining, drainID: 'drain-9');
    view.draft = 'fix the login bug';

    await model.send('fix the login bug');

    expect(model.draftReceipt?.kept, isTrue);
    expect(model.draftReceipt?.words, 'Draft kept on this device');
    expect(model.draftReceipt?.host, 'strix');
    expect(model.draftReceipt?.drainID, 'drain-9');
    expect(
      view.draft,
      'fix the login bug',
      reason: 'nothing was started, so nothing was acknowledged',
    );
    expect(view.pendingSend?.standing, SendStanding.refused);
    // The text is the operator's: an edit stays, and the next send carries it.
    view.draft = 'fix the login bug and the tests';
    expect(view.draft, 'fix the login bug and the tests');
    model.dispose();
  });

  test(
    'only a persisted submission reads as queued, and its ID once',
    () async {
      final model = ledger.model(view, host: 'strix');
      ledger.answer = (text, requestID) =>
          const SendReply(queuedID: 'hold-1', drainID: 'drain-9');
      view.draft = 'run the tests';

      await model.send('run the tests');

      final receipt = model.draftReceipt!;
      expect(receipt.queued, isTrue);
      expect(receipt.words, 'Queued on strix');
      expect(receipt.queuedID, 'hold-1');
      expect(
        view.pendingSend,
        isNull,
        reason: 'the daemon holds it; nothing is outstanding here',
      );
      expect(view.draft, isEmpty, reason: 'the daemon recorded that text');
      expect(
        'hold-1'.allMatches('${receipt.words} $receipt').length,
        1,
        reason: 'the record is named once, not by two lines',
      );
      model.dispose();
    },
  );

  test('a lost answer is read before the text is sent again', () async {
    final model = ledger.model(view, host: 'strix');
    ledger.failure = BridgeFailure(502, 'connection lost');
    view.draft = 'run the tests';
    await model.send('run the tests');
    expect(
      model.draftReceipt,
      isNull,
      reason: 'an answer nobody received proves nothing was queued',
    );
    // The daemon recorded it and the answer was lost: the read finds it, so
    // the retry sends nothing.
    ledger.failure = null;
    ledger.looked = (operation, requestID) =>
        ledger.receipt(operation, requestID, SendReceiptState.sendCompleted);

    await model.retry();

    expect(ledger.lookups, greaterThan(0), reason: 'a read happens first');
    expect(ledger.prompts, hasLength(1), reason: 'it was not sent twice');
    expect(view.pendingSend?.standing, SendStanding.accepted);
    model.dispose();
  });

  test('a receipt belongs to the host that recorded it', () async {
    final strix = ledger.model(view, host: 'strix');
    ledger.answer = (text, requestID) =>
        const SendReply(queuedID: 'hold-1', drainID: 'drain-9');
    view.draft = 'run the tests';
    await strix.send('run the tests');

    // Another host's composer, over that host's own thread, inherits neither
    // the draft nor the receipt.
    final boxView = ThreadViewState();
    final box = ledger.model(boxView, host: 'box');
    expect(box.draftReceipt, isNull);
    expect(boxView.draft, isEmpty);
    expect(strix.draftReceipt?.words, 'Queued on strix');
    expect(
      ledger.lookups,
      0,
      reason: 'a composer that saw no send asks nothing of the bridge',
    );
    box.dispose();
    boxView.dispose();
    strix.dispose();
  });

  test('a permitted steer still works while the daemon is updating', () async {
    final model = ledger.model(view, running: true, host: 'strix');

    await model.send('use the existing store');

    expect(ledger.steers, hasLength(1), reason: 'a steer is not a new start');
    expect(
      model.draftReceipt,
      isNull,
      reason: 'nothing was deferred: steering joins work already admitted',
    );
    expect(model.readOnly, isFalse);
    model.dispose();
  });

  test('a drain refusal does not close the composer', () async {
    final model = ledger.model(view, host: 'strix');
    ledger.answer = (text, requestID) =>
        const SendReply(code: sendCodeDraining, drainID: 'drain-9');
    await model.send('fix it');
    expect(model.readOnly, isFalse);

    // A reply is answered on its usual route: a drain defers starts, not the
    // answers to requests already waiting.
    ledger.answer = null;
    await model.send('approved');
    expect(ledger.prompts, hasLength(2));
    model.dispose();
  });

  test('an accepted send keeps the words typed while it was in flight', () async {
    final model = ledger.model(view, host: 'strix');
    view.draft = 'fix the login bug';
    // The person keeps typing while the request is out: the daemon acknowledged
    // the earlier revision, not this one.
    ledger.answer = (text, requestID) {
      view.draft = 'fix the login bug and the tests';
      return SendReply(
        receipt: ledger.receipt(
          SendOperation.sendOperationPrompt,
          requestID,
          SendReceiptState.sendAccepted,
        ),
      );
    };

    await model.send('fix the login bug');

    expect(view.draft, 'fix the login bug and the tests');
    expect(view.pendingSend?.standing, SendStanding.accepted);
    model.dispose();
  });

  test('a new send supersedes the receipt the last one left', () async {
    final model = ledger.model(view, host: 'strix');
    ledger.answer = (text, requestID) =>
        const SendReply(queuedID: 'hold-1', drainID: 'drain-9');
    await model.send('first');
    expect(model.draftReceipt?.queued, isTrue);

    // The next send never reaches the bridge: the queued receipt described the
    // earlier draft, and must not stand in for an answer this one never got.
    ledger.answer = null;
    ledger.failure = BridgeFailure(502, 'connection lost');
    await model.send('second');

    expect(
      model.draftReceipt,
      isNull,
      reason: 'the stale "Queued on …" outlived the draft it described',
    );
    expect(model.canRetrySafely, isTrue);
    model.dispose();
  });

  test('a refusal code this build does not know keeps the draft', () async {
    // A daemon may refuse a send with a code a later Studio introduces. The
    // send was not accepted — nothing says it was — so the text stays and the
    // outcome is unproved rather than "delivered".
    final model = ledger.model(view);
    ledger.answer = (text, requestID) => const SendReply(
      code: 'send_deferred_for_a_reason_this_build_cannot_read',
      message: 'the send was not taken',
    );
    view.draft = 'fix the login bug';

    await model.send('fix the login bug');

    expect(view.draft, 'fix the login bug');
    expect(view.pendingSend?.standing, SendStanding.unknown);
    expect(
      view.pendingSend?.standing,
      isNot(SendStanding.accepted),
      reason: 'an answer nobody understood is not a delivery',
    );
    model.dispose();
  });

  test('an HTTP failure with no code is never an acceptance', () async {
    // The client, not a fake of the receipt seam: a 502 from a forward that
    // died and a 404 from an alias repointed at another daemon are answers
    // with no code at all, and neither acknowledged the send.
    for (final status in [502, 503, 404]) {
      final draftView = ThreadViewState();
      addTearDown(draftView.dispose);
      final model = ComposerModel.forSession(
        BridgeClient(_GatewayBridge(status)),
        's-1',
        view: draftView,
        host: 'strix',
      );
      addTearDown(model.dispose);
      draftView.draft = 'run the tests';

      await model.send('run the tests');

      expect(
        draftView.draft,
        'run the tests',
        reason: 'HTTP $status acknowledged nothing',
      );
      expect(
        draftView.pendingSend?.standing,
        SendStanding.unknown,
        reason: 'HTTP $status is a failure this build cannot read',
      );
      expect(model.running, isFalse, reason: 'no turn was started');
    }
  });

  test('a session composer names the host it was built for, and links there', () async {
    // The composition root builds a thread's composer for the host that owns
    // the thread (main.dart, `composerFor`). Built without it the receipt drew
    // "Queued" with no machine named and nowhere to open.
    final model = ComposerModel.forSession(
      BridgeClient(_HeldBridge()),
      's-1',
      view: view,
      host: 'strix',
    );
    view.draft = 'run the tests';

    await model.send('run the tests');

    final receipt = model.draftReceipt!;
    expect(receipt.words, 'Queued on strix');
    expect(
      receipt.place,
      const Place(PlaceKind.settings, host: 'strix', section: 'hosts'),
      reason: 'the receipt opens that host’s own update, never another’s',
    );
    model.dispose();
  });
}
