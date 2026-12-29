// The sources stay private and are named for what they answer, so they cannot
// be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show FleetStore, describeFailure;
import 'request_id.dart';
import 'thread_ref.dart';

export '../client/contract.g.dart'
    show MarshalDecisionStatus, Thread, ThreadState, ThreadUnsent, WatchAsk;

/// One talk with Marshal, on the host that holds it.
typedef TalkEntry = ({String host, Thread thread});

/// How long a finished or stopped talk stays in the list before it moves under
/// *Earlier* (marshal-threads T11).
const talkEarlierAfter = Duration(days: 7);

/// The words for a refusal the threads routes answer with a code.
String talkFailureWords(Object error) {
  if (error is BridgeFailure) {
    return switch (error.message) {
      'busy' => 'Your last message is still on its way. Wait a moment.',
      'closed' => 'This thread is closed.',
      'conflict' => 'This message was already sent with different words.',
      'unknown_project' => 'That project is not on this host.',
      'unsupported_runner' =>
        error.reason ?? 'This daemon cannot run threads on that agent.',
      'unavailable' => 'Threads are not available on this host.',
      'not_found' => 'This thread is gone.',
      _ => describeFailure(error),
    };
  }
  return describeFailure(error);
}

/// A send a thread refused, in words.
class TalkRefusal implements Exception {
  const TalkRefusal(this.words);

  final String words;

  @override
  String toString() => words;
}

/// The talks with Marshal on every host, as the daemons report them. It reads
/// a host again when that host says its threads changed.
class ThreadsModel extends ChangeNotifier {
  ThreadsModel({
    required Listenable changes,
    required List<String> Function() hosts,
    required int Function(String host) version,
    required BridgeClient Function(String host) clientFor,
  }) : _changes = changes,
       _hosts = hosts,
       _version = version,
       _clientFor = clientFor {
    _changes.addListener(_follow);
    _follow();
  }

  /// The threads of a fleet's hosts.
  factory ThreadsModel.forFleet(
    FleetStore store,
    BridgeClient Function(String host) clientFor,
  ) => ThreadsModel(
    changes: store,
    hosts: () => [for (final host in store.hosts) host.name],
    version: store.threadsVersion,
    clientFor: clientFor,
  );

  final Listenable _changes;
  final List<String> Function() _hosts;
  final int Function(String host) _version;
  final BridgeClient Function(String host) _clientFor;

  final _lists = <String, List<Thread>>{};
  final _watches = <String, WatchAsk>{};
  final _failures = <String, String>{};

  /// The version each host's list was asked for at.
  final _asked = <String, int>{};
  final _reads = <String, int>{};
  bool _disposed = false;

  /// Every talk on every host, newest activity first.
  List<TalkEntry> get entries {
    final all = <TalkEntry>[
      for (final MapEntry(key: host, value: threads) in _lists.entries)
        for (final thread in threads) (host: host, thread: thread),
    ]..sort((a, b) => b.thread.activeAt.compareTo(a.thread.activeAt));
    return all;
  }

  TalkEntry? entry(String? host, String id) {
    for (final each in entries) {
      if (each.thread.id == id && (host == null || each.host == host)) {
        return each;
      }
    }
    return null;
  }

  /// Whether no host has answered yet.
  bool get loading =>
      _lists.isEmpty && _failures.isEmpty && _hosts().isNotEmpty;

  /// Whether [host]'s threads have been read.
  bool read(String host) => _lists.containsKey(host);

  /// Whether [host]'s threads have been read, or its read failed.
  bool answered(String host) => read(host) || _failures.containsKey(host);

  /// Whether [host] was asked for its threads and has not answered yet.
  bool pending(String host) => _hosts().contains(host) && !answered(host);

  /// Why the hosts that did not answer did not, one host to a line.
  Map<String, String> get failures => Map.unmodifiable(_failures);

  /// What Factory watch waits for on [host], or null.
  WatchAsk? watchAsk(String host) => _watches[host];

  /// The host whose Factory watch conversation is [sessionId], or null. It
  /// knows only a conversation that is waiting.
  String? watchHostOf(String sessionId) {
    for (final MapEntry(key: host, value: watch) in _watches.entries) {
      if (watch.sessionID == sessionId) return host;
    }
    return null;
  }

  void _follow() {
    if (_disposed) return;
    final hosts = _hosts();
    var dropped = false;
    for (final host in [..._lists.keys, ..._failures.keys]) {
      if (hosts.contains(host)) continue;
      _lists.remove(host);
      _watches.remove(host);
      _failures.remove(host);
      _asked.remove(host);
      dropped = true;
    }
    for (final host in hosts) {
      final version = _version(host);
      if (_asked[host] == version) continue;
      unawaited(refresh(host));
    }
    if (dropped) notifyListeners();
  }

