import 'dart:async';

import '../../model/age.dart';
import '../../model/backlog_model.dart';
import '../../model/composer_model.dart';
import '../../model/factory_hold.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart';
import '../../model/factory_usage_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../client/transport.dart' show BridgeFailure;
import '../../client/contract.g.dart';
import '../../model/floor_model.dart';
import '../../model/inbox_model.dart';
import '../../model/inference_model.dart';
import '../../model/item_overview_store.dart';
import '../../model/item_pictures_model.dart';
import '../../model/model_choices.dart';
import '../../model/model_words.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/place.dart';
import '../../model/pulls_model.dart';
import '../../model/revision_model.dart';
import '../../model/row_signals.dart';
import '../../model/stack_merge.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/work_item_model.dart';
import '../factory/hold_sheets.dart';
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../factory/item_model_sheet.dart';
import '../factory/merge_run_sheet.dart' show askMergeRunChoice;
import '../factory/revision_sheet.dart';
import '../factory/route_change_sheet.dart';
import '../factory/work_item_screen.dart';
import '../floor/worker_page.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import '../scope/studio_scope.dart';
import '../thread/link_scope.dart';
import '../now/now_asks.dart' show NowAskDesk;
import '../pulls/fix_control.dart' show pullCardActions;
import 'work_place.dart' show TranscriptModalBody;

/// One work item's place: the item as the factory store holds it, with the
/// asks it waits on and the pull requests it reached.
///
/// The place keeps the item current — the store polls — so a stage, an ask and
/// a card move without the person leaving the thread.
class WorkItemPlace extends StatefulWidget {
  const WorkItemPlace({
    super.key,
    required this.thread,
    required this.factory,
    this.pulls,
    this.threadStore,
    this.composerFor,
    this.now,
    this.density = Density.reading,
    this.onRetry,
    this.onOpenItem,
    this.onOpenOrder,
    this.readModels,
    this.onSetEdges,
    this.onOpenAudit,
    this.onAskMarshal,
    this.onOpenWork,
    this.backlog,
    this.onDiscarded,
    this.inbox,
    this.onWorkerAsked,
    this.onPriorityChanged,
    this.threadPlaceFor,
    this.parkedTranscriptFor,
    this.askDraft,
    this.desk,
    this.worker,
    this.onWorker,
    this.planChangeThreadTitle,
    this.onOpenPlanChangeThread,
  });

  /// The title of a thread that proposed a plan change, by its id, for the
  /// card the page draws. Null leaves the card naming it "a thread".
  final String? Function(String threadID)? planChangeThreadTitle;

  /// Opens a proposing thread's screen, for the card the page draws. Null
  /// leaves the card's name plain text.
  final void Function(String threadID)? onOpenPlanChangeThread;

  /// The worker whose transcript is open, as the place names it. It is read
  /// only with [onWorker].
  final String? worker;

  /// Opens a worker's transcript, or closes it with null, by moving to the
  /// place that says so: Back then returns to the item. Null keeps the choice
  /// in the page, for a host with no places.
  final void Function(String? agentID)? onWorker;

  final model.ThreadRef thread;

  /// What the person has typed on this item's asks, kept by the Studio.
  final WorkItemAskDraft? askDraft;

  /// The Studio's ask rules, shared with Now, Work and the palette.
  final NowAskDesk? desk;
  final FactoryStore factory;
  final PullsModel? pulls;

  /// Reads a parked worker's stored transcript, the way the Floor reads one
  /// (D11): the Transcript tab draws the newest worker's. Null leaves the tab
  /// saying this Studio cannot read one.
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;

  /// Opens Settings' Audit section filtered to this item: what changed about
  /// it, read from the log rather than guessed (who-did-what D5, plan 3 task
  /// 3). Null leaves the action off a build that wires no log.
  final VoidCallback? onOpenAudit;

  /// *Ask Marshal* about this item (factory-manager D10).
  final VoidCallback? onAskMarshal;

  /// The breadcrumb's way back to Work.
  final VoidCallback? onOpenWork;

  /// Opens another work item's thread, on this host: what a need and a merge
  /// that waits for one do (factory-queue decision 6).
  final void Function(String itemID)? onOpenItem;

  /// Opens the Order tab of Settings › Inference, from the priority menu's
  /// *Change the order*. The shell's own route to that tab.
  final VoidCallback? onOpenOrder;

  /// Builds the item's project's backlog (queue spec §6.4). Null leaves a
  /// finding as a fact, with no action that could only fail.
  final BacklogModel Function(String host, String root)? backlog;

