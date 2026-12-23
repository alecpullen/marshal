import 'dart:async';

import '../../model/age.dart';
import '../../model/composer_model.dart';
import '../../model/factory_store.dart';
import '../../model/factory_usage_model.dart' show formatUsageMicroUSD;
import '../../model/fleet_store.dart';
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/floor_timeline_model.dart';
import '../../model/hosts_model.dart' show HostDrain;
import '../../model/inbox_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/model_choices.dart';
import '../../model/overview_model.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/place.dart';
import '../../model/plan_progress.dart';
import '../../model/queue_model.dart';
import '../../model/revision_model.dart';
import '../../model/session_overview.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../factory/revision_sheet.dart';
import '../factory/stop_confirm.dart';
import '../factory/hold_sheets.dart';
import '../floor/floor_item_view.dart';
import '../floor/floor_queue.dart' show FloorQueueView;
import '../floor/floor_screen.dart';
import '../floor/work_desk.dart';
import '../now/now_asks.dart' show NowAskDesk, NowItemAsks;
import '../floor/parked_transcript_body.dart';
import '../floor/transcript_modal.dart';
import '../kit/kit.dart';
import '../scope/studio_scope.dart';
import '../shell/shell.dart' show PlaceNavigation;
import '../thread/link_scope.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart' show Transcript;

/// The shell's state, from what the fleet holds (§7).
///
/// A host whose token the bridge refused is `unauthorized`, never
/// `unavailable`: the two look the same from the page — nothing arrives — but
/// only one of them is about reachability, and sending a reader to check the
/// network when they need to sign in is the wrong answer to give.
StateKind? fleetStateKind({
  required bool read,
  required bool failed,
  required bool anyAgents,
  required List<HostView> hosts,
}) {
  if (!read) return StateKind.loading;
  if (hosts.isEmpty) return failed ? StateKind.error : StateKind.empty;
  if (!anyAgents && hosts.every((host) => !host.live)) {
    // Nothing is showing, so the page says why. A refusal is the one cause a
    // reader can act on, so it is named ahead of the silence beside it.
    return hosts.any((host) => host.refused)
        ? StateKind.unauthorized
        : StateKind.unavailable;
  }
  if (hosts.any((host) => !host.live)) return StateKind.stale;
  return null;
}

/// The Floor's state and the words that go with it, from what the fleet says
/// ([fleet], [fleetFailure]) and what the factory's own list read said.
///
/// Orders that were read stay on screen: a failed refresh over them is `stale`,
/// so the data is kept and marked, never wiped. A first read that failed has no
/// orders to keep, and says so as one `error` with its sentence. It is never
/// `empty` and never `stale`, because the floor was not found empty: it was not
/// read, and a stale mark with nothing under it claims data that was never
/// there.
///
/// A [factory] of null is a Floor with no factory list to read, or a fleet not
/// read yet: the fleet's own answer stands.
(StateKind?, String?) floorStateKind({
  required StateKind? fleet,
  required String? fleetFailure,
  required FactoryStore? factory,
  required List<HostView> hosts,
  required bool hasOrders,
}) {
  if (factory == null || hosts.isEmpty) return (fleet, fleetFailure);
  final refused = hosts.where((host) => host.refused).firstOrNull;
  if (!hasOrders && fleet == StateKind.unauthorized) {
    return (fleet, refused?.name);
  }
  final failure = hosts
      .map((host) => factory.failure(host.name))
      .nonNulls
      .firstOrNull;
  if (hasOrders) {
    // A host can answer the order list before its fleet stream connects.
    if (failure != null ||
        hosts.any((host) => !host.live && host.reach.name != 'connecting')) {
      return (StateKind.stale, failure);
    }
    return (null, null);
  }
  if (hosts.any(
    (host) =>
        !host.refused &&
        !factory.loaded(host.name) &&
        factory.failure(host.name) == null,
  )) {
    return (StateKind.loading, null);
  }
  if (failure != null) {
    if (hosts.any((host) => factory.loaded(host.name))) {
      // Read before and empty, and the refresh failed: what was read stands.
      return (StateKind.stale, failure);
    }
    // Nothing was ever read. A host the fleet knows is away says so as such;
    // anything else is the read's own failure, as an error.
    final away = fleet == StateKind.unavailable;
    return (away ? fleet : StateKind.error, failure);
  }
  if (hosts.every((host) => host.live || host.reach.name == 'connecting')) {
    return (null, null);
  }
  return (fleet, null);
}

/// What a queue read that failed before anything was read says, in the design
/// system's states (§7): a host the fleet cannot reach, or a bridge that
/// cannot serve the queue at all, is `unavailable`; a token the host refuses is
/// `unauthorized`; anything else is an error this Studio cannot explain.
///
/// A live bridge with no queue route answers 404, which is the same fact from
/// the reader's side as a host that is away: this daemon offers no queue here.
StateKind queueFailureState({
  required String? reach,
  required bool unavailable,
}) {
  if (unavailable) return StateKind.unavailable;
  return switch (reach) {
    'unreachable' => StateKind.unavailable,
    'unauthorized' => StateKind.unauthorized,
    _ => StateKind.error,
  };
}

/// The Factory Floor: its orders, lanes, timeline and the item surface.
///
/// Everything the place reads from the Studio is a constructor argument; the
/// services come from [StudioScope.of] (architecture.md §1, §6).
class WorkPlace extends StatelessWidget {
  const WorkPlace({
    super.key,
    required this.navigation,
    required this.audit,
    required this.spendByProject,
    required this.spendByDay,
    required this.spendByRole,
    required this.floorHostFilter,
    required this.floorProjectFilter,
    required this.floorSelection,
    required this.floorQueueChain,
    required this.floorRange,
    required this.floorView,
    required this.floorQueueView,
    required this.floorGrouping,
    required this.floorFoldOverrides,
    required this.floorPinned,
    required this.read,
    required this.failure,
    required this.floorItem,
    required this.queueFor,
    required this.drainOf,
    required this.threadOn,
    required this.showFloorItem,
    required this.go,
    required this.reread,
    required this.copyTui,
    required this.openApproveTogether,
    required this.askMarshalAbout,
    required this.onNewWorkOrder,
    required this.onGrouping,
    required this.onFolded,
    required this.onTimelineRange,
    required this.onViewChanged,
    required this.onQueueChainChanged,
    required this.onQueueViewChanged,
    required this.onSelectProject,
    required this.onSelectHost,
    required this.onPinned,
    this.itemAsksFor,
    this.itemPageFor,
    this.draftFor,
    this.desk,
  });

  /// A work item's own page, which a phone shows for a selected row (D18).
  final Widget? Function(String host, String itemID)? itemPageFor;

  /// What a person has typed on an item's asks, kept by the Studio.
  final WorkItemAskDraft Function(String host, String itemID)? draftFor;

  /// A work item's asks, wired to the factory store as the item's page wires
  /// them: what Work's row actions and its detail pane answer through. Null
  /// leaves an item's decisions to its page.
  final NowItemAsks? itemAsksFor;

  /// The screen's one `NowAskDesk` (R7), shared with the palette.
  final NowAskDesk? desk;

