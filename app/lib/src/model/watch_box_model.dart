// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart' show sendCodeTurnInFlight;
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;
import 'marshal_watch_model.dart';
import 'request_id.dart';

/// One update as the box lists it.
typedef WatchUpdateLine = ({DateTime at, String text});

/// The Factory watch box of one host: its news, its question and one message.
class WatchBoxModel extends ChangeNotifier {
  WatchBoxModel({
    required MarshalWatchModel watch,
    required Future<void> Function(String sessionId, PromptRequest request)
    prompt,
    required Future<void> Function(String sessionId, SteerRequest request)
    steer,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  }) : _watch = watch,
       _prompt = prompt,
       _steer = steer,
       _write = write {
    _open = read?.call(openKey(watch.host)) == '1';
    watch.addListener(_watchMoved);
  }

  /// The preference a host's open state is kept under.
  static String openKey(String host) => 'marshal.watchBox.$host';

  /// How many updates the open box lists.
  static const int updateCount = 3;

  final MarshalWatchModel _watch;
  final Future<void> Function(String sessionId, PromptRequest request) _prompt;
  final Future<void> Function(String sessionId, SteerRequest request) _steer;
  final void Function(String key, String value)? _write;

  bool _open = false;
  bool _sending = false;
  bool _disposed = false;
  String _failure = '';

  /// The unsent message. It outlives the page.
  String draft = '';

  /// The message accepted last, or null.
  String? _sent;

  /// The request id the last accepted message was sent under.
  String? _sentId;

  /// Whether the last accepted message was sent as a steer.
  bool _sentAsSteer = false;

  /// The updates the watch held when a steer was accepted: the running turn's
  /// answer is the next update that arrives after them.
  Set<String> _steerBaseline = const {};

  MarshalWatchModel get watch => _watch;

  /// Whether the box is open. Kept on this device for each host.
  bool get open => _open;

  void toggle() {
    _open = !_open;
    _write?.call(openKey(_watch.host), _open ? '1' : '0');
    _notify();
  }

  /// The newest three updates that have words, newest first.
  List<WatchUpdateLine> get updates => [
    for (final line in _watch.updateLines)
      if (line.text.isNotEmpty) (at: line.at, text: line.text),
  ].take(updateCount).toList();

  /// The oldest open decision, or null.
  MarshalDecisionView? get question {
    final open = _watch.openDecisions;
    return open.isEmpty ? null : open.first;
  }

  Future<void> answer(String optionId) async {
    final decision = question;
    if (decision == null) return;
    await _watch.answer(decision.id, optionId);
  }

  /// The message on its way or answered last, or null.
  String? get sent => _sent;

  /// Marshal's answer to [sent], or null before one came.
  String? get reply {
    final sentId = _sentId;
    if (sentId == null) return null;
    if (_sentAsSteer) {
      final lines = _watch.updateLines.reversed.toList();
      for (final line in lines) {
        if (_steerBaseline.contains(line.id) || line.text.isEmpty) continue;
        return line.text;
      }
      return null;
    }
    final reply = _watch.reply;
    if (reply == null || reply.requestID != sentId) return null;
    final text = reply.text.trim();
    return text.isEmpty ? null : text;
  }

  /// Whether a send is out.
  bool get sending => _sending;

  /// Why the last send failed, or null.
  String? get failure => _failure.isEmpty ? null : _failure;

  Future<void> send() async {
    if (_sending) return;
    final text = draft.trim();
    if (text.isEmpty) return;
    final sessionId = _watch.task?.sessionId ?? '';
    if (sessionId.isEmpty) {
      _failure = 'Factory watch is not running.';
      _notify();
      return;
    }
    final requestId = mintRequestId('watch');
    final before = {
      for (final line in _watch.updateLines)
        if (line.text.isNotEmpty) line.id,
    };
    _sending = true;
    _failure = '';
    _notify();
    var steered = false;
    try {
      try {
        await _prompt(
          sessionId,
          PromptRequest(text: text, requestID: requestId),
        );
      } on BridgeFailure catch (error) {
        if (error.status != 409 || error.code != sendCodeTurnInFlight) {
          rethrow;
        }
        // The session is running a turn: the same words steer it instead.
        await _steer(sessionId, SteerRequest(text: text, requestID: requestId));
        steered = true;
      }
      if (_disposed) return;
      _sent = text;
      _sentId = requestId;
      _sentAsSteer = steered;
      _steerBaseline = steered ? before : const {};
      if (draft.trim() == text) draft = '';
      unawaited(_watch.refresh());
    } catch (error) {
      if (_disposed) return;
      _failure = describeFailure(error);
    } finally {
      _sending = false;
      _notify();
    }
  }

  void _watchMoved() => _notify();

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _watch.removeListener(_watchMoved);
    super.dispose();
  }
}
