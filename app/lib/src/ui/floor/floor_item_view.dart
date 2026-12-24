import 'dart:async';

import '../../model/factory_priority.dart';
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/inbox_model.dart' as model show Ask, AskKind;
import '../../model/model_choices.dart';
import '../../model/work_item_model.dart';
import '../factory/activity_block.dart';
import '../factory/item_asks.dart';
import '../factory/plan_change_card.dart';
import '../factory/priority_control.dart';
import '../factory/recovery_form.dart' show RecoveryChoice;
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import 'floor_wait.dart';

export 'floor_wait.dart' show waitStatus, waitWord;

/// The one control that turns the item into a side panel and back
/// (floor-attention D6).
const pinToSideLabel = 'Pin to side';

/// The same control, once the item is a panel: it returns the item to a modal.
const popOutLabel = 'Pop out';

/// The control that opens Marshal's conversation on this host about the item
/// (factory-manager design D10). It is drawn only when the host serves Marshal's
/// destination and the session reading the Floor may read the item's project,
/// because otherwise the conversation could not answer; it opens Marshal with
/// the item in the composer and sends nothing.
const askMarshalLabel = 'Ask Marshal';

/// The preference a browser keeps the pinned state under (D6).
const floorPinnedPreference = 'floor.pinned';

/// One item's time as the Floor serves it (D7): the spans of a range and the
/// totals per kind.
///
/// The read that fills it is plan 5's; until a caller passes one, the item view
/// leaves the section out rather than drawing an empty track. The Studio never
/// infers a span from history prose or from a gap between two timestamps.
@immutable
class FloorItemTimeline {
  const FloorItemTimeline({
    required this.since,
    required this.until,
    required this.spans,
    this.totals = const {},
  });

  /// The start of the range, twelve hours before [until] by default (D7).
  final DateTime since;

  /// The end of the range: now, as the read that filled it saw it.
  final DateTime until;

  final List<TimeSpanData> spans;

  /// How long each kind took over the range. A kind it names nothing for has
  /// no chip; a total of zero has none either.
  final Map<TimeSpanKind, Duration> totals;
}

/// The stages a floor item's strip draws, in the assembly line's order.

/// Builds one item's view for the Floor, told how it is being shown
/// (floor-attention D5, D6).
///
/// The screen decides *where* an item opens — a modal, a pinned panel or the
/// phone's sheet — and the host supplies the store and the commands, so the
/// view itself takes no width decision and reaches for no model.
typedef FloorItemWidgetBuilder = Widget Function(
  FloorOrderSummary order, {
  required FloorWaitGroup status,
  required bool pinned,
  required bool twoColumns,
  required bool scrollToAsk,
  required bool showTitle,
  required void Function(String host, String id)? onOpenItem,
  VoidCallback? onTogglePin,
  VoidCallback? onClose,
  String? Function(String threadID)? planChangeThreadTitle,
  void Function(String threadID)? onOpenPlanChangeThread,
  String? insideThreadID,
});

/// One work item, drawn in the order floor-attention D5 sets: the ask first,
/// then the stage, Now, the actions, the timeline, its needs and the latest
/// activity.
///
/// It is the same content wherever it opens — a modal, a pinned panel, or the
/// phone's full-height sheet — and it makes no width decision of its own: the
/// host says whether it is [twoColumns] and which of modal, panel or sheet it
/// is. [FloorPinButton] is the pin control, so the sheet can put it beside its
/// own Close and the panel can draw it in the item's header.
class FloorItemView extends StatefulWidget {
  const FloorItemView({
    super.key,
    required this.order,
    required this.status,
    required this.now,
    required this.pinned,
    this.onTogglePin,
    this.onClose,
    this.showTitle = true,
    this.twoColumns = false,
    this.scrollToAsk = false,
    this.timeline,
    this.itemView,
    this.models = const [],
    this.conflict,
    this.outcome,
    this.workerAsk,
    this.workerAskRole = '',
    this.onAnswerWorkerAsk,
    this.onApprove,
    this.onAnswer,
    this.onAccept,
    this.onAdoptHead,
    this.onSoftStart,
    this.onStopWorker,
    this.onStop,
    this.onResume,
    this.onCloseWork,
    this.onDeliveryChoice,
    this.onRetryWork,
    this.onReconcile,
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onProposeChange,
    this.onAuthorizePlanChange,
    this.onRejectPlanChange,
    this.onWithdrawPlanChange,
    this.onReproposePlanChange,
    this.planChangeThreadTitle,
    this.onOpenPlanChangeThread,
    this.insideThreadID,
    this.onDropNeed,
    this.onSetPriority,
    this.onOpenTranscript,
    this.onAttachTui,
    this.onOpenPullRequest,
    this.onOpenFullPage,
    this.onOpenItem,
    this.onSteerWorker,
    this.onAskMarshal,
    this.attachCommand,
    this.moveTargets = const [],
    this.onMove,
  });

