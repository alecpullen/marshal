import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'stack_store.dart';

export '../client/contract.g.dart' show Thread, ThreadItem;

/// One line the daemon wrote about one of a thread's work items
/// (marshal-threads T30).
@immutable
class ProgressEntry {
  const ProgressEntry({
    required this.at,
    required this.itemId,
    required this.title,
    required this.text,
  });

  final DateTime at;
  final String itemId;

  /// The item's title.
  final String title;

  /// The daemon's words.
  final String text;
}

/// The progress lines of one thread. They are read when a thread with work
/// items is opened, and again when what the thread says about its items
/// changes; never on a timer, and never for a thread with none.
class ThreadProgressModel extends ChangeNotifier {
  ThreadProgressModel({required this.threadId, required this.clientFor});

  final String threadId;
  final BridgeClient Function() clientFor;

  List<ProgressEntry> _lines = const [];
  String? _failure;
  bool _loading = false;
  bool _disposed = false;

  /// What the items said when the lines were last asked for.
  String _asked = '';
  int _reads = 0;

  /// Every line, oldest first. A read that fails keeps what it had.
  List<ProgressEntry> get lines => _lines;

  /// Why the last read failed, or null.
  String? get failure => _failure;

  /// Whether the first read is in flight.
  bool get loading => _loading && _lines.isEmpty;

  /// Reads the lines if [thread]'s items say something new. It notifies only
  /// once an answer arrives, so it may be called while building.
  void follow(Thread thread) {
    final said = [
      for (final item in thread.items ?? const <ThreadItem>[])
        '${item.id}|${item.state}|${item.outcome}|${item.line}|'
            '${item.pullRequest}|${item.updatedAt}',
    ].join('\n');
    if (said == _asked) return;
    _asked = said;
    if (said.isEmpty) {
      _reads++;
      _lines = const [];
      _failure = null;
      _loading = false;
      return;
    }
    unawaited(_read());
  }

  /// Reads again after a failure.
  Future<void> retry() {
    _failure = null;
    notifyListeners();
    return _read();
  }

  Future<void> _read() async {
    final read = ++_reads;
    _loading = true;
    try {
      final progress = await clientFor().threadProgress(threadId);
      if (_disposed || read != _reads) return;
      _lines = _inOrder(progress);
      _failure = null;
    } catch (error) {
      if (_disposed || read != _reads) return;
      // A daemon from before the route has no lines to give.
      _failure = error is BridgeFailure && error.status == 404
          ? null
          : describeFailure(error);
    }
    _loading = false;
    notifyListeners();
  }

  static List<ProgressEntry> _inOrder(ThreadProgress progress) {
    final lines = <(int, ProgressEntry)>[];
    for (final story in progress.stories) {
      for (final line in story.lines) {
        final at = DateTime.tryParse(line.at);
        if (at == null || line.text.trim().isEmpty) continue;
        lines.add((
          lines.length,
          ProgressEntry(
            at: at,
            itemId: story.itemID ?? story.id,
            title: story.title,
            text: line.text,
          ),
        ));
      }
    }
    // Lines of one moment keep the order the daemon gave them.
    lines.sort((a, b) {
      final time = a.$2.at.compareTo(b.$2.at);
      return time != 0 ? time : a.$1.compareTo(b.$1);
    });
    return List.unmodifiable([for (final (_, line) in lines) line]);
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// When the turn [root] started, or null when its rows carry no time.
int? _startOf(StackStore store, String root) {
  int? first;
  final stack = [root];
  while (stack.isNotEmpty) {
    final node = store.node(stack.removeLast());
    if (node == null) continue;
    for (final at in [node.message?.at, node.step?.startedAt]) {
      if (at != null && at > 0 && (first == null || at < first)) first = at;
    }
    stack.addAll(node.children ?? const <String>[]);
  }
  return first;
}

/// Each line under the turn it follows: the last one that started by then, and
/// the first turn for a line older than all of them. Lines of a transcript
/// with no timed turn are under the empty id.
Map<String, List<ProgressEntry>> progressByTurn(
  StackStore store,
  List<ProgressEntry> lines,
) {
  final turns = [
    for (final root in store.roots)
      if (_startOf(store, root) case final at?) (root, at),
  ];
  final placed = <String, List<ProgressEntry>>{};
  for (final line in lines) {
    var turn = turns.firstOrNull?.$1 ?? '';
    for (final (root, at) in turns) {
      if (at > line.at.millisecondsSinceEpoch) break;
      turn = root;
    }
    (placed[turn] ??= []).add(line);
  }
  return placed;
}
