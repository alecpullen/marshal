import 'dart:async';

import 'package:flutter/scheduler.dart';

import '../../model/age.dart';
import '../../model/dag_model.dart';
import '../../model/factory_store.dart' show RouteChangeReport;
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart';
import '../../model/model_choices.dart' show ModelChoice, RouteRole, RouteSpec;
import '../../model/overview_model.dart' show HostCapacity;
import '../../model/rack_model.dart' show RackChildTint, RackSlot;
import '../../model/thread_ref.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../factory/route_change_sheet.dart';
import '../kit/kit.dart';
import 'floor_inspector.dart';
import 'floor_queue.dart';

typedef _CardId = (String host, String itemId);
typedef _CardView = ({
  String code,
  String project,
  String title,
  Status status,
  int doneSteps,
  int totalSteps,
  String progressLabel,
  String summaryLabel,
  Status? summaryStatus,
  bool selected,
  bool openSheet,
});

typedef _BayVariant = ({
  bool emptyOnly,
  bool openSheet,
  bool isWide,
  bool isMedium,
});
typedef _BayCacheEntry = ({
  String ordinal,
  String label,
  int count,
  bool emptyOnly,
  bool openSheet,
  List<OrderCard> children,
  PipelineBay bay,
});

bool _sameCards(List<OrderCard> a, List<OrderCard> b) {
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (!identical(a[i], b[i])) return false;
  }
  return true;
}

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
    this.onSelectProject,
    this.onSelectHost,
    this.hostFilter,
    this.onAttachTui,
    this.onOpenTranscript,
    this.onOpenSubagent,
    this.openChildren = const {},
    this.inspectorBuilder,
    this.showQueue = false,
    this.queueState,
    this.queueDetail,
    this.queueStaleAge,
    this.onMoveQueueRow,
    this.queueMoveFailure,
    this.onRetryQueue,
    this.onApproveTogether,
    this.onChangeModels,
    this.models = const [],
    this.readModels,
    this.onPause,
    this.onResume,
  });

  final FloorModel model;
  final DateTime now;
  final StateKind? state;
  final String? stateDetail;
  final String? staleAge;
  final VoidCallback? onRetry;
  final VoidCallback? onNewWorkOrder;
  final void Function(String host, String itemId)? onSelectOrder;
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

  /// Opens one of a worker's children, by its own session id, in the same
  /// popup a worker's transcript uses. Null leaves the rows facts rather than
  /// buttons.
  final void Function(String host, String agentId, int subagentId)?
  onOpenSubagent;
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

  /// Why the last [onMoveQueueRow] was refused, said above the queue.
  final String? queueMoveFailure;

  /// Reads the queue again.
  final VoidCallback? onRetryQueue;

  /// Opens the approve-together sheet: every draft, or one submission's group
  /// when one is named. Null leaves the entry and the ask off rather than
  /// drawing a control that would do nothing.
  final void Function(String? submissionID)? onApproveTogether;

  /// Re-points the named model routes on the work in flight
  /// (factory-model-routes), answered as what the change did. Null leaves the
  /// action off: a floor with nowhere to send one offers none.
  final Future<RouteChangeReport> Function(Map<RouteRole, RouteSpec> roles)?
  onChangeModels;

  /// The models the host serves, for the change-models sheet's pickers. Empty
  /// leaves each role's field the way to name one, which is what an unreadable
  /// list is worth.
  final List<ModelChoice> models;

  /// Reads the models the host serves when they were not supplied, for the
  /// change-models sheet's pickers: a floor is built before a host's models are
  /// read, so they are read when the sheet opens rather than on every rebuild.
  final Future<List<ModelChoice>> Function()? readModels;

  /// Halts the factory with the person's reason (factory-pause). Null leaves
  /// the control off: a floor with nowhere to send one offers none.
  final Future<void> Function(String reason)? onPause;

  /// Ends the pause, with the person's reason when they gave one.
  final Future<void> Function(String reason)? onResume;

  /// The workers whose children start open, by `host/agentId`. Empty draws
  /// every card closed, which is the screen's own default: a caller that knows
  /// which worker a person came for can open it from the start.
  final Set<String> openChildren;

  @override
  State<FloorScreen> createState() => _FloorScreenState();
}

