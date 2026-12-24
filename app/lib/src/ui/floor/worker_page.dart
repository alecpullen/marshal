import '../../model/factory_store.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/work_item_model.dart' show WorkerState, roleWords;
import '../../model/worker_follow.dart';
import '../kit/kit.dart';
import 'followed_worker.dart';
import 'parked_transcript_body.dart';

/// Draws a running worker's live conversation. [emptyMessage] is what it says
/// before the worker has said anything.
typedef LiveWorkerBuilder = Widget Function(
  model.ThreadRef thread,
  ThreadViewState view,
  String emptyMessage,
);

/// The word for a worker that is not running, from the item's record.
String storedStateWord(FactoryWorkerRecord? record) {
  if (record == null) return 'Parked';
  return switch (recordedStateOf(record)) {
    WorkerState.parked => 'Parked',
    WorkerState.finished => 'Finished',
    WorkerState.failed => 'Failed',
    WorkerState.working || WorkerState.unknown => 'Not running',
  };
}

/// One worker opened as a page: its live conversation while it runs, and the
/// transcript it saved, under its own name and state, when it does not.
class WorkerPage extends StatelessWidget {
  const WorkerPage({
    super.key,
    required this.host,
    required this.id,
    required this.view,
    required this.density,
    required this.now,
    this.factory,
    this.parkedTranscriptFor,
    this.live,
    this.onOpenChanges,
    this.barless = false,
  });

  /// Whether nothing above this page draws a running worker's name and state:
  /// inside a work item's page a wide window keeps the item's own top bar.
  final bool barless;

  /// The host whose daemon holds the worker's item.
  final String host;

  /// The worker's agent or session id.
  final String id;

  /// The reading position, kept while the worker starts or parks.
  final ThreadViewState view;
  final Density density;
  final DateTime now;
  final FactoryStore? factory;
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;
  final LiveWorkerBuilder? live;
  final void Function(String host, String itemID)? onOpenChanges;

  Widget _unreadable(String reason) => Center(
    child: SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: StateMessage.unreadable(
        what: 'The worker’s transcript',
        reason: reason,
      ),
    ),
  );

  Widget _live(FactoryWorkerRecord? record) {
    final build = live;
    if (build == null || record == null) {
      return _unreadable(
        'This Studio has no live transcript to read for this worker.',
      );
    }
    return build(
      workerThreadOf(host, record, now),
      view,
      workerWaitingWords(record),
    );
  }

  @override
  Widget build(BuildContext context) {
    final record = factory == null
        ? null
        : factoryWorkerIn(factory!.items(host: host), id);
    final agentID = record?.worker.agentID ?? id;
    final parked = parkedTranscriptFor;
    if (parked == null) {
      return record != null && recordedStateOf(record) == WorkerState.working
          ? _live(record)
          : _unreadable('This Studio cannot read a worker’s transcript.');
    }
    return FollowedWorker(
      key: ValueKey('followed-worker:$host/$agentID'),
      create: () => WorkerFollower(
        host: host,
        id: agentID,
        factory: factory,
        store: parked(host, agentID),
      ),
      builder: (context, follower) {
        final store = follower.store;
        final record = follower.record;
        final isLive = store.status == ParkedTranscriptStatus.live;
        final placed = (record?.item.placement?.name ?? '').trim();
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (record != null &&
                (!isLive ||
                    barless &&
                        MediaQuery.sizeOf(context).width >= Layout.narrow))
              _header(context, record, running: isLive),
            Expanded(
              key: const ValueKey('worker-body'),
              child: ParkedTranscriptBody(
                store: store,
                view: view,
                density: density,
                now: now,
                host: placed.isEmpty ? host : placed,
                what: 'The worker’s transcript',
                stateWord: storedStateWord(record),
                factory: factory,
                onOpenChanges: onOpenChanges,
                home: record == null
                    ? null
                    : (host: host, project: record.item.projectRoot),
                live: () => _live(record),
              ),
            ),
          ],
        );
      },
    );
  }

  /// Who the worker is and where it stands.
  Widget _header(
    BuildContext context,
    FactoryWorkerRecord record, {
    required bool running,
  }) {
    final e = Ember.of(context);
    final (:item, :worker) = record;
    final title = item.title.trim().isEmpty ? item.id : item.title.trim();
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s12,
        Space.s4,
        Space.s12,
        Space.s8,
      ),
      child: Row(
        children: [
          Dot(switch (recordedStateOf(record)) {
            WorkerState.failed => Status.failed,
            WorkerState.finished => Status.ready,
            _ => running ? Status.running : Status.idle,
          }),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Tip(
              message: '${roleWords(worker.role)} · $title',
              child: Text(
                '${roleWords(worker.role)} · $title',
                style: e.title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ),
        ],
      ),
    );
  }
}