  /// What a finished discard does next: the shell leaves the item's page for
  /// the Floor and says how many drafts went (factory-authoring 1 §4.3). The
  /// item's own widget cannot navigate — the place and the notice are the
  /// page's — so the count is handed out and the page takes it from there.
  final void Function(int count)? onDiscarded;

  /// Reads PLACEHOLDER, once, when the screen opens:
  /// what a retry may route the implementer to. Null leaves the current
  /// profile the retry's only choice (factory decision 7).
  final Future<List<ModelChoice>> Function()? readModels;

  /// Opens the edges sheet for this order (queue spec §5.1). Null leaves the
  /// action off a build that reads no queue, rather than offering a sheet that
  /// could not save.
  final VoidCallback? onSetEdges;

  /// The transcript a worker's conversation is read from, and its composer:
  /// F3's screen, embedded (F6 decision 6).
  final StackStore Function(model.ThreadRef thread)? threadStore;
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;
  final DateTime? now;

  /// The density the item's worker transcript opens at, passed on from the
  /// Studio: what Settings' General section chose.
  final Density density;

  final VoidCallback? onRetry;

  /// The inbox, which owns the ask a worker's request is and posts its answer:
  /// the same card answers here as in Needs you, with the same sending and
  /// failure states. Null leaves the request unanswerable here rather than
  /// drawing a control that could only fail.
  final InboxModel? inbox;

  /// Asks again what the host's items are doing, after a worker's request was
  /// answered: the card leaves when the bridge stops reporting it, not before.
  final VoidCallback? onWorkerAsked;

  /// Called once the item's priority moved, so the host's queue view can be
  /// read again (factory queue priority D8).
  final VoidCallback? onPriorityChanged;

  /// Builds the worker's conversation with its own stores; the shell holds
  /// that move-only place in R1 (architecture.md §6).
  final Widget Function(
    model.ThreadRef thread,
    StackStore Function(model.ThreadRef) build,
    ThreadViewState view,
    String emptyMessage,
  )?
  threadPlaceFor;

  @override
  State<WorkItemPlace> createState() => _WorkItemPlaceState();
}

class _WorkItemPlaceState extends State<WorkItemPlace> {
  /// The item's pictures, read when its Changes tab opens (pictures P5).
  ItemPicturesModel? _pictures;

  ItemPicturesModel? _picturesFor(String host, String itemId) {
    final client = widget.factory.clientFor(host);
    if (client == null) return _pictures;
    if (_pictures == null || _pictures!.itemId != itemId) {
      _pictures?.dispose();
      _pictures = ItemPicturesModel.withClient(client, itemId: itemId);
    }
    return _pictures;
  }

  /// What quick decisions said about the item's latest review (spec O5, O6),
  /// read once with the item's findings and again when the latest review
  /// changes.
  ItemSecondLookModel? _secondLook;
  String _secondLookKey = '';

  ItemSecondLookModel? _secondLookFor(String host, String itemId) {
    final client = widget.factory.clientFor(host);
    // Without a client, another item's cached answers must not be applied to
    // this one's findings by index (spec O7).
    if (client == null) {
      return _secondLook?.itemId == itemId ? _secondLook : null;
    }
    if (_secondLook == null || _secondLook!.itemId != itemId) {
      _secondLook?.removeListener(_changed);
      _secondLook?.dispose();
      _secondLook = ItemSecondLookModel.withClient(client, itemId: itemId);
      _secondLook!.addListener(_changed);
      _secondLookKey = '';
    }
    return _secondLook;
  }

  /// The requests this item's workers are parked on, as asks a person answers
  /// here (factory reliability finding 7).
  ///
  /// The work item model already carries them from the bridge's derived
  /// status, with the role and the session an answer names; the inbox knows how
  /// to answer one, and refuses a request it cannot name a session for.
  List<WorkerAskView> _workerAsks(String host, WorkItemView view) {
    final inbox = widget.inbox;
    if (inbox == null) return const [];
    final asks = <WorkerAskView>[];
    for (final worker in view.workerAsks) {
      final ask = inbox.workerAskFor(
        host,
        worker.request,
        sessionId: worker.sessionID,
      );
      if (ask != null) asks.add((role: worker.role, ask: ask));
    }
    return asks;
  }

  /// The bridge's refusal of the last action, in its own words: a conflict is
  /// not an error the person made, and the action stays available.
  String? _error;

  /// The worker whose conversation is open in the centre, or null while the
  /// item's activity is.
  String? _localWorker;

  String? get _worker => widget.onWorker == null ? _localWorker : widget.worker;

  void _showWorker(String? agentID) {
    final move = widget.onWorker;
    if (move != null) return move(agentID);
    setState(() => _localWorker = agentID);
  }

  /// The daemon's account of the item, read while this page is up.
  late ItemOverviewStore _overview;