  final FloorOrderSummary order;

  /// Who has the item's next move, as plan 3's row worked it out: the header's
  /// status word and its colour come from here, never from the thread's own
  /// status.
  final FloorWaitGroup status;

  /// Whether the header draws the item's title. A sheet passes false, because
  /// its own title is the item's title and the item would say it twice.
  final bool showTitle;

  /// What a relative age is measured against.
  final DateTime now;

  /// Whether the item is drawn as a side panel rather than a modal or sheet:
  /// the pin control says Pop out instead of Pin to side.
  final bool pinned;

  /// Turns the item into a side panel, or back into a modal. Null leaves the
  /// control off — below `Layout.medium` there is no side to pin to (D6).
  final VoidCallback? onTogglePin;

  /// Closes the panel. Null in a sheet, whose own Close does it.
  final VoidCallback? onClose;

  /// Whether the item is a modal at `Layout.medium` and up: items 1–6 on the
  /// left, the latest activity on the right (D5). The host decides, from the
  /// width and from whether the item is pinned.
  final bool twoColumns;

  /// Whether to scroll to the ask once drawn: a row's action button opens the
  /// item at its ask, because the ask is what the person was told it was
  /// (D3, D10).
  final bool scrollToAsk;

  /// The item's time, when plan 5's read has filled it. Null leaves the
  /// section out.
  final FloorItemTimeline? timeline;

  /// The item as its screen draws it: the asks, the activity, the needs.
  final WorkItemView? itemView;

  final List<ModelChoice> models;

  /// The bridge's refusal of the last action, in its own words.
  final String? conflict;

  /// What a command the bridge took but that changed nothing said.
  final String? outcome;

  /// The request the item's worker is parked on, when a worker asks one.
  final model.Ask? workerAsk;

  /// The role that is asking, in words.
  final String workerAskRole;

  final AnswerAsk? onAnswerWorkerAsk;
  final Future<void> Function()? onApprove;
  final Future<void> Function(String answer)? onAnswer;
  final Future<void> Function(String reason)? onAccept;
  final Future<void> Function(String reason)? onAdoptHead;
  final Future<void> Function()? onSoftStart;
  final Future<void> Function()? onStopWorker;

  /// Pauses the item: the ask's own Pause, which the page wires the same way.
  final Future<void> Function()? onStop;

  /// Continues a paused item (factory pause and close D1).
  final Future<void> Function()? onResume;

  /// Ends the item, with the reason the person gives and whether they chose
  /// to close the pull request too (factory pause and close D3). It is not
  /// [onClose], which only shuts this panel.
  final Future<void> Function(String reason, bool closePR)? onCloseWork;
  final Future<void> Function(String choice, String brief)? onDeliveryChoice;
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;
  final Future<void> Function({bool stopped})? onReconcile;
  final Future<void> Function()? onComplete;

  /// Merges the reviewed pull request and completes the item, carrying the run
  /// choice the person picked while the run is active.
  final Future<void> Function(String runChoice)? onMergeAndComplete;
  final Future<void> Function()? onReopen;
  final VoidCallback? onProposeChange;

