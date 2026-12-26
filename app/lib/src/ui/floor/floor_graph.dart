import '../../model/factory_priority.dart';
import '../../model/floor_model.dart';
import '../../model/thread_ref.dart';
import '../kit/kit.dart';

/// What waits for what: the queue's dependency graph, its own states, and the
/// chips of the items linked to nothing (work-one-list N7).
class FloorGraph extends StatelessWidget {
  const FloorGraph({
    super.key,
    required this.model,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onOpenOrder,
    this.chainItem,
    this.onSelectChainItem,
  });

  final FloorModel model;

  /// The queue read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws the graph.
  final StateKind? state;
  final String? stateDetail;
  final String? staleAge;
  final VoidCallback? onRetry;
  final void Function(String host, String itemID)? onOpenOrder;
  final String? chainItem;
  final ValueChanged<String?>? onSelectChainItem;

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state == null || state == StateKind.stale || state == StateKind.empty) {
      return _graph(context);
    }
    return switch (state) {
      StateKind.empty => _empty('Nothing is queued.'),
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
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
        name: 'Order graph',
        note: 'Not built yet.',
      ),
      StateKind.stale => const SizedBox.shrink(),
    };
  }

  Widget _empty(String message) => StateMessage.empty(message: message);

  Widget _graph(BuildContext context) {
    final nodes = model.queueNodes;
    final isolated = model.queueIsolated;
    if (nodes.isEmpty && isolated.isEmpty) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.s16),
        child: Text(
          'Nothing waits for anything else.',
          style: Ember.of(context).small.tint(Ember.of(context).muted),
        ),
      );
    }
    final ids = {for (final node in nodes) node.itemID};
    final host = model.queueHost ?? '';
    final select = onSelectChainItem;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final unlinked = isolated.isEmpty
        ? null
        : Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Label(
                isolated.length == 1
                    ? '1 item is linked to nothing'
                    : '${isolated.length} items are linked to nothing',
              ),
              const SizedBox(height: Space.s8),
              Wrap(
                spacing: Space.s6,
                runSpacing: Space.s4,
                children: [
                  for (final chip in isolated)
                    Btn(
                      chip.title,
                      onTap: onOpenOrder == null
                          ? null
                          : () => onOpenOrder!(host, chip.itemID),
                    ),
                ],
              ),
            ],
          );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (state == StateKind.stale)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s12),
            child: StateMessage.stale(age: staleAge ?? '1m', detail: stateDetail),
          ),
        if (select != null && nodes.isNotEmpty && narrow) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Menu(
              choices: [
                for (final node in nodes)
                  MenuChoice(
                    node.title,
                    node.statusWord,
                    onSelect: () => select(node.itemID),
                  ),
              ],
              anchor: (context, toggle) => Btn(
                'Choose a work item',
                icon: Glyphs.chevron_down,
                onTap: toggle,
              ),
            ),
          ),
          const SizedBox(height: Space.s12),
        ],
        if (!narrow && unlinked != null) ...[
          unlinked,
          if (nodes.isNotEmpty) const SizedBox(height: Space.s16),
        ],
        if (nodes.isNotEmpty)
          DagCanvas(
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
                  statusWord: node.statusWord.isEmpty ? null : node.statusWord,
                  chain: node.chain,
                  onOpen: onOpenOrder == null
                      ? null
                      : () => onOpenOrder!(host, node.itemID),
                ),
            ],
            edges: [
              for (final edge in model.queueEdges)
                if (ids.contains(edge.from) && ids.contains(edge.to))
                  DagEdgeData(
                    from: edge.from,
                    to: edge.to,
                    status: edge.notAlongside ? Status.idle : Status.ready,
                    tracks: edge.tracks,
                  ),
            ],
            gaps: model.queueGaps,
            selected: chainItem,
            onSelected: onSelectChainItem,
            empty: 'Nothing is queued',
          ),
        if (narrow && unlinked != null) ...[
          if (nodes.isNotEmpty) const SizedBox(height: Space.s16),
          unlinked,
        ],
      ],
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
