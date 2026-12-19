import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart';
import 'stack_store.dart';

/// Where a subagent stands, as its parent's transcript shows it.
///
/// The bridge does not report a child's state on a route of its own: a child
/// is live while the agent still lists it as a running card and no completion
/// names it (`WireCompletion.subagentID`), and its terminal state arrives as
/// that completion. So this is read from the parent's tree, never guessed from
/// an acknowledgement — a cancel's `cancelled` says the request was passed on,
/// not that the child stopped (agent control, decision 2).
enum ChildState {
  /// The child is working: no completion names it yet.
  running,

  /// A cancel was acknowledged and no completion has arrived. Anything the
  /// screen says here is "stopping", never "stopped".
  stopping,

  /// The child reported a completion that did not fail.
  finished,

  /// The completion that named it failed.
  failed,
}

/// The words a screen shows for [state]: the child's labelled status.
String childStateWords(ChildState state) => switch (state) {
  ChildState.running => 'Running',
  ChildState.stopping => 'Stopping',
  ChildState.finished => 'Finished',
  ChildState.failed => 'Failed',
};

/// One subagent of a thread, as its own screen draws it: its label, where it
/// stands, and the two controls a live child has (agent control, decisions
/// 1–3).
///
/// It reads the parent's [parent] store for the row that started the child and
/// for the completion that ended it, and holds the child's own [store] for the
/// transcript. It never fetches either: the stores do.
class ChildThreadModel extends ChangeNotifier {
  ChildThreadModel({
    required this.sessionId,
    required this.subagentId,
    required this.parent,
    required this.store,
    required this.steer,
    required this.cancel,
  }) {
    parent.addListener(_parentChanged);
  }

  /// The session the child belongs to.
  final String sessionId;

  /// The child's own id, as the parent's row names it.
  final int subagentId;

  /// The parent's transcript: where the starting row and the completion are.
  final StackStore parent;

  /// The child's transcript. Owned by the screen that built this model.
  final StackStore store;

  final Future<SubagentSteerResult> Function(String message, String requestId)
  steer;
  final Future<SubagentCancelResult> Function() cancel;

  /// A cancel was acknowledged and its completion has not arrived.
  bool _cancelRequested = false;

  /// The ID the last steer was sent under, and the message it carried: a
  /// resend of the same words after a lost answer reuses it, so the child's
  /// queue takes one instruction (decision 3).
  String? _pendingRequestID;
  String? _pendingMessage;

  /// What to say about the last steer or cancel, or null.
  String? _notice;

  /// What to say about the last steer or cancel, in the screen's words, or
  /// null when there is nothing to say.
  String? get notice => _notice;

  /// The parent's row that started this child, or null when the transcript no
  /// longer carries it (a child whose parent was compacted away).
  WireNode? get startingRow {
    for (final node in parent.nodes) {
      if ((node.tool?.subagentID ?? 0) == subagentId) return node;
    }
    return null;
  }

  /// The completion that ended this child, or null while it is live.
  WireCompletion? get completion {
    for (final node in parent.nodes) {
      final completion = node.completion;
      if (completion != null && completion.subagentID == subagentId) {
        return completion;
      }
    }
    return null;
  }

  /// What the child is called on its own screen: the display of the row that
  /// started it.
  String get label {
    final display = startingRow?.tool?.display.trim() ?? '';
    return display.isEmpty ? 'Subagent $subagentId' : display;
  }

  /// Where the child stands.
  ///
  /// A child is live while the agent still lists it as a running card and no
  /// completion names it (agent control, decision 2). The band is that list —
  /// the same one the TUI's pinned cards read — and it is the only evidence
  /// the agent reports: the row that started the child is a finished
  /// `agent.run` call from the moment the child is dispatched, so it says
  /// nothing about whether the child is still working.
  ChildState get state {
    final done = completion;
    if (done != null) {
      return done.failed == true ? ChildState.failed : ChildState.finished;
    }
    // A cancel was acknowledged and its completion has not arrived: the child
    // is stopping, never stopped, whatever the band says.
    if (_cancelRequested) return ChildState.stopping;
    return _live ? ChildState.running : ChildState.finished;
  }