  /// The plan change waiting for the person (studio polish 4, R18): the same
  /// four callbacks the work item page gives its card, so the Floor's item
  /// answers the same change with the same commands. A null Reject, Withdraw
  /// or Repropose leaves that control off the card; a null Authorize draws it
  /// disabled, as [PlanChangeCard] does.
  final Future<void> Function(String routing, String strategy)?
  onAuthorizePlanChange;
  final Future<void> Function()? onRejectPlanChange;
  final Future<void> Function()? onWithdrawPlanChange;
  final Future<void> Function()? onReproposePlanChange;

  /// The title of a thread that proposed a plan change, by its id, and how to
  /// open it: the card names the thread and links it, as on the item page.
  final String? Function(String threadID)? planChangeThreadTitle;
  final void Function(String threadID)? onOpenPlanChangeThread;

  /// The thread the Floor is showing an item inside, when it is one: the card
  /// names that thread without a link.
  final String? insideThreadID;
  final Future<void> Function(String needID)? onDropNeed;

  /// Sets the item's own priority (factory queue priority D5, D8). Null leaves
  /// the priority row a read-only fact; the item's own canSetPriority decides
  /// whether a terminal item offers a picker at all.
  final ValueChanged<FactoryPriority>? onSetPriority;

  /// Opens the item's transcript in the existing transcript modal. A worker that
  /// has stopped and left a parked session behind is read the same way: the
  /// modal asks the bridge for a stored transcript when the worker is parked,
  /// finished or failed.
  final VoidCallback? onOpenTranscript;

  final void Function(String command)? onAttachTui;

  /// Opens the item's pull request on the forge.
  final VoidCallback? onOpenPullRequest;

  /// Opens the full work item page (`/thread/<host>/<id>`), which keeps the
  /// plan, specification, settings and diff tabs (D5).
  final VoidCallback? onOpenFullPage;

  /// Opens another item in the same view: a need or a dependent (D5).
  final void Function(String host, String id)? onOpenItem;

  /// Opens Marshal's conversation on this host about this item (factory-manager
  /// design D10). Null hides the action: the host serves no Marshal destination,
  /// or the session reading the Floor may not read the item's project, and a
  /// conversation that could not answer is worse than no control.
  final VoidCallback? onAskMarshal;

  final Future<void> Function(String sessionId, String text)? onSteerWorker;

  /// The `marshal attach` command for the item's worker, when it has one.
  final String? attachCommand;

  /// The hosts the item may move to now (multi-host factory design H5,
  /// decision 5, H9): empty when it cannot move — its latest round is not
  /// published, a worker is running, or no other host admits it.
  final List<String> moveTargets;

  /// Moves the item to another host. Null leaves the move action off, and it
  /// is offered only when [moveTargets] names a host.
  final Future<void> Function(String host)? onMove;

  @override
  State<FloorItemView> createState() => _FloorItemViewState();
}

class _FloorItemViewState extends State<FloorItemView> {
  /// The ask's own box, so a row's action button can bring it into view.
  final _askKey = GlobalKey();

  @override
  void initState() {
    super.initState();
    if (widget.scrollToAsk) _scrollToAskAfterFrame();
  }

  @override
  void didUpdateWidget(FloorItemView oldWidget) {
    super.didUpdateWidget(oldWidget);
    // Opening another item from a need asks for its ask too: the view stays the
    // same widget and only the item under it changes.
    final was = (oldWidget.order.host, oldWidget.order.item.id);
    final now = (widget.order.host, widget.order.item.id);
    if (widget.scrollToAsk && (was != now || !oldWidget.scrollToAsk)) {
      _scrollToAskAfterFrame();
    }
  }