  ItemOverviewStore _readOverview() =>
      ItemOverviewStore(
          host: widget.thread.host,
          id: widget.thread.id,
          factory: widget.factory,
        )
        ..addListener(_changed)
        ..start();

  /// Each worker's own screen state, by session id: the worker is a thread
  /// this page draws in its centre, so its transcript keeps the position,
  /// folds and draft the person chose there, and a different worker does not
  /// inherit them. It opens at the Studio's configured density.
  final _workerViews = <String, ThreadViewState>{};

  ThreadViewState _workerViewFor(String sessionID) =>
      _workerViews[sessionID] ??= (ThreadViewState()..density = widget.density);

  /// The host's models, for a retry's picker. Read once when the item's screen
  /// opens: the list is a property of the host, not of the item, so a poll
  /// never reads it again (factory decision 7).
  List<ModelChoice> _models = const [];

  /// The item's project's backlog, built when the screen first draws, and the
  /// root it was built for: an item never moves between projects, so it is
  /// built once.
  BacklogModel? _backlog;
  String? _backlogRoot;

  /// The backlog a finding on this item can be sent to, or null when the host
  /// wired none.
  BacklogModel? _backlogFor(String host, String root) {
    final build = widget.backlog;
    if (build == null) return null;
    if (_backlog == null || _backlogRoot != root) {
      _backlog?.dispose();
      _backlog = build(host, root);
      _backlogRoot = root;
    }
    return _backlog;
  }

  /// The last observed item state and merge batch state, so completing a merge
  /// triggers an immediate pull-request refresh rather than leaving PrCard
  /// showing the pull request as open until the next pulls poll.
  String? _lastItemState;
  String? _lastBatchState;

  @override
  void initState() {
    super.initState();
    // The list holds summaries. The item's own page reads its rounds, plan and
    // journal, so it holds the item open: the store fetches the whole record
    // and keeps it current while this page is up.
    widget.factory.open(widget.thread.host, widget.thread.id);
    _overview = _readOverview();
    _syncTrackedItem();
    widget.factory.addListener(_factoryChanged);
    widget.pulls?.addListener(_changed);
    final read = widget.readModels;
    if (read != null) {
      // The pickers are a convenience: a list that did not arrive leaves the
      // refs they hold rather than reaching the zone as an uncaught error.
      unawaited(
        read().then<void>((models) {
          if (mounted) setState(() => _models = models);
        }, onError: (Object _) {}),
      );
    }
  }

