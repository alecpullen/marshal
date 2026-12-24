import 'dart:async';

import '../client/contract.g.dart';
import 'factory_store.dart';
import 'parked_transcript_store.dart';
import 'thread_ref.dart';
import 'thread_view_state.dart';
import 'work_item_model.dart';

// The wire types a worker's screen reads, re-exported so `ui/` need not reach
// into `client/` (test/boundary_test.dart).
export '../client/contract.g.dart' show FactoryItem, FactoryWorker;

/// One factory worker and the item that owns it, as the store holds them.
typedef FactoryWorkerRecord = ({FactoryItem item, FactoryWorker worker});

/// The worker [id] names among [items], by its agent or its session; null when
/// none of them records it.
FactoryWorkerRecord? factoryWorkerIn(Iterable<FactoryItem> items, String id) {
  if (id.isEmpty) return null;
  for (final item in items) {
    for (final worker in item.workers) {
      if (worker.agentID == id || worker.sessionID == id) {
        return (item: item, worker: worker);
      }
    }
  }
  return null;
}

/// The state the item's record supports for [record]'s worker.
WorkerState recordedStateOf(FactoryWorkerRecord record) =>
    workerStateOf(record.item, record.worker);

/// What changes when a worker starts, parks or moves on: the signal to ask the
/// transcript route again.
String workerSignature(FactoryWorkerRecord record) {
  final (:item, :worker) = record;
  String step = '';
  for (final effect in item.effects.reversed) {
    if (effect.workerRole != worker.role) continue;
    step = '${effect.id}/${effect.status}';
    break;
  }
  return '${worker.parked}|$step|${item.state}';
}

/// What a running worker with an empty transcript is waiting on, in words. It
/// says only what the item records.
///
/// The record holds no start time for the automated review, so no duration is
/// claimed.
String workerWaitingWords(FactoryWorkerRecord record) {
  final (:item, :worker) = record;
  final state = recordedStateOf(record);
  if (state == WorkerState.finished || state == WorkerState.failed) {
    return 'This worker has not said anything.';
  }
  final newest = item.workers.lastWhere(
    (other) => other.role == worker.role,
    orElse: () => worker,
  );
  final run = item.rounds.isEmpty ? null : item.rounds.last.ocrRun;
  if (worker.role == 'reviewer' &&
      newest.agentID == worker.agentID &&
      run?.state == 'running') {
    return 'The automated review is running first. The reviewer starts when '
        'it is done.';
  }
  return 'Starting';
}

/// The thread a running worker's live conversation is read as.
///
/// Its session lives on the host its item was placed on, not on the daemon
/// that holds the item's record (multi-host factory design H9, decision 3).
ThreadRef workerThreadOf(
  String host,
  FactoryWorkerRecord record,
  DateTime now,
) {
  final (:item, :worker) = record;
  final title = item.title.trim().isEmpty ? item.id : item.title.trim();
  final placed = (item.placement?.name ?? '').trim();
  return ThreadRef(
    host: placed.isEmpty ? host : placed,
    id: worker.sessionID.isNotEmpty ? worker.sessionID : worker.agentID,
    project: item.projectRoot,
    title: '${roleWords(worker.role)} · $title',
    kind: ThreadKind.agent,
    status: switch (recordedStateOf(record)) {
      WorkerState.finished => ThreadStatus.ready,
      WorkerState.failed => ThreadStatus.failed,
      _ => ThreadStatus.running,
    },
    headline: '',
    lastActive: now,
  );
}

/// Asks a factory worker's transcript route where the worker can be read, and
/// keeps asking: when the item records a move, and now and then while the
/// screen is open, so a worker that starts or parks is followed without a
/// reload.
///
/// Every way of opening a worker goes through this. A worker that is not
/// running is never read as a session, which the daemon refuses.
class WorkerFollower {
  WorkerFollower({
    required this.host,
    required this.id,
    required this.store,
    this.factory,
    Density density = Density.reading,
  }) : view = ThreadViewState()..density = density;

  /// The host whose daemon holds the worker's item.
  final String host;

  /// The worker's agent or session id.
  final String id;

  /// The route's store, which this follower owns.
  final ParkedTranscriptStore store;

  final FactoryStore? factory;

  /// The reading position the live and saved views of this worker share.
  final ThreadViewState view;

  /// How often the route is asked again when the item records no move: a
  /// runtime can start a moment after the step that says it will.
  static const every = Duration(seconds: 15);

  Timer? _timer;
  bool _disposed = false;
  String? _seen;

  /// The item held open so the record carries its steps.
  String? _held;

  /// The worker as the factory store holds it now.
  FactoryWorkerRecord? get record {
    final factory = this.factory;
    if (factory == null) return null;
    final found = factoryWorkerIn(factory.items(host: host), id);
    if (found == null) return null;
    final full = factory.byId(host, found.item.id);
    return full == null ? found : factoryWorkerIn([full], id) ?? found;
  }

  void start() {
    final now = record;
    if (now != null) _seen = workerSignature(now);
    factory?.addListener(_moved);
    _timer = Timer.periodic(every, (_) => _again());
    // A screen starts this while it is being built, and both calls can notify.
    scheduleMicrotask(() {
      if (_disposed) return;
      if (store.status == ParkedTranscriptStatus.loading) {
        unawaited(store.load());
      }
      if (now != null) {
        _held = now.item.id;
        factory?.open(host, now.item.id);
      }
    });
  }

  void _moved() {
    final now = record;
    if (now == null) return;
    final signature = workerSignature(now);
    if (signature == _seen) return;
    final first = _seen == null;
    _seen = signature;
    if (!first) unawaited(store.reload());
  }

  void _again() {
    final state = record?.item.state;
    // A finished item's stored transcript does not move any more.
    if ((state == 'closed' || state == 'discarded') &&
        store.status == ParkedTranscriptStatus.ready) {
      return;
    }
    unawaited(store.reload());
  }

  void dispose() {
    _disposed = true;
    _timer?.cancel();
    factory?.removeListener(_moved);
    final held = _held;
    if (held != null) factory?.close(host, held);
    store.dispose();
    view.dispose();
  }
}