  /// Brings the ask into view once it has been laid out. Never inside the build
  /// that found it: the box has no position until that frame is done.
  void _scrollToAskAfterFrame() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final box = _askKey.currentContext;
      if (!mounted || box == null) return;
      unawaited(
        Scrollable.ensureVisible(
          box,
          alignment: 0,
          duration: const Duration(milliseconds: 200),
        ),
      );
    });
  }

  @override
  Widget build(BuildContext context) {
    final two = widget.twoColumns;
    final activity = _activity();
    final left = <Widget>[..._headerBlock(context)];
    final main = <Widget>[
      ..._asks(context),
      ..._stage(context),
      ..._now(context),
      ..._worker(context),
      ..._actions(context),
      ..._timelineBlock(context),
      ..._edges(context),
      ..._rounds(context),
      ..._priority(context),
      // One column is D10's order, which puts the latest activity last (item
      // 7) so the ask is on the first screen: below the header it would be an
      // unasked-for preamble to the reason the item was opened.
      if (activity != null && !two) ...[
        const SizedBox(height: Space.s16),
        activity,
      ],
    ];
    final columns = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        ...left,
        const SizedBox(height: Space.s16),
        ...main,
      ],
    );
    if (!two || activity == null) return columns;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(flex: 3, child: columns),
        const SizedBox(width: Space.s24),
        Expanded(flex: 2, child: activity),
      ],
    );
  }

  /// The item's own header row: the pin control and Close, when the host draws
  /// it here rather than in a sheet's title row. Null when there is neither,
  /// which is the sheet's case: its Close sits in its title and its pin beside
  /// it.
  List<Widget> _headerBlock(BuildContext context) {
    final e = Ember.of(context);
    final pin = widget.onTogglePin;
    final close = widget.onClose;
    final move = widget.onMove;
    final programme = floorProgrammeLine(widget.order);
    final title = widget.order.item.title.trim().isEmpty
        ? widget.order.code
        : widget.order.item.title.trim();
    // The host the item's work runs on, and — for a host the home recorded
    // lost — what was lost with it and what stayed unpublished
    // (multi-host factory design H9, decision 2; H7, decision 3).
    final placed = widget.order.placedHost;
    final loss = widget.order.hostLoss;
    final lost = loss != null && loss.host.trim() == placed;
    final unreachable = widget.order.unreachableSince;
    final hostLine = <String>[
      if (placed.isNotEmpty) 'Runs on $placed',
      if (lost)
        hostLossWords(loss)
      else if (unreachable != null && placed.isNotEmpty)
        'Unreachable since ${exactTimeLabel(unreachable)}: its items wait',
    ].join(' · ');
    // The ask card above already asks the pending decision's question, so an
    // item whose ask card is drawn names the wait here rather than printing
    // the question twice. A host that read no ask card for it keeps the
    // question here, so it is never left unsaid.
    final decisionQuestion = widget.order.item.decision?.question.trim() ?? '';
    final decisionAsked =
        widget.itemView?.asks.any(
          (ask) => ask.kind == model.AskKind.decision,
        ) ??
        false;
    final decisionLine = decisionAsked ? '' : decisionQuestion;
    return [
      // D5's header: the status word in its colour, the title, and the
      // programme line under it. In a sheet the title is the sheet's own, so
      // [showTitle] leaves it out here rather than saying it twice.
      Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                FloorWaitLabel(
                  widget.status,
                  stopped: widget.itemView?.stoppedByCause ?? false,
                ),
                if (widget.showTitle && title.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    title,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.strong,
                  ),
                ],
                if (decisionLine.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    decisionLine,
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                    style: e.body,
                  ),
                ],
                if (programme.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    programme,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.faint),
                  ),
                ],
                if (hostLine.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    hostLine,
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(
                      widget.order.hostLoss != null ? e.err : e.muted,
                    ),
                  ),
                ],
                if ((widget.itemView?.blockingQueuedLabel ?? '')
                    .isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    widget.itemView!.blockingQueuedLabel,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.warn),
                  ),
                ],
                if (widget.onSoftStart != null &&
                    (widget.itemView?.canSoftStart ?? false)) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    softStartNote,
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
                ],
              ],
            ),
          ),
          // Moving an item between hosts is the home's operator's decision,
          // offered only when the item can move and another host admits it
          // (multi-host factory design H5, decision 5, H9).
          if (move case final move? when widget.moveTargets.isNotEmpty) ...[
            const SizedBox(width: Space.s8),
            Menu(
              choices: [
                for (final target in widget.moveTargets)
                  MenuChoice(
                    target,
                    'Moves the item to $target between rounds',
                    onSelect: () => unawaited(move(target)),
                  ),
              ],
              anchor: (context, toggle) =>
                  Btn('Move to…', icon: Glyphs.chevron_down, onTap: toggle),
            ),
          ],
          if (pin != null) ...[
            const SizedBox(width: Space.s8),
            FloorPinButton(pinned: widget.pinned, onTap: pin),
          ],
          if (close != null) ...[
            const SizedBox(width: Space.s8),
            IconBtn(Glyphs.xmark, tooltip: 'Close', onTap: close),
          ],
        ],
      ),
    ];
  }

  /// The item's Now (legibility D6): the rows the bridge derived, as the item's
  /// own page draws them.
  ///
  /// It reads [WorkItemView.now] and never re-derives one from the item alone:
  /// the status-driven rows (Next, Continuing, Unpushed work) are the bridge's,
  /// and a Floor item that recomputed them would show a different Now from its
  /// own page for the same item.
  List<Widget> _now(BuildContext context) {
    final rows = widget.itemView?.now ?? const <NowRow>[];
    if (rows.isEmpty) return const [];
    return [
      const Label(nowLabel),
      const SizedBox(height: Space.s4),
      Rows([
        for (final row in rows)
          RowItem(
            name: row.name,
            description: row.description,
            value: row.value,
          ),
      ]),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The item's rounds (design D7): the line summing what the rounds were
  /// spent on, and one row per round naming its causes, oldest first.
  List<Widget> _rounds(BuildContext context) {
    final view = widget.itemView;
    if (view == null) return const [];
    final line = view.roundLine;
    // A summary carries the counts of the rounds it leaves out, and its
    // placeholder rounds say nothing about them: the line alone stands for it
    // until its whole record has loaded (design D7).
    if (view.rounds.isEmpty && line == null) return const [];
    final e = Ember.of(context);
    return [
      Label(roundsLabel, count: view.roundCount),
      if (line != null) ...[
        const SizedBox(height: Space.s4),
        Text(line, style: e.small.tint(e.muted)),
      ],
      if (view.rounds.isNotEmpty) ...[
        const SizedBox(height: Space.s4),
        Rows([
          for (final round in view.rounds)
            RowItem(
              name: roundNumberWords(round.number),
              description: round.causesWords,
            ),
        ]),
      ],
      const SizedBox(height: Space.s16),
    ];
  }

  /// The item's priority (factory queue priority D8): its own and effective
  /// tier in the shared picker, a read-only fact when the item is terminal,
  /// and — when a dependent's need raised the tier — a link to the donor.
  List<Widget> _priority(BuildContext context) {
    final view = widget.itemView;
    final info = view?.priority ?? widget.order.priority;
    final terminal = const {
      'stopping',
      'stopped',
      'closed',
      'discarded',
    }.contains(widget.order.item.state);
    final canSet =
        (view?.canSetPriority ?? !terminal) && widget.onSetPriority != null;
    final open = widget.onOpenItem;
    return [
      const Label('Priority'),
      const SizedBox(height: Space.s4),
      PriorityPickerMenu(
        info: info,
        onSelect: canSet ? widget.onSetPriority : null,
      ),
      if (info.inherited) ...[
        const SizedBox(height: Space.s6),
        PriorityInheritedLine(
          info: info,
          onOpenDonor: open == null
              ? null
              : (id) => open(widget.order.host, id),
        ),
      ],
      const SizedBox(height: Space.s16),
    ];
  }

  List<Widget> _asks(BuildContext context) {
    final item = widget.itemView;
    final workerAsk = widget.workerAsk;
    final outcome = widget.outcome;
    final conflict = widget.conflict;
    final planChange = item?.planChange;
    final showItem =
        item != null &&
        (item.asks.isNotEmpty ||
            item.completionReceipt != null ||
            (conflict?.isNotEmpty ?? false) ||
            (outcome?.isNotEmpty ?? false));
    if (workerAsk == null && !showItem && planChange == null) {
      return const [];
    }
    return [
      Column(
        key: _askKey,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (workerAsk != null) ...[
            _workerAskCard(workerAsk),
            const SizedBox(height: Space.s16),
          ],
          // The plan change waiting for the person comes before the item's
          // other asks: it decides what the work is, so nothing else on the
          // item is worth answering first (studio polish 4, R18) — the same
          // order the work item page draws it in.
          if (planChange != null) ...[
            PlanChangeCard(
              change: planChange,
              now: widget.now,
              threadTitle: planChange.proposedByThreadId == null
                  ? null
                  : widget.planChangeThreadTitle?.call(
                      planChange.proposedByThreadId!,
                    ),
              insideThread:
                  planChange.proposedByThreadId != null &&
                  widget.insideThreadID == planChange.proposedByThreadId,
              onOpenThread:
                  widget.onOpenPlanChangeThread == null ||
                      planChange.proposedByThreadId == null
                  ? null
                  : () => widget.onOpenPlanChangeThread!(
                      planChange.proposedByThreadId!,
                    ),
              itemStopped:
                  (item?.asks.isNotEmpty ?? false) ||
                  (item?.decisionKind.isNotEmpty ?? false),
              onAuthorize: widget.onAuthorizePlanChange,
              onReject: widget.onRejectPlanChange,
              onWithdraw: widget.onWithdrawPlanChange,
              onRepropose: widget.onReproposePlanChange,
              onRetry:
                  item?.planChange?.authorizedNotApplied == true &&
                      widget.onRetryWork != null
                  ? () => widget.onRetryWork!(const RecoveryChoice())
                  : null,
            ),
            const SizedBox(height: Space.s16),
          ],
          if (showItem)
            ItemAsks(
              item: item,
              now: widget.now,
              conflict: widget.conflict,
              outcome: widget.outcome,
              models: widget.models,
              onApprove: widget.onApprove,
              onAnswer: widget.onAnswer,
              onAccept: widget.onAccept,
              onAdoptHead: widget.onAdoptHead,
              onStopWorker: widget.onStopWorker,
              onStop: widget.onStop,
              onResume: widget.onResume,
              onClose: widget.onCloseWork,
              onDeliveryChoice: widget.onDeliveryChoice,
              onRetryWork: widget.onRetryWork,
              onReconcile: widget.onReconcile,
              onComplete: widget.onComplete,
              onMergeAndComplete: widget.onMergeAndComplete,
              onReopen: widget.onReopen,
              onProposeChange: widget.onProposeChange,
              onDropNeed: widget.onDropNeed,
              // The panel is a navigable surface: a finish that waits on
              // another merge opens that item here, in this same view, as the
              // needs and needed-by rows do (factory reliability 10).
              onOpenItem: widget.onOpenItem == null
                  ? null
                  : (id) => widget.onOpenItem!(widget.order.host, id),
            ),
        ],
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// What the item's worker is waiting on: who asks, then the inbox's own card
  /// for the request, so it is answered here as it is in the inbox.
  Widget _workerAskCard(model.Ask ask) {
    return WorkerAskCard(
      key: const ValueKey('floor-item-worker-ask'),
      role: widget.workerAskRole,
      ask: ask,
      now: widget.now,
      onAnswer: widget.onAnswerWorkerAsk,
    );
  }

  /// Where the item is, as the work item page draws it: a fact, not a control.
  List<Widget> _stage(BuildContext context) {
    final view = widget.itemView;
    return [
      StageStrip(
        labels: floorStageLabels,
        current: widget.order.stage.index,
        status: waitStatus(widget.status),
        endWord: view?.endWord,
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The held step or stopped node, when the floor's own read named one: what
  /// the inspector drew as a card, kept because it is the one place the item
  /// says a daemon update is holding it.
  List<Widget> _worker(BuildContext context) {
    final e = Ember.of(context);
    final order = widget.order;
    if (!order.held) return const [];
    return [
      Surface(
        level: SurfaceLevel.card,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                Dot(
                  Status.needsYou,
                  tooltip: order.handover
                      ? 'The restart will not interrupt its worker'
                      : 'Held',
                ),
                const SizedBox(width: Space.s8),
                Expanded(
                  child: Text('Held for an update', style: e.bodyStrong),
                ),
              ],
            ),
            const SizedBox(height: Space.s8),
            Text(
              order.handover
                  ? 'A daemon update holds this item’s next step. Its worker '
                        'keeps running through the restart and carries on with '
                        'the same step on the new build.'
                  : 'A daemon update holds this item’s next step. It resumes '
                        'when the update lands.',
              style: e.body,
            ),
          ],
        ),
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The item's actions: its transcript, the TUI handoff, its pull request and
  /// the way to the full page. They wrap, and on a phone each is 44 tall (D10).
  List<Widget> _actions(BuildContext context) {
    final order = widget.order;
    final prs = order.item.pRs;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    Widget sized(Widget child) => narrow
        ? ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Sizes.touch),
            child: child,
          )
        : child;
    final actions = <Widget>[
      if (widget.onSoftStart != null &&
          (widget.itemView?.canSoftStart ?? false))
        sized(
          Tip(
            message: softStartTip,
            child: Btn(
              softStartLabel,
              onTap: () => unawaited(widget.onSoftStart!()),
            ),
          ),
        ),
      if (widget.onOpenTranscript != null)
        sized(Btn('Open transcript', onTap: widget.onOpenTranscript)),
      if (widget.attachCommand != null && widget.onAttachTui != null)
        sized(
          TuiAttachBtn(
            command: widget.attachCommand!,
            onTap: () => widget.onAttachTui!(widget.attachCommand!),
          ),
        ),
      // The pull request: a button when the host can open it, and otherwise the
      // fact itself. This Studio has no way to hand a URL to the browser, so a
      // button that promised the forge would be a control that does nothing.
      if (prs.isNotEmpty)
        widget.onOpenPullRequest != null
            ? sized(
                Btn(
                  'Pull request #${prs.last.number}',
                  icon: Glyphs.arrow_up_right_square,
                  onTap: widget.onOpenPullRequest,
                ),
              )
            : sized(_pullRequestFact(context, prs.last.number)),
      if (widget.onOpenFullPage != null)
        sized(
          Btn(
            'Open full page',
            icon: Glyphs.chevron_right,
            onTap: widget.onOpenFullPage,
          ),
        ),
      // Ask Marshal: the conversation, opened on this item (factory-manager
      // design D10). It sends nothing by itself, so it is an ordinary action and
      // not one of the ask's own.
      if (widget.onAskMarshal != null)
        sized(
          Btn(
            askMarshalLabel,
            icon: Glyphs.text_bubble,
            onTap: widget.onAskMarshal,
          ),
        ),
    ];
    if (actions.isEmpty) return const [];
    return [
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: actions,
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The pull request as a fact rather than a control, for a host that cannot
  /// open it: its number, in the item's own words, so the row still says which
  /// delivery the item has.
  Widget _pullRequestFact(BuildContext context, int number) {
    final e = Ember.of(context);
    return Text(
      'Pull request #$number',
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: e.small.tint(e.muted),
    );
  }

  /// The item's time over the range (D7): one `TimeTrack` and the totals in
  /// words. Left out entirely until a caller has a timeline to draw.
  List<Widget> _timelineBlock(BuildContext context) {
    final timeline = widget.timeline;
    if (timeline == null) return const [];
    final e = Ember.of(context);
    final chips = [
      for (final MapEntry(key: kind, value: spent) in timeline.totals.entries)
        if (spent > Duration.zero)
          '${durationWords(spent)} ${timeKindWords(kind)}',
    ];
    return [
      const Label('Last 12 hours'),
      const SizedBox(height: Space.s4),
      TimeTrack(
        since: timeline.since,
        until: timeline.until,
        spans: timeline.spans,
        now: timeline.until,
      ),
      if (chips.isNotEmpty) ...[
        const SizedBox(height: Space.s8),
        Text(chips.join(' · '), style: e.small.tint(e.muted)),
      ],
      const SizedBox(height: Space.s16),
    ];
  }

  /// Needs and needed by: one row per edge, each opening that item in this same
  /// view (D5).
  List<Widget> _edges(BuildContext context) {
    final view = widget.itemView;
    if (view == null) return const [];
    final needs = view.needs;
    final dependents = view.dependents;
    if (needs.isEmpty && dependents.isEmpty) return const [];
    final host = widget.order.host;
    final open = widget.onOpenItem;
    return [
      if (needs.isNotEmpty) ...[
        const Label('Needs'),
        const SizedBox(height: Space.s4),
        Rows([
          for (final need in needs)
            RowItem(
              name: need.title,
              description: 'This work item builds on it',
              value: need.stateWords,
              onTap: open == null ? null : () => open(host, need.id),
            ),
        ]),
        const SizedBox(height: Space.s16),
      ],
      if (dependents.isNotEmpty) ...[
        const Label('Needed by'),
        const SizedBox(height: Space.s4),
        Rows([
          for (final dependent in dependents)
            RowItem(
              name: dependent.title,
              description: 'It builds on this work item',
              onTap: open == null
                  ? null
                  : () => open(dependent.host, dependent.id),
            ),
        ]),
        const SizedBox(height: Space.s16),
      ],
    ];
  }

  /// The latest activity in sentences, newest first, with the rest behind Show
  /// all (legibility D6, D7). It is the page's own [ActivityBlock], so the two
  /// surfaces cannot word or space a history differently. Null only when the
  /// host handed the view no item at all.
  Widget? _activity() {
    final view = widget.itemView;
    if (view == null) return null;
    final all = view.activity;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Label(latestActivityLabel, count: all.length),
        const SizedBox(height: Space.s4),
        ActivityBlock(
          entries: all,
          now: widget.now,
          latest: true,
          onShowAll: () => _showAll(all),
        ),
      ],
    );
  }

  /// Opens the whole history in the existing activity sheet.
  void _showAll(List<ActivityEntry> all) {
    Sheet.show<void>(
      context,
      Sheet(
        title: 'Activity',
        child: ActivityBlock(entries: all, now: widget.now),
      ),
    );
  }
}

/// The one pin control (D6): **Pin to side** while the item is a modal, **Pop
/// out** once it is a panel.
///
/// The sheet puts it beside its own Close through `Sheet.headerTrailing`, and
/// the panel draws it in the item's header. It is not offered below
/// `Layout.medium`, where a narrower Floor has no side to pin to.
class FloorPinButton extends StatelessWidget {
  const FloorPinButton({super.key, required this.pinned, required this.onTap});

  final bool pinned;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) => IconBtn(
    pinned ? Glyphs.rectangle_on_rectangle : Glyphs.sidebar_right,
    tooltip: pinned ? popOutLabel : pinToSideLabel,
    onTap: onTap,
  );
}

/// A span's kind in words, as its chip reads: "2h 10m working".
String timeKindWords(TimeSpanKind kind) => switch (kind) {
  TimeSpanKind.working => 'working',
  TimeSpanKind.reviewing => 'reviewing',
  TimeSpanKind.checks => 'waiting on checks',
  TimeSpanKind.person => 'waiting on you',
  TimeSpanKind.lost => 'lost',
  TimeSpanKind.queued => 'queued',
  TimeSpanKind.merged => 'merged',
};

/// A duration as the design system words one: "45m", "8h 23m", "2d 3h".
String durationWords(Duration d) {
  final minutes = d.inMinutes.remainder(60);
  if (d.inDays > 0) {
    final hours = d.inHours.remainder(24);
    return hours == 0 ? '${d.inDays}d' : '${d.inDays}d ${hours}h';
  }
  if (d.inHours > 0) {
    return minutes == 0 ? '${d.inHours}h' : '${d.inHours}h ${minutes}m';
  }
  return '${d.inMinutes}m';
}