  final PlaceNavigation navigation;
  final FleetAudit audit;
  final FleetUsage? spendByProject;
  final FleetUsage? spendByDay;
  final FleetUsage? spendByRole;
  final String? floorHostFilter;
  final String? floorProjectFilter;
  final ({String host, String id})? floorSelection;
  final String? floorQueueChain;
  final FloorRange floorRange;
  final FloorView floorView;
  final FloorQueueView floorQueueView;
  final FloorGrouping floorGrouping;
  final Map<String, bool> floorFoldOverrides;
  final bool floorPinned;
  final bool read;
  final String? failure;
  final ({String host, String id})? floorItem;
  final QueueModel? Function(String host) queueFor;
  final HostDrain? Function(String host) drainOf;
  final model.ThreadRef? Function(String host, String id) threadOn;
  final void Function(String? host, String? id) showFloorItem;
  final void Function(Place place) go;
  final Future<void> Function() reread;
  final void Function(String command) copyTui;
  final void Function(String host, String? submissionID) openApproveTogether;
  final void Function(FloorOrderSummary order) askMarshalAbout;
  final void Function(FloorModel floorModel) onNewWorkOrder;
  final ValueChanged<FloorGrouping> onGrouping;
  final ValueChanged<Map<String, bool>> onFolded;
  final ValueChanged<FloorRange> onTimelineRange;
  final ValueChanged<FloorView> onViewChanged;
  final ValueChanged<String?> onQueueChainChanged;
  final ValueChanged<FloorQueueView> onQueueViewChanged;
  final ValueChanged<String?> onSelectProject;
  final ValueChanged<String?> onSelectHost;
  final ValueChanged<bool> onPinned;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final store = services.fleet.store;
    final overview = buildOverview(
      store,
      services.attention.inbox,
      audit: audit,
      pulls: services.attention.pulls?.views ?? const [],
      usageByProject: spendByProject,
      usageByDay: spendByDay,
      usageByRole: spendByRole,
    );
    final hostFilter = floorHostFilter;
    final allItems = [
      if (services.factory.factory != null)
        for (final host in store.hosts)
          for (final item in services.factory.factory!.items(host: host.name))
            (host: host.name, item: item),
    ];
    // What the Floor draws, which the host filter narrows and the project filter
    // narrows again. [allItems] stays whole for the one question that must not
    // be answered from a filtered view: whether an item a link named exists on
    // its host at all.
    final items = [
      for (final entry in allItems)
        if (hostFilter == null || entry.host == hostFilter) entry,
    ];
    // The items the Studio could not decode, one row each beside the readable
    // orders (self-resolving stops 8).
    final unreadable = [
      if (services.factory.factory != null)
        for (final host in store.hosts)
          if (hostFilter == null || host.name == hostFilter)
            for (final item in services.factory.factory!.unreadable(host.name))
              FloorUnreadableRow(
                host: host.name,
                id: item.id,
                title: item.title,
                error: item.error,
              ),
    ];
    // Whether the link that opened the Floor named an item its host does not
    // hold, asked of everything the store has rather than of the filtered view
    // (floor-attention D10).
    final missing = _missingFloorItem([
      for (final entry in allItems) (entry.host, entry.item.id),
      for (final entry in unreadable) (entry.host, entry.id),
    ]);
    final workerIds =
        services.factory.factory?.workerAgentIds ?? const <String>{};
    final independentAgents = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter)
          for (final agent in store.agents(host: host.name))
            if (!workerIds.contains(agent.id))
              model.threadFor(host.name, agent),
    ];
    // The agents that are factory workers carry what each is doing and its
    // todos; the item's plan-task count is the bridge's read of the
    // implementer's commits against the plan's own headings.
    final workerAgents = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter)
          for (final agent in store.agents(host: host.name))
            if (workerIds.contains(agent.id)) model.threadFor(host.name, agent),
    ];
    final planProgress = <(String, String), PlanTaskProgress>{
      for (final entry in items)
        (entry.host, entry.item.id): ?planTaskProgressOf(
          entry.item,
          services.factory.factory?.progressOf(entry.host, entry.item.id),
        ),
    };
    final queueHost = _floorQueueHost(store);
    final queue = queueHost == null ? null : queueFor(queueHost);

    // The host's pause (factory-pause): the queue carries the flag and the
    // health record carries who set it and why, so a floor that read neither
    // reports no pause rather than inventing one.
    final pause = queueHost == null
        ? null
        : services.factory.factory?.healthOf(queueHost)?.pause;

    // The factory's own troubles, above the assembly line (legibility spec D8).
    // They belong to the hosts this Floor is showing, in the store's host
    // order; when more than one is shown each row says which host it is about,
    // because "Scheduler" alone would not.
    final healthHosts = _floorHealthHosts(store, [
      for (final entry in items) entry.host,
    ], queueHost);
    final health = <HealthRow>[
      for (final name in healthHosts)
        for (final row in factoryHealthRows(
          name,
          services.factory.factory?.healthOf(name),
          store.now,
          drain: drainOf(name),
          // The Factory's own workers, so the restart row offers to pause only
          // the turns a yield stops (fast restart, R5).
          workerAgents: services.factory.factory?.workerAgentIds ?? const {},
        ))
          healthHosts.length > 1
              ? HealthRow(
                  '$name · ${row.name}',
                  row.description,
                  value: row.value,
                  host: row.host,
                  pause: row.pause,
                )
              : row,
    ];

    // The model and the screen are rebuilt whenever the queue answers: its
    // rows, its lanes and how much it holds are the scheduler's, so a read, a
    // move or an approval changes what the view draws.
    Widget floor() {
      // Who has each item's next move, as the bridge derived it (floor-attention
      // D2): the list never infers a party, or a time, from history prose. The
      // same map gives the Floor's order summaries their priority (factory
      // queue priority D2), so the model reads it before the list is built.
      final statuses = {
        for (final entry in items)
          (entry.host, entry.item.id): ?services.factory.factory?.statusOf(
            entry.host,
            entry.item.id,
          ),
      };
      final floorModel = buildFloorModel(
        items: items,
        independentAgents: independentAgents,
        workerAgents: workerAgents,
        planProgress: planProgress,
        hosts: overview.capacity,
        needsYouCount: services.attention.inbox.asks.length,
        readyPullCount: services.attention.pulls?.readyCount ?? 0,
        spend: overview.spend,
        projectFilter: floorProjectFilter,
        selectedItemId: floorSelection?.id,
        selectedItemHost: floorSelection?.host,
        queueRows: queue?.rows ?? const [],
        lanes: queue?.lanes ?? 0,
        held: queue?.held ?? 0,
        queueHost: queueHost,
        queueNext: queue != null && queue.nextKnown ? queue.next : null,
        queueFree: queue?.free ?? 0,
        health: health,
        now: store.now,
        heldItems: services.factory.factory?.heldItems ?? const {},
        pausedItems: services.factory.factory?.pausedItems ?? const {},
        // The hosts whose restart is a hand-over: the items they hold say the
        // restart will not interrupt their worker (fast restart, R3/R8).
        handoverHosts: {
          for (final name in healthHosts)
            if (drainOf(name)?.status?.kind == 'handover') name,
        },
        holds: services.factory.factory?.holds ?? const {},
        unreadable: unreadable,
        statuses: statuses,
        // The lanes the home stores per host and each host's last capacity
        // report: the Floor's rack groups by host when the factory runs
        // more than one (multi-host factory design H9, decision 1).
        hostCapacities: services.factory.factory?.hostCapacities ?? const [],
        hostLanes: services.factory.factory?.hostLanes ?? const {},
        // Each host the home last reported unreachable, with when it last
        // knew it so: the rack says why the host's items wait (multi-host
        // factory design H7, H9).
        hostUnreachable: services.factory.factory?.hostUnreachable ?? const {},
        itemSignals: {
          for (final entry in items)
            (
              entry.host,
              entry.item.id,
            ): services.factory.factory?.signalsOf(entry.host, entry.item.id) ??
                const [],
        },
        paused: (queue?.paused ?? false) || pause != null,
        pausedBy: pause?.by ?? '',
        pausedReason: pause?.reason ?? '',
      );
      final (state, detail) = _floorState(
        context,
        store,
        hostFilter: hostFilter,
        hasOrders:
            floorModel.allOrders.isNotEmpty ||
            floorModel.pausedOrders.isNotEmpty ||
            floorModel.unreadable.isNotEmpty,
      );
      // The Timeline view's rows (D8) and the health line's lost time (D9),
      // both read from the timelines the store already holds. Nothing is
      // fetched here: the view's own opening is what asks for them.
      final timelineGroups = floorTimelineRows(
        floorModel.timelineOrders,
        (host, id) => services.factory.factory?.timelineOf(host, id),
        floorRange,
        store.now,
        showFloorItem,
        // The same statuses the list is built from, so a programme's rows are
        // in the same oldest-wait-first order as the list beside them.
        statuses: statuses,
      );
      final lostRecent = floorLostInTwelveHours(
        floorModel.allOrders,
        (host, id) => services.factory.factory?.timelineOf(host, id),
      );
      final factory = services.factory.factory;
      final inboxModel = services.attention.inbox;
      // The list draws the paused items beside the rest; no count does.
      final listed = [...floorModel.allOrders, ...floorModel.pausedOrders];
      return WorkDesk(
        orders: listed,
        statuses: statuses,
        asks: inboxModel.asks,
        now: store.now,
        itemAsksFor: itemAsksFor,
        draftFor: draftFor,
        holdFor: factory == null
            ? null
            : (host, id) => HoldCommands.of(factory, host, id),
        selected: floorItem != null,
        desk: desk,
        onAnswer: (ask, action, {reply, answers}) =>
            inboxModel.answer(ask, action, reply: reply, answers: answers),
        onSelect: showFloorItem,
        onOpenFullPage: (host, id) =>
            navigation.go(Place(PlaceKind.thread, host: host, id: id)),
        onOpenItem: (host, id) =>
            navigation.go(Place(PlaceKind.thread, host: host, id: id)),
        modelFor: (entry) {
          final order = entry.order;
          if (order == null) return null;
          final route = statuses[(order.host, order.item.id)]?.route;
          final model = route?.model.trim() ?? '';
          return model.isEmpty ? null : model;
        },
        spendFor: (entry) {
          final order = entry.order;
          if (order == null) return null;
          final totals = factory?.usageOf(order.host, order.item.id)?.totals;
          if (totals == null) return null;
          if (totals.costMicroUSD == 0 && (totals.unpricedTurns ?? 0) > 0) {
            return 'Unpriced';
          }
          return formatUsageMicroUSD(totals.costMicroUSD);
        },
        builder: (deskContext, tools) => FloorScreen(
          rowActions: tools.rowActions,
          allActions: tools.allActions,
          rowMenu: tools.menu,
          itemPageFor: itemPageFor,
          detailBuilder: tools.detail,
          model: floorModel,
          now: store.now,
          seen: services.places.seen,
          usage: services.attention.plans,
          showQueue: floorView == FloorView.queue,
          showTimeline: floorView == FloorView.timeline,
          initialQueueView: floorQueueView,
          queueChainItem: floorQueueChain,
          onQueueChainChanged: onQueueChainChanged,
          onQueueViewChanged: onQueueViewChanged,
          state: state,
          stateDetail: detail,
          staleAge: state == StateKind.stale ? _floorStaleAge(store) : null,
          // The attention list's three groupings, its folded groups and its one
          // health line (D3, D4, D9).
          groups: floorListGroups(
            listed,
            statuses,
            floorGrouping,
            store.now,
            unreadable: floorModel.unreadable,
          ),
          grouping: floorGrouping,
          foldOverrides: floorFoldOverrides,
          health: floorHealthLine(
            scheduler: queueHost == null
                ? null
                : services.factory.factory?.healthOf(queueHost)?.scheduler,
            orders: floorModel.allOrders,
            statuses: statuses,
            lanes: queue?.lanes ?? 0,
            held: queue?.held ?? 0,
            idleSlots: queue?.idleSlots ?? 0,
            lostRecent: lostRecent ?? Duration.zero,
            lostRecentKnown: lostRecent != null,
            signals: [
              for (final signal
                  in queueHost == null
                      ? const <FactorySignal>[]
                      : services.factory.factory
                                ?.healthOf(queueHost)
                                ?.signals ??
                            const <FactorySignal>[])
                (
                  kind: signal.kind,
                  text: signal.text,
                  warn: signal.severity == 'warn',
                ),
            ],
          ),
          onGrouping: onGrouping,
          onFolded: onFolded,
          // The Timeline view (D8): its rows, its window and its read, which
          // starts when the view opens and stops when the person leaves it.
          timelineGroups: timelineGroups,
          timelineRange: floorRange,
          onTimelineRange: (range) {
            onTimelineRange(range);
            unawaited(_readFloorTimelines(context, floorModel, store.now));
          },
          timelineState: _floorTimelineState(context, floorModel, store.now),
          timelineDetail: _floorTimelineDetail(context, floorModel, store.now),
          timelineStaleAge: _floorStaleAge(store),
          onRetryTimeline: () =>
              unawaited(_readFloorTimelines(context, floorModel, store.now)),
          onViewChanged: (view) {
            onViewChanged(view);
            // The Timeline draws items merged on earlier days, which the hot
            // list leaves out once they are archived (spec D3): it asks the
            // bridge for closed items while it is the one shown.
            services.factory.factory?.includeClosed(view == FloorView.timeline);
            if (view == FloorView.timeline) {
              unawaited(_readFloorTimelines(context, floorModel, store.now));
            } else {
              _hideFloorTimelines(context);
            }
          },
          onRetry: () {
            unawaited(reread());
            if (detail != null) {
              unawaited(services.factory.factory?.refresh(hostFilter));
            }
          },
          // The restart row is a link to the host's Daemon update, and the
          // pause it offers is the host's own route (fast restart, R5/R8).
          onOpenHostUpdate: (host) =>
              go(Place(PlaceKind.settings, section: 'hosts', host: host)),
          onPauseRunningWork: services.factory.pauseRunningWork == null
              ? null
              : (pause) => services.factory.pauseRunningWork!(pause.host),
          queueState: _queueStateOf(queue, store, queueHost),
          queueDetail: _queueDetailOf(queue),
          onMoveQueueRow: queue == null
              ? null
              : (itemID, {before, after}) =>
                    unawaited(queue.move(itemID, before: before, after: after)),
          onSetQueuePriority: queue == null
              ? null
              : (itemID, priority) =>
                    unawaited(queue.setPriority(itemID, priority)),
          onMoveQueueRowTop: queue == null
              ? null
              : (itemID) => unawaited(queue.moveToTop(itemID)),
          onMoveQueueRowBottom: queue == null
              ? null
              : (itemID) => unawaited(queue.moveToBottom(itemID)),
          queueMoveFailure: queue?.moveFailure,
          onRetryQueue: queue == null ? null : () => unawaited(queue.refresh()),
          onApproveTogether: queue == null || services.factory.factory == null
              ? null
              : (submissionID) => openApproveTogether(queue.host, submissionID),
          // Changing the models on the work in flight (factory-model-routes) is a
          // host's own operation, so it is offered only when the floor reads one
          // host's queue and has a factory to send it with.
          onChangeModels: queue == null || services.factory.factory == null
              ? null
              : (roles) => services.factory.factory!.repointRoutes(
                  queue.host,
                  roles: roles,
                ),
          readModels: queue == null
              ? null
              : () => retryModelChoices(
                  services.attention.inbox.client(queue.host),
                ),
          // Pausing is the host's decision, so it goes to the host whose queue
          // this floor reads, and the queue is read again afterwards: its flag is
          // what the banner is drawn from (factory-pause).
          onPause: queue == null || services.factory.factory == null
              ? null
              : (reason) async {
                  await services.factory.factory!.pause(
                    queue.host,
                    reason: reason,
                  );
                  await queue.refresh();
                },
          onResume: queue == null || services.factory.factory == null
              ? null
              : (reason) async {
                  await services.factory.factory!.resume(
                    queue.host,
                    reason: reason,
                  );
                  await queue.refresh();
                },
          onNewWorkOrder:
              (services.compose.newWorkFor != null ||
                  services.factory.handoffFor != null)
              ? () => onNewWorkOrder(floorModel)
              : null,
          onSelectOrder: (host, id) => showFloorItem(host, id),
          onSelectProject: onSelectProject,
          onSelectHost: onSelectHost,
          onAttachTui: copyTui,
          onOpenTranscript: (host, id) => unawaited(
            _openFloorTranscriptModal(
              context,
              navigation,
              host: host,
              id: id,
              // A worker's slot names its agent, not its item, so the order
              // the slot belongs to says whether the host its work runs on is
              // unreachable: the popup then shows the last transcript the
              // home can read and says it is stale (multi-host factory
              // design H9, decision 3), as the item's modal passes it.
              unreachableHost: _floorUnreachableHost(floorModel, host, id),
            ),
          ),
          // A child row opens its own transcript in the same popup, through a
          // store that reads the child's stack and opens no session.
          onOpenSubagent: (host, agentId, subagentId) => unawaited(
            _openSubagentTranscript(
              context,
              navigation,
              host: host,
              agentId: agentId,
              subagentId: subagentId,
            ),
          ),
          // The one item surface (floor-attention D5, D6): the same content as a
          // modal, as a pinned panel and as the phone's sheet. The host builds
          // it, because the store and the commands are the shell's; the screen
          // decides where it opens.
          itemBuilder:
              (
                order, {
                required status,
                required pinned,
                required twoColumns,
                required scrollToAsk,
                required showTitle,
                required onOpenItem,
                onTogglePin,
                onClose,
              }) => FloorItemHost(
                key: ValueKey('floor-item/${order.host}/${order.item.id}'),
                order: order,
                status: status,
                now: store.now,
                pinned: pinned,
                twoColumns: twoColumns,
                scrollToAsk: scrollToAsk,
                showTitle: showTitle,
                onOpenItem: onOpenItem,
                onTogglePin: onTogglePin,
                onClose: onClose,
                factory: services.factory.factory,
                inbox: services.attention.inbox,
                // The queue is read again once a worker's request is answered: its
                // `ask` is the bridge's answer about the fleet, which no stream
                // carries to it.
                onWorkerAsked: () =>
                    unawaited(queue?.refresh() ?? Future.value()),
                onPriorityChanged: () =>
                    unawaited(queue?.refresh() ?? Future.value()),
                readModels: () => retryModelChoices(
                  services.attention.inbox.client(order.host),
                ),
                steerWorker: (sessionId, text) => steerWorker(
                  services.attention.inbox.client(order.host),
                  sessionId,
                  text,
                ),
                onAttachTui: copyTui,
                onOpenTranscript: () {
                  final worker = order.item.workers.isEmpty
                      ? null
                      : order.item.workers.first;
                  final id = worker == null || worker.agentID.trim().isEmpty
                      ? order.item.id
                      : worker.agentID;
                  final orderTitle = order.item.title.trim().isEmpty
                      ? order.code
                      : order.item.title.trim();
                  unawaited(
                    _openFloorTranscriptModal(
                      context,
                      navigation,
                      host: order.host,
                      id: id,
                      title: orderTitle,
                      subtitle: '${order.workHost} · ${order.code}',
                      // A host the home cannot reach has no session anything
                      // can read now: the popup shows the last transcript the
                      // home can read and says it is stale (multi-host
                      // factory design H9, decision 3).
                      unreachableHost:
                          order.unreachableSince != null &&
                              order.placedHost.isNotEmpty
                          ? order.placedHost
                          : null,
                    ),
                  );
                },
                // The full page keeps the tabs the item's own screen draws: the
                // plan, the specification, the settings and the diff (D5).
                onOpenFullPage: () => navigation.go(
                  Place(PlaceKind.thread, host: order.host, id: order.item.id),
                ),
                // Ask Marshal (factory-manager design D10): the conversation,
                // opened on this item, sending nothing. It is offered only when
                // the host serves Marshal's destination and the session may read
                // the item's project.
                onAskMarshal: services.marshal.marshalFor == null
                    ? null
                    : () => askMarshalAbout(order),
                canAskMarshal: services.marshal.canAskMarshal == null
                    ? null
                    : () => services.marshal.canAskMarshal!(
                        order.host,
                        order.item.projectRoot,
                      ),
              ),
          pinned: floorPinned,
          onPinned: onPinned,
          onCloseOrder: () => showFloorItem(null, null),
          onOpenFullPage: (host, id) =>
              navigation.go(Place(PlaceKind.thread, host: host, id: id)),
          // The item a link named is not on this floor: say so once, rather than
          // opening nothing (floor-attention D10).
          missingItem: missing,
          // And the item it named is opened, as a row's tap opens one. A Floor
          // reached another way names none, so it opens nothing.
          linkedItem: missing == null ? floorItem : null,
        ),
      );
    }

    if (queue == null) return floor();
    return AnimatedBuilder(animation: queue, builder: (context, _) => floor());
  }

  /// The host whose queue the Floor reads: the host it is filtered to, else the
  /// first host the fleet lists, which is the order the switcher shows.
  String? _floorQueueHost(FleetStore store) {
    final filter = floorHostFilter;
    if (filter != null) return filter;
    final hosts = store.hosts;
    return hosts.isEmpty ? null : hosts.first.name;
  }

  /// The hosts whose factory health this Floor shows (legibility spec D8): the
  /// ones holding an item it draws, in the store's host order, or the queue's
  /// host when none does.
  ///
  /// It follows the items on screen and not the whole fleet, so a host filter
  /// narrows the health block with the lanes it sits above. A host that holds an
  /// item but is no longer listed still counts: the item is on screen, so its
  /// daemon's troubles are too.
  ///
  /// It takes the hosts and not the items because `ui/` never names a
  /// `client/` type: the caller's item list is the contract's, and this only
  /// needs the names out of it.
  List<String> _floorHealthHosts(
    FleetStore store,
    Iterable<String> holding,
    String? queueHost,
  ) {
    final held = holding.toSet();
    final hosts = <String>[
      for (final host in store.hosts)
        if (held.contains(host.name)) host.name,
    ];
    for (final name in held) {
      if (!hosts.contains(name)) hosts.add(name);
    }
    if (hosts.isEmpty && queueHost != null) hosts.add(queueHost);
    return hosts;
  }

  /// What the Floor's queue view says about its read, in the design system's
  /// states: loading before the first answer, empty when the host holds
  /// nothing, stale when a later read failed and the last rows are still
  /// drawn, and the failure itself — unavailable, signed out or an error —
  /// when nothing was ever read.
  StateKind? _queueStateOf(QueueModel? queue, FleetStore store, String? host) {
    if (queue == null) return null;
    if (queue.failure == null) {
      if (!queue.loaded) return StateKind.loading;
      return queue.rows.isEmpty ? StateKind.empty : null;
    }
    if (queue.loaded) return StateKind.stale;
    final reach = host == null
        ? null
        : store.hosts
              .where((held) => held.name == host)
              .map((held) => held.reach.name)
              .firstOrNull;
    return queueFailureState(reach: reach, unavailable: queue.unavailable);
  }

  /// What the queue's state says, in words: the bridge's own when a read
  /// failed, and that nothing is queued when the queue is empty.
  String? _queueDetailOf(QueueModel? queue) {
    if (queue == null) return null;
    final failure = queue.failure;
    if (failure != null) return failure;
    if (queue.loaded && queue.rows.isEmpty) return 'Nothing is queued';
    return null;
  }

  /// What the Timeline view says about its own read (D8, §7): loading before
  /// the first answer, empty when there is nothing to trace, stale when a
  /// refresh failed over an older answer, unavailable when the host serves no
  /// timeline route at all, and error when the first read failed.
  StateKind? _floorTimelineState(
    BuildContext context,
    FloorModel model,
    DateTime now,
  ) {
    final factory = StudioScope.of(context).factory.factory;
    final orders = floorTimelineOrders(model.timelineOrders, floorRange, now);
    if (factory == null || orders.isEmpty) return null;
    var read = 0;
    var failed = 0;
    var stale = 0;
    var unavailable = 0;
    for (final order in orders) {
      final id = order.item.id;
      final timeline = factory.timelineOf(order.host, id);
      if (timeline != null) {
        read++;
        // A bridge without the route answers no window at all.
        if (timeline.until.trim().isEmpty) unavailable++;
      }
      if (factory.timelineFailure(order.host, id) != null) {
        failed++;
        if (timeline != null) stale++;
      }
    }
    if (read == 0) {
      if (failed > 0) return StateKind.error;
      return floorView == FloorView.timeline ? StateKind.loading : null;
    }
    if (unavailable == orders.length) return StateKind.unavailable;
    if (stale > 0) return StateKind.stale;
    return null;
  }

  /// The Timeline view's words: the first read that failed, in the bridge's
  /// own words, or null when nothing failed.
  String? _floorTimelineDetail(
    BuildContext context,
    FloorModel model,
    DateTime now,
  ) {
    final factory = StudioScope.of(context).factory.factory;
    if (factory == null) return null;
    for (final order in floorTimelineOrders(
      model.timelineOrders,
      floorRange,
      now,
    )) {
      final why = factory.timelineFailure(order.host, order.item.id);
      if (why != null) return 'The item timeline could not be read: $why';
    }
    return null;
  }

  /// What the Floor says about an item a link named that its host does not hold,
  /// or null when the link named one it does, or named none at all
  /// (floor-attention D10).
  ///
  /// [items] is every (host, id) the store holds, not the Floor's filtered view:
  /// a project or host filter hides an item from the list without removing it
  /// from the host, so asking the filtered model would report a live item as
  /// gone.
  String? _missingFloorItem(Iterable<(String, String)> items) {
    final wanted = floorItem;
    if (wanted == null) return null;
    for (final (host, id) in items) {
      if (host == wanted.host && id == wanted.id) return null;
    }
    return 'That work item is no longer on this host';
  }

  String _floorStaleAge(FleetStore store) {
    DateTime? oldest;
    for (final host in store.hosts) {
      final contact = host.lastContact;
      if (contact == null) continue;
      if (oldest == null || contact.isBefore(oldest)) oldest = contact;
    }
    return relativeAge(oldest ?? store.now, store.now);
  }

  (StateKind?, String?) _floorState(
    BuildContext context,
    FleetStore store, {
    required String? hostFilter,
    required bool hasOrders,
  }) {
    final hosts = [
      for (final host in store.hosts)
        if (hostFilter == null || host.name == hostFilter) host,
    ];
    final fleet = fleetStateKind(
      read: read,
      failed: failure != null,
      anyAgents: store.agents(host: hostFilter).isNotEmpty,
      hosts: hosts,
    );
    return floorStateKind(
      fleet: fleet,
      fleetFailure: failure,
      factory: read ? StudioScope.of(context).factory.factory : null,
      hosts: hosts,
      hasOrders: hasOrders,
    );
  }

  model.ThreadRef _resolveFloorThread(
    BuildContext context,
    String host,
    String id, {
    String? title,
    String? subtitle,
    model.ThreadStatus? status,
  }) {
    final direct = threadOn(host, id);
    if (direct != null) {
      return model.ThreadRef(
        host: direct.host,
        id: direct.id,
        project: direct.project,
        title: title ?? direct.title,
        kind: direct.kind,
        status: status ?? direct.status,
        headline: subtitle ?? direct.headline,
        stepsDone: direct.stepsDone,
        lastActive: direct.lastActive,
        planning: direct.planning,
        closed: direct.closed,
        messageCount: direct.messageCount,
      );
    }

    final factory = StudioScope.of(context).factory.factory;
    if (factory != null) {
      for (final item in factory.items(host: host)) {
        for (final worker in item.workers) {
          if (worker.agentID != id && worker.sessionID != id) continue;
          final itemTitle = item.title.trim().isNotEmpty
              ? item.title.trim()
              : item.id;
          final workerStatus = switch (workerStateOf(item, worker)) {
            WorkerState.working => model.ThreadStatus.running,
            WorkerState.failed => model.ThreadStatus.failed,
            WorkerState.finished => model.ThreadStatus.ready,
            WorkerState.parked => model.ThreadStatus.idle,
            WorkerState.unknown => statusOfItem(item),
          };
          final resolvedId = worker.sessionID.isNotEmpty
              ? worker.sessionID
              : worker.agentID;
          // The worker's session lives on the host its item was placed on,
          // not on the daemon that holds the item's record: opening it goes
          // there through the relay (multi-host factory design H9, decision
          // 3).
          final placedHost = (item.placement?.name ?? '').trim();
          return model.ThreadRef(
            host: placedHost.isEmpty ? host : placedHost,
            id: resolvedId,
            project: item.projectRoot,
            title: title ?? '${roleWords(worker.role)} · $itemTitle',
            kind: model.ThreadKind.agent,
            status: status ?? workerStatus,
            headline: subtitle ?? itemTitle,
            lastActive: StudioScope.of(context).fleet.store.now,
          );
        }
      }
    }

    return model.ThreadRef(
      host: host,
      id: id,
      project: '',
      title: title ?? id,
      kind: model.ThreadKind.agent,
      status: status ?? model.ThreadStatus.idle,
      headline: subtitle ?? '',
      lastActive: StudioScope.of(context).fleet.store.now,
    );
  }

  Future<void> _openFloorTranscriptModal(
    BuildContext context,
    PlaceNavigation navigation, {
    required String host,
    required String id,
    String? title,
    String? subtitle,
    model.ThreadStatus? status,
    int? subagentId,
    String? unreachableHost,
  }) async {
    // What the modal shows is read again each time the fleet or the factory
    // changes: it is a route, outside this screen's subtree, so a status read
    // once would still say "running" — and the composer would still offer
    // Stop — after the worker had finished (design-system.md §9).
    final openedAs = _resolveFloorThread(context, host, id).status;
    model.ThreadRef resolve() {
      // The status the caller named — the floor's node — is what the person
      // clicked, so it holds until the thread's own status moves on from the
      // one it had when the modal opened.
      final moved = _resolveFloorThread(context, host, id).status != openedAs;
      return _resolveFloorThread(
        context,
        host,
        id,
        title: title,
        subtitle: subtitle,
        status: moved ? null : status,
      );
    }

    final opened = resolve();
    final modalTitle = title ?? (opened.title.isNotEmpty ? opened.title : id);
    final modalSubtitle =
        subtitle ??
        (opened.headline.isNotEmpty
            ? '$host · ${opened.headline}'
            : '$host · ${opened.id}');
    final attach = tuiAttachFor(
      agentId: id,
      host: host,
      hostIsProfile: _hostIsProfile(context, host),
    );
    final childStore = StudioScope.of(context).fleet.subagentStore;
    // The popup is above the Studio's scope, so what its transcript reads the
    // work item from is handed to it.
    final factory = StudioScope.of(context).factory.factory;
    Widget liveBody(model.ThreadRef thread) => TranscriptModalBody(
      factory: factory,
      thread: thread,
      now: StudioScope.of(context).fleet.store.now,
      density: StudioScope.of(context).preferences.density,
      // A child's transcript is read with its own id, through a store that
      // opens no session: opening a child is a read, and never resumes the
      // worker behind it.
      threadStore: subagentId == null
          ? StudioScope.of(context).fleet.threadStore
          : childStore == null
          ? null
          : (thread) => childStore(thread, subagentId),
      // A child has no conversation of its own: the popup reads its transcript,
      // and the worker's own composer is not borrowed for it.
      composerFor: subagentId == null
          ? StudioScope.of(context).compose.composerFor
          : null,
      // A child row in the worker's popup opens the child's own popup, by the
      // same id the rack uses: both name the numeric subagent id the roster
      // and the card's row carry (D3). A child's own popup opens none.
      onOpenSubagent: subagentId != null
          ? null
          : (childId) => unawaited(
              _openSubagentTranscript(
                context,
                navigation,
                host: host,
                agentId: id,
                subagentId: childId,
              ),
            ),
    );
    // A factory worker with no running agent has no session the bridge will
    // read, so its stored transcript is read another way (and starts nothing).
    // A worker the bridge finds running after all falls back to [liveBody]. A
    // child's transcript is always the live read of its own stack.
    final parkedFor = StudioScope.of(context).fleet.parkedTranscriptFor;
    final worker = _factoryWorkerOn(context, host, id);
    // A worker the item's record cannot place — no effect read yet — keeps the
    // session read, as one that is working does.
    //
    // An unreachable host's worker has no session anything can read now, so it
    // shows the last transcript the home can read and says it is stale
    // (multi-host factory design H9, decision 3).
    final stored =
        unreachableHost != null ||
        (subagentId == null &&
            worker != null &&
            (worker.state == WorkerState.parked ||
                worker.state == WorkerState.finished ||
                worker.state == WorkerState.failed));
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([
        StudioScope.of(context).fleet.store,
        ?factory,
      ]),
      build: (sheetContext) {
        final thread = resolve();
        return buildTranscriptModalSheet(
          title: modalTitle,
          subtitle: modalSubtitle,
          status: _modalStatus(thread.status),
          attach: attach,
          onCopyTui: () => copyTui(attach.command),
          // A child has no place of its own to open full page: the worker's
          // thread is where that work lives, and the child is a read of it.
          onOpenFullPage: subagentId != null
              ? null
              : () {
                  Navigator.of(context).maybePop();
                  navigation.go(Place(PlaceKind.thread, host: host, id: id));
                },
          onClose: () => Navigator.of(context).maybePop(),
          transcript: LinkScope.carry(
            context,
            sheetContext,
            child: !stored
                ? liveBody(thread)
                : parkedFor == null
                ? Center(
                    child: StateMessage.unreadable(
                      what: 'The saved transcript',
                      reason: 'This Studio cannot read a parked worker.',
                    ),
                  )
                : ParkedModalTranscript(
                    build: () => parkedFor(host, worker?.agentID ?? id),
                    density: StudioScope.of(context).preferences.density,
                    now: StudioScope.of(context).fleet.store.now,
                    host: host,
                    unreachableHost: unreachableHost,
                    factory: factory,
                    onOpenChanges: (host, itemID) {
                      Navigator.of(sheetContext).maybePop();
                      navigation.go(
                        Place(PlaceKind.thread, host: host, id: itemID),
                      );
                    },
                    live: () => liveBody(resolve()),
                  ),
          ),
        );
      },
    );
  }

  /// Opens one of a worker's children in the same popup the worker's transcript
  /// uses, titled by the worker's role and the child's label. It reads the
  /// child's stack and opens nothing else: a read never resumes the worker.
  Future<void> _openSubagentTranscript(
    BuildContext context,
    PlaceNavigation navigation, {
    required String host,
    required String agentId,
    required int subagentId,
  }) async {
    final worker = _factoryWorkerOn(context, host, agentId);
    final role = _roleWord(worker?.role ?? '');
    await _openFloorTranscriptModal(
      context,
      navigation,
      host: host,
      id: agentId,
      title: '$role · ${_subagentLabelOf(context, host, agentId, subagentId)}',
      subagentId: subagentId,
    );
  }

  /// What a session called one of its children, or "Subagent {id}" when it
  /// named none. The popup is titled by the same words the card's row shows.
  String _subagentLabelOf(
    BuildContext context,
    String host,
    String agentId,
    int subagentId,
  ) {
    for (final agent in StudioScope.of(
      context,
    ).fleet.store.agents(host: host)) {
      if (agent.id != agentId) continue;
      final children = agent.subagents;
      if (children == null) continue;
      for (final child in children) {
        if (child.id != subagentId) continue;
        final label = (child.label ?? '').trim();
        return label.isEmpty ? 'Subagent $subagentId' : label;
      }
    }
    return 'Subagent $subagentId';
  }

  /// A factory role in the design's words: "implementer" is an Implementer.
  static String _roleWord(String role) {
    final trimmed = role.trim();
    if (trimmed.isEmpty) return 'Worker';
    return '${trimmed[0].toUpperCase()}${trimmed.substring(1).toLowerCase()}';
  }

  /// The factory worker whose agent or session is [id] on [host], the state its
  /// item's record supports, and the role its slot is named by; null for
  /// anything that is not one.
  ({String agentID, WorkerState state, String role})? _factoryWorkerOn(
    BuildContext context,
    String host,
    String id,
  ) {
    final factory = StudioScope.of(context).factory.factory;
    if (factory == null) return null;
    for (final item in factory.items(host: host)) {
      for (final worker in item.workers) {
        if (worker.agentID == id || worker.sessionID == id) {
          return (
            agentID: worker.agentID,
            state: workerStateOf(item, worker),
            role: worker.role,
          );
        }
      }
    }
    return null;
  }

  /// The host the order a worker's slot names runs on, when the home cannot
  /// reach it now, or null when it can or the slot names no order: the list's
  /// transcript popup opens the last transcript the home can read and says it
  /// is stale, exactly as the item's modal does (multi-host factory design
  /// H9, decision 3).
  String? _floorUnreachableHost(FloorModel model, String host, String id) {
    for (final order in model.allOrders) {
      if (order.host != host) continue;
      if (order.item.id != id &&
          !order.item.workers.any(
            (worker) => worker.agentID == id || worker.sessionID == id,
          )) {
        continue;
      }
      if (order.unreachableSince != null && order.placedHost.isNotEmpty) {
        return order.placedHost;
      }
      return null;
    }
    return null;
  }

  /// Whether [host] is a fleet.toml profile this client can name with
  /// `--host`: an SSH destination the daemon itself reported for it (D6).
  ///
  /// A browser names its home daemon by the page's hostname, which is no
  /// profile anywhere, so that host is never one here (F11).
  bool _hostIsProfile(BuildContext context, String host) {
    final label = host.trim();
    if (label.isEmpty || label == 'local') return false;
    for (final view in StudioScope.of(context).fleet.store.hosts) {
      if (view.name != label) continue;
      return (view.destination ?? '').trim().isNotEmpty;
    }
    return false;
  }

  Future<void> _readFloorTimelines(
    BuildContext context,
    FloorModel model,
    DateTime now,
  ) async {
    final factory = StudioScope.of(context).factory.factory;
    if (factory == null || floorView != FloorView.timeline) return;
    final since = floorRangeSince(floorRange, now);
    // Every row the axis can draw, whatever the model's own set reaches back
    // to: a merge older than the range is off the axis and is not read — plus
    // every owned item, which the health line's twelve-hour sum is gated on
    // (D9) and which includes a merge earlier today that no 12 h axis draws.
    final byHost = <String, List<String>>{};
    for (final order in floorTimelineReads(
      model.timelineOrders,
      model.allOrders,
      floorRange,
      now,
    )) {
      byHost.putIfAbsent(order.host, () => []).add(order.item.id);
    }
    // Clear first: a host the new range leaves with no rows must stop polling
    // the selection the old range installed, rather than refresh it for the
    // rest of the session.
    factory.hideAllTimelines();
    for (final entry in byHost.entries) {
      await factory.readTimelines(entry.key, entry.value, since);
    }
  }

  /// Stops the Timeline view's reads when the person leaves it. Each host's
  /// cached timelines stay, so returning to the view draws at once.
  ///
  /// Every selection is dropped, not just the shown hosts' ones: a host can
  /// hold a selection the current range no longer draws, and leaving the view
  /// is the moment nothing shows it any more.
  void _hideFloorTimelines(BuildContext context) {
    StudioScope.of(context).factory.factory?.hideAllTimelines();
  }
}

