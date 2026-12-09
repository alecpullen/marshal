// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;
import 'thread_view_state.dart';

/// One thread's composer: whether a turn is running, whether the session can
/// only be read, and the routes a send, a stop and a mode change post.
///
/// The routes are functions rather than a client so a test drives every
/// outcome — accepted, refused, read-only — with no socket (model/README.md).
/// The draft belongs to the thread, in [ThreadViewState], so it survives a
/// reconnect and a screen that rebuilds.
///
/// When the daemon records ordinary sends (the receipt routes are supplied and
/// it advertises them), a send carries a request ID the bridge admits under,
/// and its outcome is the bridge's receipt rather than a guess. The ID is kept
/// with the draft *before* the first attempt, so a reconnect can ask what
/// became of the send instead of inviting a second one (remote Studio F12).
class ComposerModel extends ChangeNotifier {
  ComposerModel({
    required Future<void> Function(String text) prompt,
    required Future<void> Function(String text) steer,
    required Future<void> Function() cancel,
    required Future<void> Function(String mode) setMode,
    required Future<AccessState> Function() access,
    required this.view,
    bool running = false,
    bool readOnly = false,
    String? readOnlyReason,
    String permissionMode = 'Ask',
    String? model,
    Future<SendReply> Function(String text, String requestID)? recordPrompt,
    Future<SendReply> Function(String text, String requestID)? recordSteer,
    Future<SendReceipt?> Function(SendOperation operation, String requestID)?
    receipt,
    Future<bool> Function()? recordsSends,
    String Function()? newRequestID,
  }) : _prompt = prompt,
       _steer = steer,
       _cancel = cancel,
       _setMode = setMode,
       _access = access,
       _recordPrompt = recordPrompt,
       _recordSteer = recordSteer,
       _receipt = receipt,
       _recordsSends = recordsSends,
       _newRequestID = newRequestID ?? _mintRequestID,
       _running = running,
       _readOnly = readOnly,
       _readOnlyReason = readOnlyReason,
       _permissionMode = permissionMode,
       _model = model {
    // A composer opened over a thread that still has a send outstanding is
    // what a reconnect builds, and it owes that send a reconciliation: this is
    // where "reconcile on reconnect" actually happens.
    if (_recordsSends != null || _receipt != null) _prime();
  }

  /// The composer that drives one session's own routes.
  ///
  /// A daemon that keeps receipts answers a send with its receipt, and the
  /// composer records the request ID with the draft as it posts it. A daemon
  /// older than receipts advertises none, and the composer then sends exactly
  /// as it did before: one ID-less send, and a retry that is a new send.
  factory ComposerModel.forSession(
    BridgeClient client,
    String sessionId, {
    required ThreadViewState view,
    bool running = false,
  }) {
    // The thread's draft is kept on the daemon too, so the same reply can be
    // finished on another device (remote Studio plan 3 task 2). A daemon
    // without the store answers nothing and the text stays local; the read is
    // started here, unawaited, so opening a thread is never blocked by it.
    unawaited(
      view.shareDraft(
        SharedDraftRoutes.forThread(
          client,
          workKind: 'session',
          workID: sessionId,
        ),
      ),
    );
    return ComposerModel(
      prompt: (text) => client.prompt(sessionId, PromptRequest(text: text)),
      steer: (text) => client.steer(sessionId, SteerRequest(text: text)),
      cancel: () => client.cancel(sessionId),
      setMode: (mode) => client.setMode(sessionId, ModeRequest(mode: mode)),
      access: () => client.access(sessionId),
      recordPrompt: (text, requestID) => client.recordPrompt(
        sessionId,
        PromptRequest(text: text, requestID: requestID),
      ),
      recordSteer: (text, requestID) => client.recordSteer(
        sessionId,
        SteerRequest(text: text, requestID: requestID),
      ),
      receipt: (operation, requestID) =>
          client.sendReceipt(sessionId, operation, requestID),
      recordsSends: client.recordsSends,
      view: view,
      running: running,
    );
  }

  /// The thread whose draft this composer keeps.
  final ThreadViewState view;

  final Future<void> Function(String text) _prompt;
  final Future<void> Function(String text) _steer;
  final Future<void> Function() _cancel;
  final Future<void> Function(String mode) _setMode;
  final Future<AccessState> Function() _access;

