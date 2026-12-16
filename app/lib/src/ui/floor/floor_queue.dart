import '../../model/factory_priority.dart';
import '../../model/floor_model.dart';
import '../../model/thread_ref.dart';
import '../factory/priority_control.dart';
import '../kit/kit.dart';

/// The Floor's queue view (queue spec §8): the queued and running orders and
/// the edges between them, above the waiting orders in rank order with the
/// reason each one waits.
///
/// It is a reader of the projection [FloorModel] already holds and of the
/// callbacks its host gives it: a move is reported as the row that moved and
/// the neighbour it goes beside, which is exactly what `QueueModel.move`
/// takes. Nothing here sorts the queue — the rank is the scheduler's.
class FloorQueue extends StatelessWidget {
  const FloorQueue({
    super.key,
    required this.model,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onMove,
    this.onSetPriority,
    this.moveFailure,
    this.onOpenOrder,
    this.onShowBays,
  });

  final FloorModel model;

  /// The queue read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws the queue.
  final StateKind? state;

  /// The state's words: what failed, or that nothing is queued.
  final String? stateDetail;

  /// How old the queue read is, when it is stale.
  final String? staleAge;

  /// Reads the queue again.
  final VoidCallback? onRetry;

  /// Moves an order beside [before] or [after] — the `rank` command.
  final void Function(String itemID, {String? before, String? after})? onMove;

  /// Moves an order into a priority tier — the `set_priority` command
  /// (factory queue priority D5, D8). Null leaves each row's priority as a
  /// quiet fact instead of a menu.
  final void Function(String itemID, FactoryPriority priority)? onSetPriority;

  /// Why the last move was refused, in the bridge's words. The rows stay where
  /// the scheduler has them, so without it a refused drag looks like one that
  /// was never made.
  final String? moveFailure;

  /// Opens one order, by the host it belongs to and its id.
  final void Function(String host, String itemID)? onOpenOrder;

  /// Leaves the queue for the assembly line.
  final VoidCallback? onShowBays;

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state == null || state == StateKind.stale) return _queue(context);
    return switch (state) {
      StateKind.empty => _empty(context),
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.error => StateMessage.error(
        message: stateDetail ?? 'The queue could not be read.',
        retry: StateAction('Try again', onTap: onRetry ?? () {}),
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: model.queueHost ?? 'This host',
        lastSeen: staleAge,
        action: onRetry != null
            ? StateAction('Try again', onTap: onRetry!)
            : null,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: model.queueHost,
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Queue',
        note: 'Not built yet.',
      ),
      // Handled above: the queue is drawn, marked with how old it is.
      StateKind.stale => const SizedBox.shrink(),
    };
  }

  Widget _queue(BuildContext context) {
    final e = Ember.of(context);
    final waiting = model.queue;
    final nodes = model.queueNodes;
    final nodesByID = {for (final node in nodes) node.itemID: node};
    final edges = [
      for (final edge in model.queueEdges)
        if (nodesByID.containsKey(edge.from) && nodesByID.containsKey(edge.to))
          edge,
    ];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (state == StateKind.stale)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s12),
            child: StateMessage.stale(
              age: staleAge ?? '1m',
              detail: stateDetail,
            ),
          ),
        if (moveFailure case final why?) ...[
          Box(
            tone: BoxTone.failing,
            child: Text('The work item was not moved: $why', style: e.body),
          ),
          const SizedBox(height: Space.s12),
        ],
        if (nodes.isNotEmpty) ...[
          LayoutBuilder(
            builder: (context, box) => DagCanvas(
              // Needs are the order's real dependencies, so they are drawn
              // solid in `ok`; the kit's conduit dashes only a running edge
              // and has no dashed status of its own, so a not-alongside pair
              // takes `border` — the faintest line there is (§10, decision
              // 25).
              nodes: [
                for (final node in nodes)
                  DagNodeData(
                    id: node.itemID,
                    badge: node.code,
                    title: node.title,
                    status: _status(node.status),
                    layer: node.layer,
                    index: node.index,
                    workerLabel: node.workerLabel,
                    metricLabel: node.metricLabel,
                    onTap: onOpenOrder != null
                        ? () => onOpenOrder!(model.queueHost ?? '', node.itemID)
                        : null,
                  ),
              ],
              edges: [
                for (final edge in edges)
                  DagEdgeData(
                    from: edge.from,
                    to: edge.to,
                    status: edge.notAlongside ? Status.idle : Status.ready,
                  ),
              ],
              empty: 'Nothing is queued',
            ),
          ),
          const SizedBox(height: Space.s16),
        ],
        if (waiting.isEmpty)
          _empty(context)
        else ...[
          Row(
            children: [
              Expanded(child: Label('Waiting', count: waiting.length)),
              if (onMove != null && waiting.length > 1)
                Flexible(
                  child: Text(
                    'Drag a row, or use its arrows, to rank it',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    textAlign: TextAlign.end,
                    style: e.monoSmall.tint(e.faint),
                  ),
                ),
            ],
          ),
          const SizedBox(height: Space.s8),
          RankedList(
            items: [
              for (final row in waiting)
                RankedItem(
                  id: row.itemID,
                  rank: row.rank,
                  title: row.title,
                  reason: row.reason,
                  // Tier headers appear only when some row is above normal,
                  // keeping an unprioritized queue exactly as it was (D8).
                  group: row.showTierGroup
                      ? row.priority.effective.label
                      : null,
                  trailing: onSetPriority != null
                      ? PriorityPickerMenu(
                          info: row.priority,
                          compact: true,
                          onSelect: (priority) =>
                              onSetPriority!(row.itemID, priority),
                        )
                      : (row.priority.isNotable
                            ? PriorityPill(row.priority)
                            : null),
                  onTap: onOpenOrder != null
                      ? () => onOpenOrder!(model.queueHost ?? '', row.itemID)
                      : null,
                ),
            ],
            onMove: onMove == null ? null : _moved,
            empty: 'Nothing is queued',
            gripTooltip: 'Drag to rank this work item',
          ),
        ],
      ],
    );
  }

  /// Turns a move between two places into the order it goes beside, which is
  /// what the queue's `rank` command takes.
  void _moved(int from, int to) {
    final move = onMove;
    final rows = model.queue;
    if (move == null) return;
    if (from < 0 || from >= rows.length) return;
    if (to < 0 || to >= rows.length) return;
    if (from == to) return;
    final moving = rows[from].itemID;
    final beside = rows[to].itemID;
    if (to < from) {
      move(moving, before: beside);
    } else {
      move(moving, after: beside);
    }
  }

  Widget _empty(BuildContext context) {
    final retry = onRetry;
    final bays = onShowBays;
    return StateMessage.empty(
      message: stateDetail ?? 'Nothing is queued',
      action: StateAction(
        bays != null ? 'Show the assembly line' : 'Try again',
        onTap: bays ?? retry ?? () {},
      ),
    );
  }
}

Status _status(ThreadStatus s) => switch (s) {
  ThreadStatus.needsYou => Status.needsYou,
  ThreadStatus.running => Status.running,
  ThreadStatus.ready => Status.ready,
  ThreadStatus.failed => Status.failed,
  ThreadStatus.idle => Status.idle,
};