class _FloorScreenState extends State<FloorScreen> {
  /// Whether the queue view is the one the bays' header is showing.
  late bool _queue = widget.showQueue;

  /// Which workers' children are open, by host and agent id. It is the
  /// screen's state, not the card's, so a disclosure stays open across the
  /// rebuilds a live floor makes, and for as long as the Floor is shown.
  late final _openChildren = <String>{...widget.openChildren};

  /// The card built for each visible order, keyed by host and item id rather
  /// than by station: an update that leaves a card's view alone keeps the
  /// instance, while a move between stations carries it to the new bay.
  final Map<_CardId, ({_CardView view, OrderCard widget})> _cards = {};

  /// One bay per station, cached by its ordered card widgets and header
  /// inputs: a rebuild of the shell must not replace a station whose work,
  /// count and layout did not change. Five stations bound the map.
  final Map<Stage, _BayCacheEntry> _bays = {};
  _BayVariant? _bayVariant;

  void _syncBayVariant(_BayVariant variant) {
    if (_bayVariant == variant) return;
    _bayVariant = variant;
    _bays.clear();
  }

  static String _openKey(String host, String agentId) => '$host/$agentId';

  _CardId _cardIdOf(FloorOrderSummary order) => (order.host, order.item.id);

  List<_CardId> _visibleCardIds(FloorModel model) => [
    for (final orders in model.byStage.values)
      for (final order in orders) _cardIdOf(order),
  ];

  void _retainCards(Iterable<_CardId> ids) {
    final visible = ids.toSet();
    _cards.removeWhere((id, _) => !visible.contains(id));
  }

  _CardView _cardViewOf(
    FloorModel model,
    FloorOrderSummary order, {
    required bool openSheet,
  }) {
    final selected =
        model.selectedOrder != null &&
        model.selectedOrder!.host == order.host &&
        model.selectedOrder!.item.id == order.item.id;
    return (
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
      selected: selected,
      openSheet: openSheet,
    );
  }

  OrderCard _buildOrderCard(_CardId id, _CardView view) => OrderCard(
    key: ValueKey<_CardId>(id),
    code: view.code,
    project: view.project,
    title: view.title,
    status: view.status,
    doneSteps: view.doneSteps,
    totalSteps: view.totalSteps,
    progressLabel: view.progressLabel,
    summaryLabel: view.summaryLabel,
    summaryStatus: view.summaryStatus,
    selected: view.selected,
    onTap: () => _selectCardById(id, openSheet: view.openSheet),
  );

  /// A card's tap names the order it showed, but the order itself is read from
  /// the floor as it is now: an update that left the card looking the same
  /// must not tap an obsolete summary or open another host's order by mistake.
  void _selectCardById(_CardId id, {required bool openSheet}) {
    for (final orders in widget.model.byStage.values) {
      for (final order in orders) {
        if (_cardIdOf(order) != id) continue;
        _selectOrder(order, openSheet: openSheet);
        return;
      }
    }
  }

  /// What the floor draws now, for the sheet an order opens: a sheet lives in
  /// the navigator's overlay, outside this screen's subtree, so it cannot
  /// follow a rebuild of the screen by itself. It listens here instead, and
  /// reads its order by id from the model this holds (never from the order
  /// that was tapped).
  late final ValueNotifier<_FloorView> _view = ValueNotifier(
    _FloorView(widget.model, widget.now),
  );
  bool _viewUpdateQueued = false;