class FloorItemHost extends StatefulWidget {
  const FloorItemHost({
    super.key,
    required this.order,
    required this.status,
    required this.now,
    required this.pinned,
    required this.twoColumns,
    required this.scrollToAsk,
    required this.showTitle,
    this.onOpenItem,
    this.onTogglePin,
    this.onClose,
    this.factory,
    this.inbox,
    this.onWorkerAsked,
    this.onPriorityChanged,
    required this.readModels,
    required this.steerWorker,
    required this.onAttachTui,
    required this.onOpenTranscript,
    required this.onOpenFullPage,
    this.onAskMarshal,
    this.canAskMarshal,
  });

  final FloorOrderSummary order;

  /// Who has the item's next move, as the Floor's list worked it out.
  final FloorWaitGroup status;
  final DateTime now;

  /// How the Floor is showing it: pinned to the side, in two columns, opened at
  /// its ask, with its title in the sheet's row rather than its own header.
  final bool pinned;
  final bool twoColumns;
  final bool scrollToAsk;
  final bool showTitle;

  /// Opens another item in the same view: a need or a dependent.
  final void Function(String host, String id)? onOpenItem;
  final VoidCallback? onTogglePin;
  final VoidCallback? onClose;
  final FactoryStore? factory;

  /// The inbox a worker's request is answered through, as an agent's is.
  final InboxModel? inbox;

