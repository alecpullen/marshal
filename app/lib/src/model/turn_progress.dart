import 'package:flutter/foundation.dart';

import '../client/contract.g.dart' show WireRunning;
import 'stack_store.dart';
import 'thread_view_state.dart' show Outgoing, OutgoingState;

/// What an agent is doing, as the status line says it.
enum ProgressKind {
  reconnecting,
  running,
  thinking,
  writing,
  starting,
  waiting,
  working,
}

/// One thing an agent is doing now.
@immutable
class TurnProgress {
  const TurnProgress(
    this.kind,
    this.words, {
    this.key = '',
    this.startedAt,
    this.detail,
  });

  final ProgressKind kind;

  /// The words of the line, with no time in them.
  final String words;

  /// What tells one call or thought from the next of the same kind.
  final String key;

  /// When it began, where the daemon or the send says so; null when unknown.
  final DateTime? startedAt;

  /// The running call's latest line of output, or null.
  final String? detail;

  @override
  bool operator ==(Object other) =>
      other is TurnProgress &&
      other.kind == kind &&
      other.words == words &&
      other.key == key &&
      other.startedAt == startedAt &&
      other.detail == detail;

  @override
  int get hashCode => Object.hash(kind, words, key, startedAt, detail);

  @override
  String toString() => 'TurnProgress(${kind.name}, $words, $key)';
}

/// What the agent of [store] is doing, or null when there is nothing to say:
/// no turn runs, or it waits for the person.
///
/// [store] is null before the thread has a session. [running] is whether the
/// host says a turn runs. [outgoing] are the messages sent from here that the
/// transcript does not hold yet; one that was taken counts as a turn about to
/// start. [asking] is whether a question waits for the person. [connected] is
/// whether the host answers. [external] is whether the agent is not Marshal's
/// own.
TurnProgress? turnProgress(
  StackStore? store, {
  required bool running,
  List<Outgoing> outgoing = const [],
  bool asking = false,
  bool connected = true,
  bool external = false,
}) {
  if (asking) return null;
  final taken = [
    for (final out in outgoing)
      if (!out.steer &&
          (out.state == OutgoingState.sending ||
              out.state == OutgoingState.sent ||
              out.state == OutgoingState.queued))
        out,
  ];
  if (!running) {
    if (taken.isEmpty) return null;
    // A message still on its way says so under itself, and nothing else.
    if (taken.every((out) => out.state == OutgoingState.sending)) return null;
  }
  if (!connected) {
    return TurnProgress(
      ProgressKind.reconnecting,
      external
          ? 'Reconnecting. The agent keeps working'
          : 'Reconnecting. Marshal keeps working',
    );
  }
  if (store == null ||
      (store.status == StackStatus.loading && store.roots.isEmpty)) {
    return TurnProgress(
      ProgressKind.starting,
      'Starting the agent',
      startedAt: _newestAt(taken),
    );
  }
  final last = _lastTurnTop(store);
  final call = _runningCall(store, last);
  if (call != null) return call;
  final thinking = _liveThinking(store);
  if (thinking != null) return thinking;
  final writing = _writingStep(store, last);
  if (writing != null) return writing;
  return TurnProgress(
    external ? ProgressKind.working : ProgressKind.waiting,
    external ? 'Working' : 'Waiting for the model',
  );
}

/// When the newest of [outgoing] was sent, or null.
DateTime? _newestAt(List<Outgoing> outgoing) {
  DateTime? newest;
  for (final out in outgoing) {
    if (newest == null || out.at.isAfter(newest)) newest = out.at;
  }
  return newest;
}

DateTime? _timeOf(int? millis) => millis == null || millis <= 0
    ? null
    : DateTime.fromMillisecondsSinceEpoch(millis);

/// The last turn's own nodes: its children when it is a turn node, else the
/// node itself.
List<WireNode> _lastTurnTop(StackStore store) {
  final roots = store.roots;
  if (roots.isEmpty) return const [];
  final root = store.node(roots.last);
  if (root == null) return const [];
  if (root.kind != 'turn') return [root];
  return [for (final id in root.children ?? const <String>[]) ?store.node(id)];
}

