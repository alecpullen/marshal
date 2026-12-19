import '../../model/factory_priority.dart';
import '../../model/floor_model.dart';
import '../../model/thread_ref.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../factory/priority_control.dart';
import '../kit/kit.dart';

/// The queue's views, in navigation order. Each view keeps its own scroll
/// position and draws only the rows the operator asked to see.
enum FloorQueueView { waiting, next, blocked, lanes, graph }

/// The queue's current view. Ranking, claim order and lane ownership come
/// from the bridge; opening a different view changes only what is shown.
class FloorQueue extends StatelessWidget {
  const FloorQueue({
    super.key,
    required this.model,
    this.view = FloorQueueView.waiting,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onMove,
    this.onSetPriority,
    this.onMoveToTop,
    this.onMoveToBottom,
    this.moveFailure,
    this.onOpenOrder,
    required this.onShowList,
    required this.onShowWaiting,
    this.chainItem,
    this.onSelectChainItem,
  });

  final FloorModel model;
  final FloorQueueView view;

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

  /// Moves an order to the top or bottom of its effective tier — the `rank`
  /// command naming that tier's first or last item (factory queue page D2).
  final void Function(String itemID)? onMoveToTop;
  final void Function(String itemID)? onMoveToBottom;

  /// Why the last move was refused, in the bridge's words. The rows stay where
  /// the scheduler has them, so without it a refused drag looks like one that
  /// was never made.
  final String? moveFailure;

  /// Opens one order, by the host it belongs to and its id.
  final void Function(String host, String itemID)? onOpenOrder;

  /// Returns to the Floor list or the queue's ranked work.
  final VoidCallback onShowList;
  final VoidCallback onShowWaiting;