  /// The host's routing, which the priority menu's order words come from. It
  /// arrives after the first frame, so the menu is redrawn when it lands.
  InferenceModel? _inference;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // A dependency, not a plain lookup: a scope that is replaced rebinds here.
    final inference = context
        .dependOnInheritedWidgetOfExactType<StudioScope>()
        ?.services
        .attention
        .inference;
    if (identical(inference, _inference)) return;
    _inference?.removeListener(_changed);
    _inference = inference;
    _inference?.addListener(_changed);
  }

  @override
  void didUpdateWidget(WorkItemPlace oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory.removeListener(_factoryChanged);
      widget.factory.addListener(_factoryChanged);
    }
    if (!identical(oldWidget.pulls, widget.pulls)) {
      oldWidget.pulls?.removeListener(_changed);
      widget.pulls?.addListener(_changed);
    }
    if (oldWidget.thread.host != widget.thread.host ||
        oldWidget.thread.id != widget.thread.id ||
        !identical(oldWidget.factory, widget.factory)) {
      oldWidget.factory.close(oldWidget.thread.host, oldWidget.thread.id);
      widget.factory.open(widget.thread.host, widget.thread.id);
      _overview.dispose();
      _overview = _readOverview();
      _syncTrackedItem();
    }
  }

  @override
  void dispose() {
    _overview.dispose();
    widget.factory.close(widget.thread.host, widget.thread.id);
    widget.factory.removeListener(_factoryChanged);
    widget.pulls?.removeListener(_changed);
    _inference?.removeListener(_changed);
    _inference = null;
    _pictures?.dispose();
    _secondLook?.removeListener(_changed);
    _secondLook?.dispose();
    _backlog?.dispose();
    for (final view in _workerViews.values) {
      view.dispose();
    }
    _workerViews.clear();
    super.dispose();
  }

  void _syncTrackedItem() {
    final item = widget.factory.byId(widget.thread.host, widget.thread.id);
    _lastItemState = item?.state;
    _lastBatchState = item?.completion?.batch?.state;
  }

  void _factoryChanged() {
    final item = widget.factory.byId(widget.thread.host, widget.thread.id);
    final state = item?.state;
    final batchState = item?.completion?.batch?.state;
    final mergeFinished =
        (batchState == 'complete' && _lastBatchState != 'complete') ||
        (state == 'closed' && _lastItemState != 'closed');
    _lastItemState = state;
    _lastBatchState = batchState;
    if (mergeFinished) {
      unawaited(widget.pulls?.refresh(widget.thread.host));
    }
    _changed();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final host = widget.thread.host;
    final item = widget.factory.byId(host, widget.thread.id);
    // The page reads what a summary leaves out, so it draws once the item's
    // whole record has arrived: loading until then, and the bridge's words if
    // it could not be read.
    if (item == null || !widget.factory.isFull(host, widget.thread.id)) {
      return _missing(context, host);
    }
    final pulls = widget.pulls?.forThread(widget.thread) ?? const <PullView>[];
    // The host's items go with the item, so a need's state and "Needed by" are
    // read from the items themselves rather than guessed (factory-queue
    // decision 7).
    final store = widget.factory;
    final secondLook = _secondLookFor(host, item.id);
    final reviewKey = latestReviewKey(item);
    if (secondLook != null && reviewKey != _secondLookKey) {
      _secondLookKey = reviewKey;
      if (reviewKey.isNotEmpty) unawaited(secondLook.read());
    }
    // Where a priority's work goes is only said for an item on a host pool,
    // and only once the host's routing has been read.
    final routing = StudioScope.maybeOf(context)?.attention.inference
        ?.routingFor(host);
    final view = WorkItemView.of(
      host,
      item,
      items: widget.factory.items(host: host),
      held: widget.factory.isHeld(host, item.id),
      hold: widget.factory.holdOf(host, item.id),
      // The bridge's derived status is what a stop card explains itself from
      // (factory-legibility D1, D3).
      status: store.statusOf(host, item.id),
      statusOf: (id) => store.statusOf(host, id),
      progress: store.progressOf(host, item.id),
      caller: store.callerOf(host),
      callerState: store.callerStateOf(host),
      merge: store.mergePhaseFor(host, item.id),
      secondLook: secondLook?.value,
      pools: routing?.settings?.settings.providerPools ?? const [],
    );
    // Who is asking decides what a held item offers (factory hold D18).
    if (item.hold != null && store.callerStateOf(host) == CallerState.loading) {
      unawaited(store.readCaller(host));
    }
    final worker = view.workers
        .where((each) => each.agentID == _worker)
        .firstOrNull;
    final build = widget.threadStore;
    final usageData = store.usageOf(host, item.id);
    final usageReadAt = store.usageReadAt(host, item.id);
    final usageIsStale = store.usageIsStale(host, item.id);
    final usage = store.usageIsUnavailable(host, item.id)
        ? const FactoryUsageView.unavailable()
        : usageData == null
        ? switch (store.usageFailure(host, item.id)) {
            final failure? => FactoryUsageView.error(failure),
            null => const FactoryUsageView.loading(),
          }
        : FactoryUsageView.of(
            usageData,
            stale: usageIsStale,
            staleAge: usageIsStale && usageReadAt != null
                ? relativeAge(usageReadAt, widget.now ?? DateTime.now())
                : null,
          );
    final words = priorityOrderWords(routing, view.ordersPool);
    final orderOf = words == null
        ? null
        : (FactoryPriority tier) => words(tier.wire);
    // Today's share, when the item waits on one: what the block offers, and
    // what only a host that can take the choice offers.
    final shareHold = view.shareHold;
    final shareInference = _inference;
    final shareProvider = (shareHold?.provider ?? '').trim();
    final shareReading = shareHold == null || shareInference == null
        ? null
        : shareInference
              .providersOn(host)
              .where((p) => p.id == shareProvider)
              .firstOrNull;
    final shareDay = shareReading?.day;
    final shareClientAvailable = shareInference?.clientFor?.call(host) != null;
    final shareModelAvailable = widget.factory.clientFor(host) != null;
    final shareRole = shareHold == null
        ? RouteRole.implementer
        : shareHoldRole(item, shareHold);
    return WorkItemScreen(
      orderOf: orderOf,
      onOrder: orderOf == null ? null : widget.onOpenOrder,
      warnings: signalSentences(widget.factory.signalsOf(host, item.id)),
      askDraft: widget.askDraft,
      desk: widget.desk,
      factory: store,
      planChangeThreadTitle: widget.planChangeThreadTitle,
      onOpenPlanChangeThread: widget.onOpenPlanChangeThread,
      insideThreadID: null,
      center: worker == null
          ? null
          : WorkerPage(
              key: ValueKey('worker-page:${worker.agentID}'),
              host: host,
              id: worker.agentID,
              view: _workerViewFor(worker.sessionID),
              density: widget.density,
              now: widget.now ?? DateTime.now(),
              factory: store,
              parkedTranscriptFor: widget.parkedTranscriptFor,
              barless: true,
              onBack: () => _showWorker(null),
              live: build == null
                  ? null
                  : (thread, view, emptyMessage) =>
                        widget.threadPlaceFor?.call(
                          thread,
                          build,
                          view,
                          emptyMessage,
                        ) ??
                        const SizedBox.shrink(),
            ),
      liveTranscriptFor: build == null
          ? null
          : (thread, emptyMessage) => TranscriptModalBody(
              key: ValueKey('tab-live:${thread.id}'),
              factory: store,
              thread: thread,
              now: widget.now ?? DateTime.now(),
              density: widget.density,
              threadStore: build,
              composerFor: widget.composerFor,
              emptyMessage: emptyMessage,
            ),
      overview: _overview.view,
      onOpenWorker: (opened) => _showWorker(opened.agentID),
      onSetEdges: widget.onSetEdges,
      onOpenAudit: widget.onOpenAudit,
      onAskMarshal: widget.onAskMarshal,
      onOpenWork: widget.onOpenWork,
      // Offered only when the item can move and another host admits it: the
      // bridge refuses a target that is unreachable, stale or below a floor.
      moveTargets: factoryItemCanMove(item)
          ? factoryMoveTargets(
              item: item,
              hostCapacities: store.hostCapacities,
              hostUnreachable: store.hostUnreachable,
              now: widget.now ?? DateTime.now(),
              memoryFloor:
                  store.hostSettingsOf(host)?.settings.memoryFloor ?? 0,
            )
          : const [],
      onMove: (target) => _command(() => store.move(host, item.id, target)),
      onProposeChange: build == null
          ? null
          : () => unawaited(_propose(context, host, view)),
      // The plan change waiting for the person (plan change review plan,
      // task 3): one card's three commands, each naming the exact proposal,
      // version and candidate the person read, so a stale one is refused and
      // the card says so in the bridge's words.
      onAuthorizePlanChange: view.planChange == null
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
      onRejectPlanChange: view.planChange == null
          ? null
          : () => store.rejectRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      onWithdrawPlanChange: view.planChange == null
          ? null
          : () => store.withdrawRevision(
              host,
              item.id,
              proposalId: view.planChange!.id,
              proposalVersion: view.planChange!.version,
            ),
      // A proposal written against a revision that has moved is proposed again
      // against the revision approved now, carrying the same text: the bridge
      // refuses the old one rather than rebasing it silently.
      onReproposePlanChange: view.planChange == null
          ? null
          : () => _propose(
              context,
              host,
              view,
              proposed: view.planChange!.proposed,
              reason: view.planChange!.reason,
            ),
      // The files this draft was built from, re-read at the refs it recorded
      // (factory-authoring 4 D2). Only a draft with a recorded source offers it,
      // which the tab decides from the item it draws.
      onRefreshSources: item.state == 'draft'
          ? () => store.refreshSources(host, item.id)
          : null,
      // A review finding can be sent to the item's project backlog (queue spec
      // §6.4). Null when the host wired no backlog: the finding stays a fact.
      onAddToBacklog: switch (_backlogFor(host, item.projectRoot)) {
        null => null,
        final backlog => (finding, index) async {
          final entry = await backlog.addFinding(
            itemID: view.id,
            itemTitle: view.title,
            // The round the review came from, so the entry's link names it
            // (queue spec §6.1).
            round: finding.round,
            index: index,
            title: finding.title,
            notes: finding.detail,
          );
          if (entry == null) {
            return (
              words: backlog.failure ?? 'The finding was not added.',
              ok: false,
            );
          }
          return (words: 'In the backlog: ${entry.title}', ok: true);
        },
      },
      item: view,
      holds: HoldCommands.of(store, host, item.id),
      onRetryCaller: () => unawaited(store.readCaller(host)),
      density: widget.density,
      parkedTranscriptFor: widget.parkedTranscriptFor,
      // A worker's request is answered where the item is shown: the bridge's
      // status names each parked worker, and the inbox owns the ask (factory
      // reliability finding 7).
      workerAsks: _workerAsks(host, view),
      onAnswerWorkerAsk: widget.inbox == null
          ? null
          : (ask, action, {reply, answers}) {
              unawaited(
                widget.inbox!
                    .answer(ask, action, reply: reply, answers: answers)
                    .whenComplete(() => widget.onWorkerAsked?.call()),
              );
            },
      now: widget.now,
      pulls: pulls,
      pictures: _picturesFor(host, item.id),
      conflict: _error ?? store.conflictOf(host, item.id),
      outcome: store.outcomeOf(host, item.id),
      usage: usage,
      onRetryUsage: () async => store.rereadUsage(host, item.id),
      onRetry: widget.onRetry,
      onOpenItem: widget.onOpenItem,
      stackMergeFor: _stackMergeModel,
      onStopStack: (stackID) => _command(() async {
        final client = store.clientFor(host);
        if (client == null) return null;
        await client.stopFactoryStack(stackID);
        unawaited(store.refresh(host));
        return null;
      }),
      onSetPriority: (priority) => _command(() async {
        await store.setPriority(host, item.id, priority);
        widget.onPriorityChanged?.call();
        return null;
      }),
      onDropNeed: (needID) =>
          _command(() => store.dropNeed(host, item.id, needID)),
      onReview: switch (LinkScope.maybeOf(context)) {
        null => null,
        final links => () => links.open(Place.review(host: host, id: item.id)),
      },
      onSetReview: (skipIfClean) async {
        try {
          await store.setReview(host, item.id, skipIfClean: skipIfClean);
        } finally {
          unawaited(_overview.load());
        }
      },
      onAnswer: (answer) => _command(
        () => store.answerDecision(
          host,
          item.id,
          decisionID: view.decisionID,
          answer: answer,
        ),
      ),
      // A refused acceptance is the card's to show, in the bridge's own words and
      // with the reason the person typed still in the sheet, so it is thrown to
      // the card rather than swallowed into this screen's banner (design C5).
      onAccept: (reason) =>
          store.accept(host, item.id, view.decisionID, reason),
      // An adoption's refusal is the bridge's own answer too: it re-reads the
      // pull request, so its words belong beside the reason the person kept.
      onAdoptHead: (reason) =>
          store.adoptHead(host, item.id, view.decisionID, reason),
      // The deliberate soft-start override (blast radius design D3): the item
      // starts on the blocking need's current published head, and its ready
      // gate still waits for the need.
      onSoftStart: () => store.softStart(host, item.id),
      // A stop's refusal is the bridge's own answer too — the worker is in the
      // middle of a turn — so it is thrown to the card that sent it.
      onStopWorker: () => store.stopWorker(host, item.id, view.decisionID),
      // A delivery choice's refusal is the bridge's own answer too: it is
      // thrown to the card or the sheet that sent it, which keeps the brief.
      onDeliveryChoice: (choice, brief) => store.deliveryChoice(
        host,
        item.id,
        view.decisionID,
        choice,
        brief: brief,
      ),
      onRetryWork: (choice) => _command(
        () => store.retry(
          host,
          item.id,
          reason: choice.note,
          rounds: choice.rounds,
          merges: choice.merges,
          implementerRoute: choice.route.isEmpty ? null : choice.route,
        ),
      ),
      onReconcile: ({bool stopped = false}) => _command(
        () => store.reconcile(
          host,
          item.id,
          stoppedWorker: stopped ? view.workerID : null,
        ),
      ),
      models: _models,
      onComplete: () => _command(() => store.complete(host, item.id)),
      onMergeAndComplete: (runChoice) => _merge(host, item.id, runChoice),
      onReopen: () => _command(() => store.reopen(host, item.id)),
      onStop: () => _command(() => store.stopItem(host, item.id)),
      onResume: () => _command(() => store.resumeItem(host, item.id)),
      onClose: (reason, closePR) => _command(
        () => store.closeItem(host, item.id, reason: reason, closePR: closePR),
      ),
      // A discard ends the draft and everything that needs it in one request,
      // then leaves for the Floor: the item is in no list any more, so its own
      // page is the one place it cannot stay (factory-authoring 1 §4.3).
      onDiscard: (ids, reason) => _discard(host, item.id, ids, reason),
      dependents: [
        for (final each in store.liveDependentsOf(host, {item.id}))
          (
            id: each.id,
            title: each.title.trim().isEmpty ? each.id : each.title.trim(),
            isDraft: each.state == 'draft',
          ),
      ],
      pullActionsFor: widget.pulls == null
          ? null
          : (context, pull) =>
                pullCardActions(context, pull: pull, model: widget.pulls!),
      onDoNotWait: view.optionalCheck == null
          ? null
          : () => store.doNotWaitFor(
              host,
              item.projectRoot,
              view.optionalCheck!.key,
            ),
      onShareMore: shareHold == null || shareInference == null
          ? null
          : shareClientAvailable
          ? () => _share(host, shareProvider, 'more', shareInference)
          : null,
      onShareIgnore: shareHold == null || shareInference == null
          ? null
          : shareClientAvailable
          ? () => _share(host, shareProvider, 'ignore', shareInference)
          : null,
      onChangeShareModel: shareHold == null || !shareModelAvailable
          ? null
          : () => unawaited(
              _changeShareModel(
                context,
                host,
                item.id,
                routesOf(item),
                shareRole,
              ),
            ),
      onChangeModel: (role, follows) =>
          unawaited(_changeModel(context, host, view, role, follows)),
      shareWindow: (shareDay?.window ?? '').toLowerCase(),
      shareUntil: shareReading == null || shareDay == null
          ? null
          : shareUntilWords(shareReading, widget.now ?? DateTime.now()),
    );
  }

  /// Opens who does [role] on one item, or gives it back to the default.
  Future<void> _changeModel(
    BuildContext context,
    String host,
    WorkItemView view,
    RouteRole role,
    bool follows,
  ) async {
    final item = widget.factory.byId(host, view.id);
    if (item == null) return;
    final config = item.approvals.isEmpty
        ? item.draft.config
        : item.approvals.last.config;
    final spec = RouteSpec.of(switch (role) {
      RouteRole.implementer => config.implementerRouting,
      RouteRole.reviewer => config.reviewerRouting,
      RouteRole.followUpReviewer => config.followUpReviewerRouting,
    });
    final routing = StudioScope.maybeOf(context)?.attention.inference
        ?.routingFor(host);
    await showItemModelSheet(
      context,
      role: role,
      follows: follows,
      defaultWords: _defaultWordsFor(routing, role, view.projectRoot),
      current: spec.model,
      currentThinking: spec.thinking,
      models: _models,
      onDefault: () async {
        final report = await widget.factory.followDefault(host, role, [
          view.id,
        ]);
        if (report.refused > 0) {
          throw BridgeFailure(
            0,
            report.refusals.firstOrNull?.reason ?? 'The bridge refused it',
          );
        }
        if (report.skipped > 0) {
          throw BridgeFailure(0, 'This item cannot take a route change now.');
        }
        await widget.factory.refresh(host);
      },
      onModel: (model, thinking) async {
        await widget.factory.repointItem(
          host,
          view.id,
          roles: {role: RouteSpec(model: model, thinking: thinking)},
        );
        await widget.factory.refresh(host);
      },
    );
  }

  /// The default for [role] in words, as the item sheet names it: the
  /// project's own default when it has one (G5), else the host's.
  String _defaultWordsFor(
    InferenceRouting? routing,
    RouteRole role,
    String root,
  ) {
    const unset = 'Not set. Each project says who.';
    if (role == RouteRole.followUpReviewer) return unset;
    final settings = routing?.settings?.settings;
    final fields = root.isEmpty ? null : routing?.defaults[root]?.fields;
    bool own(FactoryDefaultField? field) {
      final source = field?.source ?? '';
      return source == 'projectFactoryDefaults' ||
          source == 'projectAgentDefaults';
    }

    final poolField = role == RouteRole.implementer
        ? 'implementerPool'
        : 'reviewerPool';
    final routeField = role == RouteRole.implementer
        ? 'implementerRouting'
        : 'reviewerRouting';
    final projectPool = fields?[poolField];
    var name = own(projectPool) && projectPool?.value is String
        ? (projectPool!.value as String).trim()
        : '';
    if (name.isEmpty) {
      final projectRoute = fields?[routeField];
      if (own(projectRoute)) {
        final spec = RouteSpec.of(projectRoute?.value);
        if (spec.agent.isNotEmpty) return spec.label;
        if (spec.model.isNotEmpty) {
          return '${modelDisplayName(modelName(spec.model))}, '
              '${_effortWords(spec.thinking)}';
        }
      }
    }
    if (name.isEmpty && settings != null) {
      name =
          ((role == RouteRole.implementer
                      ? settings.defaultImplementerPool
                      : settings.defaultReviewerPool) ??
                  '')
              .trim();
    }
    if (name.isEmpty) return unset;
    final pool = (settings?.providerPools ?? const <FactoryProviderPool>[])
        .where((p) => p.name == name)
        .firstOrNull;
    if (pool == null) return name;
    final groups = pool.groups ?? const <FactoryPoolGroup>[];
    if (groups.length == 1) {
      return '${groups.first.name}, ${_effortWords(groups.first.thinking ?? '')}';
    }
    if (groups.isEmpty && pool.routes.length == 1) {
      return '${modelDisplayName(modelName(pool.routes.first.model))}, '
          '${_effortWords(pool.routes.first.thinking ?? '')}';
    }
    return name;
  }

  static String _effortWords(String? level) =>
      level == null || level.isEmpty ? 'default effort' : '$level effort';

  /// Applies one choice about today's share and reads the item's status again.
  Future<String?> _share(
    String host,
    String provider,
    String action,
    InferenceModel inference,
  ) async {
    final failure = await inference.chooseShare(host, provider, action);
    await widget.factory.refresh(host);
    return failure;
  }

  Future<void> _changeShareModel(
    BuildContext context,
    String host,
    String id,
    Map<RouteRole, RouteSpec> current,
    RouteRole role,
  ) async {
    await showRouteChangeSheet(
      context,
      RouteChangeSheet(
        title: RouteChangeSheet.itemTitle,
        current: current,
        itemCount: 1,
        models: _models,
        initialRole: role,
        onSubmit: (roles) async {
          await widget.factory.repointItem(host, id, roles: roles);
          await widget.factory.refresh(host);
          return const RouteChangeReport(
            changed: 1,
            unchanged: 0,
            skipped: 0,
            refused: 0,
            refusals: [],
          );
        },
      ),
    );
  }

  /// Opens the plan-revision sheet: the approved plan against the proposed
  /// one, and the one action that sends it (F6 decision 6).
  ///
  /// [proposed] pre-fills the field with a change that was written before —
  /// what a proposal refused for naming a revision that has moved is answered
  /// with, since the same text is proposed again against the revision approved
  /// now (plan change review plan, task 3).
  Future<void> _propose(
    BuildContext context,
    String host,
    WorkItemView view, {
    String? proposed,
    String reason = '',
  }) async {
    final profiles = await widget.factory.verificationProfiles(
      host,
      view.projectRoot,
    );
    if (!context.mounted) return;
    final model = RevisionModel(
      approved: view.plan,
      spec: view.spec,
      baseRevision: view.revision,
      baseHash: view.baseHash,
      activeCriteria: view.acceptanceCriteria,
      profiles: profiles,
      submit: (plan) async {
        await widget.factory.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
          reason: reason,
        );
      },
      submitWithCriteria: (plan, criteria) async {
        await widget.factory.proposeRevision(
          host,
          view.id,
          plan: plan,
          spec: view.spec,
          baseRevision: view.revision,
          baseHash: view.baseHash,
          reason: reason,
          acceptanceCriteria: criteria,
        );
      },
    );
    if (proposed != null) model.change(proposed);
    await showRevisionSheet(context, model);
    model.dispose();
  }

  /// Runs one command, keeping the bridge's refusal for the thread to say and
  /// leaving the action where it was, so the person can decide again.
  Future<void> _command(Future<Object?> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// The confirmation sheet's model for an item's ready stack: it reads the
  /// preview from the host, sends the press, and sends an ordinary merge when
  /// one row is left. Every settled write rereads the host's list so the item
  /// pages show where the stack stands at once.
  StackMergeModel _stackMergeModel(String itemID) => stackMergeModelFor(
    widget.factory,
    widget.thread.host,
    itemID,
    runChoiceOf: (target) => askMergeRunChoice(context, target),
  );

  /// Merges the reviewed pull request and completes the item. The identity is
  /// the item's own record of the reviewed pull request, resolved inside the
  /// store, so nothing the surface assembled can be merged (F6 decision 5).
  /// [runChoice] is the answer the item page's confirmation collected about a
  /// run that is still working; it is empty when nothing was in a turn.
  Future<void> _merge(String host, String id, String runChoice) async {
    await _command(
      () => widget.factory.mergeAndComplete(host, id, runChoice: runChoice),
    );
  }

  /// Discards [ids] and reports how many went (factory-authoring 1 §4.3). One
  /// item is the single-item command; more than one is the all-or-nothing
  /// request, because a chain that needs each other only goes together.
  ///
  /// The page navigates and says how many, through [onDiscarded]: the place
  /// and the notice belong to the shell, not to the item's own widget.
  Future<void> _discard(
    String host,
    String id,
    List<String> ids,
    String reason,
  ) async {
    try {
      if (ids.length == 1) {
        await widget.factory.discard(host, id, reason: reason);
      } else {
        await widget.factory.discardMany(host, ids, reason: reason);
      }
      if (!mounted) return;
      setState(() => _error = null);
      widget.onDiscarded?.call(ids.length);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  /// The item until the store has it: loading while the first read is in
  /// flight, and the bridge's own words when the read failed (§7).
  Widget _missing(BuildContext context, String host) {
    final retry = StateAction(
      'Read the factory again',
      onTap: () {
        widget.onRetry?.call();
        widget.factory.reread(host, widget.thread.id);
      },
    );
    final failure =
        widget.factory.failure(host) ??
        widget.factory.detailFailure(host, widget.thread.id);
    return PageBody(
      title: widget.thread.title,
      children: [
        if (failure == null)
          const StateMessage.loading(lines: 4)
        else
          StateMessage.error(
            message: 'The work item could not be read.',
            retry: retry,
          ),
      ],
    );
  }
}
