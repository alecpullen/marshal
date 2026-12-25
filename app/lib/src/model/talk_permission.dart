import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/transport.dart';
import 'nav_model.dart' show projectName;
import 'threads_model.dart' show TalkRefusal, talkFailureWords;

/// The projects a refused message needs allowed, on the host that refused it.
typedef TalkPermissionAsk = ({
  String host,
  String agent,
  List<String> projects,
});

/// The question a thread's refused message asks before it is sent again (P2). One belongs
/// to the thread not started, and one to each thread.
class TalkPermission extends ChangeNotifier {
  TalkPermission(this._allowProject);

  final Future<void> Function(String host, String root) _allowProject;

  TalkPermissionAsk? _asking;
  Completer<_PermissionAnswer>? _answer;
  bool _allowing = false;
  bool _disposed = false;

  /// What is being asked, or null.
  TalkPermissionAsk? get asking => _asking;

  /// Whether the projects are being allowed now.
  bool get allowing => _allowing;

  /// Runs [send]. When the host refuses it for the projects' permission, asks, and runs it
  /// once more after the person allowed them. Not now, and a project that could not be
  /// allowed, throw a [TalkRefusal] in words. Every other failure is rethrown as it is.
  Future<T> guard<T>(String host, Future<T> Function() send) async {
    try {
      return await send();
    } on BridgeFailure catch (failure) {
      final projects = failure.projects;
      if (failure.code != 'agent_not_allowed' || projects.isEmpty) rethrow;
      final agent = failure.agent ?? 'This agent';
      if (_disposed) {
        // Nothing can answer a question once disposed: fail the send at once.
        throw TalkRefusal(_notSentWords(agent, projects));
      }
      if (_asking != null) {
        // A second ask while one is open answers the first with Not now.
        _declineQuietly();
      }
      final ask = (
        host: host,
        agent: agent,
        projects: List<String>.unmodifiable(projects),
      );
      final waiter = Completer<_PermissionAnswer>();
      _asking = ask;
      _answer = waiter;
      _allowing = false;
      _notify();
      final answer = await waiter.future;
      if (answer.error != null) {
        throw TalkRefusal(talkFailureWords(answer.error!));
      }
      if (answer.allowed) {
        // After a yes a second refusal is not asked about again: it is rethrown.
        return await send();
      }
      throw TalkRefusal(_notSentWords(agent, projects));
    }
  }

  /// Allows every project asked about, then lets the send go on. Does nothing when nothing
  /// is asked or a press is already running.
  Future<void> allow() async {
    final ask = _asking;
    final answer = _answer;
    if (_disposed || ask == null || answer == null || _allowing) return;
    _allowing = true;
    _notify();
    Object? failure;
    try {
      for (final root in ask.projects) {
        // A newer question, a decline, or dispose ends this one: stop allowing
        // projects the person is no longer being asked about.
        if (_disposed || _asking != ask) break;
        await _allowProject(ask.host, root);
      }
    } catch (error) {
      failure = error;
    }
    // Only the current ask's answer owns _allowing: a stale loop must not clear
    // it for a newer question whose own allow is running.
    final stopped = _disposed || _asking != ask;
    if (!stopped) {
      _asking = null;
      _answer = null;
      _allowing = false;
      _notify();
    }
    if (!answer.isCompleted) {
      answer.complete(
        stopped
            ? const _PermissionAnswer.decline()
            : failure == null
            ? const _PermissionAnswer.allow()
            : _PermissionAnswer.failed(failure),
      );
    }
  }

  /// Not now. Does nothing when nothing is asked, or while the projects are being allowed.
  void decline() {
    if (_disposed || _asking == null || _allowing) return;
    _declineQuietly();
    _notify();
  }

  void _declineQuietly() {
    final answer = _answer;
    _asking = null;
    _answer = null;
    _allowing = false;
    if (answer != null && !answer.isCompleted) {
      answer.complete(const _PermissionAnswer.decline());
    }
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    final answer = _answer;
    _asking = null;
    _answer = null;
    if (answer != null && !answer.isCompleted) {
      answer.complete(const _PermissionAnswer.decline());
    }
    super.dispose();
  }

  static String _notSentWords(String agent, List<String> projects) =>
      'Not sent. $agent is not allowed in '
      '${projects.map(projectName).join(', ')} yet.';
}

class _PermissionAnswer {
  const _PermissionAnswer.allow() : allowed = true, error = null;
  const _PermissionAnswer.decline() : allowed = false, error = null;
  const _PermissionAnswer.failed(this.error) : allowed = false;

  final bool allowed;
  final Object? error;
}