  @override
  void didUpdateWidget(FloorScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.model, widget.model)) {
      _retainCards([
        for (final orders in widget.model.byStage.values)
          for (final order in orders) _cardIdOf(order),
      ]);
    }
    if (!identical(oldWidget.model, widget.model) ||
        oldWidget.now != widget.now) {
      _publishView();
    }
  }

  /// Hands the sheet the floor as it is now. Never inside the build that
  /// found the change: the sheet is not this screen's descendant, and the
  /// framework refuses to dirty it from here.
  void _publishView() {
    if (_viewUpdateQueued) return;
    _viewUpdateQueued = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _viewUpdateQueued = false;
      if (!mounted) return;
      _view.value = _FloorView(widget.model, widget.now);
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  @override
  void dispose() {
    _cards.clear();
    _bays.clear();
    _bayVariant = null;
    _view.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final state = widget.state;
    if (state == StateKind.loading ||
        state == StateKind.error ||
        state == StateKind.unavailable ||
        state == StateKind.unauthorized ||
        state == StateKind.planned) {
      _cards.clear();
      _bays.clear();
      _bayVariant = null;
    }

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

          // A paused factory says so under its header, on every branch that has
          // read the factory: a host that could not be read is not reported as
          // paused (factory-pause §4).
          final banner =
              model.paused &&
                  (state == null ||
                      state == StateKind.stale ||
                      state == StateKind.empty)
              ? _pauseBanner(model)
              : null;
          final top = banner == null
              ? bar
              : Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [bar, banner],
                );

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
                  // The pause banner is content here, not chrome: at a doubled
                  // text scale a fixed block above three capped ones would
                  // overflow the narrow layout instead of scrolling (§4).
                  Expanded(
                    child: _centeredState(
                      Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        mainAxisSize: MainAxisSize.min,
                        children: [?banner, emptyMessage],
                      ),
                    ),
                  ),
                  _healthSection(
                    model,
                    maxHeight: constraints.maxHeight * 0.25,
                  ),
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
            final bayVariant = (
              emptyOnly: true,
              openSheet: false,
              isWide: isWide,
              isMedium: isMedium,
            );
            final emptyBayLayout = _bayLayout(
              _pipelineBays(model, emptyOnly: true, variant: bayVariant),
              isWide: isWide,
              isMedium: isMedium,
              variant: bayVariant,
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
                                  if (banner != null) ...[
                                    banner,
                                    const SizedBox(height: Space.s12),
                                  ],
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
                if (rack != null) _rackStrip(rack, constraints),
              ],
            );
          }

          final bayVariant = (
            emptyOnly: false,
            openSheet: !isWide,
            isWide: isWide,
            isMedium: isMedium,
          );
          final bays = _pipelineBays(
            model,
            openSheet: !isWide,
            variant: bayVariant,
          );
          final bayLayout = _bayLayout(
            bays,
            isWide: isWide,
            isMedium: isMedium,
            variant: bayVariant,
          );

          final rack = _workerRack(model, openSheet: !isWide);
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
            if (_modelsOutcome case final report?) ...[
              // What a bulk model change did, said where the person sent it
              // (§7). It is one fact about the floor, so it sits above the
              // line rather than on any one order.
              RouteChangeOutcome(
                report: report,
                onRetry: widget.onChangeModels == null
                    ? null
                    : () => unawaited(_openChangeModels(model)),
                onClose: () => setState(() => _modelsOutcome = null),
              ),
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
                          _rackStrip(rack, constraints),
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
                          // The assembly line takes the whole height above
                          // the rack (factory-floor.md §7, A1).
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
                                    const SizedBox(height: Space.s12),
                                    bayLayout,
                                  ],
                                ),
                              ),
                            ),
                          ),
                          _rackStrip(rack, constraints),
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
              top,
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
            widget.stateDetail ?? 'No active work items on the factory floor.',
        action: StateAction(
          widget.onNewWorkOrder != null ? 'New work item' : 'Try again',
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
      subtitle: attentionLine(model.allOrders),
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

  /// The telemetry bar's work-order actions: the primary button that starts
  /// one, and the menu beside it for the actions that are not the one primary —
  /// approving drafts together, and re-pointing the models on the work already
  /// in flight.
  Widget? _workOrderAction(FloorModel model) {
    final newWork = widget.onNewWorkOrder;
    final approve = widget.onApproveTogether;
    final changeModels = widget.onChangeModels;
    final pause = widget.onPause;
    final resume = widget.onResume;
    final primary = newWork == null
        ? null
        : Btn.primary('New work item', onTap: newWork);
    final choices = <MenuChoice>[
      if (approve != null && _draftsOf(model).length >= 2)
        MenuChoice(
          'Approve drafts together',
          'Choose several drafts, set their needs, and approve them in one '
              'action',
          onSelect: () => approve(null),
        ),
      if (changeModels != null && model.changeableItems > 0)
        MenuChoice(
          'Change models…',
          'Re-point a model on every work item already in flight, without '
              'cancelling a turn',
          onSelect: () => unawaited(_openChangeModels(model)),
        ),
      // A paused floor offers resuming here and in the banner above it, which
      // is the one thing a paused host needs a person to do (factory-pause).
      if (model.paused && resume != null)
        MenuChoice(
          'Resume the factory',
          'Admit new work again; work already in flight is not affected',
          onSelect: () => unawaited(_openPauseSheet(model)),
        ),
      if (!model.paused && pause != null)
        MenuChoice(
          'Pause the factory',
          'Start no new step until a person resumes it; running turns settle',
          onSelect: () => unawaited(_openPauseSheet(model)),
        ),
    ];
    if (choices.isEmpty) return primary;
    final menu = Menu(
      choices: choices,
      anchor: (context, toggle) => IconBtn(
        Glyphs.chevron_down,
        tooltip: 'More floor actions',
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

  /// Opens the change-models sheet (factory-model-routes) over the floor's own
  /// routes and items, and keeps what it answers so the floor reports it.
  ///
  /// The result is a fact about the floor, not one order's, so it is drawn
  /// above the assembly line rather than on a card.
  Future<void> _openChangeModels(FloorModel model) async {
    final send = widget.onChangeModels;
    if (send == null) return;
    // The host's models are read when the sheet opens, not on every rebuild of
    // the floor: a picker with nothing in it still lets a person type a ref.
    var models = widget.models;
    if (models.isEmpty && widget.readModels != null) {
      try {
        models = await widget.readModels!();
      } catch (_) {
        models = const [];
      }
    }
    if (!mounted) return;
    final report = await showRouteChangeSheet(
      context,
      RouteChangeSheet(
        current: model.routesInForce,
        itemCount: model.changeableItems,
        models: models,
        onSubmit: send,
      ),
    );
    if (report == null || !mounted) return;
    // A change the bridge refused somewhere is said where the person can act on
    // it, which is the floor they just left (§7), and it stays until dismissed.
    setState(() => _modelsOutcome = report);
  }

  /// What the last change-models action did, or null before one answered.
  RouteChangeReport? _modelsOutcome;

  /// Opens the pause or the resume sheet (factory-pause): one field for the
  /// person's reason and one action, which confirms with or without words.
  Future<void> _openPauseSheet(FloorModel model) async {
    final paused = model.paused;
    final send = paused ? widget.onResume : widget.onPause;
    if (send == null) return;
    await Sheet.show<void>(
      context,
      Sheet(
        title: paused
            ? _FactoryPauseSheet.resumeTitle
            : _FactoryPauseSheet.pauseTitle,
        child: _FactoryPauseSheet(paused: paused, send: send),
      ),
    );
  }

  /// The standing banner a paused floor draws: who halted the factory and why,
  /// and the one control that ends it.
  ///
  /// It is page-level chrome rather than a row of the line, because a paused
  /// host is a fact about every order: nothing new starts anywhere until it is
  /// lifted (factory-pause §4).
  Widget _pauseBanner(FloorModel model) {
    final e = Ember.of(context);
    final resume = widget.onResume;
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s16,
        Space.s8,
        Space.s16,
        Space.s8,
      ),
      child: Box(
        tone: BoxTone.attention,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text('The factory is paused', style: e.bodyStrong),
                  const SizedBox(height: Space.s2),
                  Text(
                    model.pauseWords ?? 'Paused by operator',
                    style: e.small.tint(e.muted),
                  ),
                  const SizedBox(height: Space.s2),
                  Text(
                    'Work already running finishes its turn. Nothing new '
                    'starts until you resume it.',
                    style: e.small.tint(e.muted),
                  ),
                ],
              ),
            ),
            if (resume != null) ...[
              const SizedBox(width: Space.s12),
              Btn('Resume', onTap: () => unawaited(_openPauseSheet(model))),
            ],
          ],
        ),
      ),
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

  /// One ask per submission of drafts (queue spec §5.4, §8), plus one ask for
  /// any drafts made on their own without a submission: the plans the person
  /// can still approve.
  List<Widget> _submissionAsks(FloorModel model) {
    final approve = widget.onApproveTogether;
    if (approve == null) return const [];
    final groups = <String, ({String title, int count, String? at})>{};
    var unsubmittedCount = 0;
    String? oldestUnsubmittedAt;
    for (final order in _draftsOf(model)) {
      final at = order.item.createdAt;
      final submission = order.item.submission;
      if (submission == null) {
        unsubmittedCount++;
        oldestUnsubmittedAt = _olderAt(oldestUnsubmittedAt, at);
        continue;
      }
      final held = groups[submission.id];
      groups[submission.id] = (
        title: submission.title,
        count: (held?.count ?? 0) + 1,
        at: _olderAt(held?.at, at),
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
            // Approving starts work, so a paused factory keeps the control where
            // it is and says why it cannot start any (§9).
            AskAction(
              'Review the plans',
              primary: true,
              onTap: model.paused ? null : () => approve(id),
              note: model.paused ? pauseActionNote : null,
            ),
          ],
        ),
      if (unsubmittedCount > 0)
        AskCard(
          kind: AskKind.approval,
          title: unsubmittedCount == 1
              ? '1 draft to approve'
              : '$unsubmittedCount drafts to approve',
          waiting: _ageOf(oldestUnsubmittedAt),
          waitingSince: null,
          actions: [
            AskAction(
              unsubmittedCount == 1 ? 'Review the draft' : 'Review the drafts',
              primary: true,
              onTap: model.paused ? null : () => approve(null),
              note: model.paused ? pauseActionNote : null,
            ),
          ],
        ),
    ];
  }

  /// The earlier of [oldest] and [candidate], ignoring empty timestamps.
  static String? _olderAt(String? oldest, String candidate) {
    if (candidate.isEmpty) return oldest;
    if (oldest == null || oldest.isEmpty || candidate.compareTo(oldest) < 0) {
      return candidate;
    }
    return oldest;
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
    final filterMenu = _filterMenu(model);
    final hostMenu = _hostMenu(model);
    final summary = Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Flexible(
          child: Text(
            attentionLine(model.allOrders),
            // At 390 the line is four counts wide: it wraps rather than
            // ellipsizing, because a count cut off ("1 queu…") is exactly the
            // attention the line exists to give (legibility D10).
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: e.monoSmall.tint(e.muted),
          ),
        ),
      ],
    );
    // The controls the wide bar keeps in its row: the host whose orders show
    // (remote-studio F06), the project filter, and the work-order action
    // (with its "Approve drafts together" menu once two drafts exist). A
    // populated floor keeps all three at 390 as well, and they wrap rather
    // than overflow when the window is narrow or the text is large.
    final workOrderAction = showPrimaryAction ? _workOrderAction(model) : null;
    final controls = <Widget>[?hostMenu, ?filterMenu, ?workOrderAction];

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
          'Show work items from every host',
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
          'Show work items from every project',
          onSelect: () => widget.onSelectProject!(null),
        ),
        for (final project in model.projects)
          MenuChoice(
            project,
            'Show only work items in $project',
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
              TabItem('Assembly line', count: model.lineCount),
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
    moveFailure: widget.queueMoveFailure,
    onOpenOrder: widget.onSelectOrder,
    onShowBays: () => setState(() => _queue = false),
  );

  Widget _bayLayout(
    List<PipelineBay> bays, {
    required bool isWide,
    required bool isMedium,
    required _BayVariant variant,
  }) {
    _syncBayVariant(variant);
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

  List<PipelineBay> _pipelineBays(
    FloorModel model, {
    bool emptyOnly = false,
    bool openSheet = false,
    required _BayVariant variant,
  }) {
    _syncBayVariant(variant);
    const stations = [
      (Stage.plan, '01', 'Plan'),
      (Stage.implement, '02', 'Implement'),
      (Stage.checks, '03', 'Checks'),
      (Stage.review, '04', 'Review'),
      (Stage.ready, '05', 'Ready'),
    ];
    if (emptyOnly) {
      _cards.clear();
    } else {
      _retainCards(_visibleCardIds(model));
    }
    return [
      for (final (stage, ordinal, label) in stations)
        _bayFor(
          model,
          stage,
          ordinal,
          label,
          emptyOnly: emptyOnly,
          openSheet: openSheet,
        ),
    ];
  }

  PipelineBay _bayFor(
    FloorModel model,
    Stage stage,
    String ordinal,
    String label, {
    bool emptyOnly = false,
    bool openSheet = false,
  }) {
    final orders = emptyOnly
        ? const <FloorOrderSummary>[]
        : (model.byStage[stage] ?? const <FloorOrderSummary>[]);
    final children = <OrderCard>[];
    for (final order in orders) {
      final id = _cardIdOf(order);
      final view = _cardViewOf(model, order, openSheet: openSheet);
      final cached = _cards[id];
      final card = cached != null && cached.view == view
          ? cached.widget
          : _buildOrderCard(id, view);
      if (cached == null || cached.view != view) {
        _cards[id] = (view: view, widget: card);
      }
      children.add(card);
    }
    final cachedBay = _bays[stage];
    if (cachedBay != null &&
        cachedBay.ordinal == ordinal &&
        cachedBay.label == label &&
        cachedBay.count == orders.length &&
        cachedBay.emptyOnly == emptyOnly &&
        cachedBay.openSheet == openSheet &&
        _sameCards(cachedBay.children, children)) {
      return cachedBay.bay;
    }
    final bay = PipelineBay(
      ordinal: ordinal,
      label: label,
      count: orders.length,
      children: children,
    );
    _bays[stage] = (
      ordinal: ordinal,
      label: label,
      count: orders.length,
      emptyOnly: emptyOnly,
      openSheet: openSheet,
      children: children,
      bay: bay,
    );
    return bay;
  }

  /// Selects [order]. Where the inspector is not docked (medium and narrow,
  /// factory-floor.md §7, A4) it also opens in a sheet on the order's current
  /// stage, so a phone reaches the order's asks in one tap.
  void _selectOrder(FloorOrderSummary order, {required bool openSheet}) {
    widget.onSelectOrder?.call(order.host, order.item.id);
    if (!openSheet) return;
    final node = currentStageNode(order);
    if (node == null) return;
    _openInspectorSheet(context, order, node);
  }

  /// The worker rack, kept to a share of the floor: a worker's open children
  /// list scrolls inside the strip rather than pushing the lanes off the
  /// screen. A closed rack is the height it always was.
  Widget _rackStrip(Widget rack, BoxConstraints constraints) => ConstrainedBox(
    constraints: BoxConstraints(maxHeight: constraints.maxHeight * 0.5),
    child: SingleChildScrollView(child: rack),
  );

  Widget _workerRack(FloorModel model, {bool openSheet = false}) {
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
            stateWord: lane.filled ? '' : 'Free',
            tooltip: lane.filled
                ? 'Lane ${lane.number} · ${lane.title ?? lane.itemID}'
                : 'Lane ${lane.number} · empty',
            onTap: lane.filled && widget.onSelectOrder != null
                ? () => _selectLane(model, lane, openSheet: openSheet)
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
            childrenLine: slot.childrenLine,
            children: _childrenOf(slot),
            childrenOpen: _openChildren.contains(
              _openKey(slot.host, slot.agentId),
            ),
            onToggleChildren: () {
              final key = _openKey(slot.host, slot.agentId);
              setState(() {
                if (!_openChildren.remove(key)) _openChildren.add(key);
              });
            },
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
        'parked: its session is saved and its work item resumes it'
      else if (slot.summary.isNotEmpty)
        slot.summary,
      if (slot.route.isNotEmpty) 'Model: ${slot.route}',
      if (slot.todoCurrent.isNotEmpty) 'Todo: ${slot.todoCurrent}',
    ];
    return parts.join(' · ');
  }

  /// A worker's children as the card's rows draw them. A row opens its own
  /// transcript only where the agent kept the child's state and this screen has
  /// somewhere to open it; every other row is a fact whose tooltip says why.
  List<RackChildData> _childrenOf(RackSlot slot) {
    final open = widget.onOpenSubagent;
    return [
      for (final child in slot.children)
        RackChildData(
          label: child.label,
          statusWord: child.statusWord,
          tone: _childTone(child.tint),
          route: child.route,
          headline: child.headline,
          integration: child.integration,
          tooltip: child.drillable
              ? "Open ${child.label}'s transcript"
              : "This subagent's transcript is no longer kept",
          onTap: child.drillable && open != null
              ? () => open(slot.host, slot.agentId, child.id)
              : null,
        ),
    ];
  }

  /// The model's tint role in the kit's words. The kit does not import the
  /// model, so the two vocabularies meet here.
  static RackChildTone _childTone(RackChildTint tint) => switch (tint) {
    RackChildTint.running => RackChildTone.running,
    RackChildTint.done => RackChildTone.done,
    RackChildTint.error => RackChildTone.error,
    RackChildTint.muted => RackChildTone.muted,
  };

  Widget _buildInspector(
    FloorOrderSummary order,
    FloorDagNode node, {
    DateTime? now,
  }) {
    final builder = widget.inspectorBuilder;
    if (builder != null) return builder(order, node);
    final transcriptId = (node.agentId != null && node.agentId!.isNotEmpty)
        ? node.agentId!
        : order.item.id;
    return FloorInspector(
      order: order,
      node: node,
      now: now ?? widget.now,
      itemView: WorkItemView.of(order.host, order.item, held: order.held),
      onAttachTui: widget.onAttachTui,
      onOpenTranscript: widget.onOpenTranscript != null
          ? () => widget.onOpenTranscript!(order.host, transcriptId)
          : null,
    );
  }

  /// A filled lane's tap: the order it holds, as a card's tap selects it.
  /// An order the floor does not list (filtered out) is only selected.
  void _selectLane(
    FloorModel model,
    FloorLaneSlot lane, {
    required bool openSheet,
  }) {
    for (final order in model.allOrders) {
      if (order.host == lane.host && order.item.id == lane.itemID) {
        _selectOrder(order, openSheet: openSheet);
        return;
      }
    }
    widget.onSelectOrder?.call(lane.host, lane.itemID!);
  }

  void _openInspectorSheet(
    BuildContext context,
    FloorOrderSummary order,
    FloorDagNode node,
  ) {
    // The inspector's header names the order's title, so the sheet carries
    // only its code rather than saying the title twice. Its body follows the
    // floor: the order is read again by id each time the floor changes, so a
    // press that changes the order shows in the sheet it was pressed in.
    final host = order.host;
    final id = order.item.id;
    final code = order.code;
    Sheet.show<void>(
      context,
      Sheet(
        title: code,
        child: ValueListenableBuilder<_FloorView>(
          valueListenable: _view,
          builder: (context, view, _) =>
              _sheetBody(context, view, host, id, code),
        ),
      ),
    );
  }

  /// The sheet's content for the order [host]/[id] as [view] holds it: the
  /// inspector on the order's current stage, or, once the order has left the
  /// floor, what became of it and the way out.
  Widget _sheetBody(
    BuildContext context,
    _FloorView view,
    String host,
    String id,
    String code,
  ) {
    for (final order in view.model.allOrders) {
      if (order.host != host || order.item.id != id) continue;
      final node = currentStageNode(order);
      if (node != null) return _buildInspector(order, node, now: view.now);
      break;
    }
    return Padding(
      padding: const EdgeInsets.all(Space.s16),
      child: StateMessage.empty(
        message: departureWords(code, view.model.departed[(host, id)]),
        action: StateAction('Close', onTap: () => Navigator.of(context).pop()),
      ),
    );
  }
}

