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
import 'place.dart';
import 'thread_view_state.dart';

/// Where an independent send stands once the daemon has answered it, when the
/// answer was not a plain acceptance (durable restart, plan 6 task 3).
///
/// The distinction is the whole point of the receipt: a daemon that is
/// updating can either *record* the work durably and start it later, or
/// *refuse* it before its first side effect. Only the first may be called
/// queued, because only the first proves the work survived; the second leaves
/// the text exactly where it was, on this device.
enum DraftPlacement {
  /// The daemon durably recorded the submission (a persisted held entry) and
  /// will start it once the update finishes.
  queued,

  /// The daemon refused it before any side effect. Nothing was recorded.
  kept,
}

/// What became of the draft an independent send carried, as one line the
/// originating composer draws beside its own field (plan 6 task 3).
///
/// It names the host that answered, so a receipt recorded through one host is
/// never redrawn as another's: a composer is one thread on one daemon, and the
/// words it draws carry that daemon's name rather than whichever host the
/// window happens to have in scope now.
@immutable
class DraftReceipt {
  const DraftReceipt({
    required this.placement,
    required this.host,
    this.queuedID,
    this.drainID,
  });

  /// Where the send stands.
  final DraftPlacement placement;

  /// The host whose daemon answered. Empty when the composer was built without
  /// one, and the words then name no host rather than guessing.
  final String host;

  /// The daemon's own record of the work, for a send it durably queued. It is
  /// drawn once, so the same id cannot read as two receipts.
  final String? queuedID;

  /// The drain that deferred it, when the daemon named one.
  final String? drainID;

  /// Whether the daemon durably recorded the work.
  bool get queued => placement == DraftPlacement.queued;

  /// Whether the text never left this device.
  bool get kept => placement == DraftPlacement.kept;

  /// The line the composer draws. A queued send names its host because the
  /// person's next question is which machine is holding it; a kept draft is
  /// always this device's, and says so.
  String get words => !queued
      ? 'Draft kept on this device'
      : (host.isEmpty ? 'Queued' : 'Queued on $host');

  /// Where that host's own update detail is, for a composer that can leave its
  /// place. Null when this composer was built without a host to open.
  Place? get place => host.isEmpty
      ? null
      : Place(PlaceKind.settings, host: host, section: 'hosts');