  /// The routes that record a send under a request ID, or null on a bridge
  /// built without receipts. They are separate from [_prompt] and [_steer] so
  /// the plain pair keeps working exactly as it did.
  final Future<SendReply> Function(String text, String requestID)?
  _recordPrompt;
  final Future<SendReply> Function(String text, String requestID)? _recordSteer;

  /// The lookup a reconnect reconciles a pending send with.
  final Future<SendReceipt?> Function(
    SendOperation operation,
    String requestID,
  )?
  _receipt;

  /// Whether the daemon advertises receipt support, asked once. Null while it
  /// has not been asked; a false answer keeps a retry from being offered as
  /// safe, because on such a bridge it is not.
  final Future<bool> Function()? _recordsSends;

  /// Mints the request ID a send is admitted under.
  final String Function() _newRequestID;

  bool _running;
  bool _cancellationRequested = false;
  bool _readOnly;
  String? _readOnlyReason;
  String _permissionMode;
  String? _model;
  String? _failure;
  bool? _receiptsAvailable;

  static final _random = Random();
  static int _requestSeq = 0;

  /// A request ID that is unique to this send on this device, without asking
  /// the bridge for one: the whole point is that the ID exists before the
  /// first attempt does, so the record survives an answer that never arrives.
  static String _mintRequestID() {
    _requestSeq++;
    final stamp = DateTime.now().microsecondsSinceEpoch;
    final noise = _random.nextInt(1 << 32).toRadixString(16).padLeft(8, '0');
    return 'send-$stamp-$_requestSeq-$noise';
  }

  /// Whether a turn is running: a send steers, and Stop is offered.
  bool get running => _running;

  /// Whether a stop has been asked for and the session has not yet reported
  /// that the turn ended.
  ///
  /// Cancelling is a request, so Steer and Stop stay offered and the composer
  /// says it is waiting. Only [setRunning] with the session's own report
  /// confirms the stop.
  bool get cancellationRequested => _cancellationRequested;

  /// Whether the session can only be read. The composer is then one line
  /// saying why (spec decision 12).
  bool get readOnly => _readOnly;

  /// Why the session is read-only, in words.
  String? get readOnlyReason => _readOnlyReason;

  /// The permission mode chip's label.
  String get permissionMode => _permissionMode;

  /// The model chip's label, or null for no chip.
  String? get model => _model;

  /// Why the last send failed, in the bridge's words.
  String? get failure => _failure;

  /// Takes the running flag from what the session reports, so a screen that
  /// reopens a live thread offers Steer and Stop.
  ///
  /// This is the only confirmation of a stop: taking the session's report
  /// clears any cancellation the composer asked for.
  void setRunning(bool running) {
    // A report that the turn is still running does not confirm a stop: only
    // the session saying it ended clears the request. An unchanged false
    // report may still be that confirmation, so it is not short-circuited.
    if (_running == running && (running || !_cancellationRequested)) return;
    _running = running;
    if (!running) _cancellationRequested = false;
    notifyListeners();
  }

