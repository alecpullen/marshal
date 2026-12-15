import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;

/// What the Inspect tab draws for one node (f4-inspector.md decision 11):
/// the facts, then the tabs' bodies.
///
/// The model's own vocabulary, so the tab reads it without reaching for the
/// bridge's contract (ui/ never touches client/).
@immutable
class InspectFacts {
  const InspectFacts({
    this.title = '',
    this.kind = '',
    this.actor,
    this.why,
    this.took,
    this.sandbox,
    this.approval,
    this.callId,
    this.output = '',
    this.arguments = '',
    this.thinking = const [],
    this.modelRequest,
  });

  final String title;
  final String kind;
  final String? actor;
  final String? why;
  final String? took;
  final String? sandbox;
  final String? approval;
  final String? callId;
  final String output;
  final String arguments;
  final List<String> thinking;

  /// The newest model request, in words, once it has been asked for.
  final String? modelRequest;
}

/// One node's detail, and the newest model request behind it.
class InspectModel extends ChangeNotifier {
  InspectModel(
    this._client, {
    required this.sessionId,
    this.subagentId = 0,
    this.opener,
  });

  /// A model holding what a caller gives it, for a test or the gallery.
  InspectModel.seeded({InspectFacts? facts, this.modelRequest})
    : _client = null,
      sessionId = '',
      subagentId = 0,
      opener = null,
      _facts = facts ?? const InspectFacts();

  final BridgeClient? _client;
  final String sessionId;
  final int subagentId;

  /// Asks the bridge to open the session, when this model reads a session's
  /// detail rather than an agent's: the same opener the thread's transcript
  /// runs before it reads (P7 decision 5).
  ///
  /// The bridge answers a node or a request only for a session it tracks, and
  /// a session can stop being tracked while its transcript stays on screen —
  /// its project child stopped or was replaced. A read the bridge refuses as
  /// an unknown session is therefore asked once more after the session is
  /// opened, rather than leaving "unknown session" on a thread a person can
  /// see. Null for an agent, whose session the bridge owns.
  final Future<void> Function()? opener;

  InspectFacts _facts = const InspectFacts();

  /// The newest model request, in words, once it has been asked for.
  String? modelRequest;
  String? _nodeId;
  bool _loading = false;
  String? _error;

  /// Whether the thread that owned this model closed it: a read still in
  /// flight when the place closes answers into nothing rather than into a
  /// disposed notifier.
  bool _disposed = false;

  /// What the tab draws.
  InspectFacts get facts => _facts;

  String? get nodeId => _nodeId;
  bool get loading => _loading;
  String? get error => _error;
  bool get requestLoading => _loadingRequest;
  bool _loadingRequest = false;

  /// Counts selections. A read that answers after a person moved to another
  /// node belongs to the node they left: it must not replace what is on
  /// screen, which is a fact about the node they are looking at now.
  int _selectSeq = 0;

  /// Inspects [nodeId]: reads its detail. Null clears the tab.
  Future<void> select(String? nodeId) async {
    final seq = ++_selectSeq;
    _nodeId = nodeId;
    modelRequest = null;
    if (nodeId == null) {
      _facts = const InspectFacts();
      // A read for the previous node may still be in flight. Its guarded
      // `finally` will skip this selection's seq, so the spinner it set must
      // be cleared here — otherwise clearing the tab leaves it spinning.
      _loading = false;
      _error = null;
      _notify();
      return;
    }
    final client = _client;
    if (client == null) {
      _loading = false;
      _notify();
      return;
    }
    _loading = true;
    _error = null;
    _notify();
    try {
      final answer = await _reopening(
        () => client.node(sessionId, nodeId, subagentId),
      );
      if (_disposed || seq != _selectSeq) return;
      _facts = _factsOf(answer);
    } catch (error) {
      if (_disposed || seq != _selectSeq) return;
      _error = describeFailure(error);
    } finally {
      if (!_disposed && seq == _selectSeq) {
        _loading = false;
        _notify();
      }
    }
  }

  /// Reads the newest model request, on demand (decision 11).
  Future<void> loadRequest() async {
    final client = _client;
    if (client == null || modelRequest != null) return;
    _loadingRequest = true;
    _notify();
    try {
      final request = await _reopening(() => client.lastRequest(sessionId));
      final model = request?.request;
      modelRequest = model == null
          ? 'This session has made no request.'
          : _requestSummary(model);
      _notify();
    } catch (error) {
      modelRequest =
          'The request could not be read: '
          '${describeFailure(error)}';
      _notify();
    } finally {
      _loadingRequest = false;
      _notify();
    }
  }

  /// Runs [read], and when the bridge says it does not know the session, opens
  /// the session and runs it once more. Any other failure, and a second
  /// refusal, is the read's answer.
  Future<T> _reopening<T>(Future<T> Function() read) async {
    try {
      return await read();
    } on BridgeFailure catch (error) {
      final open = opener;
      if (open == null || error.status != 404) rethrow;
      await open();
      return read();
    }
  }