  /// Called once a worker's request was answered, so the queue that reported it
  /// is read again.
  final VoidCallback? onWorkerAsked;

  /// Called once the item's priority moved, so the host's queue view can be
  /// read again (factory queue priority D8).
  final VoidCallback? onPriorityChanged;
  final Future<List<ModelChoice>> Function() readModels;
  final Future<void> Function(String sessionId, String text) steerWorker;
  final void Function(String command) onAttachTui;
  final VoidCallback onOpenTranscript;

  /// Opens the full work item page, which keeps the plan, specification,
  /// settings and diff tabs the item's own screen draws (D5).
  final VoidCallback onOpenFullPage;

  /// Opens Marshal's conversation on this host about the item (factory-manager
  /// design D10). Null when the host serves no Marshal destination.
  final VoidCallback? onAskMarshal;

  /// Whether the session reading the Floor may read the item's project, which
  /// is what *Ask Marshal* is offered on: a conversation that could not read
  /// the work could not answer. Null — an app that wires no access read — hides
  /// the action.
  final Future<bool> Function()? canAskMarshal;

  @override
  State<FloorItemHost> createState() => _FloorItemHostState();
}

class _FloorItemHostState extends State<FloorItemHost> {
  String? _error;
  List<ModelChoice> _models = const [];

