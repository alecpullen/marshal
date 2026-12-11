import '../../model/age.dart';
import '../../model/dag_model.dart';
import '../../model/floor_model.dart';
import '../../model/overview_model.dart' show HostCapacity;
import '../../model/rack_model.dart' show RackSlot;
import '../../model/thread_ref.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../kit/kit.dart';
import 'floor_inspector.dart';
import 'floor_queue.dart';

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
    this.showQueue = false,
    this.queueState,
    this.queueDetail,
    this.queueStaleAge,
    this.onMoveQueueRow,
    this.onRetryQueue,
    this.onApproveTogether,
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

  /// Whether the screen opens on the queue rather than the bays.
  final bool showQueue;

  /// The queue read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws it.
  final StateKind? queueState;

  /// What the queue's state says, in words.
  final String? queueDetail;

  /// How old the queue read is, when it is stale.
  final String? queueStaleAge;

  /// Ranks an order beside a neighbour — `QueueModel.move`.
  final void Function(String itemID, {String? before, String? after})?
  onMoveQueueRow;

  /// Reads the queue again.
  final VoidCallback? onRetryQueue;

  /// Opens the approve-together sheet: every draft, or one submission's group
  /// when one is named. Null leaves the entry and the ask off rather than
  /// drawing a control that would do nothing.
  final void Function(String? submissionID)? onApproveTogether;

  @override
  State<FloorScreen> createState() => _FloorScreenState();
}

