import '../../model/factory_priority.dart';
import '../../model/floor_model.dart';
import '../../model/thread_ref.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../factory/priority_control.dart';
import '../kit/kit.dart';

/// The fold key the queue page's Order graph is remembered under, beside the
/// Floor's attention list and worker rack folds (factory queue page D2).
const floorQueueGraphKey = 'queue:graph';

/// The Floor's queue view (queue spec §8, factory queue page D2): who holds
/// each lane, what starts next in the bridge's claim order, what is blocked
/// and what would unblock it, the queued orders in rank order with the reason
/// each one waits, and the order graph in a collapsible section.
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
    this.onMoveToTop,
    this.onMoveToBottom,
    this.moveFailure,
    this.onOpenOrder,
    this.onShowBays,
    this.orderGraphFolded = false,
    this.onToggleOrderGraph,
    this.chainItem,
    this.onSelectChainItem,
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

  /// Leaves the queue for the assembly line.
  final VoidCallback? onShowBays;

  /// Whether the Order graph section is folded. The screen resolves this from
  /// the person's choice, or from the default (closed above about twenty
  /// nodes).
  final bool orderGraphFolded;

  /// Folds or unfolds the Order graph section.
  final VoidCallback? onToggleOrderGraph;

  /// The item whose chain the order graph highlights (wide) or draws (narrow),
  /// or null for none (factory queue page D3). The Floor keeps the choice, so
  /// a pick on a phone survives the screen's rebuilds.
  final String? chainItem;

  /// Picks an item for the order graph's chain, or clears it with null.
  final ValueChanged<String?>? onSelectChainItem;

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
    final next = model.queueNext;
    final host = model.queueHost ?? '';

    final sections = <Widget>[];
    void section(Widget child) {
      if (sections.isNotEmpty) {
        sections.add(const SizedBox(height: Space.s16));
      }
      sections.add(child);
    }

    if (model.lanes.isNotEmpty) section(_lanes(context, model.lanes));
    if (next != null && next.isNotEmpty) {
      section(_upNext(context, next, host));
    }
    if (model.queueBlocked.isNotEmpty) {
      section(_blocked(context, model.queueBlocked, host));
    }
    if (waiting.isEmpty) {
      section(_empty(context));
    } else {
      section(_allQueued(context, waiting));
    }
    final isolated = model.queueIsolated;
    if (nodes.isNotEmpty || isolated.isNotEmpty) {
      section(_orderGraph(context, nodes, edges, isolated));
    }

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
        ...sections,
      ],
    );
  }

  /// Lanes: one row per lane, who holds it, its step in words and how long it
  /// has held. A free lane says so.
  Widget _lanes(BuildContext context, List<FloorLaneSlot> lanes) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        _heading(context, 'Lanes', count: lanes.length),
        _rows(context, [for (final lane in lanes) _laneRow(context, lane)]),
      ],
    );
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
                  lane.filled ? (lane.title ?? lane.itemID!) : 'Free',
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: lane.filled ? e.bodyStrong : e.body.tint(e.muted),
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
  ) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        _heading(context, 'Up next', count: next.length),
        _rows(context, [for (final row in next) _nextRow(context, row, host)]),
      ],
    );
  }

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
  ) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        _heading(context, 'Blocked', count: blocked.length),
        _rows(context, [
          for (final row in blocked) _blockedRow(context, row, host),
        ]),
      ],
    );
  }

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

  /// All queued: priority's ranked list, with tier headers and a row menu that
  /// carries its priority choices and Move to top/bottom.
  Widget _allQueued(BuildContext context, List<FloorQueueRow> waiting) {
    final e = Ember.of(context);
    final canMenu =
        onSetPriority != null || onMoveToTop != null || onMoveToBottom != null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          children: [
            Expanded(child: Label('All queued', count: waiting.length)),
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
                group: row.showTierGroup ? row.priority.effective.label : null,
                trailing: canMenu
                    ? PriorityPickerMenu(
                        info: row.priority,
                        compact: true,
                        onSelect: onSetPriority == null
                            ? null
                            : (priority) =>
                                  onSetPriority!(row.itemID, priority),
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
                    : (row.priority.isNotable
                          ? PriorityPill(row.priority)
                          : null),
                onTap: _rowTap(context, model.queueHost ?? '', row.itemID),
              ),
          ],
          onMove: onMove == null ? null : _moved,
          empty: 'Nothing is queued',
          gripTooltip: 'Drag to rank this work item',
        ),
      ],
    );
  }

  /// What tapping a queue row does: on a phone it picks the item for the
  /// order graph's chain (factory queue page D3) — opening an item linked to
  /// nothing, which is a chip and never a node, since a pick would show no
  /// chain; on a wider screen it opens the item.
  VoidCallback? _rowTap(BuildContext context, String host, String itemID) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final select = onSelectChainItem;
    final isolated = model.queueIsolated.any((chip) => chip.itemID == itemID);
    if (narrow && select != null && !isolated) return () => select(itemID);
    final open = onOpenOrder;
    return open == null ? null : () => open(host, itemID);
  }

  /// The order graph in a collapsible section, last on the page: the orders
  /// linked to nothing as a compact strip of chips above it, then the graph
  /// itself (factory queue page D3).
  Widget _orderGraph(
    BuildContext context,
    List<FloorQueueNode> nodes,
    List<FloorQueueEdge> edges,
    List<FloorQueueIsolated> isolated,
  ) {
    final e = Ember.of(context);
    final folded = orderGraphFolded;
    final host = model.queueHost ?? '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Surface.flush(
          level: SurfaceLevel.bg,
          bordered: false,
          radius: Radii.bar,
          onTap: onToggleOrderGraph,
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Sizes.touch),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Icon(
                  folded ? Glyphs.chevron_right : Glyphs.chevron_down,
                  size: Sizes.iconRow,
                  color: e.muted,
                ),
                const SizedBox(width: Space.s8),
                Expanded(
                  child: Text(
                    'Order graph',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.bodyStrong,
                  ),
                ),
                const SizedBox(width: Space.s6),
                Text('${nodes.length}', style: e.monoSmall.tint(e.muted)),
              ],
            ),
          ),
        ),
        if (!folded) ...[
          const SizedBox(height: Space.s8),
          if (isolated.isNotEmpty) ...[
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
            if (nodes.isNotEmpty) const SizedBox(height: Space.s16),
          ],
          if (nodes.isNotEmpty)
            DagCanvas(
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
                    statusWord: node.statusWord.isEmpty
                        ? null
                        : node.statusWord,
                    chain: node.chain,
                    onOpen: onOpenOrder != null
                        ? () => onOpenOrder!(host, node.itemID)
                        : null,
                  ),
              ],
              edges: [
                for (final edge in edges)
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
        ],
      ],
    );
  }

  Widget _heading(BuildContext context, String title, {int? count}) => Padding(
    padding: const EdgeInsets.only(bottom: Space.s8),
    child: Label(title, count: count),
  );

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