  /// Whether this session may read the item's project, so *Ask Marshal* is
  /// offered (factory-manager design D10). It starts false and the read is
  /// asked once: an action that appears a moment late is better than one that
  /// opens a conversation which cannot answer.
  bool _canAskMarshal = false;

  @override
  void initState() {
    super.initState();
    // The Floor lists summaries; the inspector shows more of the order than a
    // card does, so the order it shows is held open and read whole.
    widget.factory?.open(widget.order.host, widget.order.item.id);
    if (widget.factory != null) {
      // A model list that did not arrive leaves the pickers with the refs they
      // hold; it is not the inspector's own error to draw.
      unawaited(
        widget.readModels().then<void>((models) {
          if (mounted) setState(() => _models = models);
        }, onError: (Object _) {}),
      );
    }
    final canAsk = widget.canAskMarshal;
    if (canAsk != null) {
      unawaited(
        canAsk().then((allowed) {
          if (mounted && allowed) setState(() => _canAskMarshal = true);
        }),
      );
    }
  }

  @override
  void didUpdateWidget(FloorItemHost oldWidget) {
    super.didUpdateWidget(oldWidget);
    final was = (oldWidget.order.host, oldWidget.order.item.id);
    final now = (widget.order.host, widget.order.item.id);
    if (was != now || !identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory?.close(was.$1, was.$2);
      widget.factory?.open(now.$1, now.$2);
    }
  }