/// The call running in the last turn's steps, as the status line names it.
///
/// A call that runs at the turn's own level — a stray active call with no
/// step to hold it — is this agent's too, and is named the same way. Calls
/// are read newest step first so the live step's call is the one named, and
/// the rest are counted as "and N more".
TurnProgress? _runningCall(StackStore store, List<WireNode> last) {
  final calls = <(WireNode, WireRunning)>[];
  for (final node in last.reversed) {
    if (node.kind == 'step') {
      for (final id in (node.children ?? const <String>[]).reversed) {
        final child = store.node(id);
        final running = child?.tool?.running;
        if (child == null || running == null) continue;
        calls.add((child, running));
      }
    } else {
      final running = node.tool?.running;
      if (running != null) calls.add((node, running));
    }
  }
  if (calls.isEmpty) return null;
  final (node, running) = calls.first;
  final tool = node.tool!;
  final verb = (tool.verb ?? '').trim().isNotEmpty
      ? tool.verb!.trim()
      : tool.display.trim().isNotEmpty
      ? tool.display.trim()
      : tool.name.trim();
  final target = (running.subject ?? running.target ?? '').trim();
  final raw = '$verb $target'.trim();
  final said = raw.isEmpty ? 'Running a call' : raw;
  final more = calls.length - 1;
  return TurnProgress(
    ProgressKind.running,
    more > 0 ? '$said and $more more' : said,
    key: (running.callID ?? '').isEmpty ? node.id : running.callID!,
    startedAt: _timeOf(running.startedAt),
    detail: _lastLine(running.output),
  );
}

/// The last line of [output] that says something, or null.
String? _lastLine(String? output) {
  final lines = [
    for (final line in (output ?? '').split(RegExp(r'\r\n|\r|\n')))
      if (line.trim().isNotEmpty) line.trim(),
  ];
  return lines.isEmpty ? null : lines.last;
}

/// The live thinking, when the agent shares its thinking now.
TurnProgress? _liveThinking(StackStore store) {
  final node = store.node('think:live');
  final thinking = node?.thinking;
  if (thinking == null || thinking.text.trim().isEmpty) return null;
  return TurnProgress(
    ProgressKind.thinking,
    'Thinking',
    key: 'think:live',
    startedAt: _timeOf(thinking.startedAt),
  );
}

/// The last step, while a reply is arriving: live, with narration and no
/// calls of its own.
TurnProgress? _writingStep(StackStore store, List<WireNode> last) {
  WireNode? stepNode;
  for (final node in last) {
    if (node.kind == 'step') stepNode = node;
  }
  final step = stepNode?.step;
  if (stepNode == null || step == null) return null;
  if (!(stepNode.live ?? false)) return null;
  if ((stepNode.children ?? const <String>[]).isNotEmpty) return null;
  final narrated =
      (step.rest ?? '').trim().isNotEmpty ||
      (step.narration ?? const <String>[]).any(
        (text) => text.trim().isNotEmpty,
      );
  if (!narrated) return null;
  return TurnProgress(
    ProgressKind.writing,
    'Writing',
    key: stepNode.id,
    startedAt: _timeOf(step.startedAt),
  );
}

/// When the thing being done began, and whether the wait has grown long.
///
/// It holds what this page has seen: a start is known when [TurnProgress] says
/// it, or when the page saw one thing change into another.
class ProgressClock {
  /// How long a wait goes without news before it is called slow.
  static const slowAfter = Duration(seconds: 30);

  ProgressKind? _kind;
  String _key = '';
  DateTime? _since;
  DateTime? _lastNews;
  int? _rev;
  bool _holding = false;

  /// Takes what is being done at [at]. [rev] is the store's revision: a new
  /// one is news.
  void take(TurnProgress? progress, {required int rev, required DateTime at}) {
    if (progress == null) {
      _kind = null;
      _key = '';
      _since = null;
      _lastNews = null;
      _rev = null;
      _holding = false;
      return;
    }
    final same = _holding && progress.kind == _kind && progress.key == _key;
    if (same) {
      if (rev != _rev) _lastNews = at;
      // A start that arrives after the thing was first seen is still its own.
      _since ??= progress.startedAt;
      _kind = progress.kind;
      _key = progress.key;
      _rev = rev;
      return;
    }
    // A lost connection has no start to count from, so no time is shown.
    // Anything else began at its own start where the daemon or the send says
    // so, else now when the page saw something else before, else unknown.
    _since = progress.kind == ProgressKind.reconnecting
        ? null
        : progress.startedAt ?? (_holding ? at : null);
    _lastNews = at;
    _kind = progress.kind;
    _key = progress.key;
    _rev = rev;
    _holding = true;
  }

  /// When the current thing began, or null when that is not known.
  DateTime? get since => _since;

  /// How long until the model's wait with no news becomes slow, or null when
  /// the thing being done is not waiting for the model. Zero once it is slow
  /// already.
  Duration? remainingToSlow(DateTime at) {
    if (_kind != ProgressKind.waiting) return null;
    final news = _lastNews;
    if (news == null) return null;
    final left = slowAfter - at.difference(news);
    return left.isNegative ? Duration.zero : left;
  }

  /// Whether the model has said nothing for [slowAfter] while it is waited
  /// for. Only [ProgressKind.waiting] is ever slow.
  bool slowAt(DateTime at) {
    if (_kind != ProgressKind.waiting) return false;
    final news = _lastNews;
    if (news == null) return false;
    return at.difference(news) >= slowAfter;
  }
}

/// The words of a wait that has grown long.
const slowModelWords = 'Still waiting for the model. It is slower than usual';