  /// Notifies the tab, unless the thread that owned this model has closed
  /// it: a read already in flight still lands, and its answer must not reach
  /// a disposed notifier.
  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  static InspectFacts _factsOf(NodeDetailResponse answer) {
    final node = answer.node;
    final detail = answer.detail;
    final calls = detail.calls ?? const <CallDetail>[];
    final call = calls.isEmpty ? null : calls.first;
    final wireCall = (node.tool?.calls ?? const <WireCall>[]).isEmpty
        ? null
        : node.tool!.calls!.first;
    final step = detail.step;
    final title =
        node.step?.headline ??
        node.tool?.display ??
        node.message?.content ??
        node.id;
    return InspectFacts(
      title: title,
      kind: node.kind,
      actor: step?.owner,
      why: step?.why,
      took: wireCall?.durationMs == null ? null : '${wireCall!.durationMs} ms',
      sandbox: _sandbox(call?.sandbox),
      approval: [
        if ((wireCall?.approval ?? '').isNotEmpty) wireCall!.approval!,
        if ((wireCall?.risk ?? '').isNotEmpty) wireCall!.risk!,
      ].join(' · '),
      callId: call?.callID ?? wireCall?.callID,
      output: _withWorkspace(
        call == null
            ? (node.message?.content ?? node.completion?.report ?? '')
            : (call.output ?? call.diff ?? ''),
        call?.workspace,
      ),
      arguments: call?.args ?? '',
      thinking: [
        for (final thought in detail.thinking ?? const <ThoughtDetail>[])
          thought.text,
        for (final text in detail.narration ?? const <String>[]) text,
      ],
    );
  }

  /// The sandbox record as the registry writes it: its own field names, not
  /// the wire's, so both spellings are read.
  static String? _sandbox(Object? raw) {
    if (raw is! Map) return null;
    final backend = raw['Backend'] ?? raw['backend'];
    final network =
        raw['NetworkIsolated'] == true || raw['networkIsolated'] == true;
    final parts = [
      if (backend is String && backend.isNotEmpty) backend,
      if (network) 'network isolated',
    ];
    return parts.isEmpty ? null : parts.join(' · ');
  }

  /// [_withWorkspace] appends a call's workspace lifecycle facts to the output
  /// body it is shown under. It is additive: a call that recorded no evidence
  /// — every legacy receipt — keeps exactly the output it had.
  ///
  /// The facts state only what the payload holds. An absent candidate,
  /// integration or cleanup reads as none recorded or not recorded, never as
  /// success, and a pending integration or cleanup says so in as many words: a
  /// receipt that accepted the merge but could not remove the worktree is not a
  /// finished operation.
  static String _withWorkspace(String output, SubagentWorkspace? ws) {
    if (ws == null) return output;
    final lines = <String>[];
    final head = [
      if ((ws.mode ?? '').isNotEmpty) ws.mode!,
      if ((ws.root ?? '').isNotEmpty) ws.root!,
    ].join(' · ');
    if (head.isNotEmpty) lines.add('workspace: $head');
    if ((ws.taskKey ?? '').isNotEmpty) lines.add('task: ${ws.taskKey}');
    lines.add(
      (ws.candidateSHA ?? '').isEmpty
          ? 'candidate: none recorded'
          : 'candidate: ${ws.candidateSHA}',
    );
    final target = [
      if ((ws.targetBranch ?? '').isNotEmpty) ws.targetBranch!,
      if ((ws.targetRoot ?? '').isNotEmpty) ws.targetRoot!,
    ].join(' · ');
    if (target.isNotEmpty) lines.add('target: $target');
    if ((ws.execution ?? '').isNotEmpty) {
      lines.add('execution: ${ws.execution}');
    }
    switch (ws.integration) {
      case null:
      case '':
        lines.add('integration: not recorded');
      case 'intent':
        lines.add('integration: pending — the work is not in the target yet');
      default:
        lines.add('integration: ${ws.integration}');
    }
    switch (ws.cleanup) {
      case null:
      case '':
        // Nothing recorded: say nothing rather than invent a state.
        break;
      case 'integrated_cleanup_pending':
        lines.add(
          'cleanup: integrated, cleanup pending — the worktree and branch remain',
        );
      default:
        lines.add('cleanup: ${ws.cleanup}');
    }
    if ((ws.reason ?? '').isNotEmpty) lines.add('reason: ${ws.reason}');
    if (lines.isEmpty) return output;
    final body = lines.join('\n');
    return output.isEmpty ? body : '$output\n\n$body';
  }

  static String _requestSummary(ModelRequest request) {
    final model = request.model ?? request.provider ?? 'a model';
    final lines = [
      '$model · ${request.messages.length} messages · '
          '${request.tools.length} tools',
      for (final message in request.messages.take(4))
        '${message.role}: ${message.content.split('\n').first}',
    ];
    return lines.join('\n');
  }
}