  @override
  void dispose() {
    widget.factory?.close(widget.order.host, widget.order.item.id);
    super.dispose();
  }

  Future<void> _command(Future<Object?> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// The ask's Stop, through the sheet the work item page puts in front of the
  /// same control: the two surfaces draw one button, so they must not differ in
  /// what a tap costs.
  Future<void> _confirmStop(FactoryStore store) async {
    final host = widget.order.host;
    final id = widget.order.item.id;
    if (!await confirmStopWork(context)) return;
    if (!mounted) return;
    await _command(() => store.stopItem(host, id));
  }

  Future<void> _propose(
    BuildContext context,
    String host,
    WorkItemView view, {
    String? proposed,
  }) async {
    final store = widget.factory;
    if (store == null) return;
    final profiles = await store.verificationProfiles(host, view.projectRoot);
    if (!context.mounted) return;
    final model = RevisionModel(
      approved: view.plan,
      spec: view.spec,
      baseRevision: view.revision,
      baseHash: view.baseHash,
      activeCriteria: view.acceptanceCriteria,
      profiles: profiles,
      submit: (plan) async {
        await store.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
        );
      },
      submitWithCriteria: (plan, criteria) async {
        await store.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
          acceptanceCriteria: criteria,
        );
      },
    );
    // The same change carried again, as the work item page's propose does: a
    // proposal written against a revision that has moved is proposed again
    // against the revision approved now rather than silently rebased
    // (studio polish 4, R18).
    if (proposed != null) model.change(proposed);
    await showRevisionSheet(context, model);
    model.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final order = widget.order;
    final host = order.host;
    final item = order.item;
    final store = widget.factory;
    final view = WorkItemView.of(
      host,
      item,
      // The host's items go with the item, so a need's state and "Needed by"
      // are read from the items themselves rather than guessed — the same
      // argument the work item page makes for the same view
      // (factory-queue decision 7).
      items: store?.items(host: host) ?? const [],
      held: order.held,
      hold: order.hold,
      // The bridge's derived status is what a stop card explains itself from
      // (factory-legibility D1, D3).
      status: store?.statusOf(host, item.id),
      // The Floor lists summaries: the round list is built once the whole
      // record has loaded, and the line above it reads before then.
      whole: store?.isFull(host, item.id) ?? false,
    );
    final inbox = widget.inbox;
    final workerAsk = order.workerAsk;
    // The request's card follows the inbox, which keeps its sending and its
    // failure: the Floor shows what the answer did, in the bridge's words.
    // The answer names the worker's own session, from the item's worker
    // record: a request's id is unique only within its session.
    final sessionId = workerAsk == null ? '' : workerSessionOf(item, workerAsk);
    if (inbox == null || workerAsk == null || sessionId.isEmpty) {
      return _inspector(context, view, null);
    }
    return ListenableBuilder(
      listenable: inbox,
      builder: (context, _) => _inspector(
        context,
        view,
        inbox.workerAskFor(host, workerAsk, sessionId: sessionId),
      ),
    );
  }

  Widget _inspector(
    BuildContext context,
    WorkItemView view,
    inbox.Ask? workerAsk,
  ) {
    final order = widget.order;
    final host = order.host;
    final item = order.item;
    final store = widget.factory;
    final inbox = widget.inbox;
    // The item's worker, for the transcript and the TUI handoff: the item's own
    // record names it, and a view that names none falls back to no control
    // rather than to an item id that is not a session.
    final worker = item.workers.isEmpty ? null : item.workers.first;
    final attachId = worker == null
        ? ''
        : (worker.agentID.trim().isEmpty
              ? worker.sessionID.trim()
              : worker.agentID.trim());
    final attachCommand = attachId.isEmpty
        ? null
        : tuiAttachCommand(agentId: attachId, host: host);
    return FloorItemView(
      order: order,
      status: widget.status,
      now: widget.now,
      pinned: widget.pinned,
      twoColumns: widget.twoColumns,
      scrollToAsk: widget.scrollToAsk,
      showTitle: widget.showTitle,
      itemView: view,
      // The item's own twelve hours (D7), from the read the store made when
      // this item opened. Null until it answers, which leaves the section out
      // rather than drawing an empty track.
      timeline: _itemTimeline(store, host, item.id),
      models: _models,
      workerAsk: workerAsk,
      workerAskRole: order.workerAsk?.role ?? '',
      attachCommand: attachCommand,
      // Moving an item between hosts is the home's operator's decision,
      // offered only when the item can move and another host admits it
      // (multi-host factory design H5, decision 5, H9). The bridge refuses a
      // target that is unreachable, whose report is stale, or that is below
      // its disk or memory floor, so those are left out here too.
      moveTargets: factoryItemCanMove(item)
          ? factoryMoveTargets(
              item: item,
              hostCapacities: store?.hostCapacities ?? const [],
              hostUnreachable: store?.hostUnreachable ?? const {},
              now: widget.now,
              memoryFloor:
                  store?.hostSettingsOf(host)?.settings.memoryFloor ?? 0,
            )
          : const [],
      onMove: store == null
          ? null
          : (target) => _command(() => store.move(host, item.id, target)),
      onOpenItem: widget.onOpenItem,
      onSetPriority: store == null
          ? null
          : (priority) => _command(() async {
              await store.setPriority(host, item.id, priority);
              widget.onPriorityChanged?.call();
              return null;
            }),
      onTogglePin: widget.onTogglePin,
      onClose: widget.onClose,
      onAnswerWorkerAsk: inbox == null
          ? null
          : (ask, action, {reply, answers}) {
              unawaited(
                inbox
                    .answer(ask, action, reply: reply, answers: answers)
                    .whenComplete(() => widget.onWorkerAsked?.call()),
              );
            },
      conflict: _error ?? store?.conflictOf(host, item.id),
      outcome: store?.outcomeOf(host, item.id),
      onAttachTui: widget.onAttachTui,
      onOpenTranscript: widget.onOpenTranscript,
      onOpenFullPage: widget.onOpenFullPage,
      // Ask Marshal is offered only once the session's read on the item's
      // project is known, so a conversation that could not answer is never an
      // action (factory-manager design D10).
      onAskMarshal: _canAskMarshal ? widget.onAskMarshal : null,
      onApprove: store == null
          ? null
          : () => _command(() => store.approve(host, item.id)),
      onAnswer: store == null
          ? null
          : (answer) => _command(
              () => store.answerDecision(
                host,
                item.id,
                decisionID: view.decisionID,
                answer: answer,
              ),
            ),
      // The Floor answers the same stop as the work item's screen, and a refusal
      // is the card's to show, so it is thrown rather than caught here (C5).
      onAccept: store == null
          ? null
          : (reason) => store.accept(host, item.id, view.decisionID, reason),
      onAdoptHead: store == null
          ? null
          : (reason) => store.adoptHead(host, item.id, view.decisionID, reason),
      onSoftStart: store == null
          ? null
          : () => _command(() => store.softStart(host, item.id)),
      onStopWorker: store == null
          ? null
          : () => store.stopWorker(host, item.id, view.decisionID),
      // The ask's own Pause: the page's stop of the item (a convergence ask
      // draws it), wired here so the control a person sees does what it says.
      // It takes the page's confirmation: one tap must not end a run (§9).
      onStop: store == null ? null : () => _confirmStop(store),
      onResume: store == null
          ? null
          : () => _command(() => store.resumeItem(host, item.id)),
      onCloseWork: store == null
          ? null
          : (reason, closePR) => _command(
              () => store.closeItem(
                host,
                item.id,
                reason: reason,
                closePR: closePR,
              ),
            ),
      onDropNeed: store == null
          ? null
          : (needID) => _command(() => store.dropNeed(host, item.id, needID)),
      onDeliveryChoice: store == null
          ? null
          : (choice, brief) => store.deliveryChoice(
              host,
              item.id,
              view.decisionID,
              choice,
              brief: brief,
            ),
      onRetryWork: store == null
          ? null
          : (choice) => _command(
              () => store.retry(
                host,
                item.id,
                reason: choice.note,
                rounds: choice.rounds,
                merges: choice.merges,
                implementerRoute: choice.route.isEmpty ? null : choice.route,
              ),
            ),
      onReconcile: store == null
          ? null
          : ({bool stopped = false}) => _command(
              () => store.reconcile(
                host,
                item.id,
                stoppedWorker: stopped ? view.workerID : null,
              ),
            ),
      onComplete: store == null
          ? null
          : () => _command(() => store.complete(host, item.id)),
      onMergeAndComplete: store == null
          ? null
          : (runChoice) => _command(
              () => store.mergeAndComplete(host, item.id, runChoice: runChoice),
            ),
      onReopen: store == null
          ? null
          : () => _command(() => store.reopen(host, item.id)),
      onProposeChange: store == null
          ? null
          : () => unawaited(_propose(context, host, view)),
      // The plan change waiting for the person (studio polish 4, R18): the
      // same four commands the work item page wires to its card, each naming
      // the exact proposal, version and candidate the person read so a stale
      // one is refused and the card says so in the bridge's words.
      onAuthorizePlanChange: store == null || view.planChange == null
          ? null
          : (routing, strategy) => store.authorizeRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
              baseRevision: view.planChange!.baseRevision,
              baseHash: view.planChange!.baseHash,
              candidateHash: view.planChange!.candidateHash,
              routing: routing,
              strategy: strategy,
            ),
      onRejectPlanChange: store == null || view.planChange == null
          ? null
          : () => store.rejectRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      onWithdrawPlanChange: store == null || view.planChange == null
          ? null
          : () => store.withdrawRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      // A proposal written against a revision that has moved is proposed again
      // against the revision approved now, carrying the same text.
      onReproposePlanChange: store == null || view.planChange == null
          ? null
          : () => _propose(
              context,
              host,
              view,
              proposed: view.planChange!.proposed,
            ),
    );
  }

  /// The item's own timeline as the item view draws it (D7): the twelve hours
  /// the store read when this item opened, or null until that read answers or
  /// when the bridge serves no timeline route (its window is empty).
  FloorItemTimeline? _itemTimeline(
    FactoryStore? store,
    String host,
    String id,
  ) {
    final timeline = store?.timelineOf(host, id);
    if (timeline == null) return null;
    var since = DateTime.tryParse(timeline.since);
    final until = DateTime.tryParse(timeline.until);
    if (since == null || until == null) return null;
    // An incremental refresh keeps the range's first left edge while its right
    // one moves, so a held timeline's window grows past the twelve hours the
    // heading names. The track is drawn over the trailing twelve, which is
    // what the person is being shown, and the chips clip to the same window.
    const window = Duration(hours: 12);
    final trailing = until.subtract(window);
    if (since.isBefore(trailing)) since = trailing;
    return FloorItemTimeline(
      since: since,
      until: until,
      spans: floorTimelineSpans(timeline, widget.now),
      totals: floorTimelineTotals(timeline, window: window),
    );
  }
}