/// What the floor draws at one moment: its model and the time it was read.
@immutable
class _FloorView {
  const _FloorView(this.model, this.now);

  final FloorModel model;
  final DateTime now;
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

/// The note a work-starting action carries while the factory is paused (§9):
/// the control stays where it is and says why it cannot start work.
const pauseActionNote =
    'The factory is paused, so no new work starts until you resume it';

/// Asks why the factory is being paused or resumed (factory-pause): one field,
/// and one action that confirms with or without words.
///
/// A pause needs no reason to be taken — the bridge journals whatever is typed
/// and never blocks on it — so unlike `ReasonSheet` the confirm is offered with
/// an empty field. A refusal is the bridge's own answer, said here where the
/// person acted (§7), and the action is offered again.
class _FactoryPauseSheet extends StatefulWidget {
  const _FactoryPauseSheet({required this.paused, required this.send});

  /// The sheet's title when it halts the factory, and when it resumes one.
  static const String pauseTitle = 'Pause the factory';
  static const String resumeTitle = 'Resume the factory';

  /// Whether this sheet ends a pause rather than starting one.
  final bool paused;

  /// Sends the decision with the person's reason. Throwing says the bridge
  /// refused it, in its own words.
  final Future<void> Function(String reason) send;

  @override
  State<_FactoryPauseSheet> createState() => _FactoryPauseSheetState();
}

class _FactoryPauseSheetState extends State<_FactoryPauseSheet> {
  final _reason = TextEditingController();
  bool _sending = false;
  String? _failure;

