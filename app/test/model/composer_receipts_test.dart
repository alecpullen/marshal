import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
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

  Future<SendReceipt?> lookup(
    SendOperation operation,
    String requestID,
  ) async =>
      looked?.call(operation, requestID) ??
      held['${operation.wire}/$requestID'];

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
      recordPrompt: withReceipts ? recordPrompt : null,
      recordSteer: withReceipts ? recordSteer : null,
      receipt: withReceipts ? lookup : null,
      recordsSends: withReceipts ? recordsSends : null,
      newRequestID: newRequestID ?? () => 'req-${++seq}',
    );
  }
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
}