  @override
  String toString() => queued
      ? 'DraftReceipt(queued $queuedID on $host)'
      : 'DraftReceipt(kept on $host)';
}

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
    String host = '',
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
       _host = host,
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
    String host = '',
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
      host: host,
    );
  }

  /// A composer holding what a caller gives it, for a test or the gallery: it
  /// posts nothing, and draws the receipt it was handed.
  factory ComposerModel.fixture({
    required ThreadViewState view,
    DraftReceipt? draftReceipt,
    bool running = false,
    bool readOnly = false,
    String host = '',
  }) {
    final model = ComposerModel(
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
      running: running,
      readOnly: readOnly,
      host: host,
    );
    model._draftReceipt = draftReceipt;
    return model;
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

  /// The host whose daemon this composer posts to, as the fleet names it. The
  /// receipt names it, and a composer built for another host therefore cannot
  /// redraw this one's receipt as its own.
  final String _host;

  bool _running;
  bool _cancellationRequested = false;
  bool _readOnly;
  String? _readOnlyReason;
  String _permissionMode;
  String? _model;
  String? _failure;
  DraftReceipt? _draftReceipt;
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

  /// What became of the last independent send when a daemon that is updating
  /// answered it (durable restart, plan 6 task 3), or null when the answer was
  /// an ordinary acceptance or no send has been made.
  ///
  /// Only a send the daemon durably recorded reads as queued; a refusal, a
  /// lost answer and a timeout keep the draft and say so instead. It belongs to
  /// this thread's host, so a composer built for another host never redraws it.
  DraftReceipt? get draftReceipt => _draftReceipt;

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
    // One send at a time. Two taps a frame apart would both read `_running`
    // false and post two prompts, and the second is not a steer of the first.
    if (message.isEmpty || _readOnly || _sending) return;
    _sending = true;
    try {
      _failure = null;
      // A new send supersedes the last receipt: what a previous send became is
      // not what this one did, and a stale "Queued on …" must not outlive the
      // draft it described.
      _draftReceipt = null;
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
        _clearDraft(message);
      } catch (error) {
        _failure = _words(error);
      }
      notifyListeners();
    } finally {
      _sending = false;
    }
  }

  /// Whether a send is in flight, so a second one is a duplicate rather than a
  /// steer.
  bool _sending = false;

  /// Clears the draft once the bridge holds the send.
  ///
  /// The daemon's copy is cleared too, and only at the revision this device
  /// actually read: a draft another device typed since is newer than the send,
  /// so it becomes this thread's text instead of being deleted. A send made
  /// while the draft was never shared clears nothing.
  ///
  /// Only the text the daemon acknowledged is cleared. A person who typed a
  /// further sentence while the request was in flight has already moved past
  /// that revision, and their newer words are not the bridge's to take.
  void _clearDraft(String acknowledged) {
    // Compared without surrounding whitespace: a send trims what it posts, so
    // a draft that differs only by a trailing space is still the text the
    // daemon just acknowledged.
    if (view.draft.trim() != acknowledged.trim()) return;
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
    // Every answer supersedes the last receipt: what a previous send became is
    // not what this one did.
    _draftReceipt = null;
    if (reply.queued) {
      // The daemon durably recorded the submission and will start it when its
      // update finishes. This is the one answer a composer may call queued,
      // and the draft it acknowledged is the text it now owns.
      _draftReceipt = DraftReceipt(
        placement: DraftPlacement.queued,
        host: _host,
        queuedID: reply.queuedID,
        drainID: reply.drainID,
      );
      view.pendingSend = null;
      _clearDraft(pending.text);
      return;
    }
    if (reply.draining) {
      if (pending.steer) {
        // A steer joins work already admitted, so a fence has nothing to
        // defer; if a daemon answers the code all the same, nothing was
        // applied. The draft stays, and it is not a queued submission either.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = reply.message;
        return;
      }
      // An independent send a drain deferred before its first side effect:
      // nothing was started, so nothing was recorded and the text is still the
      // operator's. It is *not* queued, and it does not read as a failure.
      _draftReceipt = DraftReceipt(
        placement: DraftPlacement.kept,
        host: _host,
        drainID: reply.drainID,
      );
      view.pendingSend = pending.withStanding(SendStanding.refused);
      _failure = null;
      return;
    }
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
    if (reply.code != null) {
      // A code this build does not know is not a success: the bridge stopped
      // this send for a reason this version cannot read, so the draft stays
      // and the outcome is unproved (SendStanding.unknown). Accepting it here
      // would clear a draft on the strength of an answer nobody understood.
      view.pendingSend = pending.withStanding(SendStanding.unknown);
      _failure = reply.message;
      return;
    }
    // Accepted: the bridge holds the send, and the draft is now its text.
    view.pendingSend = pending.withStanding(
      reply.replayed ? SendStanding.replayed : SendStanding.accepted,
    );
    _clearDraft(pending.text);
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
  ///
  /// An outcome nobody received is read back before it is written again: the
  /// bridge may already hold the send, and sending the text a second time
  /// would be a second one rather than a resolution. Only a read that proves
  /// nothing was admitted lets the retry post.
  Future<void> retry() async {
    final pending = view.pendingSend;
    if (pending == null || _readOnly) return;
    final record = pending.steer ? _recordSteer : _recordPrompt;
    if (record == null) return;
    _failure = null;
    // A retry is a fresh attempt at the send: the last receipt described the
    // answer that made this retry necessary, and is superseded by this one.
    _draftReceipt = null;
    if (pending.standing == SendStanding.unknown &&
        _receipt != null &&
        await _records()) {
      await reconcile();
      final settled = view.pendingSend;
      if (settled == null) return;
      if (settled.standing != SendStanding.refused) {
        // Admitted, or still unproved: a retry would be a second send rather
        // than a resolution, so nothing is posted.
        notifyListeners();
        return;
      }
    }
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

  /// A send, receipt read, stop or mode change can answer after the thread
  /// that owned this composer closed. Guard notifications here so every
  /// post-`await` site inherits the guard rather than repeating it, as the
  /// other `ChangeNotifier` models do.
  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  static String _words(Object error) => describeFailure(error);
}