  /// Sends the draft: a steer while a turn runs, a prompt otherwise.
  ///
  /// A prompt starts a turn, so the composer becomes a controller of it; the
  /// draft is cleared only once the bridge accepted it.
  ///
  /// When this daemon records sends, the draft's request ID is kept with the
  /// draft *before* the attempt and the answer is the bridge's receipt: an
  /// accepted send clears the draft, a send the bridge cannot prove keeps it,
  /// and a send refused as a conflict keeps it too. When it does not, the
  /// plain routes run exactly as they did before receipts existed.
  Future<void> send(String text) async {
    final message = text.trim();
    if (message.isEmpty || _readOnly) return;
    _failure = null;
    if (await _records()) {
      await _sendRecorded(message);
      return;
    }
    try {
      if (_running) {
        await _steer(message);
      } else {
        await _prompt(message);
        _running = true;
        // A new turn is not the cancelled one: no request is pending on it.
        _cancellationRequested = false;
      }
      _clearDraft();
    } catch (error) {
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// Clears the draft once the bridge holds the send.
  ///
  /// The daemon's copy is cleared too, and only at the revision this device
  /// actually read: a draft another device typed since is newer than the send,
  /// so it becomes this thread's text instead of being deleted. A send made
  /// while the draft was never shared clears nothing.
  void _clearDraft() {
    view.draft = '';
    unawaited(view.clearSharedDraft());
  }

  /// Sends the draft under a request ID the bridge admits it under.
  ///
  /// The ID is minted and kept with the draft before the first attempt, which
  /// is what makes the record survive an answer that never arrives: a retry
  /// reuses the ID, so it resolves the send already made instead of making a
  /// second one.
  Future<void> _sendRecorded(String message) async {
    final steer = _running;
    final record = steer ? _recordSteer : _recordPrompt;
    if (record == null) {
      // A composer given receipt lookups but no record routes — a partial
      // wiring no screen builds — sends the plain way rather than failing.
      _failure = 'this thread cannot record a send';
      notifyListeners();
      return;
    }
    final pending = PendingSend(
      requestID: _newRequestID(),
      text: message,
      steer: steer,
    );
    view.pendingSend = pending;
    notifyListeners();
    try {
      final reply = await record(message, pending.requestID);
      _takeReply(pending, reply);
    } catch (error) {
      // The answer never arrived. Whether the bridge admitted the send is
      // exactly what cannot be told from here, so the ID stays with the draft
      // for a retry or a reconcile to resolve.
      _failure = _words(error);
      view.pendingSend = pending.withStanding(SendStanding.unknown);
    }
    notifyListeners();
  }

  /// Records what the bridge's answer to one send means for the draft.
  void _takeReply(PendingSend pending, SendReply reply) {
    final receipt = reply.receipt;
    switch (reply.code) {
      case sendCodeRequestConflict:
        // The ID already names other text. The draft is the operator's, so it
        // stays; the next send mints a new ID.
        view.pendingSend = pending.withStanding(SendStanding.conflict);
        _failure = reply.message;
        return;
      case sendCodeTurnInFlight:
        // Nothing was recorded against the ID — the turn was someone else's —
        // so the ID is free and the draft may be sent again under it.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = reply.message;
        return;
      case sendCodeRefused:
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = receipt?.reason?.isNotEmpty == true
            ? receipt!.reason
            : reply.message;
        return;
      case sendCodeOutcomeUnknown:
        view.pendingSend = pending.withStanding(SendStanding.unknown);
        _failure = receipt?.reason?.isNotEmpty == true
            ? receipt!.reason
            : reply.message;
        return;
    }
    // Accepted: the bridge holds the send, and the draft is now its text.
    view.pendingSend = pending.withStanding(
      reply.replayed ? SendStanding.replayed : SendStanding.accepted,
    );
    view.draft = '';
    if (!pending.steer) {
      _running = true;
      _cancellationRequested = false;
    }
  }

  /// Retries the pending send under the ID it was admitted with.
  ///
  /// It is offered only where the bridge records receipts, because that is
  /// what makes a retry safe: a bridge that keeps none cannot tell a retry
  /// from a second send, so an operator there must decide for themselves.
  bool get canRetrySafely =>
      _receiptsAvailable == true && view.pendingSend != null;

  /// Retries the pending send, resolving it under its own request ID.
  Future<void> retry() async {
    final pending = view.pendingSend;
    if (pending == null || _readOnly) return;
    final record = pending.steer ? _recordSteer : _recordPrompt;
    if (record == null) return;
    _failure = null;
    view.pendingSend = pending.withStanding(SendStanding.sending);
    notifyListeners();
    try {
      final reply = await record(pending.text, pending.requestID);
      _takeReply(pending, reply);
    } catch (error) {
      _failure = _words(error);
      view.pendingSend = pending.withStanding(SendStanding.unknown);
    }
    notifyListeners();
  }

  /// Reconciles a pending send with what the bridge holds, which is what a
  /// reconnect does: the answer may have been lost while the send itself was
  /// admitted, and asking is the only way to tell.
  ///
  /// A bridge that keeps no receipts, or a send that never reached admission,
  /// answers nothing, and the send stays pending — the draft is still the
  /// operator's to send again.
  Future<void> reconcile() async {
    final pending = view.pendingSend;
    final lookup = _receipt;
    if (pending == null || lookup == null || !await _records()) return;
    try {
      final receipt = await lookup(
        pending.steer
            ? SendOperation.sendOperationSteer
            : SendOperation.sendOperationPrompt,
        pending.requestID,
      );
      if (_disposed) return;
      if (receipt == null) {
        // No record of it: the bridge never admitted this send, so it cannot
        // have run. The draft is safe to send again.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        return;
      }
      view.pendingSend = pending.withStanding(_standingOf(receipt));
      switch (receipt.state) {
        case SendReceiptState.sendAccepted:
        case SendReceiptState.sendCompleted:
        case SendReceiptState.sendDispatched:
          // Admitted, so the bridge owns the text now.
          if (view.draft == pending.text) view.draft = '';
          if (!pending.steer) _running = true;
        case SendReceiptState.sendRefused:
          _failure = receipt.reason;
        case SendReceiptState.sendUnknown:
        case SendReceiptState.unknown:
          _failure = receipt.reason;
      }
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// The composer's standing for one of the bridge's receipt states.
  static SendStanding _standingOf(SendReceipt receipt) {
    switch (receipt.state) {
      case SendReceiptState.sendAccepted:
      case SendReceiptState.sendDispatched:
      case SendReceiptState.sendCompleted:
        return SendStanding.accepted;
      case SendReceiptState.sendRefused:
        return SendStanding.refused;
      case SendReceiptState.sendUnknown:
      case SendReceiptState.unknown:
        return SendStanding.unknown;
    }
  }

  /// Settles what a freshly built composer owes its thread: the capability
  /// answer, and the reconciliation of a send the previous connection left
  /// outstanding.
  ///
  /// It runs unawaited, like [refreshAccess]: the screen that opens the thread
  /// does not wait for it, and a model disposed first is left alone. Nothing
  /// is dispatched here — reconcile only reads.
  void _prime() {
    unawaited(() async {
      final records = await _records();
      if (_disposed) return;
      final pending = view.pendingSend;
      // Only a send the bridge has not settled is worth asking about: one it
      // already answered is answered.
      if (records && pending != null && !pending.standing.settled) {
        await reconcile();
        return;
      }
      notifyListeners();
    }());
  }

  /// Whether this daemon records ordinary sends, asked once and kept.
  Future<bool> _records() async {
    if (_receiptsAvailable != null) return _receiptsAvailable!;
    final probe = _recordsSends;
    if (probe == null) {
      _receiptsAvailable = false;
      return false;
    }
    try {
      _receiptsAvailable = await probe();
    } catch (_) {
      _receiptsAvailable = false;
    }
    return _receiptsAvailable!;
  }

  /// Asks the session to stop the running turn.
  ///
  /// Cancelling is a request, not a confirmed stop: the composer says it is
  /// waiting and keeps Steer and Stop until the session reports the turn's
  /// state through [setRunning].
  Future<void> stop() async {
    _failure = null;
    try {
      await _cancel();
      _cancellationRequested = true;
    } catch (error) {
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// Switches the permission mode and takes what the session committed.
  Future<void> selectMode(String mode) async {
    if (mode == _permissionMode) return;
    _failure = null;
    final before = _permissionMode;
    _permissionMode = mode;
    notifyListeners();
    try {
      await _setMode(mode);
      await refreshAccess();
    } catch (error) {
      _permissionMode = before;
      _failure = _words(error);
      notifyListeners();
    }
  }

  /// Reads the session's committed access tuple, which the mode chip names.
  ///
  /// The mode never makes the composer read-only: a session in plan or default
  /// mode can still be prompted, and the bridge asks for approval where it
  /// needs one, so this only reports the mode.
  ///
  /// It is started unawaited when a thread opens and at each turn boundary, so
  /// the answer can arrive after the thread's composer is gone: a disposed
  /// model is left alone rather than notified.
  Future<void> refreshAccess() async {
    try {
      final state = await _access();
      if (_disposed) return;
      _permissionMode = switch (state.mode) {
        'ask' => 'Ask',
        'act' => state.auto ? 'Act · Auto' : 'Act',
        _ => _permissionMode,
      };
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
    }
    if (_disposed) return;
    notifyListeners();
  }

  /// Whether [dispose] has run: a read this model started may still land.
  bool _disposed = false;

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  static String _words(Object error) => describeFailure(error);
}
