import '../../model/work_item_model.dart';
import '../kit/kit.dart';

/// The work item's Agents table (D11): each worker the factory started, with
/// its role, a model identifier, its last action and the way into its own
/// conversation.
///
/// Opening one is the host's: the row calls [onOpen] with the worker, and the
/// screen behind it opens that agent's transcript. A host that passes none
/// draws the rows as facts, which is what the read-only thread needs.
class AgentsTab extends StatelessWidget {
  const AgentsTab({super.key, required this.item, this.onOpen});

  final WorkItemView item;

  /// Opens a worker's conversation. Null leaves the rows closed.
  final void Function(WorkItemWorker worker)? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final open = onOpen;
    if (item.workers.isEmpty) {
      return StateMessage.empty(
        message:
            'No worker yet: the factory starts one when the plan is approved.',
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Agents', count: item.workers.length),
        const SizedBox(height: Space.s6),
        KitTable(
          columns: const [
            KitColumn('Role', flex: 2),
            KitColumn('Model', flex: 2),
            KitColumn('Last', flex: 3),
            KitColumn('Time', flex: 1, end: true),
          ],
          rows: [
            for (final worker in item.workers)
              KitRow(
                onTap: open == null ? null : () => open(worker),
                [
                  Row(
                    children: [
                      Dot(_statusOf(worker.state)),
                      const SizedBox(width: Space.s6),
                      Flexible(
                        child: Text(
                          worker.words,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: e.bodyStrong,
                        ),
                      ),
                    ],
                  ),
                  Text(
                    worker.agentID,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.mono,
                  ),
                  Text(
                    worker.stateWords,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
                  Text('—', style: e.mono.tint(e.faint)),
                ],
              ),
          ],
        ),
      ],
    );
  }

  static Status _statusOf(WorkerState state) => switch (state) {
    WorkerState.working => Status.running,
    WorkerState.finished => Status.ready,
    WorkerState.failed => Status.failed,
    WorkerState.parked => Status.idle,
    WorkerState.unknown => Status.idle,
  };
}