  /// The selected dependency chain, held across Queue views by the Floor.
  final String? chainItem;
  final ValueChanged<String?>? onSelectChainItem;

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state == null || state == StateKind.stale || state == StateKind.empty) {
      return _queue(context);
    }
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
    final next = model.queueNext;
    final host = model.queueHost ?? '';
    final section = switch (view) {
      FloorQueueView.waiting =>
        model.queue.isEmpty
            ? _empty(context)
            : _allQueued(context, model.queue),
      FloorQueueView.next =>
        next == null
            ? _emptyView('This host does not report what starts next.')
            : next.isEmpty
            ? _emptyView('No work is ready to start.')
            : _upNext(context, next, host),
      FloorQueueView.blocked =>
        model.queueBlocked.isEmpty
            ? _emptyView('No work is blocked.')
            : _blocked(context, model.queueBlocked, host),
      FloorQueueView.lanes =>
        model.hostRacks.isNotEmpty
            ? _hostRacks(context, model.hostRacks)
            : model.lanes.isEmpty
            ? _emptyView('No lanes are available.')
            : _lanes(context, model.lanes),
      FloorQueueView.graph => _orderGraph(context),
    };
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
        if (view == FloorQueueView.waiting && moveFailure != null) ...[
          Box(
            tone: BoxTone.failing,
            child: Text(
              'The work item was not moved: $moveFailure',
              style: e.body,
            ),
          ),
          const SizedBox(height: Space.s12),
        ],
        section,
      ],
    );
  }

  /// The rack grouped by host (multi-host factory design H9, decision 1): each
  /// group is headed by the host's name, whether the home can reach it and
  /// what its last capacity report said it can run, then the host's own lanes
  /// in the host's own numbering.
  ///
  /// A single-host factory draws the rack alone, with no group heading
  /// ([FloorModel.hostRacks] is empty for it).
  Widget _hostRacks(BuildContext context, List<FloorHostRack> racks) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final (index, rack) in racks.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s16),
          _hostRackGroup(context, rack, e),
        ],
      ],
    );
  }

  Widget _hostRackGroup(BuildContext context, FloorHostRack rack, Ember e) {
    final name = rack.host.trim().isEmpty ? 'This host' : rack.host;
    final since = rack.unreachableSince;
    final laneFacts = rack.hasLanes
        ? rack.held == 0
              ? '${rack.lanes.length} ${rack.lanes.length == 1 ? 'lane' : 'lanes'} · none held'
              : '${rack.lanes.length} ${rack.lanes.length == 1 ? 'lane' : 'lanes'} · ${rack.held} held'
        : 'no lanes set';
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Padding(
            padding: const EdgeInsets.all(Space.s12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.baseline,
                  textBaseline: TextBaseline.alphabetic,
                  children: [
                    Expanded(
                      child: Text(
                        name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.bodyStrong,
                      ),
                    ),
                    const SizedBox(width: Space.s8),
                    Text(
                      laneFacts,
                      maxLines: 1,
                      style: e.small.tint(e.muted),
                    ),
                  ],
                ),
                const SizedBox(height: Space.s2),
                Text(
                  since != null
                      ? 'Unreachable since ${exactTimeLabel(since)}: its items '
                            'wait, and no effect is sent to it'
                      : 'Reachable',
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(since != null ? e.err : e.muted),
                ),
                const SizedBox(height: Space.s2),
                Text(
                  rack.capacityWords,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(e.muted),
                ),
              ],
            ),
          ),
          const Hairline(),
          if (rack.hasLanes) ...[
            for (final (index, entry)
                in _laneEntries(context, rack.lanes).indexed) ...[
              if (index > 0) const Hairline(),
              entry,
            ],
          ] else
            Padding(
              padding: const EdgeInsets.symmetric(
                horizontal: Space.s12,
                vertical: Space.s8,
              ),
              child: Text(
                'No lanes are set for this host, so nothing is placed on it.',
                style: e.small.tint(e.muted),
              ),
            ),
        ],
      ),
    );
  }

  /// Occupied lanes show their holder and step. Free lane numbers share a
  /// single row so a large idle host does not push the queue off screen.
  Widget _lanes(BuildContext context, List<FloorLaneSlot> lanes) =>
      _rows(context, _laneEntries(context, lanes));

  List<Widget> _laneEntries(
    BuildContext context,
    List<FloorLaneSlot> lanes,
  ) {
    final free = lanes.where((lane) => !lane.filled).toList();
    final e = Ember.of(context);
    return <Widget>[
      for (final lane in lanes)
        if (lane.filled) _laneRow(context, lane),
      if (free.isNotEmpty)
        _row(
          context,
          child: Wrap(
            spacing: Space.s8,
            runSpacing: Space.s4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text(
                free.length == 1 ? 'Free' : '${free.length} free',
                style: e.small.tint(e.muted),
              ),
              for (final lane in free) Pill('L${lane.number}'),
            ],
          ),
        ),
    ];
  }

  Widget _laneRow(BuildContext context, FloorLaneSlot lane) {
    final e = Ember.of(context);
    final open = lane.filled && onOpenOrder != null && lane.itemID != null
        ? () => onOpenOrder!(lane.host, lane.itemID!)
        : null;
    final facts = [
      if (lane.step.trim().isNotEmpty) lane.step.trim(),
      if (lane.heldFor.trim().isNotEmpty) lane.heldFor.trim(),
    ].join(' · ');
    final factsText = Text(
      facts,
      maxLines: 2,
      overflow: TextOverflow.ellipsis,
      style: e.small.tint(e.muted),
    );
    return _row(
      context,
      onTap: open,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: Space.s24,
            child: Text(
              'L${lane.number}',
              maxLines: 1,
              style: e.monoSmall.tint(e.faint),
            ),
          ),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  lane.title ?? lane.itemID ?? '',
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
                if (facts.isNotEmpty) ...[
                  const SizedBox(height: Space.s2),
                  if (lane.heldSince case final since?)
                    Tip(
                      message: 'Held since ${exactTimeLabel(since)}',
                      child: factsText,
                    )
                  else
                    factsText,
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }

  /// Up next: the bridge's claim order, numbered, with each row's step and
  /// effective tier. The first free-lanes rows start on the next pass.
  Widget _upNext(
    BuildContext context,
    List<FloorQueueNextRow> next,
    String host,
  ) => _rows(context, [for (final row in next) _nextRow(context, row, host)]);

  Widget _nextRow(BuildContext context, FloorQueueNextRow row, String host) {
    final e = Ember.of(context);
    final open = _rowTap(context, host, row.itemID);
    return _row(
      context,
      onTap: open,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: Space.s24,
            child: Text(
              '${row.rank}',
              maxLines: 1,
              style: e.monoSmall.tint(e.faint),
            ),
          ),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  row.title,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.bodyStrong,
                ),
                const SizedBox(height: Space.s2),
                Text(
                  row.step,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(e.muted),
                ),
                const SizedBox(height: Space.s6),
                Wrap(
                  spacing: Space.s6,
                  runSpacing: Space.s4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    if (row.priority.isNotable)
                      PriorityPill(row.priority)
                    else
                      Pill(row.priority.effective.label),
                    Pill(row.nextPass ? 'next pass' : 'when a lane frees'),
                  ],
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  /// Blocked: owned orders waiting on something other than a lane or a person,
  /// worded as what unblocks them. A row opens its item; the links below open
  /// the items it waits on.
  Widget _blocked(
    BuildContext context,
    List<FloorQueueBlocked> blocked,
    String host,
  ) => _rows(context, [
    for (final row in blocked) _blockedRow(context, row, host),
  ]);

  Widget _blockedRow(BuildContext context, FloorQueueBlocked row, String host) {
    final e = Ember.of(context);
    final open = _rowTap(context, host, row.itemID);
    return _row(
      context,
      onTap: open,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            row.title,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: e.bodyStrong,
          ),
          const SizedBox(height: Space.s2),
          Text(row.reason, style: e.small.tint(e.muted)),
          if (row.waitsOn.isNotEmpty && onOpenOrder != null) ...[
            const SizedBox(height: Space.s6),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s4,
              children: [
                for (final on in row.waitsOn)
                  Btn(
                    'Open ${on.title}',
                    onTap: () => onOpenOrder!(host, on.itemID),
                  ),
              ],
            ),
          ],
        ],
      ),
    );
  }

  /// Waiting work in scheduler rank order, with each row's own controls.
  Widget _allQueued(BuildContext context, List<FloorQueueRow> waiting) {
    final canMenu =
        onSetPriority != null || onMoveToTop != null || onMoveToBottom != null;
    return RankedList(
      items: [
        for (final row in waiting)
          RankedItem(
            id: row.itemID,
            rank: row.rank,
            title: row.title,
            reason: row.reason,
            // Tier headers appear only when some row is above normal,
            // keeping an unprioritized queue exactly as it was (D8).
            group: row.showTierGroup ? row.priority.effective.label : null,
            trailing: canMenu
                ? PriorityPickerMenu(
                    info: row.priority,
                    compact: true,
                    onSelect: onSetPriority == null
                        ? null
                        : (priority) => onSetPriority!(row.itemID, priority),
                    extraChoices: [
                      if (onMoveToTop != null)
                        MenuChoice(
                          'Move to top',
                          'Moves to the top of its '
                              '${row.priority.effective.label.toLowerCase()} '
                              'tier',
                          onSelect: () => onMoveToTop!(row.itemID),
                        ),
                      if (onMoveToBottom != null)
                        MenuChoice(
                          'Move to bottom',
                          'Moves to the bottom of its '
                              '${row.priority.effective.label.toLowerCase()} '
                              'tier',
                          onSelect: () => onMoveToBottom!(row.itemID),
                        ),
                    ],
                  )
                : (row.priority.isNotable ? PriorityPill(row.priority) : null),
            onTap: _rowTap(context, model.queueHost ?? '', row.itemID),
          ),
      ],
      onMove: onMove == null ? null : _moved,
      empty: 'Nothing is queued',
      gripTooltip: 'Drag to rank this work item',
    );
  }

  VoidCallback? _rowTap(BuildContext context, String host, String itemID) {
    final select = onSelectChainItem;
    if (select != null &&
        MediaQuery.sizeOf(context).width < Layout.narrow &&
        model.queueNodes.any((node) => node.itemID == itemID)) {
      return () => select(itemID);
    }
    final open = onOpenOrder;
    return open == null ? null : () => open(host, itemID);
  }

  Widget _orderGraph(BuildContext context) {
    final nodes = model.queueNodes;
    final isolated = model.queueIsolated;
    if (nodes.isEmpty && isolated.isEmpty) {
      return _emptyView('No queue dependencies to show.');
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
              Label('Not linked to anything', count: isolated.length),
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

  /// A bordered group of rows separated by hairlines, as the kit's lists are
  /// (design-system.md §5: only the kit's `Box` carries a border).
  Widget _rows(BuildContext context, List<Widget> rows) => Box.flush(
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < rows.length; i++) ...[
          if (i > 0) const Hairline(),
          rows[i],
        ],
      ],
    ),
  );

  /// One pressable row of a section: the hover fill, pointer and focus ring
  /// the kit's `Surface` gives a row, over the row's own padding.
  Widget _row(
    BuildContext context, {
    required Widget child,
    VoidCallback? onTap,
  }) {
    final padded = Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s12,
        vertical: Space.s8,
      ),
      child: child,
    );
    if (onTap == null) return padded;
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      onTap: onTap,
      child: padded,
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

  Widget _empty(BuildContext context) => StateMessage.empty(
    message: stateDetail ?? 'Nothing is queued',
    action: StateAction('Show list', onTap: onShowList),
  );

  Widget _emptyView(String message) => StateMessage.empty(
    message: message,
    action: StateAction('Show waiting work', onTap: onShowWaiting),
  );
}

Status _status(ThreadStatus s) => switch (s) {
  ThreadStatus.needsYou => Status.needsYou,
  ThreadStatus.running => Status.running,
  ThreadStatus.ready => Status.ready,
  ThreadStatus.failed => Status.failed,
  ThreadStatus.idle => Status.idle,
};