Status _modalStatus(model.ThreadStatus status) => switch (status) {
  model.ThreadStatus.needsYou => Status.needsYou,
  model.ThreadStatus.running => Status.running,
  model.ThreadStatus.ready => Status.ready,
  model.ThreadStatus.failed => Status.failed,
  model.ThreadStatus.idle => Status.idle,
};

/// Owns the read of a parked worker's stored transcript for the life of the
/// modal.
class ParkedModalTranscript extends StatefulWidget {
  const ParkedModalTranscript({
    super.key,
    required this.build,
    required this.density,
    required this.now,
    required this.host,
    required this.live,
    this.unreachableHost,
    this.factory,
    this.onOpenChanges,
  });

  final FactoryStore? factory;
  final void Function(String host, String itemID)? onOpenChanges;

  final ParkedTranscriptStore Function() build;
  final Density density;
  final DateTime now;
  final String host;
  final Widget Function() live;

  /// The host the home cannot reach, when that is why the stored transcript
  /// is shown: it is the last the home can read, and it is stale (multi-host
  /// factory design H9, decision 3).
  final String? unreachableHost;

  @override
  State<ParkedModalTranscript> createState() => _ParkedModalTranscriptState();
}

class _ParkedModalTranscriptState extends State<ParkedModalTranscript> {
  late final ParkedTranscriptStore _store = widget.build();