  /// Reads one host's threads again.
  Future<void> refresh(String host) async {
    _asked[host] = _version(host);
    final read = (_reads[host] ?? 0) + 1;
    _reads[host] = read;
    try {
      final list = await _clientFor(host).threads();
      if (_disposed || _reads[host] != read) return;
      _lists[host] = List.unmodifiable(list.threads);
      final watch = list.watch;
      if (watch == null) {
        _watches.remove(host);
      } else {
        _watches[host] = watch;
      }
      _failures.remove(host);
    } catch (error) {
      if (_disposed || _reads[host] != read) return;
      // A daemon from before threads has no such route: it holds none, which
      // is not a failure to report.
      if (error is BridgeFailure && error.status == 404) {
        _lists[host] = const [];
        _watches.remove(host);
        _failures.remove(host);
      } else {
        _failures[host] = error is BridgeFailure && error.status >= 500
            ? 'The threads on this host could not be read.'
            : describeFailure(error);
      }
    }
    notifyListeners();
  }

  /// Reads every host again.
  Future<void> reload() => Future.wait([for (final h in _hosts()) refresh(h)]);

  /// Puts what a route answered into the list at once, ahead of the delta. An
  /// answer that arrives after a newer one was read changes nothing: a thread
  /// is made before its session exists, and the list that names the session can
  /// overtake the reply that does not.
  void _keep(String host, Thread thread) {
    final held = _lists[host] ?? const <Thread>[];
    if (held.any(
      (each) => each.id == thread.id && each.revision > thread.revision,
    )) {
      return;
    }
    final list = [...held]
      ..removeWhere((each) => each.id == thread.id)
      ..insert(0, thread);
    _lists[host] = List.unmodifiable(list);
    notifyListeners();
  }

  /// Keeps a thread as a route just answered it, and reads the list again so
  /// that a read already on its way cannot put the older one back.
  void adopt(String host, Thread thread) {
    _keep(host, thread);
    unawaited(refresh(host));
  }

  Future<Thread> create(String host, ThreadCreateRequest request) async {
    final thread = await _clientFor(host).createThread(request);
    adopt(host, thread);
    return thread;
  }

  Future<void> send(String host, String id, PromptRequest message) async {
    _keep(host, await _clientFor(host).sendThreadMessage(id, message));
  }

  /// Sends the thread's failed message again under a new request ID.
  Future<void> resend(String host, String id) async {
    _keep(
      host,
      await _clientFor(host).resendThreadMessage(
        id,
        ThreadResendRequest(requestID: mintRequestId('talk')),
      ),
    );
  }

  /// Starts the thread's agent so its transcript can be read.
  Future<void> open(String host, String id) async {
    _keep(host, await _clientFor(host).openThread(id));
  }

  Future<void> rename(String host, String id, String title) async {
    _keep(host, await _clientFor(host).renameThread(id, title));
  }

  Future<void> close(String host, String id) async {
    _keep(host, await _clientFor(host).closeThread(id));
  }

  Future<void> delete(String host, String id) async {
    await _clientFor(host).deleteThread(id);
    _lists[host] = List.unmodifiable([
      for (final each in _lists[host] ?? const <Thread>[])
        if (each.id != id) each,
    ]);
    notifyListeners();
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _changes.removeListener(_follow);
    super.dispose();
  }
}

/// Whether a talk that stopped or finished has been quiet long enough to move
/// under *Earlier*.
bool talkIsEarlier(Thread thread, DateTime now) {
  if (thread.state != ThreadState.threadClosed) return false;
  final at = DateTime.tryParse(thread.activeAt);
  return at != null && now.difference(at) > talkEarlierAfter;
}

/// A talk as the asks and the transcript name it. Its id is the agent's
/// session, which is what a request is answered under.
ThreadRef talkRef(String host, Thread thread) => ThreadRef(
  host: host,
  id: thread.sessionID ?? '',
  project: '',
  title: thread.title,
  kind: ThreadKind.session,
  status: switch (thread.state) {
    ThreadState.threadAsking ||
    ThreadState.threadPlansReady => ThreadStatus.needsYou,
    ThreadState.threadWorking => ThreadStatus.running,
    ThreadState.threadFailed => ThreadStatus.failed,
    ThreadState.threadIdle ||
    ThreadState.threadClosed ||
    ThreadState.unknown => ThreadStatus.idle,
  },
  headline: thread.line,
  lastActive: DateTime.tryParse(thread.activeAt) ?? DateTime(1970),
  talkId: thread.id,
);
