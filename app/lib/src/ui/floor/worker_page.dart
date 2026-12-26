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
    this.onBack,
  });

  /// Closes the worker inside a work item's page. It is drawn as *Back to
  /// activity*, except on a phone over a running worker, whose conversation
  /// has its own top bar and Back.
  final VoidCallback? onBack;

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

  /// [child] under the way back to the item, when there is one to draw.
  Widget _closable(BuildContext context, Widget child, {bool live = false}) {
    final back = onBack;
    final phone = MediaQuery.sizeOf(context).width < Layout.narrow;
    // The button keeps its place in the tree when it goes, so a worker that
    // starts or parks keeps the body's state.
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (back == null || live && phone)
          const SizedBox.shrink()
        else
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Layout.pageSide,
              Layout.pageTop,
              Layout.pageSide,
              Space.s8,
            ),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Back to activity',
                icon: Glyphs.chevron_left,
                onTap: back,
              ),
            ),
          ),
        Expanded(child: child),
      ],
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
      final running =
          record != null && recordedStateOf(record) == WorkerState.working;
      return _closable(
        context,
        running
            ? _live(record)
            : _unreadable('This Studio cannot read a worker’s transcript.'),
        live: running,
      );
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
        final recordedLive =
            record != null &&
            recordedStateOf(record) == WorkerState.working &&
            live != null;
        final isLive =
            store.status == ParkedTranscriptStatus.live ||
            (store.status == ParkedTranscriptStatus.loading && recordedLive);
        final placed = (record?.item.placement?.name ?? '').trim();
        final page = Column(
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
                recordedLive: recordedLive,
                home: record == null
                    ? null
                    : (host: host, project: record.item.projectRoot),
                live: () => _live(record),
              ),
            ),
          ],
        );
        return onBack == null ? page : _closable(context, page, live: isLive);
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
    final name = '${roleWords(worker.role)} · $title';
    final dot = Dot(switch (recordedStateOf(record)) {
      WorkerState.failed => Status.failed,
      WorkerState.finished => Status.ready,
      _ => running ? Status.running : Status.idle,
    });
    final scope = TopBarScope.maybeOf(context);
    if (onBack == null &&
        MediaQuery.sizeOf(context).width < Layout.narrow &&
        scope != null) {
      return scope.bar(
        title: name,
        subtitle: storedStateWord(record),
        extras: [dot],
      );
    }
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s12,
        Space.s4,
        Space.s12,
        Space.s8,
      ),
      child: Row(
        children: [
          dot,
          const SizedBox(width: Space.s8),
          Expanded(
            child: Tip(
              message: name,
              child: Text(
                name,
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
