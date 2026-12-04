import '../../model/dag_model.dart';
import '../../model/floor_model.dart';
import '../../model/overview_model.dart' show HostCapacity;
import '../../model/thread_ref.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../kit/kit.dart';
import 'floor_inspector.dart';

/// The responsive Factory Floor control plane screen (factory-floor.md §3–§4).
class FloorScreen extends StatefulWidget {
  const FloorScreen({
    super.key,
    required this.model,
    required this.now,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.onNewWorkOrder,
    this.onSelectOrder,
    this.onSelectNode,
    this.onSelectProject,
    this.onSelectHost,
    this.hostFilter,
    this.onAttachTui,
    this.onOpenTranscript,
    this.inspectorBuilder,
  });

  final FloorModel model;
  final DateTime now;
  final StateKind? state;
  final String? stateDetail;
  final String? staleAge;
  final VoidCallback? onRetry;
  final VoidCallback? onNewWorkOrder;
  final void Function(String host, String itemId)? onSelectOrder;
  final void Function(String nodeId)? onSelectNode;
  final void Function(String? project)? onSelectProject;

  /// Chooses which host's orders the floor shows, or every host when it is
  /// null (remote-studio F06): two daemons can hold work whose project roots
  /// look the same, and the floor says which one it is showing.
  final void Function(String? host)? onSelectHost;

  /// The host whose orders are showing, or null for every host. The narrow
  /// layout names it on the switcher, so the selection is never invisible.
  final String? hostFilter;
  final void Function(String command)? onAttachTui;
  final void Function(String host, String id)? onOpenTranscript;
  final Widget Function(FloorOrderSummary order, FloorDagNode node)?
  inspectorBuilder;

  @override
  State<FloorScreen> createState() => _FloorScreenState();
}

class _FloorScreenState extends State<FloorScreen> {
  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final state = widget.state;

    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth;
          final isNarrow = width < Layout.narrow;
          final isWide = width >= Layout.medium;
          final isMedium = !isNarrow && !isWide;
          final isEmpty =
              state == StateKind.empty ||
              (state == null && model.allOrders.isEmpty);

          final bar = isNarrow
              ? _narrowStatusStrip(
                  context,
                  model,
                  showPrimaryAction: !isEmpty,
                )
              : _telemetryBar(model, showPrimaryAction: !isEmpty);