  /// Whether the agent still lists the child as a running card.
  ///
  /// The band's entities are `sub:<id>` for a running child
  /// (`internal/viewmodel/band.go`), so a child the agent has stopped
  /// listing — finished, cancelled, or lost with the parent turn — is not
  /// live, and neither is one whose parent transcript no longer carries the
  /// band at all.
  bool get _live {
    for (final node in parent.nodes) {
      for (final entity in node.band?.entities ?? const <WireBandEntity>[]) {
        if (entity.ref == 'sub:$subagentId') return true;
      }
    }
    return false;
  }

  /// The state as the words the screen shows under the breadcrumb.
  String get stateWords => childStateWords(state);

  /// Whether the child can be steered: only while it is live (decision 2).
  bool get canSteer => state == ChildState.running;

  /// Sends one instruction to the child (decision 3).
  ///
  /// The answer is an acceptance: `accepted` says the child's queue took it,
  /// and the notice says exactly that rather than "done". A lost answer keeps
  /// its request ID, so sending the same words again repeats one delivery.
  Future<void> sendSteer(String message) async {
    final text = message.trim();
    if (text.isEmpty || !canSteer) return;
    final requestID = _pendingRequestID != null && _pendingMessage == text
        ? _pendingRequestID!
        : _newRequestID();
    _pendingRequestID = requestID;
    _pendingMessage = text;
    try {
      final result = await steer(text, requestID);
      _pendingRequestID = null;
      _pendingMessage = null;
      _notice = result.status == 'accepted'
          ? 'Queued for the subagent'
          : 'The bridge answered ${_statusWords(result.status)}';
    } on BridgeFailure catch (failure) {
      if (_codeOf(failure) == 'connection_lost') {
        // The instruction may have been accepted before the answer went: the
        // same ID is what makes the next send the same delivery.
        _notice =
            'The bridge lost the answer. Sending again repeats the same '
            'request.';
      } else {
        _notice = failure.message;
      }
    }
    notifyListeners();
  }

  /// Asks the live child to stop. `cancelled` is an acknowledgement, so the
  /// child shows [ChildState.stopping] from the moment the request is sent
  /// until its completion arrives — never "stopped" (decision 2).
  Future<void> requestCancel() async {
    if (!canSteer) return;
    _cancelRequested = true;
    _notice = null;
    notifyListeners();
    try {
      final result = await cancel();
      if (!result.cancelled) {
        // The child had already finished: nothing was asked of it, and the
        // words say so rather than leaving it "stopping" for ever.
        _cancelRequested = false;
        _notice = 'The subagent had already finished.';
      }
    } on BridgeFailure catch (failure) {
      _cancelRequested = false;
      _notice = failure.message;
    }
    notifyListeners();
  }

  void _parentChanged() => notifyListeners();

  @override
  void dispose() {
    parent.removeListener(_parentChanged);
    super.dispose();
  }

  /// One client-generated ID per instruction, made without anything the
  /// bridge could have supplied.
  String _newRequestID() {
    _requestSeq++;
    return 'studio-subagent-$subagentId-'
        '${DateTime.now().microsecondsSinceEpoch}-$_requestSeq';
  }

  static int _requestSeq = 0;

  /// The code a refusal carries beside its words, when the bridge sent one.
  static String? _codeOf(Object error) {
    if (error is! BridgeFailure) return null;
    try {
      final decoded = jsonDecode(error.message);
      if (decoded is Map<String, dynamic>) {
        final code = decoded['code'];
        if (code is String) return code;
      }
    } on FormatException {
      // Not JSON: the body is the message, and carries no code.
    }
    return null;
  }

  /// A status word a person can read: `refused` is `Refused`.
  static String _statusWords(String status) {
    final word = status.trim();
    if (word.isEmpty) return 'nothing';
    return '${word[0].toUpperCase()}${word.substring(1)}';
  }
}
