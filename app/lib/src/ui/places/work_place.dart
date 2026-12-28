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
import '../../model/overview_model.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/place.dart';
import '../../model/plan_progress.dart';
import '../../model/queue_model.dart';
import '../../model/session_overview.dart';
import '../../model/stack_merge.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../../model/worker_follow.dart';
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../factory/merge_run_sheet.dart' show askMergeRunChoice;
import '../factory/hold_sheets.dart';
import '../floor/floor_screen.dart';
import '../floor/followed_worker.dart';
import '../floor/worker_page.dart' show storedStateWord;
import '../floor/work_desk.dart';
import '../now/now_asks.dart' show NowAskDesk, NowItemAsks;
import '../floor/parked_transcript_body.dart';
import '../floor/transcript_modal.dart';
import '../kit/kit.dart';
import '../shared/item_link.dart';
import '../scope/studio_scope.dart';
import '../shell/shell.dart' show PlaceNavigation;
import '../thread/link_scope.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart' show Transcript, saidNothing;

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
    required this.floorFoldOverrides,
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
    required this.onNewWorkOrder,
    required this.onFolded,
    required this.onTimelineRange,
    required this.onViewChanged,
    required this.onQueueChainChanged,
    required this.onSelectProject,
    required this.onSelectHost,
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
  final Map<String, bool> floorFoldOverrides;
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
  final void Function(FloorModel floorModel) onNewWorkOrder;
  final ValueChanged<Map<String, bool>> onFolded;
  final ValueChanged<FloorRange> onTimelineRange;
  final ValueChanged<FloorView> onViewChanged;
  final ValueChanged<String?> onQueueChainChanged;
  final ValueChanged<String?> onSelectProject;
  final ValueChanged<String?> onSelectHost;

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
          healthHosts.length > 1 ? row.onHost(name) : row,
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
        merges: services.factory.factory?.mergePhases ?? const {},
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
            navigation.go(itemLink(context, host, id)),
        onOpenItem: (host, id) => navigation.go(itemLink(context, host, id)),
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
        builder: (deskContext, tools) {
          // The rows the list draws come from all three sets: an earlier
          // merge is only on the timeline, and a paused member is in
          // pausedOrders. A stack's progress must read every member (M9).
          final stackItems = [
            for (final order in [
              ...floorModel.allOrders,
              ...floorModel.pausedOrders,
              ...floorModel.timelineOrders,
            ])
              order.item,
          ];
          return FloorScreen(
            outlines: services.factory.outline,
            stackMergeFor: factory == null
                ? null
                : (host, itemID) => stackMergeModelFor(
                    factory,
                    host,
                    itemID,
                    runChoiceOf: (target) =>
                        askMergeRunChoice(deskContext, target),
                  ),
            stackProgressFor: (row) => stackProgressOf(
              row.order.item,
              items: stackItems,
              status: (id) => statuses[(row.order.host, id)],
            ),
            rowActions: tools.rowActions,
            allActions: tools.allActions,
            rowMenu: tools.menu,
            holdFor: factory == null
                ? null
                : (host, id) => HoldCommands.of(factory, host, id),
            itemPageFor: itemPageFor,
            // A plan change a thread proposed names that thread and opens it,
            // as the item page's and Now's cards do.
            planChangeThreadTitle: (threadID) =>
                services.talks?.threads.entry(null, threadID)?.thread.title,
            onOpenPlanChangeThread: (threadID) {
              final host =
                  services.talks?.threads.entry(null, threadID)?.host ??
                  floorSelection?.host ??
                  hostFilter ??
                  queueHost;
              go(Place.talk(host: host, id: threadID));
            },
            model: floorModel,
            now: store.now,
            seen: services.places.seen,
            inference: services.attention.inference,
            onOpenInference: (tab) {
              services.attention.inference?.tab.value = tab;
              go(const Place(PlaceKind.settings, section: 'inference'));
            },
            factoryView: floorView == FloorView.factory,
            queueChainItem: floorQueueChain,
            onQueueChainChanged: onQueueChainChanged,
            state: state,
            stateDetail: detail,
            staleAge: state == StateKind.stale ? _floorStaleAge(store) : null,
            // The attention list's groups, its folded groups and its one
            // health line (D3, D4, D9).
            groups: floorListGroups(
              listed,
              statuses,
              FloorGrouping.waitingOn,
              store.now,
              unreadable: floorModel.unreadable,
            ),
            foldOverrides: floorFoldOverrides,
            health: floorHealthLine(
              scheduler: queueHost == null
                  ? null
                  : services.factory.factory?.healthOf(queueHost)?.scheduler,
              orders: floorModel.allOrders,
              statuses: statuses,
              lanes: queue?.lanes ?? 0,
              held: queue?.held ?? 0,
              lostRecent: lostRecent ?? Duration.zero,
              lostRecentKnown: lostRecent != null,
              waits: [
                for (final name in healthHosts)
                  for (final wait in factoryWaits(
                    services.factory.factory?.healthOf(name),
                    store.now,
                  ))
                    healthHosts.length > 1 ? '$wait on $name' : wait,
              ],
            ),
            onFolded: onFolded,
            // The Timeline view (D8): its rows, its window and its read, which
            // starts when the view opens and stops when the person leaves it.
            timelineGroups: timelineGroups,
            timelineItems: {
              for (final order in floorTimelineReads(
                floorModel.timelineOrders,
                floorModel.allOrders,
                floorRange,
                store.now,
              ))
                (order.host, order.item.id),
            },
            onTimelineItems: () =>
                unawaited(_readFloorTimelines(context, floorModel, store.now)),
            timelineRange: floorRange,
            onTimelineRange: (range) {
              onTimelineRange(range);
              unawaited(
                _readFloorTimelines(
                  context,
                  floorModel,
                  store.now,
                  range: range,
                ),
              );
            },
            timelineState: _floorTimelineState(context, floorModel, store.now),
            timelineDetail: _floorTimelineDetail(
              context,
              floorModel,
              store.now,
            ),
            timelineStaleAge: _floorStaleAge(store),
            onRetryTimeline: () =>
                unawaited(_readFloorTimelines(context, floorModel, store.now)),
            onViewChanged: (view) {
              onViewChanged(view);
              // The Timeline draws items merged on earlier days, which the hot
              // list leaves out once they are archived (spec D3): it asks the
              // bridge for closed items while it is the one shown.
              services.factory.factory?.includeClosed(
                view == FloorView.factory,
              );
              if (view == FloorView.factory) {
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
                : (itemID, {before, after}) => unawaited(
                    queue.move(itemID, before: before, after: after),
                  ),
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
            onRetryQueue: queue == null
                ? null
                : () => unawaited(queue.refresh()),
            onApproveTogether: queue == null || services.factory.factory == null
                ? null
                : (submissionID) =>
                      openApproveTogether(queue.host, submissionID),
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
            onCloseOrder: () => showFloorItem(null, null),
            onOpenFullPage: (host, id) =>
                navigation.go(itemLink(context, host, id)),
            // The item a link named is not on this floor: say so once, rather than
            // opening nothing (floor-attention D10).
            missingItem: missing,
            // And the item it named is opened, as a row's tap opens one. A Floor
            // reached another way names none, so it opens nothing.
            linkedItem: missing == null ? floorItem : null,
          );
        },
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
      return floorView == FloorView.factory ? StateKind.loading : null;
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
    Widget liveBody(
      model.ThreadRef thread, [
      String? emptyMessage,
      ThreadViewState? view,
    ]) => TranscriptModalBody(
      emptyMessage: emptyMessage,
      view: view,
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
    // read, so where it is read from is asked of its transcript route, and
    // asked again as it moves. A child's transcript is always the live read of
    // its own stack.
    final parkedFor = StudioScope.of(context).fleet.parkedTranscriptFor;
    final worker = _factoryWorkerOn(context, host, id);
    // An unreachable host's worker has no session anything can read now, so it
    // shows the last transcript the home can read and says it is stale
    // (multi-host factory design H9, decision 3).
    final followed =
        subagentId == null && (worker != null || unreachableHost != null);
    final density = StudioScope.of(context).preferences.density;
    final now = StudioScope.of(context).fleet.store.now;

    Sheet sheet(
      BuildContext sheetContext, {
      required Status status,
      required bool attachable,
      required Widget transcript,
    }) => buildTranscriptModalSheet(
      title: modalTitle,
      subtitle: modalSubtitle,
      status: status,
      attach: attachable ? attach : null,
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
      transcript: LinkScope.carry(context, sheetContext, child: transcript),
    );

    final agentID = worker?.agentID ?? id;
    // Built before the sheet: its header reads the route's answer too.
    final follower = !followed || parkedFor == null
        ? null
        : WorkerFollower(
            host: host,
            id: agentID,
            factory: factory,
            density: density,
            store: parkedFor(host, agentID),
          );
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([
        StudioScope.of(context).fleet.store,
        ?factory,
        ?follower?.store,
      ]),
      build: (sheetContext) {
        final thread = resolve();
        if (!followed) {
          return sheet(
            sheetContext,
            status: _modalStatus(thread.status),
            attachable: true,
            transcript: liveBody(thread),
          );
        }
        if (follower == null) {
          // A host that wired no transcript route can still read a worker the
          // record does not call stopped.
          final stopped =
              unreachableHost != null ||
              worker?.state == WorkerState.parked ||
              worker?.state == WorkerState.finished ||
              worker?.state == WorkerState.failed;
          if (!stopped) {
            return sheet(
              sheetContext,
              status: _modalStatus(thread.status),
              attachable: true,
              transcript: liveBody(thread),
            );
          }
          return sheet(
            sheetContext,
            status: _modalStatus(thread.status),
            attachable: false,
            transcript: Center(
              child: StateMessage.unreadable(
                what: 'The saved transcript',
                reason: 'This Studio cannot read a parked worker.',
              ),
            ),
          );
        }
        final store = follower.store;
        final record = follower.record;
        final live = store.status == ParkedTranscriptStatus.live;
        final loading = store.status == ParkedTranscriptStatus.loading;
        final working =
            record == null || recordedStateOf(record) == WorkerState.working;
        var status = _modalStatus(thread.status);
        if (!live && !loading && status == Status.running) {
          status = Status.idle;
        }
        return sheet(
          sheetContext,
          status: status,
          // The daemon refuses to attach to a worker that is not running, so
          // no command is offered for one.
          attachable: live || (working && (unreachableHost != null || loading)),
          transcript: FollowedWorker(
            create: () => follower,
            builder: (followedContext, follower) => ParkedTranscriptBody(
              store: follower.store,
              view: follower.view,
              density: density,
              now: now,
              host: host,
              stateWord: storedStateWord(follower.record),
              unreachableHost: unreachableHost,
              factory: factory,
              onOpenChanges: (host, itemID) {
                Navigator.of(sheetContext).maybePop();
                navigation.go(Place(PlaceKind.thread, host: host, id: itemID));
              },
              live: () {
                final record = follower.record;
                return liveBody(
                  resolve(),
                  record == null ? null : workerWaitingWords(record),
                  follower.view,
                );
              },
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

  /// Reads the timelines Factory view draws over [range], or over the page's
  /// own range when it is null. A press on a range passes the one pressed: this
  /// widget still holds the old one until it is built again.
  Future<void> _readFloorTimelines(
    BuildContext context,
    FloorModel model,
    DateTime now, {
    FloorRange? range,
  }) async {
    final factory = StudioScope.of(context).factory.factory;
    // Every caller reads for Factory view: a tap or a link that just opened it
    // calls before this place has rebuilt with the new `floorView`, so the
    // widget's own field is stale here and cannot gate the read.
    if (factory == null) return;
    final shown = range ?? floorRange;
    final since = floorRangeSince(shown, now);
    // Every row the axis can draw, whatever the model's own set reaches back
    // to: a merge older than the range is off the axis and is not read — plus
    // every owned item, which the health line's twelve-hour sum is gated on
    // (D9) and which includes a merge earlier today that no 12 h axis draws.
    final byHost = <String, List<String>>{};
    for (final order in floorTimelineReads(
      model.timelineOrders,
      model.allOrders,
      shown,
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

Status _modalStatus(model.ThreadStatus status) => switch (status) {
  model.ThreadStatus.needsYou => Status.needsYou,
  model.ThreadStatus.running => Status.running,
  model.ThreadStatus.ready => Status.ready,
  model.ThreadStatus.failed => Status.failed,
  model.ThreadStatus.idle => Status.idle,
};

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
    this.emptyMessage,
    this.view,
  });

  final FactoryStore? factory;

  /// The reading position a followed worker keeps between its saved and live
  /// views. Null gives the popup its own.
  final ThreadViewState? view;

  /// What a factory worker that has said nothing is waiting on. Null draws the
  /// empty transcript as it is.
  final String? emptyMessage;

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
  late final ThreadViewState _view =
      widget.view ?? (ThreadViewState()..density = widget.density);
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
    if (widget.view == null) _view.dispose();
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
        transcript: widget.emptyMessage != null && saidNothing(store, _view)
            ? Center(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.all(Space.s16),
                  child: StateMessage.empty(message: widget.emptyMessage!),
                ),
              )
            : Transcript(
                kind: TranscriptKind.worker,
                store: store,
                view: _view,
                now: widget.now,
                running: _turnRunning,
                factory: widget.factory,
                home: (
                  host: widget.thread.host,
                  project: widget.thread.project,
                ),
              ),
        composer: composer == null
            ? null
            : ThreadComposer(model: composer, view: _view),
      ),
    );
  }
}