class _FloorScreenState extends State<FloorScreen> {
  /// Whether the queue view is the one the bays' header is showing.
  late bool _queue = widget.showQueue;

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
              ? _narrowStatusStrip(context, model, showPrimaryAction: !isEmpty)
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
            final rack = model.rack.isNotEmpty || model.lanes.isNotEmpty
                ? _workerRack(model)
                : null;
            if (isNarrow) {
              return Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  bar,
                  _healthSection(
                    model,
                    maxHeight: constraints.maxHeight * 0.25,
                  ),
                  Expanded(child: _centeredState(emptyMessage)),
                  // The rack grows with its workers' lines and the text size,
                  // so it scrolls inside a share of the screen rather than
                  // pushing the message out of it.
                  if (rack != null)
                    ConstrainedBox(
                      constraints: BoxConstraints(
                        maxHeight: constraints.maxHeight * 0.5,
                      ),
                      child: SingleChildScrollView(child: rack),
                    ),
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
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.stretch,
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  if (model.health.isNotEmpty) ...[
                                    _healthSection(model),
                                    const SizedBox(height: Space.s12),
                                  ],
                                  _bayHeader(model),
                                  const SizedBox(height: Space.s12),
                                  emptyBayLayout,
                                ],
                              ),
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
          // What the floor says above its two views: the factory's own
          // troubles, then any submission of drafts waiting for one person's
          // approval, then the assembly line and the queue.
          //
          // Health is page content and scrolls with the rest: as a fixed
          // sibling of the line it would steal height from a rack that cannot
          // shrink, and at a doubled text scale that overflows instead of
          // scrolling (legibility spec D8).
          final header = <Widget>[
            if (model.health.isNotEmpty) ...[
              _healthSection(model),
              const SizedBox(height: Space.s16),
            ],
            for (final ask in _submissionAsks(model)) ...[
              ask,
              const SizedBox(height: Space.s12),
            ],
            _bayHeader(model),
          ];
          final queueSection = _queueSection(model);

          final floorBody = _queue
              ? (isWide
                    ? Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Expanded(
                            child: SingleChildScrollView(
                              child: Padding(
                                padding: const EdgeInsets.all(Space.s16),
                                child: Column(
                                  crossAxisAlignment:
                                      CrossAxisAlignment.stretch,
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    ...header,
                                    const SizedBox(height: Space.s16),
                                    queueSection,
                                  ],
                                ),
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
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.stretch,
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  ...header,
                                  const SizedBox(height: Space.s16),
                                  queueSection,
                                ],
                              ),
                            ),
                            rack,
                          ],
                        ),
                      ))
              : (isWide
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
                                        padding: const EdgeInsets.all(
                                          Space.s16,
                                        ),
                                        child: Column(
                                          crossAxisAlignment:
                                              CrossAxisAlignment.stretch,
                                          mainAxisSize: MainAxisSize.min,
                                          children: [
                                            ...header,
                                            const SizedBox(height: Space.s12),
                                            bayLayout,
                                          ],
                                        ),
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
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.stretch,
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  ...header,
                                  const SizedBox(height: Space.s12),
                                  bayLayout,
                                ],
                              ),
                            ),
                            const Hairline(),
                            dagSection,
                            rack,
                          ],
                        ),
                      ));

          final selectedOrder = model.selectedOrder;
          final selectedNode = model.selectedNode;
          final showDockedInspector =
              isWide &&
              !_queue &&
              selectedOrder != null &&
              selectedNode != null;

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
    // A parked worker is resting, not running: a rack of nothing else says
    // nothing about the orders, so they are counted instead.
    if (model.rack.any((s) => !s.parked)) {
      return model.rack.where((s) => s.status == ThreadStatus.running).length;
    }
    return model.allOrders
        .where((o) => o.status == ThreadStatus.running)
        .length;
  }

  /// The factory's own troubles, drawn under the telemetry bar (legibility spec
  /// D8): nothing at all when there are no rows, because a healthy factory has
  /// nothing to say and a bridge that does not report health is not shown as
  /// either health or trouble.
  ///
  /// [maxHeight] caps it and makes it scroll inside that cap, for the one place
  /// it is not already inside a scroll view. Everywhere else it is page content
  /// and scrolls with the page, which is what keeps a tall block at a doubled
  /// text scale from pushing the line out of the layout.
  Widget _healthSection(FloorModel model, {double? maxHeight}) {
    if (model.health.isEmpty) return const SizedBox.shrink();
    final content = Padding(
      padding: const EdgeInsets.fromLTRB(Space.s16, 0, Space.s16, 0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          const SizedBox(height: Space.s12),
          const Label('Factory health'),
          const SizedBox(height: Space.s4),
          Rows([
            for (final row in model.health)
              RowItem(
                name: row.name,
                description: row.description,
                value: row.value,
              ),
          ]),
        ],
      ),
    );
    if (maxHeight == null) return content;
    return ConstrainedBox(
      constraints: BoxConstraints(maxHeight: maxHeight),
      child: SingleChildScrollView(child: content),
    );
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
            tooltip: _hostTooltip(
              h,
              lanes: h.host == model.queueHost ? model.lanes.length : null,
              held: h.host == model.queueHost ? model.held : null,
            ),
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
      primaryAction: showPrimaryAction ? _workOrderAction(model) : null,
    );
  }

  /// The telemetry bar's work-order action: the primary button that starts one,
  /// and — once two drafts exist — the menu beside it that approves them
  /// together.
  Widget? _workOrderAction(FloorModel model) {
    final newWork = widget.onNewWorkOrder;
    final approve = widget.onApproveTogether;
    final primary = newWork == null
        ? null
        : Btn.primary('New work order', onTap: newWork);
    if (approve == null || _draftsOf(model).length < 2) return primary;
    final menu = Menu(
      choices: [
        MenuChoice(
          'Approve drafts together',
          'Choose several drafts, set their needs, and approve them in one '
              'action',
          onSelect: () => approve(null),
        ),
      ],
      anchor: (context, toggle) => IconBtn(
        Glyphs.chevron_down,
        tooltip: 'More work order actions',
        onTap: toggle,
      ),
    );
    if (primary == null) return menu;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        primary,
        const SizedBox(width: Space.s8),
        menu,
      ],
    );
  }

  /// The drafts of the host whose queue the Floor reads: the orders still
  /// waiting for an approval. They are the ones "Approve drafts together"
  /// covers, so the entry and the sheet count the same set.
  List<FloorOrderSummary> _draftsOf(FloorModel model) {
    final host = model.queueHost;
    return [
      for (final order in model.allOrders)
        if (order.item.state == 'draft' && (host == null || order.host == host))
          order,
    ];
  }

  /// One ask per submission of drafts (queue spec §5.4, §8): the plans the
  /// person can still approve, under the call that carried them.
  List<Widget> _submissionAsks(FloorModel model) {
    final approve = widget.onApproveTogether;
    if (approve == null) return const [];
    final groups = <String, ({String title, int count, String? at})>{};
    for (final order in _draftsOf(model)) {
      final submission = order.item.submission;
      if (submission == null) continue;
      final held = groups[submission.id];
      final at = order.item.createdAt;
      final oldest = held?.at;
      groups[submission.id] = (
        title: submission.title,
        count: (held?.count ?? 0) + 1,
        at: oldest == null || (at.isNotEmpty && at.compareTo(oldest) < 0)
            ? at
            : oldest,
      );
    }
    return [
      for (final MapEntry(key: id, value: group) in groups.entries)
        AskCard(
          kind: AskKind.approval,
          title:
              '${group.title}: ${group.count == 1 ? '1 plan' : '${group.count} plans'} '
              'to approve',
          waiting: _ageOf(group.at),
          waitingSince: null,
          actions: [
            AskAction(
              'Review the plans',
              primary: true,
              onTap: () => approve(id),
            ),
          ],
        ),
    ];
  }

  /// How long a submission has waited, in the design system's words: from the
  /// oldest of its drafts' creation, or "now" when no time could be read.
  String _ageOf(String? at) {
    final parsed = at == null ? null : DateTime.tryParse(at);
    if (parsed == null) return 'now';
    return relativeAge(parsed, widget.now);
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

  /// The bays' header: the two views of the floor, the assembly line and the
  /// queue, with how much is in each.
  Widget _bayHeader(FloorModel model) {
    return Row(
      children: [
        Expanded(
          child: Tabs(
            tabs: [
              TabItem('Assembly line', count: model.allOrders.length),
              TabItem('Queue', count: model.queue.length),
            ],
            index: _queue ? 1 : 0,
            onChanged: (index) => setState(() => _queue = index == 1),
          ),
        ),
      ],
    );
  }

  Widget _queueSection(FloorModel model) => FloorQueue(
    model: model,
    state: widget.queueState,
    stateDetail: widget.queueDetail,
    staleAge: widget.queueStaleAge ?? widget.staleAge,
    onRetry: widget.onRetryQueue ?? widget.onRetry,
    onMove: widget.onMoveQueueRow,
    onOpenOrder: widget.onSelectOrder,
    onShowBays: () => setState(() => _queue = false),
  );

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
      // Two bays to a row: five stations are two, two and one.
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          for (var i = 0; i < bays.length; i += 2) ...[
            if (i > 0) const SizedBox(height: Space.s12),
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(child: bays[i]),
                const SizedBox(width: Space.s12),
                Expanded(
                  child: i + 1 < bays.length ? bays[i + 1] : const SizedBox(),
                ),
              ],
            ),
          ],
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
      (Stage.checks, '03', 'Checks'),
      (Stage.review, '04', 'Review'),
      (Stage.ready, '05', 'Ready'),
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
            summaryStatus: _status(order.summaryStatus),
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
                  style: e.monoSmall.tint(
                    _status(order.summaryStatus).color(e),
                  ),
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
      label: model.lanes.isEmpty ? 'Workers' : 'Lanes & workers',
      hint: 'Click a worker to inspect transcript or copy TUI command',
      slots: [
        // One slot per lane, filled by the order holding it or left empty, so
        // the rack says how much of the host's capacity is in use.
        for (final lane in model.lanes)
          RackSlotData(
            slotCode: 'L${lane.number}',
            host: lane.host,
            role: lane.filled ? (lane.title ?? lane.itemID!) : 'Empty',
            detail: 'Lane ${lane.number}',
            status: lane.filled ? Status.running : Status.idle,
            tooltip: lane.filled
                ? 'Lane ${lane.number} · ${lane.title ?? lane.itemID}'
                : 'Lane ${lane.number} · empty',
            onTap: lane.filled && widget.onSelectOrder != null
                ? () => widget.onSelectOrder!(lane.host, lane.itemID!)
                : null,
          ),
        for (final slot in model.rack)
          RackSlotData(
            slotCode: slot.slotCode,
            host: slot.host,
            // A parked worker says so in its own words: the idle dot is the
            // same as an empty lane's, and the role is what tells them apart.
            role: slot.parked ? '${slot.role} · parked' : slot.role,
            detail: slot.detail,
            status: _status(slot.status),
            tooltip: _slotTooltip(slot),
            summary: slot.summary,
            route: slot.route,
            // A parked worker is not changing, so it carries no age.
            age: slot.parked || slot.activityAt == null
                ? ''
                : relativeAge(slot.activityAt!, widget.now),
            progress: [
              for (final row in slot.progress)
                RackProgressData(
                  label: row.label,
                  total: row.total,
                  done: row.done,
                ),
            ],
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

  /// What a worker's slot says on hover: who it is and where, what it is doing
  /// in full, and the todo in progress. A parked worker says so.
  String _slotTooltip(RackSlot slot) {
    final parts = [
      '${slot.role} on ${slot.host} · ${slot.detail}',
      if (slot.parked)
        'parked: its session is saved and its order resumes it'
      else if (slot.summary.isNotEmpty)
        slot.summary,
      if (slot.route.isNotEmpty) 'Model: ${slot.route}',
      if (slot.todoCurrent.isNotEmpty) 'Todo: ${slot.todoCurrent}',
    ];
    return parts.join(' · ');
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

String _hostTooltip(HostCapacity host, {int? lanes, int? held}) {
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
  final laneWords = lanes == null
      ? ''
      : ', $lanes ${lanes == 1 ? 'lane' : 'lanes'}'
            '${held != null && held > 0 ? ' ($held held)' : ''}';
  return '${host.host} ($reachWord): $threads$needs$laneWords';
}
