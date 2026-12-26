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
class WorkerPage extends StatefulWidget {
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

  @override
  State<WorkerPage> createState() => _WorkerPageState();
}

class _WorkerPageState extends State<WorkerPage> {
  /// The record that opened a live conversation once the first transcript
  /// read was in flight. Once the page has drawn a live worker, it keeps that
  /// record and its header while the read is still in flight, even if the
  /// item's record moves or goes away: the daemon's answer decides from then
  /// on.
  FactoryWorkerRecord? _latchedRecord;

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
    final build = widget.live;
    if (build == null || record == null) {
      return _unreadable(
        'This Studio has no live transcript to read for this worker.',
      );
    }
    return build(
      workerThreadOf(widget.host, record, widget.now),
      widget.view,
      workerWaitingWords(record),
    );
  }

  /// [child] under the way back to the item, when there is one to draw.
  Widget _closable(BuildContext context, Widget child, {bool live = false}) {
    final back = widget.onBack;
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
    final record = widget.factory == null
        ? null
        : factoryWorkerIn(widget.factory!.items(host: widget.host), widget.id);
    final agentID = record?.worker.agentID ?? widget.id;
    final parked = widget.parkedTranscriptFor;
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
      key: ValueKey('followed-worker:${widget.host}/$agentID'),
      create: () => WorkerFollower(
        host: widget.host,
        id: agentID,
        factory: widget.factory,
        store: parked(widget.host, agentID),
      ),
      builder: (context, follower) {
        final store = follower.store;
        final record = follower.record;
        final loading = store.status == ParkedTranscriptStatus.loading;
        final workingRecord =
            record != null &&
                recordedStateOf(record) == WorkerState.working &&
                widget.live != null
            ? record
            : null;
        if (!loading) {
          _latchedRecord = null;
        } else if (workingRecord != null) {
          _latchedRecord ??= workingRecord;
        }
        final latched = loading ? _latchedRecord : null;
        final shown = latched ?? record;
        final isLive =
            store.status == ParkedTranscriptStatus.live ||
            (loading && (workingRecord != null || latched != null));
        final placed = (shown?.item.placement?.name ?? '').trim();
        final page = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (shown != null &&
                (!isLive ||
                    widget.barless &&
                        MediaQuery.sizeOf(context).width >= Layout.narrow))
              _header(context, shown, running: isLive),
            Expanded(
              key: const ValueKey('worker-body'),
              child: ParkedTranscriptBody(
                store: store,
                view: widget.view,
                density: widget.density,
                now: widget.now,
                host: placed.isEmpty ? widget.host : placed,
                what: 'The worker’s transcript',
                stateWord: storedStateWord(shown),
                factory: widget.factory,
                onOpenChanges: widget.onOpenChanges,
                recordedLive: workingRecord != null || latched != null,
                home: shown == null
                    ? null
                    : (host: widget.host, project: shown.item.projectRoot),
                live: () => _live(latched ?? record),
              ),
            ),
          ],
        );
        return widget.onBack == null
            ? page
            : _closable(context, page, live: isLive);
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
    if (widget.onBack == null &&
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