  @override
  void dispose() {
    _reason.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    if (_sending) return;
    setState(() {
      _sending = true;
      _failure = null;
    });
    try {
      await widget.send(_reason.text.trim());
      if (!mounted) return;
      Navigator.of(context).maybePop();
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _failure = describeFailure(error);
        _sending = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final paused = widget.paused;
    final label = paused
        ? _FactoryPauseSheet.resumeTitle
        : _FactoryPauseSheet.pauseTitle;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          paused
              ? 'The factory starts admitting steps again as soon as you '
                    'resume it. A turn already running is not affected.'
              : 'No new step starts while the factory is paused. Work already '
                    'in flight finishes its turn, and what is queued waits '
                    'until you resume it.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Reason',
          controller: _reason,
          hint: paused ? 'Why you are resuming it' : 'Why you are pausing it',
          enabled: !_sending,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) => _send(),
        ),
        if (_failure case final failure?) ...[
          const SizedBox(height: Space.s12),
          StateMessage.error(
            message: failure,
            retry: StateAction('Try again', onTap: _send),
          ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              _sending ? 'Sending…' : label,
              onTap: _sending ? null : _send,
            ),
            Btn('Cancel', onTap: () => Navigator.of(context).maybePop()),
          ],
        ),
      ],
    );
  }
}