  @override
  void dispose() {
    _store.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ParkedTranscriptBody(
    store: _store,
    density: widget.density,
    now: widget.now,
    host: widget.host,
    live: widget.live,
    unreachableHost: widget.unreachableHost,
    factory: widget.factory,
    onOpenChanges: widget.onOpenChanges,
  );
}

class TranscriptModalBody extends StatefulWidget {
  const TranscriptModalBody({
    super.key,
    required this.thread,
    required this.now,
    required this.density,
    this.threadStore,
    this.composerFor,
    this.onOpenSubagent,
    this.factory,
  });

  final FactoryStore? factory;

  final model.ThreadRef thread;
  final DateTime now;
  final Density density;
  final StackStore Function(model.ThreadRef thread)? threadStore;
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Opens one of the worker's children in the transcript popup, by its own
  /// id. Null leaves a child row a fact. A child's own transcript never
  /// opens a child of its own here.
  final void Function(int subagentId)? onOpenSubagent;

  @override
  State<TranscriptModalBody> createState() => _TranscriptModalBodyState();
}

class _TranscriptModalBodyState extends State<TranscriptModalBody> {
  StackStore? _store;
  late final ThreadViewState _view = ThreadViewState()
    ..density = widget.density;
  ComposerModel? _composer;

  bool get _turnRunning =>
      widget.thread.status == model.ThreadStatus.running ||
      widget.thread.status == model.ThreadStatus.needsYou;

  @override
  void initState() {
    super.initState();
    final buildStore = widget.threadStore;
    if (buildStore != null) {
      final store = buildStore(widget.thread)..start();
      _store = store;
      _composer = widget.composerFor?.call(widget.thread, _view);
      _composer?.setRunning(_turnRunning);
      final composer = _composer;
      if (composer != null) unawaited(composer.refreshAccess());
    }
  }

  @override
  void didUpdateWidget(TranscriptModalBody old) {
    super.didUpdateWidget(old);
    if (old.thread.status != widget.thread.status) {
      _composer?.setRunning(_turnRunning);
    }
  }

  @override
  void dispose() {
    _store
      ?..stop()
      ..dispose();
    _view.dispose();
    _composer?.dispose();
    super.dispose();
  }

  /// Moves the transcript's browse cursor to a plan step's first recorded
  /// beat and unfolds what the person folded away: the transcript's own cursor
  /// and folds, never an opened detail or another tab (D2).
  void _openTask(String ref) {
    final store = _store;
    if (store == null || store.node(ref) == null) return;
    bool unfoldTo(String parentId) {
      final node = store.node(parentId);
      if (node == null) return false;
      final children = node.children ?? const <String>[];
      if (children.contains(ref)) {
        if (_view.folded(parentId)) _view.toggleFold(parentId);
        return true;
      }
      for (final child in children) {
        if (unfoldTo(child)) {
          if (_view.folded(parentId)) _view.toggleFold(parentId);
          return true;
        }
      }
      return false;
    }

    for (final root in store.roots) {
      if (root == ref) break;
      if (unfoldTo(root)) break;
    }
    _view.cursor = ref;
  }

  @override
  Widget build(BuildContext context) {
    final store = _store;
    if (store == null) {
      return Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: StateMessage.unavailable(host: widget.thread.host),
        ),
      );
    }
    final composer = _composer;
    // The same overview, plan and transcript components a session's screen
    // draws: the projection is rebuilt whenever the store moves, so a worker
    // finishing with the popup open stops saying it runs, and its plan and
    // children are read from its own stack.
    return ListenableBuilder(
      listenable: store,
      builder: (context, _) => TranscriptBody(
        overview: SessionOverview.fromStack(
          store,
          thread: widget.thread,
          historical: widget.thread.closed,
        ),
        session: (store.sessionId, store.subagentId),
        status: widget.thread.closed ? null : widget.thread.status,
        now: widget.now,
        onOpenTask: _openTask,
        onOpenSubagent: widget.onOpenSubagent,
        transcript: Transcript(
          store: store,
          view: _view,
          now: widget.now,
          running: _turnRunning,
          factory: widget.factory,
          home: (host: widget.thread.host, project: widget.thread.project),
        ),
        composer: composer == null
            ? null
            : ThreadComposer(model: composer, view: _view),
      ),
    );
  }
}