          if (state == StateKind.loading ||
              state == StateKind.error ||
              state == StateKind.unavailable ||
              state == StateKind.unauthorized ||
              state == StateKind.planned) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                bar,
                Expanded(child: _centeredState(_stateMessage(state!, model))),
              ],
            );
          }

          if (isEmpty) {
            final emptyMessage = _stateMessage(StateKind.empty, model);
            final rack = model.rack.isNotEmpty ? _workerRack(model) : null;
            if (isNarrow) {
              return Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  bar,
                  Expanded(child: _centeredState(emptyMessage)),
                  ?rack,
                ],
              );
            }
            final emptyBayLayout = _bayLayout(
              _pipelineBays(model, emptyOnly: true),
              isWide: isWide,
              isMedium: isMedium,
            );
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                bar,
                Expanded(
                  child: LayoutBuilder(
                    builder: (context, area) => Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        ConstrainedBox(
                          constraints: BoxConstraints(
                            maxHeight: area.maxHeight / 2,
                          ),
                          child: SingleChildScrollView(
                            child: Padding(
                              padding: const EdgeInsets.all(Space.s16),
                              child: emptyBayLayout,
                            ),
                          ),
                        ),
                        const Hairline(),
                        Expanded(child: _centeredState(emptyMessage)),
                      ],
                    ),
                  ),
                ),
                ?rack,
              ],
            );
          }

          final bays = _pipelineBays(model);
          final bayLayout = _bayLayout(
            bays,
            isWide: isWide,
            isMedium: isMedium,
          );

          final dagSection = _dagSection(
            context,
            model,
            openSheetOnTap: !isWide,
            expandCanvas: isWide,
          );
          final rack = _workerRack(model);

          final floorBody = isWide
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(
                      child: LayoutBuilder(
                        builder: (context, area) => Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            ConstrainedBox(
                              constraints: BoxConstraints(
                                maxHeight: area.maxHeight / 2,
                              ),
                              child: SingleChildScrollView(
                                child: Padding(
                                  padding: const EdgeInsets.all(Space.s16),
                                  child: bayLayout,
                                ),
                              ),
                            ),
                            const Hairline(),
                            Expanded(child: dagSection),
                          ],
                        ),
                      ),
                    ),
                    rack,
                  ],
                )
              : SingleChildScrollView(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Padding(
                        padding: const EdgeInsets.all(Space.s16),
                        child: bayLayout,
                      ),
                      const Hairline(),
                      dagSection,
                      rack,
                    ],
                  ),
                );

          final selectedOrder = model.selectedOrder;
          final selectedNode = model.selectedNode;
          final showDockedInspector =
              isWide && selectedOrder != null && selectedNode != null;

          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              bar,
              if (state == StateKind.stale)
                Padding(
                  padding: const EdgeInsets.fromLTRB(
                    Space.s16,
                    Space.s8,
                    Space.s16,
                    0,
                  ),
                  child: Row(
                    children: [
                      Expanded(
                        child: StateMessage.stale(
                          age: widget.staleAge ?? '1m',
                          detail: widget.stateDetail,
                        ),
                      ),
                      if (widget.onRetry != null) ...[
                        const SizedBox(width: Space.s12),
                        Btn('Try again', onTap: widget.onRetry),
                      ],
                    ],
                  ),
                ),
              Expanded(
                child: showDockedInspector
                    ? Row(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Expanded(child: floorBody),
                          const Hairline.vertical(),
                          SizedBox(
                            width: Layout.inspectorFloor,
                            child: _buildInspector(selectedOrder, selectedNode),
                          ),
                        ],
                      )
                    : floorBody,
              ),
            ],
          );
        },
      ),
    );
  }

  Widget _centeredState(Widget child) => LayoutBuilder(
    builder: (context, box) => SingleChildScrollView(
      child: ConstrainedBox(
        constraints: BoxConstraints(minHeight: box.maxHeight),
        child: Center(
          child: Padding(
            padding: const EdgeInsets.all(Space.s24),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: child,
            ),
          ),
        ),
      ),
    ),
  );

  StateMessage _stateMessage(StateKind state, FloorModel model) {
    final retry = StateAction('Try again', onTap: widget.onRetry ?? () {});
    final defaultHost = model.hosts.isNotEmpty
        ? model.hosts.first.host
        : 'local';
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message:
            widget.stateDetail ?? 'No active work orders on the factory floor.',
        action: StateAction(
          widget.onNewWorkOrder != null ? 'New work order' : 'Try again',
          onTap: widget.onNewWorkOrder ?? widget.onRetry ?? () {},
        ),
      ),
      StateKind.stale => StateMessage.stale(
        age: widget.staleAge ?? '1m',
        detail: widget.stateDetail,
      ),
      StateKind.error => StateMessage.error(
        message: widget.stateDetail ?? 'The factory floor could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: defaultHost,
        lastSeen: widget.staleAge,
        action: widget.onRetry != null ? retry : null,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: widget.stateDetail,
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Factory floor',
        note: 'Not built yet.',
      ),
    };
  }

  int _runningCount(FloorModel model) {
    if (model.rack.isNotEmpty) {
      return model.rack.where((s) => s.status == ThreadStatus.running).length;
    }
    return model.allOrders
        .where((o) => o.status == ThreadStatus.running)
        .length;
  }

  TelemetryBar _telemetryBar(
    FloorModel model, {
    required bool showPrimaryAction,
  }) {
    final count = model.allOrders.length;
    final spend = model.spend;
    final spendLabel = spend != null
        ? '\$${spend.spentUSD.toStringAsFixed(2)}'
        : null;
    final spendFraction = spend != null && spend.capUSD > 0
        ? spend.fraction
        : null;
    final spendTooltip = spend != null
        ? (spend.capUSD > 0
              ? 'Daily spend: \$${spend.spentUSD.toStringAsFixed(2)} '
                    'of \$${spend.capUSD.toStringAsFixed(2)}'
              : 'Daily spend: \$${spend.spentUSD.toStringAsFixed(2)}')
        : null;

    return TelemetryBar(
      title: 'Factory floor',
      subtitle: '$count active ${count == 1 ? 'order' : 'orders'}',
      runningCount: _runningCount(model),
      hosts: [
        for (final h in model.hosts)
          HostChip(
            label: '${h.host} ${h.threads}',
            status: _hostStatus(h),
            tooltip: _hostTooltip(h),
            // A chip already showing narrows back to every host: the wide bar
            // is the host selection here, and it must offer the way back
            // (remote-studio F06).
            onTap: widget.onSelectHost != null
                ? () => widget.onSelectHost!(
                    widget.hostFilter == h.host ? null : h.host,
                  )
                : null,
          ),
      ],
      spendLabel: spendLabel,
      spendFraction: spendFraction,
      spendTooltip: spendTooltip,
      filter: _filterMenu(model),
      primaryAction: showPrimaryAction && widget.onNewWorkOrder != null
          ? Btn.primary('New work order', onTap: widget.onNewWorkOrder)
          : null,
    );
  }

  Widget _narrowStatusStrip(
    BuildContext context,
    FloorModel model, {
    required bool showPrimaryAction,
  }) {
    final e = Ember.of(context);
    final count = model.allOrders.length;
    final runningCount = _runningCount(model);
    final filterMenu = _filterMenu(model);
    final hostMenu = _hostMenu(model);
    final summary = Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Flexible(
          child: Text(
            '$count active ${count == 1 ? 'order' : 'orders'}',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.monoSmall.tint(e.muted),
          ),
        ),
        if (runningCount > 0) ...[
          const SizedBox(width: Space.s8),
          Dot(Status.running, tooltip: '$runningCount running'),
          const SizedBox(width: Space.s6),
          Flexible(
            child: Text(
              '$runningCount running',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: e.monoSmall.tint(e.active),
            ),
          ),
        ],
      ],
    );
    // The controls the wide bar keeps in its row: the host whose orders show
    // (remote-studio F06), the project filter, and the one primary action. A
    // populated floor keeps all three at 390 as well, and they wrap rather
    // than overflow when the window is narrow or the text is large.
    final controls = <Widget>[
      ?hostMenu,
      ?filterMenu,
      if (showPrimaryAction && widget.onNewWorkOrder != null)
        Btn.primary('New work order', onTap: widget.onNewWorkOrder),
    ];

    return Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s16,
              vertical: Space.s8,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                summary,
                if (controls.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Wrap(
                    spacing: Space.s8,
                    runSpacing: Space.s8,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: controls,
                  ),
                ],
              ],
            ),
          ),
          const Hairline(),
        ],
      ),
    );
  }

  /// The host selector the narrow layout needs (remote-studio F06): a floor
  /// showing one daemon says which, and choosing another is one tap away.
  /// Null when the fleet lists no host to choose between, because a menu of
  /// one answer is noise.
  Widget? _hostMenu(FloorModel model) {
    if (model.hosts.length < 2 || widget.onSelectHost == null) return null;
    return Menu(
      choices: [
        MenuChoice(
          'All hosts',
          'Show orders from every host',
          onSelect: () => widget.onSelectHost!(null),
        ),
        for (final host in model.hosts)
          MenuChoice(
            host.host,
            _hostTooltip(host),
            onSelect: () => widget.onSelectHost!(host.host),
          ),
      ],
      anchor: (context, toggle) => Btn(
        widget.hostFilter ?? 'All hosts',
        icon: Glyphs.chevron_down,
        onTap: toggle,
      ),
    );
  }

  Widget? _filterMenu(FloorModel model) {
    if (model.projects.length <= 1 || widget.onSelectProject == null) {
      return null;
    }
    return Menu(
      choices: [
        MenuChoice(
          'All projects',
          'Show orders from every project',
          onSelect: () => widget.onSelectProject!(null),
        ),
        for (final project in model.projects)
          MenuChoice(
            project,
            'Show only orders in $project',
            onSelect: () => widget.onSelectProject!(project),
          ),
      ],
      anchor: (context, toggle) => Btn(
        model.projectFilter ?? 'All projects',
        icon: Glyphs.chevron_down,
        onTap: toggle,
      ),
    );
  }

  Widget _bayLayout(
    List<PipelineBay> bays, {
    required bool isWide,
    required bool isMedium,
  }) {
    if (isWide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (var i = 0; i < bays.length; i++) ...[
            if (i > 0) const SizedBox(width: Space.s12),
            Expanded(child: bays[i]),
          ],
        ],
      );
    }
    if (isMedium) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: bays[0]),
              const SizedBox(width: Space.s12),
              Expanded(child: bays[1]),
            ],
          ),
          const SizedBox(height: Space.s12),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: bays[2]),
              const SizedBox(width: Space.s12),
              Expanded(child: bays[3]),
            ],
          ),
        ],
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < bays.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          bays[i],
        ],
      ],
    );
  }

  List<PipelineBay> _pipelineBays(FloorModel model, {bool emptyOnly = false}) {
    const stations = [
      (Stage.plan, '01', 'Plan'),
      (Stage.implement, '02', 'Implement'),
      (Stage.review, '03', 'Review'),
      (Stage.ready, '04', 'Ready'),
    ];
    return [
      for (final (stage, ordinal, label) in stations)
        _bayFor(model, stage, ordinal, label, emptyOnly: emptyOnly),
    ];
  }

  PipelineBay _bayFor(
    FloorModel model,
    Stage stage,
    String ordinal,
    String label, {
    bool emptyOnly = false,
  }) {
    final orders = emptyOnly
        ? const <FloorOrderSummary>[]
        : (model.byStage[stage] ?? const <FloorOrderSummary>[]);
    return PipelineBay(
      ordinal: ordinal,
      label: label,
      count: orders.length,
      children: [
        for (final order in orders)
          OrderCard(
            code: order.code,
            // The owner is part of the card's identity, not decoration
            // (remote-studio F06): two daemons can hold work whose project
            // roots read the same, and a decision card must say which one it
            // is asking about.
            project: '${order.projectName} · ${order.host}',
            title: order.item.title.trim().isEmpty
                ? order.item.id
                : order.item.title.trim(),
            status: _status(order.status),
            doneSteps: order.doneSteps,
            totalSteps: order.totalSteps,
            progressLabel: order.progressLabel,
            summaryLabel: order.summaryLabel,
            summaryStatus: _status(order.status),
            selected:
                model.selectedOrder?.item.id == order.item.id &&
                model.selectedOrder?.host == order.host,
            onTap: () => widget.onSelectOrder?.call(order.host, order.item.id),
          ),
      ],
    );
  }

  Widget _dagSection(
    BuildContext context,
    FloorModel model, {
    required bool openSheetOnTap,
    required bool expandCanvas,
  }) {
    final e = Ember.of(context);
    final order = model.selectedOrder;
    if (order == null) {
      if (!expandCanvas) {
        return const Padding(
          padding: EdgeInsets.all(Space.s16),
          child: DagCanvas(nodes: [], edges: []),
        );
      }
      return Padding(
        padding: const EdgeInsets.all(Space.s16),
        child: LayoutBuilder(
          builder: (context, box) => SingleChildScrollView(
            child: ConstrainedBox(
              constraints: BoxConstraints(minHeight: box.maxHeight),
              child: const DagCanvas(nodes: [], edges: []),
            ),
          ),
        ),
      );
    }
    final status = _status(order.status);
    final title = order.item.title.trim().isEmpty
        ? order.item.id
        : order.item.title.trim();

    final nodes = [
      for (final n in order.dag.nodes)
        DagNodeData(
          id: n.id,
          badge: n.badge,
          title: n.title,
          status: _status(n.status),
          layer: n.layer,
          index: n.index,
          workerLabel: n.workerLabel,
          metricLabel: n.metricLabel,
          selected: model.selectedNode?.id == n.id,
          onTap: () {
            widget.onSelectNode?.call(n.id);
            if (openSheetOnTap) {
              _openInspectorSheet(context, order, n);
            }
          },
        ),
    ];
    final edges = [
      for (final edge in order.dag.edges)
        DagEdgeData(from: edge.from, to: edge.to, status: _status(edge.status)),
    ];

    final canvas = DagCanvas(nodes: nodes, edges: edges);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: expandCanvas ? MainAxisSize.max : MainAxisSize.min,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s16,
            Space.s16,
            Space.s16,
            Space.s8,
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      '${order.code} · ${order.projectName}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.monoSmall.tint(e.muted),
                    ),
                    const SizedBox(height: Space.s2),
                    Text(
                      title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.strong,
                    ),
                  ],
                ),
              ),
              const SizedBox(width: Space.s12),
              Dot(status, tooltip: status.word),
              const SizedBox(width: Space.s6),
              Flexible(
                child: Text(
                  order.summaryLabel,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  textAlign: TextAlign.end,
                  style: e.monoSmall.tint(status.color(e)),
                ),
              ),
            ],
          ),
        ),
        if (expandCanvas)
          Expanded(
            child: Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s16,
                0,
                Space.s16,
                Space.s16,
              ),
              child: LayoutBuilder(
                builder: (context, box) => SingleChildScrollView(
                  child: ConstrainedBox(
                    constraints: BoxConstraints(minHeight: box.maxHeight),
                    child: canvas,
                  ),
                ),
              ),
            ),
          )
        else
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              0,
              Space.s16,
              Space.s16,
            ),
            child: canvas,
          ),
      ],
    );
  }

  Widget _workerRack(FloorModel model) {
    return WorkerRack(
      label: 'Workers',
      hint: 'Click a worker to inspect transcript or copy TUI command',
      slots: [
        for (final slot in model.rack)
          RackSlotData(
            slotCode: slot.slotCode,
            host: slot.host,
            role: slot.role,
            detail: slot.detail,
            status: _status(slot.status),
            tooltip: '${slot.role} on ${slot.host} · ${slot.detail}',
            onTap: widget.onOpenTranscript != null
                ? () => widget.onOpenTranscript!(slot.host, slot.agentId)
                : widget.onAttachTui != null
                ? () => widget.onAttachTui!(
                    tuiAttachCommand(agentId: slot.agentId, host: slot.host),
                  )
                : null,
          ),
      ],
    );
  }

  Widget _buildInspector(FloorOrderSummary order, FloorDagNode node) {
    final builder = widget.inspectorBuilder;
    if (builder != null) return builder(order, node);
    final transcriptId = (node.agentId != null && node.agentId!.isNotEmpty)
        ? node.agentId!
        : order.item.id;
    return FloorInspector(
      order: order,
      node: node,
      now: widget.now,
      itemView: WorkItemView.of(order.host, order.item),
      onAttachTui: widget.onAttachTui,
      onOpenTranscript: widget.onOpenTranscript != null
          ? () => widget.onOpenTranscript!(order.host, transcriptId)
          : null,
    );
  }

  void _openInspectorSheet(
    BuildContext context,
    FloorOrderSummary order,
    FloorDagNode node,
  ) {
    final title = order.item.title.trim().isEmpty
        ? order.code
        : order.item.title.trim();
    Sheet.show<void>(
      context,
      Sheet(title: title, child: _buildInspector(order, node)),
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

Status _hostStatus(HostCapacity host) => switch (host.reach.name) {
  'unreachable' || 'unauthorized' => Status.failed,
  'stale' || 'connecting' => host.needsYou > 0 ? Status.needsYou : Status.idle,
  _ =>
    host.needsYou > 0
        ? Status.needsYou
        : (host.threads > 0 ? Status.running : Status.ready),
};

String _hostTooltip(HostCapacity host) {
  final reachWord = switch (host.reach.name) {
    'live' => 'live',
    'stale' => 'stale',
    'unreachable' => 'unreachable',
    'unauthorized' => 'signed out',
    'connecting' => 'connecting',
    _ => host.reach.name,
  };
  final threads = host.threads == 1 ? '1 thread' : '${host.threads} threads';
  final needs = host.needsYou > 0 ? ', ${host.needsYou} needs you' : '';
  return '${host.host} ($reachWord): $threads$needs';
}
