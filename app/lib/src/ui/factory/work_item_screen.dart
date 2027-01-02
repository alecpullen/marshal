import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart' show Clipboard, ClipboardData;

import '../../model/age.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart';
import '../../model/factory_usage_model.dart';
import '../../model/inbox_model.dart' as model;
import '../../model/item_overview_store.dart';
import '../../model/item_pictures_model.dart';
import '../../model/model_choices.dart';
import '../../model/nav_model.dart' show projectName;
import '../../model/parked_transcript_store.dart';
import '../../model/plan_progress.dart' show PlanTaskState;
import '../../model/pulls_model.dart';
import '../../model/thread_ref.dart';
import '../../model/thread_view_state.dart' show Density;
import '../../model/work_item_model.dart';
import '../../model/worker_follow.dart';
import '../floor/followed_worker.dart';
import '../floor/parked_transcript_body.dart';
import '../floor/worker_page.dart' show storedStateWord;
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import '../shared/phone_back.dart';
import 'activity_block.dart';
import 'agents_tab.dart';
import 'awaited_check_block.dart';
import 'optional_check_block.dart';
import '../now/now_asks.dart' show ItemPageHold, NowAskDesk;
import 'item_asks.dart';
import '../../model/stack_merge.dart';
import 'overview_sections.dart';
import 'stack_progress_card.dart';
import 'checks_tab.dart';
import 'hold_block.dart';
import 'hold_sheets.dart';
import 'plan_change_card.dart';
import 'plan_tab.dart';
import 'priority_control.dart';
import 'reason_sheet.dart';
import 'recovery_form.dart';
import 'share_wait_block.dart';
import 'stop_confirm.dart';
import 'pulls_tab.dart';
import 'work_item_header.dart';
import 'work_item_properties.dart';

/// The action that ends a draft before it was ever approved
/// (factory-authoring 1 §4.3). It is destructive and cannot be undone, so it
/// is drawn beside the approval and confirmed in a sheet.
const discardDraftLabel = 'Discard draft';

/// What the discard sheet says sending it does: one line, because the sheet's
/// reason field and its detail carry the rest.
const discardDraftIntro =
    'Discard this draft? It leaves the Floor and the queue, and cannot be '
    'undone.';

/// The discard sheet's reason field: a discard takes a note it does not need.
const discardDraftReasonHint = 'Why (optional)';

/// Why a discard is drawn disabled: one of the items that needs this one is
/// not itself a draft, so it cannot be thrown away in the same request and the
/// bridge would refuse the whole call.
const discardBlockedWords =
    'A plan that is not a draft needs it; drop that need first';

/// What the action's tooltip says: what pressing it opens, not what it does,
/// because the sheet is where the consequence is spelled out.
const discardDraftTip = 'Discard this draft, and the drafts that need it';

/// One item that names a draft being discarded in its edges, as the sheet lists
/// it: whether it is a draft decides whether it can go in the same request.
typedef DiscardDependent = ({String id, String title, bool isDraft});

/// The ids a discard of [itemID] sends: the draft itself, plus every dependent
/// that is itself a draft (factory-authoring 1 §4.3).
///
/// A dependent that is not a draft cannot travel with it — the bridge refuses
/// the whole request — so it is named in the sheet and left out of the set.
List<String> discardIdsOf(String itemID, List<DiscardDependent> dependents) => [
  itemID,
  for (final each in dependents)
    if (each.isDraft) each.id,
];

/// The confirmation a discard is asked in (factory-authoring 1 §4.3): what it
/// ends, the drafts that go with it, anything that blocks it, and an optional
/// note.
///
/// It is one named builder rather than a sheet assembled where it is shown, so
/// the screen and the gallery fixture open the same confirmation.
Sheet discardSheetFor({
  required String itemID,
  List<DiscardDependent> dependents = const [],
}) {
  final drafts = [
    for (final each in dependents)
      if (each.isDraft) each,
  ];
  final blocked = [
    for (final each in dependents)
      if (!each.isDraft) each,
  ];
  final count = 1 + drafts.length;
  final many = count > 1;
  return Sheet(
    title: many ? 'Discard $count drafts?' : 'Discard this draft?',
    child: ReasonSheet(
      intro: discardDraftIntro,
      hint: discardDraftReasonHint,
      primary: many ? 'Discard $count drafts' : discardDraftLabel,
      // A dependent that is not a draft stops the request whatever the person
      // types, so it is the sheet's blocker and not its reason gate: words
      // must not unlock a send the bridge would refuse.
      blocked: blocked.isEmpty ? null : discardBlockedWords,
      detail: discardDetailOf(drafts, blocked),
    ),
  );
}

/// What the discard sheet lists under its field: the drafts that go with this
/// one, and anything that stops them going together.
String? discardDetailOf(
  List<DiscardDependent> drafts,
  List<DiscardDependent> blocked,
) {
  final lines = [
    for (final each in drafts) 'Also discards ${each.title}',
    for (final each in blocked)
      '${each.title} is not a draft; drop its need first',
  ];
  return lines.isEmpty ? null : lines.join('\n');
}

/// The item's whole history as the sheet the page opens behind "All activity":
/// one named builder, so the screen and the gallery fixture open the same sheet.
Sheet activitySheetFor({
  required List<ActivityEntry> entries,
  required DateTime now,
}) => Sheet(
  title: 'Activity',
  child: ActivityBlock(entries: entries, now: now),
);

/// A work item's thread (F6 decisions 4–6): its stage, what it waits on, the
/// pull request it reached, its activity, and its five inspector tabs.
///
/// It is the item's activity rather than a transcript: the planner, the
/// implementer, the reviewer and the user are named in words, one entry per
/// thing that happened. The asks it is blocked on are pinned above it, and the
/// tabs read its plan, its workers, its checks, the change on its branch and
/// its pull requests.
///
/// The screen takes a [WorkItemView] and callbacks and never fetches (§5):
/// the store it projects from, the pull requests and the change tab are the
/// host's.
///
/// Its order is deliberate: what it is doing, then what just happened, then the
/// reference. The asks it is blocked on come first, Now and the latest activity
/// follow them above the fold, and the pull request and the tabs that read its
/// plan, workers, checks and change come after. What needs a person, and what
/// they might revise, are not buried under the timeline.
class WorkItemScreen extends StatefulWidget {
  const WorkItemScreen({
    super.key,
    this.desk,
    required this.item,
    this.state,
    this.now,
    this.pulls = const [],
    this.changes,
    this.pictures,
    this.changedFiles,
    this.center,
    this.onBack,
    this.onRetry,
    this.conflict,
    this.outcome,
    this.onReview,
    this.onSetReview,
    this.onAnswer,
    this.onRetryWork,
    this.onReconcile,
    this.models = const [],
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onStop,
    this.onResume,
    this.onClose,
    this.onDiscard,
    this.dependents = const [],
    this.onDropNeed,
    this.onSetPriority,
    this.onOpenItem,
    this.stackMergeFor,
    this.onStopStack,
    this.orderOf,
    this.onOrder,
    this.onOpenWorker,
    this.onProposeChange,
    this.onRefreshSources,
    this.onSetEdges,
    this.onOpenAudit,
    this.onAskMarshal,
    this.onOpenWork,
    this.moveTargets = const [],
    this.onMove,
    this.onAddToBacklog,
    this.pullActionsFor,
    this.onAccept,
    this.onAdoptHead,
    this.onSoftStart,
    this.onStopWorker,
    this.onDeliveryChoice,
    this.workerAsks = const [],
    this.warnings = const [],
    this.onAnswerWorkerAsk,
    this.onDoNotWait,
    this.onShareMore,
    this.onChangeShareModel,
    this.onChangeModel,
    this.onShareIgnore,
    this.shareWindow = 'week',
    this.shareUntil,
    this.usage,
    this.onRetryUsage,
    this.onAuthorizePlanChange,
    this.onRejectPlanChange,
    this.onWithdrawPlanChange,
    this.onReproposePlanChange,
    this.planChangeThreadTitle,
    this.onOpenPlanChangeThread,
    this.insideThreadID,
    this.parkedTranscriptFor,
    this.factory,
    this.liveTranscriptFor,
    this.density = Density.reading,
    this.askDraft,
    this.holds,
    this.onRetryCaller,
    this.overview,
    this.initialTab = 0,
  });

  /// The tab the page opens on: 0 Overview, 2 Changes. The Studio opens it on
  /// the Overview; a fixture that shows the Pictures part opens on Changes.
  final int initialTab;

  /// What the daemon says of the item for the Overview. Null, or a daemon
  /// without the route, draws the page from the item's record alone.
  final ItemOverviewView? overview;

  /// Sends the item's hold commands (factory hold D18). Null draws who has a
  /// held item with no way to act on it, and offers no *Hold…*.
  final HoldCommands? holds;

  /// Asks again who is reading, when a held item could not tell.
  final VoidCallback? onRetryCaller;

  /// The Studio's ask rules, which hold this item's one controller. Null keeps
  /// one of the page's own.
  final NowAskDesk? desk;

  final WorkItemView item;

  /// What the person has typed on the item's asks, when the Studio keeps it.
  final WorkItemAskDraft? askDraft;

  /// Reads the newest worker's stored transcript, the way the Floor reads a
  /// parked worker's (D11). Null leaves the transcript tab saying this
  /// Studio cannot read one rather than drawing an empty one.
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;

  /// The store the item came from, so the Transcript tab follows its worker
  /// as it starts and parks.
  final FactoryStore? factory;

  /// Draws a running worker's live conversation in the Transcript tab. Null
  /// leaves the tab a way into the worker's own page.
  final Widget Function(ThreadRef thread, String emptyMessage)?
  liveTranscriptFor;

  /// The density the transcript opens at.
  final Density density;

  /// The store's data state, when it is not ready (§7).
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  /// The pull request cards this item's thread shows, from the pulls model.
  final List<PullView> pulls;

  /// F4's Changes tab, for the item's branch. Null says the change is not
  /// being read rather than drawing an empty one.
  final Widget? changes;

  /// The pictures the item shows: its approved pictures and the before and
  /// after screens its last round left behind (pictures P5). Null draws no
  /// pictures part at all.
  final ItemPicturesModel? pictures;

  /// How many files the item's branch changes, when the host has read them.
  /// Null leaves the Changes tab with no count: the pull requests are not
  /// files, and a number that counted them would read as the diff's size.
  final int? changedFiles;

  /// The worker's own conversation, when one is open: the centre swaps for it
  /// and [onBack] returns to the activity (F6 decision 6).
  final Widget? center;

  /// Returns from a worker's conversation to the item's activity.
  final VoidCallback? onBack;

  final VoidCallback? onRetry;

  /// The bridge's refusal of the last action, when it was a version
  /// conflict: the item moved, and the action is still available.
  final String? conflict;

  /// What a command the bridge took but that changed nothing said
  /// (factory-legibility D5), or null when the item moved.
  final String? outcome;

  /// Approves a draft and starts it.
  final VoidCallback? onReview;

  /// Chooses whether the review is skipped when everything passes.
  final Future<void> Function(bool skipIfClean)? onSetReview;

  /// Answers the decision with the person's words.
  final Future<void> Function(String answer)? onAnswer;

  /// Retries the failure with the settings the person chose.
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;

  /// Reconciles an item whose outcome is not known, attesting the worker has
  /// stopped when [stopped] (factory decision 7).
  final Future<void> Function({bool stopped})? onReconcile;

  /// The models the host serves, for the retry's picker: read once when the
  /// screen opens, and empty when the list could not be read, which leaves
  /// the current profile the only choice.
  final List<ModelChoice> models;

  /// Says the work counts as done.
  final Future<void> Function()? onComplete;

  /// Merges the reviewed pull request and completes the item, carrying the run
  /// choice the person picked while the run is active.
  final Future<void> Function(String runChoice)? onMergeAndComplete;

  /// Reopens a completed item.
  final Future<void> Function()? onReopen;

  /// Pauses the work, after the confirmation the header's menu opens.
  final Future<void> Function()? onStop;

  /// Continues a paused item (factory pause and close D1).
  final Future<void> Function()? onResume;

  /// Ends the work, with the reason the person gives and whether they chose
  /// to close the pull request too (factory pause and close D3).
  final Future<void> Function(String reason, bool closePR)? onClose;

  /// Discards drafts: this item alone, or the whole chain of drafts that need
  /// it, in one all-or-nothing request (factory-authoring 1 §4.3). Null leaves
  /// the action off, which is what every item that is not a draft gets.
  final Future<void> Function(List<String> ids, String reason)? onDiscard;

  /// The live items that name this one in their edges, as the discard sheet
  /// lists them: the drafts go with it, and anything else disables the discard
  /// until its need is dropped ([liveDependentsOf] answers it from the store).
  final List<DiscardDependent> dependents;

  /// Drops one of the item's needs: what a failed need, a base the needs no
  /// longer share, or a pull request the forge cannot move is answered with
  /// (factory-queue decision 3).
  final Future<void> Function(String needID)? onDropNeed;

  /// Sets the item's own priority (factory queue priority D5, D8). Null leaves
  /// the priority row a read-only fact; [WorkItemView.canSetPriority] decides
  /// whether a terminal item offers a picker at all.
  final ValueChanged<FactoryPriority>? onSetPriority;

  /// Opens another work item's thread: what a need ("Builds on") and a merge
  /// that waits for one ("Merge *need* first") do.
  final void Function(String itemID)? onOpenItem;

  /// Builds the stack sheet's model for an item: the preview, the style and
  /// the press. Null offers no *Merge stack* action.
  final StackMergeModel Function(String itemID)? stackMergeFor;

  /// Ends a running stack for what has not been sent (*Stop after this one*).
  final Future<void> Function(String stackID)? onStopStack;

  /// The order a priority's work goes to, in words, drawn in the priority menu.
  /// Null when the item has no host pool, or the Order tab's rows are unknown.
  final String Function(FactoryPriority tier)? orderOf;

  /// Opens the Order tab from the priority menu. Null offers no change.
  final VoidCallback? onOrder;

  /// Opens a worker's own conversation (F6 plan 1, task 5).
  final void Function(WorkItemWorker worker)? onOpenWorker;

  /// Opens the revision sheet (F6 plan 1, task 5).
  final VoidCallback? onProposeChange;

  /// Re-reads the files this draft records, and answers the fields that moved
  /// (factory-authoring 4 D2). Null leaves the Plan tab's *Refresh* action off:
  /// a host that wired none, and every item that is not a draft.
  final Future<List<WorkItemSourceRefresh>> Function()? onRefreshSources;

  /// Opens the edges sheet: what this order needs, and what it may not run
  /// alongside (queue spec §5.1). Null leaves the action off.
  final VoidCallback? onSetEdges;

  /// Opens Settings' Audit section filtered to this item: what changed about
  /// it, read from the log rather than guessed (who-did-what D5). Null leaves
  /// the action off, which is what a build with no log gets.
  final VoidCallback? onOpenAudit;

  /// Opens Marshal's conversation on this item, sending nothing. Null leaves
  /// the action off: no conversation could answer.
  final VoidCallback? onAskMarshal;

  /// The hosts the item may move to now (multi-host factory design H5, H9),
  /// and the move: the home operator's decision, between rounds.
  final List<String> moveTargets;
  final ValueChanged<String>? onMove;

  /// The breadcrumb's *Work*: the way back to the list.
  final VoidCallback? onOpenWork;

  /// Sends one review finding to the project's backlog (queue spec §6.4), and
  /// answers where it went in words. Null leaves the findings as facts.
  final Future<({String words, bool ok})> Function(
    WorkItemFinding finding,
    int index,
  )?
  onAddToBacklog;

  /// What each pull request card's buttons do.
  final PrActions Function(BuildContext context, PullView pull)? pullActionsFor;

  /// Accepts the findings the item stopped on, with the person's reason
  /// (design C5). The decision it answers is the item's own, so the screen
  /// names it from the view and not from the sheet.
  final Future<void> Function(String reason)? onAccept;

  /// Adopts the head the item's pull request stands on now, with the person's
  /// reason: how an ownership conflict a hand rebase left is answered
  /// (`web/bridge/factory_adopt_head.go`). The decision it answers is the
  /// item's own, as the acceptance's is.
  final Future<void> Function(String reason)? onAdoptHead;

  /// Starts a blocked queued item on its blocking need's current published
  /// pull request head without dropping the need edge (blast radius design
  /// D3). Null leaves the control off, and the bridge's served actions decide
  /// whether the item is offered it at all.
  final Future<void> Function()? onSoftStart;

  /// Stops the runtime of the item's worker and records it stopped: the answer
  /// to an unknown outcome the attestation cannot settle while a runtime is
  /// live (`web/bridge/factory_stop_worker.go`). It is thrown to the card, so
  /// a refusal is shown there in the bridge's words.
  final Future<void> Function()? onStopWorker;

  /// Says what the continued run does once its delivery pull request merged,
  /// with the person's brief when the choice takes one
  /// (`web/bridge/factory_controller.go`). The decision it answers is the
  /// item's own, as the adoption's is.
  final Future<void> Function(String choice, String brief)? onDeliveryChoice;

  /// The requests this item's workers are parked on, each with the role of the
  /// worker holding it, in the order the bridge reported them (factory
  /// reliability finding 7). They are drawn above the item's own asks: a
  /// request a worker waits on is answered where the item is shown, which is
  /// where a person is told the item needs them.
  final List<WorkerAskView> workerAsks;

  /// What the factory warns of on this item, each said whole: a row has room
  /// for one, in fewer words.
  final List<String> warnings;

  /// Answers a worker's request, the way the inbox answers one. Null leaves the
  /// card drawn without a control that would do nothing.
  final AnswerAsk? onAnswerWorkerAsk;

  /// Adds the optional check the item waits for to its project's settings, so
  /// the factory stops waiting for it. Null leaves the block with no button.
  final Future<void> Function()? onDoNotWait;

  /// What the person does about today's share when an item waits on one. Each
  /// answers why it failed, or null. Null leaves that button out.
  final Future<String?> Function()? onShareMore;
  final VoidCallback? onChangeShareModel;

  /// Opens who does [role] for this item, or gives it back to the default.
  /// Null leaves *Change* off the item's route row.
  final void Function(RouteRole role, bool follows)? onChangeModel;
  final Future<String?> Function()? onShareIgnore;

  /// The plan window the share is of: "week" or "month".
  final String shareWindow;

  /// The day of the reset, worded for the ignore button.
  final String? shareUntil;

  /// The item's measured cost and time breakdown by phase, when the host
  /// reports it. Null leaves the section off: a caller that wired no usage
  /// read draws the page it always did.
  final FactoryUsageView? usage;

  /// Reads the item's usage again, for a failed read's one retry. Null leaves a
  /// failure drawn without a control that would do nothing.
  final Future<void> Function()? onRetryUsage;

  /// Authorizes the plan change waiting for the person, with the routing and
  /// the strategy they chose (plan change review plan, task 3). Null leaves the
  /// card's Authorize drawn without a control that would do nothing, which is
  /// what a host that cannot send revision commands gets.
  final Future<void> Function(String routing, String strategy)?
  onAuthorizePlanChange;

  /// Rejects the plan change: the question is closed and the work keeps the
  /// revision it was started under. Null leaves the action off.
  final Future<void> Function()? onRejectPlanChange;

  /// Withdraws the plan change, freeing the item for a replacement. Null
  /// leaves the action off.
  final Future<void> Function()? onWithdrawPlanChange;

  /// Proposes the same change again against the revision that is approved now,
  /// which is what a proposal written against a revision that has moved is
  /// answered with. Null leaves the offer off.
  final Future<void> Function()? onReproposePlanChange;

  /// The title of a thread that proposed a plan change, by its id. Null leaves
  /// the card naming it "a thread".
  final String? Function(String threadID)? planChangeThreadTitle;

  /// Opens a proposing thread's screen. Null leaves the card's name plain text.
  final void Function(String threadID)? onOpenPlanChangeThread;

  /// The thread this page is, when the item page is drawn as one: a plan
  /// change proposed by this thread names it without a link, because the person
  /// is already there.
  final String? insideThreadID;

  @override
  State<WorkItemScreen> createState() => _WorkItemScreenState();
}

class _WorkItemScreenState extends State<WorkItemScreen> {
  int _tab = 0;

  /// Whether the pictures part shows every state and width, not only the ready
  /// state at 390 and 1440 in the theme in force.
  bool _showAllPictures = false;

  /// Whether a change to the review choice is being sent from either place the
  /// page draws the switch (the page's Review part and the draft's approval
  /// card): the approval waits for it and neither switch sends a second one.
  bool _reviewSending = false;

  /// Why the last choice about today's share failed, said in its block; null
  /// once a choice is sent and before one is.
  String? _shareFailure;

  /// Whether a choice about today's share is in flight: the block's buttons
  /// wait for it so one tap cannot add two days' shares.
  bool _shareSending = false;

  Future<void> _chooseShare(Future<String?> Function() choice) async {
    if (_shareSending) return;
    final holdKey = _shareHoldKey(widget.item);
    setState(() {
      _shareSending = true;
      _shareFailure = null;
    });
    String? failure;
    try {
      failure = await choice();
    } catch (_) {
      failure = 'Could not send the choice';
    }
    if (!mounted) return;
    setState(() {
      _shareSending = false;
      // A refusal belongs to the hold that was held when it was sent; a hold
      // that has since moved to another provider or reset shows no failure of
      // its own.
      if (_shareHoldKey(widget.item) == holdKey) _shareFailure = failure;
    });
  }

  static String _shareHoldKey(WorkItemView item) {
    final hold = item.shareHold;
    return hold == null ? '' : '${hold.provider}/${hold.step}/${hold.until}';
  }

  void _setReviewSending(bool sending) {
    if (!mounted || _reviewSending == sending) return;
    setState(() => _reviewSending = sending);
  }

  /// The asks' decisions and what the person has begun on them: the one
  /// builder of an ask's actions, which the page's header and the card both
  /// draw, and the state that must outlive the card (a typed answer, a form, a
  /// confirmation, a refusal, a command in flight). It lives here so a tab
  /// change or a store refresh loses none of it.
  ///
  /// With a [WorkItemScreen.desk] it is the desk's one controller for this
  /// item, so a row's swipe, the palette and this page act as one.
  late final ItemAskController _asks =
      widget.desk?.attach(
        widget.item.host,
        widget.item.id,
        _hold,
        draft: widget.askDraft,
      ) ??
      ItemAskController(draft: widget.askDraft, onNeedsCard: _showCard);

  late final _hold = ItemPageHold(
    onScreen: () => mounted && _onScreen,
    show: _showCard,
  );

  /// Whether the page is the one being looked at: false while it is kept
  /// offstage behind another, or on its way out.
  bool _onScreen = true;

  @override
  void activate() {
    super.activate();
    _onScreen = true;
  }

  @override
  void deactivate() {
    _onScreen = false;
    super.deactivate();
  }

  /// Shows the Overview, where the card keeps the confirmation, the form or
  /// the refusal a header action leaves.
  void _showCard() {
    if (!mounted) return;
    if (_tab != 0) setState(() => _tab = 0);
    // A phone's buttons are pinned under the page, so what one leaves on the
    // card may be off screen: it is scrolled to.
    if (!_phone) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final card = _cardKey.currentContext;
      if (!mounted || card == null) return;
      // An action that opened a sheet of its own keeps the page where it is.
      if (!(ModalRoute.of(context)?.isCurrent ?? true)) return;
      Scrollable.ensureVisible(card);
    });
  }

  /// The asks' card, for a phone to scroll to.
  final _cardKey = GlobalKey();

  bool get _phone => MediaQuery.sizeOf(context).width < Layout.narrow;

  @override
  void didUpdateWidget(WorkItemScreen old) {
    super.didUpdateWidget(old);
    // A refusal, or a command that changed nothing, is said on the card.
    final said =
        (widget.conflict != null && widget.conflict != old.conflict) ||
        (widget.outcome != null && widget.outcome != old.outcome);
    if (said && _phone) _showCard();
    if (old.pictures != widget.pictures) {
      old.pictures?.removeListener(_picturesChanged);
      widget.pictures?.addListener(_picturesChanged);
    }
    // The item's round moved: its pictures are read again (pictures P5).
    if (widget.item.roundCount != old.item.roundCount) {
      widget.pictures?.read();
    }
    // A refusal belongs to the hold it was said about: it goes when the hold
    // moves to another provider or clears.
    if (_shareFailure != null &&
        _shareHoldKey(widget.item) != _shareHoldKey(old.item)) {
      _shareFailure = null;
    }
  }

  @override
  void initState() {
    super.initState();
    _tab = widget.initialTab;
    _asks.addListener(_typed);
    widget.pictures?.addListener(_picturesChanged);
  }

  void _picturesChanged() {
    if (mounted) setState(() {});
  }

  /// Opens the Changes tab: the pictures part reads the route when it does
  /// (pictures P5).
  void _selectTab(int index) {
    setState(() => _tab = index);
    if (index == 2) unawaited(widget.pictures?.read());
  }

  void _typed() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    _asks.removeListener(_typed);
    widget.pictures?.removeListener(_picturesChanged);
    final desk = widget.desk;
    if (desk == null) {
      _asks.dispose();
    } else {
      desk.detach(widget.item.host, widget.item.id, _hold);
    }
    super.dispose();
  }

  DateTime get _now => widget.now ?? DateTime.now();

  /// Whether a hold refuses this caller every change to the item (D6).
  bool get _refused => widget.item.itemHold?.refusal != null;

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final state = widget.state;
    final center = widget.center;
    _onScreen = TickerMode.valuesOf(context).enabled;
    final asks = _asksCard(item);
    if (center != null) {
      // A centre that draws its own way back is given no second one.
      if (widget.onBack == null) return center;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Layout.pageSide,
              Layout.pageTop,
              Layout.pageSide,
              Space.s8,
            ),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Back to activity',
                icon: Glyphs.chevron_left,
                onTap: widget.onBack,
              ),
            ),
          ),
          Expanded(child: center),
        ],
      );
    }
    if (state != null && state != StateKind.stale) {
      return PageBody(title: item.title, children: [_stateMessage(state)]);
    }
    if (_phone) return _phonePage(context, item, state, asks);
    // A discarded draft is readable by its id for ever, but it is over: the
    // page says when and by whom, keeps the plan and the spec as they were,
    // and offers nothing to press (factory-authoring 1 D4).
    if (item.state == 'discarded') {
      final discard = item.discarded;
      return SingleChildScrollView(
        padding: const EdgeInsets.fromLTRB(
          Layout.pageSide,
          Layout.pageTop,
          Layout.pageSide,
          Space.s32,
        ),
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.page),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _header(context, item, discarded: true),
                const SizedBox(height: Space.s16),
                // The read-only page is drawn from what the store holds, so
                // a stale read says so rather than passing the last copy off
                // as current (design-system.md §7). The states that replace
                // content are handled above, before this page is drawn.
                if (state == StateKind.stale) ...[
                  _stateMessage(StateKind.stale),
                  const SizedBox(height: Space.s8),
                ],
                if (discard != null) ...[
                  Notice(text: _discardedLine(discard)),
                  if (discard.reason.isNotEmpty) ...[
                    const SizedBox(height: Space.s8),
                    Text(discard.reason, style: Ember.of(context).body),
                  ],
                ],
                const SizedBox(height: Space.s16),
                Tabs(tabs: _tabItems(item), index: _tab, onChanged: _selectTab),
                const SizedBox(height: Space.s12),
                if (_tab == 0)
                  _overview(context, item, _main(context, item, asks))
                else
                  _tabContent(context),
              ],
            ),
          ),
        ),
      );
    }
    return _page(context, item, state, main: _main(context, item, asks));
  }

  /// Whether the page draws the daemon's overview, held or on its way.
  bool get _overviewed =>
      widget.overview != null &&
      widget.overview!.status != ItemOverviewStatus.unsupported;

  /// Whether the ready box stands for the completion card: the daemon says the
  /// item is ready and the card would say nothing more than the header's two
  /// actions and the menu's rest do.
  bool _readyStands(WorkItemView item) =>
      _overviewed &&
      widget.overview!.data?.now.kind == 'ready' &&
      item.listedReady &&
      item.asks.length == 1 &&
      item.asks.first.title == readyAskTitle &&
      item.blockingQueuedLabel.isEmpty &&
      (widget.conflict ?? '').isEmpty &&
      (widget.outcome ?? '').isEmpty;

  /// The Overview's main column. With the daemon's overview: what the item is
  /// for, what is happening or waits on a person, what changed, the plan, the
  /// rounds and the workers (O1–O9). Without it, what the item's record says:
  /// why, what waits on a person, the plan, the rounds and the agents. A
  /// discarded item draws the same, read-only.
  List<Widget> _main(BuildContext context, WorkItemView item, ItemAsks asks) {
    // A discarded item is over: nothing waits on anyone, so its page keeps the
    // plan and the agents it had and draws no decision.
    final live = item.state != 'discarded';
    final held = item.itemHold;
    final e = Ember.of(context);
    final overview = _overviewed ? widget.overview : null;
    final data = overview?.data;
    final why = !live || _asks.absorbsReason() ? null : _why(context, item);
    final carded =
        item.asks.isNotEmpty ||
        item.completionReceipt != null ||
        (widget.conflict?.isNotEmpty ?? false) ||
        (widget.outcome?.isNotEmpty ?? false);
    final ready = _readyStands(item);
    // Where a stack merge stands stands where the ready card does while the
    // item is part of one and is not closed. While it runs the completion ask
    // has no actions and is not drawn under it; a stopped item that is ready
    // again keeps its ordinary merge under the card (M7, M9, M10).
    final progress = live && item.state != 'closed' ? item.stackProgress : null;
    final progressRunning =
        progress != null && progress.state == StackProgressState.running;
    // Whether a card already says what waits on the person, so the Now box
    // would say it twice.
    final asked =
        held != null ||
        why != null ||
        widget.workerAsks.isNotEmpty ||
        (live && item.awaitedCheck != null) ||
        (live && item.optionalCheck != null) ||
        (live && item.shareHold != null) ||
        item.planChange?.awaitingPerson == true ||
        (!ready && (item.asks.isNotEmpty || item.completionReceipt != null));
    final column = <Widget>[
      if (data?.goal?.trim() case final goal? when goal.isNotEmpty) ...[
        OverviewGoal(goal),
        const SizedBox(height: Space.s20),
      ],
      if (overview != null) ..._warnings(context),
      if (overview?.status == ItemOverviewStatus.stale) ...[
        StateMessage.stale(
          age: overview!.staleAge ?? 'a while',
          detail: overview.failure,
        ),
        const SizedBox(height: Space.s16),
      ],
      // Who has it comes first: nothing else on a held item is worth reading
      // before that (factory hold D18).
      if (live && held != null) ...[
        HoldBlock(
          hold: held,
          now: _now,
          commands: widget.holds,
          onRetryCaller: widget.onRetryCaller,
        ),
        const SizedBox(height: Space.s16),
      ],
      if (live && item.waitingOnHeld.isNotEmpty) ...[
        Text(item.waitingOnHeld, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
      ],
      // The Why region leads when the item waits on a person, has stopped
      // or has failed (D12).
      if (why != null) ...[why, const SizedBox(height: Space.s16)],
      if (live && item.awaitedCheck != null) ...[
        AwaitedCheckBlock(check: item.awaitedCheck!),
        const SizedBox(height: Space.s16),
      ],
      if (live && item.optionalCheck != null) ...[
        OptionalCheckBlock(
          key: ValueKey(
            'optional-check-${item.optionalCheck!.key.kind}:'
            '${item.optionalCheck!.key.name}:'
            '${item.optionalCheck!.key.appID}',
          ),
          check: item.optionalCheck!,
          now: _now,
          onDoNotWait: widget.onDoNotWait,
        ),
        const SizedBox(height: Space.s16),
      ],
      if (live && item.shareHold != null) ...[
        ShareWaitBlock(
          key: ValueKey(
            'share-wait-${item.shareHold!.provider}:${item.shareHold!.step}',
          ),
          provider: item.shareProviderName,
          window: widget.shareWindow,
          until: widget.shareUntil,
          onMore: widget.onShareMore == null
              ? null
              : () => unawaited(_chooseShare(widget.onShareMore!)),
          onChangeModel: widget.onChangeShareModel,
          onIgnore: widget.onShareIgnore == null
              ? null
              : () => unawaited(_chooseShare(widget.onShareIgnore!)),
          sending: _shareSending,
          failure: _shareFailure,
        ),
        const SizedBox(height: Space.s16),
      ],
      // One stop is freezing this many queued items (blast radius design
      // D2): the card says so concisely beside the stage.
      // With an ask, its card says it under the decision instead.
      if (live && item.asks.isEmpty && item.blockingQueuedLabel.isNotEmpty) ...[
        const SizedBox(height: Space.s8),
        Text(item.blockingQueuedLabel, style: e.small.tint(e.warn)),
      ],
      if (live && widget.onSoftStart != null && item.canSoftStart) ...[
        const SizedBox(height: Space.s8),
        Text(softStartNote, style: e.small.tint(e.muted)),
      ],
      if (live && widget.workerAsks.isNotEmpty) ...[
        const SizedBox(height: Space.s16),
        for (final (index, view) in widget.workerAsks.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s8),
          WorkerAskCard(
            key: ValueKey(workerAskKey(view.ask)),
            role: view.role,
            ask: view.ask,
            now: _now,
            onAnswer: widget.onAnswerWorkerAsk,
          ),
        ],
      ],
      // The plan change waiting for the person comes before the item's other
      // asks: it decides what the work is, so nothing else on the item is
      // worth answering first (plan change review plan, task 2).
      if (live)
        if (item.planChange case final change?) ...[
          const SizedBox(height: Space.s16),
          PlanChangeCard(
            change: change,
            now: _now,
            threadTitle: change.proposedByThreadId == null
                ? null
                : widget.planChangeThreadTitle?.call(
                    change.proposedByThreadId!,
                  ),
            insideThread:
                change.proposedByThreadId != null &&
                widget.insideThreadID == change.proposedByThreadId,
            onOpenThread:
                widget.onOpenPlanChangeThread == null ||
                    change.proposedByThreadId == null
                ? null
                : () => widget.onOpenPlanChangeThread!(
                    change.proposedByThreadId!,
                  ),
            itemStopped: item.asks.isNotEmpty || item.decisionKind.isNotEmpty,
            onAuthorize: _refused ? null : widget.onAuthorizePlanChange,
            onReject: _refused ? null : widget.onRejectPlanChange,
            onWithdraw: _refused ? null : widget.onWithdrawPlanChange,
            onRepropose: _refused ? null : widget.onReproposePlanChange,
            // The change applies at the item's next step, and a decision the
            // item is stopped on is what stops one from being taken: Retry
            // beside the sentence is the one action that moves it on.
            onRetry: widget.item.planChange?.authorizedNotApplied == true
                ? widget.onRetryWork == null
                      ? null
                      : () => widget.onRetryWork!(const RecoveryChoice())
                : null,
          ),
        ],
      if (progress != null) ...[
        const SizedBox(height: Space.s16),
        StackProgressCard(
          progress: progress,
          onOpenItem: widget.onOpenItem,
          onStop: progressRunning && widget.onStopStack != null
              ? () => unawaited(widget.onStopStack!(progress.id))
              : null,
        ),
      ],
      if (live && carded && !ready) ...[
        const SizedBox(height: Space.s16),
        KeyedSubtree(key: _cardKey, child: asks),
      ],
      // Nothing waits on the person here, so the one thing happening is said
      // (O2).
      if (live && !asked && data != null) ...[
        NowBox(happening: _nowHeading(item, data.now), now: _now),
      ],
      if (item.turns.isNotEmpty) ...[
        const SizedBox(height: Space.s24),
        ..._whoDoesTheWork(context, item),
      ],
      // The steps the item's workers could not do are the person's (design
      // D4): they are listed under their own heading, in the workers' words,
      // so a step left at the merge is read here rather than rediscovered.
      if (item.leftForPerson.isNotEmpty) ...[
        const SizedBox(height: Space.s16),
        Label(leftForPersonLabel, count: item.leftForPerson.length),
        const SizedBox(height: Space.s4),
        Rows([
          for (final step in item.leftForPerson)
            RowItem(name: withoutCodeMarks(step), description: ''),
        ]),
      ],
      if (overview != null && data == null) ...[
        const SizedBox(height: Space.s24),
        if (overview.status == ItemOverviewStatus.error)
          StateMessage.error(
            message: overview.failure ?? 'The overview could not be read.',
            retry: StateAction('Try again', onTap: overview.onRetry ?? () {}),
          )
        else
          const StateMessage.loading(lines: 4),
      ],
      if (data != null) ...[
        if (data.changed case final changed?) ...[
          const SizedBox(height: Space.s24),
          OverviewChanged(changed),
        ],
        if (data.steps.isNotEmpty) ...[
          const SizedBox(height: Space.s24),
          OverviewPlan(data.steps),
        ],
        if (data.review case final review?) ...[
          const SizedBox(height: Space.s24),
          OverviewReview(
            review: review,
            onChanged: widget.onSetReview,
            busy: _reviewSending,
            onSendingChanged: _setReviewSending,
          ),
        ],
        if (data.rounds.isNotEmpty) ...[
          const SizedBox(height: Space.s24),
          OverviewRounds(data.rounds),
        ],
        if (data.workers.isNotEmpty) ...[
          const SizedBox(height: Space.s24),
          OverviewWorkers(data.workers, openOf: _openWorker),
        ],
      ],
      // Without the daemon's overview the record's own plan, rounds and
      // workers stand; a failed first read keeps the plan and the workers.
      if (overview == null || overview.status == ItemOverviewStatus.error) ...[
        // The plan's steps (D11): a checklist with "N of M done".
        if (item.planSteps.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          PlanChecklist(
            steps: [
              for (final step in item.planSteps)
                PlanStep(
                  step.title,
                  state: switch (step.state) {
                    PlanTaskState.done => PlanStepState.done,
                    PlanTaskState.stopped => PlanStepState.stopped,
                    PlanTaskState.pending => PlanStepState.pending,
                  },
                  duration: step.duration,
                ),
            ],
          ),
        ],
        // Rounds remain only when one has a recorded cause (D13).
        if (item.rounds.any((round) => round.causes.isNotEmpty)) ...[
          const SizedBox(height: Space.s16),
          ..._rounds(context, item),
        ],
        const SizedBox(height: Space.s16),
        AgentsTab(item: item, onOpen: widget.onOpenWorker, now: _now),
      ],
    ];
    // The first section starts at the top of the column, level with the
    // property column beside it: a section's own lead-in gap is for what
    // precedes it.
    while (column.isNotEmpty && column.first is SizedBox) {
      column.removeAt(0);
    }
    // Two lead-ins in a row are one gap, the later section's.
    for (var i = column.length - 2; i >= 0; i--) {
      if (column[i] is SizedBox && column[i + 1] is SizedBox) {
        column.removeAt(i);
      }
    }
    return column;
  }

  /// Whether the page draws a HoldBlock whose release is primary (W2): the
  /// item is held by the reader, the page has the commands, and the bridge
  /// admits releasing it. A held item the reader may not release gives the
  /// asks their primary action back.
  bool _holdReleaseLeads(WorkItemView item) {
    final held = item.itemHold;
    if (item.state == 'discarded' || held == null || widget.holds == null) {
      return false;
    }
    return held.mine && held.holdNote('release_hold') == null;
  }

  /// What pressing a worker's line does: opens its transcript, when the item's
  /// record names it.
  VoidCallback? _openWorker(FactoryOverviewWorker row) {
    final open = widget.onOpenWorker;
    if (open == null) return null;
    final worker = widget.item.workers
        .where((each) => each.agentID == row.agentID)
        .firstOrNull;
    return worker == null ? null : () => open(worker);
  }

  /// The asks' card, and the binding of the controller to what the screen now
  /// holds. The controller is bound on every build so the header, whichever
  /// tab is showing, offers the decisions of the item as it is now.
  ItemAsks _asksCard(WorkItemView item) {
    final card = ItemAsks(
      controller: _asks,
      // A held item's decisions stay on their card, disabled in words.
      liftHeader: item.itemHold == null,
      // While the hold's Release… is the page's main button, the asks and
      // the finish card keep every action but drop the primary emphasis (W2).
      quietPrimary: _holdReleaseLeads(item),
      reason: _reasonOf(item),
      item: item,
      now: _now,
      conflict: widget.conflict,
      outcome: widget.outcome,
      onReview: widget.onReview,
      overviewReview: _overviewed ? widget.overview?.data?.review : null,
      onSetReview: widget.onSetReview,
      reviewSending: _reviewSending,
      onReviewSendingChanged: _setReviewSending,
      onAnswer: widget.onAnswer,
      onRetryWork: widget.onRetryWork,
      onReconcile: widget.onReconcile,
      models: widget.models,
      onComplete: widget.onComplete,
      onMergeAndComplete: widget.onMergeAndComplete,
      onReopen: widget.onReopen,
      onProposeChange: widget.onProposeChange,
      onDropNeed: widget.onDropNeed,
      onAccept: widget.onAccept,
      onAdoptHead: widget.onAdoptHead,
      onStopWorker: widget.onStopWorker,
      onDeliveryChoice: widget.onDeliveryChoice,
      onOpenItem: widget.onOpenItem,
      stackMergeFor: widget.stackMergeFor,
      // While a stack runs the progress card speaks for the completion ask;
      // a decision, a receipt or a conflict still has its card here.
      omitCompletionAsk:
          item.state != 'closed' &&
          item.stackProgress?.state == StackProgressState.running,
      // Stopping from an ask takes the same confirmation the header's menu
      // does: it is destructive either way (§9).
      onStop: widget.onStop == null ? null : () => _confirmStop(context),
      onResume: widget.onResume,
      onClose: widget.onClose,
    );
    // A page kept offstage holds what it last saw, so it leaves the binding
    // to whoever is on screen.
    if (widget.desk == null ||
        !_asks.isBound ||
        TickerMode.valuesOf(context).enabled) {
      _asks.bind(card);
    }
    return card;
  }

  /// One list of tabs: Overview first, then the inspector views (D11).
  int? _changesCount() {
    final files = widget.changedFiles;
    return files == null || files <= 0 ? null : files;
  }

  int? _checksCount(WorkItemView item) =>
      item.checks.isEmpty ? null : item.checks.length;

  List<TabItem> _tabItems(WorkItemView item) => [
    const TabItem('Overview'),
    const TabItem('Transcript'),
    TabItem('Changes', count: _changesCount()),
    TabItem('Checks', count: _checksCount(item)),
    const TabItem('Plan'),
  ];

  Widget _page(
    BuildContext context,
    WorkItemView item,
    StateKind? state, {
    required List<Widget> main,
  }) {
    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Layout.pageTop,
        Layout.pageSide,
        Space.s32,
      ),
      child: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.page),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (state == StateKind.stale) ...[
                StateMessage.stale(
                  age: relativeAge(item.lastActive, _now),
                  detail:
                      'The factory has not answered; this is what it '
                      'last said.',
                ),
                const SizedBox(height: Space.s16),
              ],
              _header(context, item),
              const SizedBox(height: Space.s16),
              Tabs(tabs: _tabItems(item), index: _tab, onChanged: _selectTab),
              const SizedBox(height: Space.s12),
              _tab == 0 ? _overview(context, item, main) : _tabContent(context),
            ],
          ),
        ),
      ),
    );
  }

  /// The item on a phone (Studio redesign D18): back and `⋯`, the chip and
  /// where it runs, the title, the stage, the views, and the two decisions
  /// pinned at the foot.
  Widget _phonePage(
    BuildContext context,
    WorkItemView item,
    StateKind? state,
    ItemAsks asks,
  ) {
    final e = Ember.of(context);
    final discarded = item.state == 'discarded';
    final status = _rowStatus(item);
    final actions = _headerActions(context, item);
    final back = PhoneBack.maybeOf(context);
    // A stopped or ready item says what its row in the lists says, with the
    // row's age.
    final row = item.stoppedByCause || item.listedReady;
    // A held item's chip says how long it has been held (D8).
    final since =
        item.itemHold?.since ??
        (row || item.asks.isEmpty ? item.lastActive : item.asks.first.since);
    final word = item.stoppedByCause
        ? 'Stopped'
        : item.listedReady
        ? 'Ready to merge'
        : _chip(item, status, discarded: discarded);
    final where = [
      projectName(item.projectRoot),
      if (item.host.isNotEmpty) item.host,
    ].join(' \u00B7 ');
    final discard = item.discarded;
    const inset = EdgeInsets.symmetric(horizontal: Space.s16);
    final pinned = [
      if (!discarded) ...[?actions.secondary, ?actions.primary],
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s8),
          child: Row(
            children: [
              if (back != null) BackLink(back.label, onTap: back.onBack!),
              const Spacer(),
              if (actions.more.isNotEmpty)
                Menu(
                  choices: actions.more,
                  anchor: (context, toggle) => IconBtn(
                    Glyphs.ellipsis,
                    tooltip: 'More actions',
                    onTap: toggle,
                  ),
                ),
            ],
          ),
        ),
        Expanded(
          child: SingleChildScrollView(
            key: PageStorageKey<String>('item-${item.host}/${item.id}'),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Padding(
                  padding: inset,
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      if (state == StateKind.stale) ...[
                        _stateMessage(StateKind.stale),
                        const SizedBox(height: Space.s8),
                      ],
                      Row(
                        children: [
                          Flexible(
                            flex: 3,
                            child: Pill(
                              [
                                word,
                                // A merge is seconds long and has no age.
                                if (!discarded && item.mergePhase == null)
                                  relativeAge(since, _now),
                              ].join(' '),
                              status: status,
                            ),
                          ),
                          const SizedBox(width: Space.s8),
                          Flexible(
                            flex: 2,
                            child: CutText(
                              where,
                              maxLines: 1,
                              style: e.small.tint(e.muted),
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: Space.s8),
                      Text(item.title, style: e.display),
                      const SizedBox(height: Space.s8),
                      Row(
                        children: [
                          StageMarker(
                            stages: 5,
                            current: item.stage.index,
                            status: status,
                            tooltip: _headerWords(item),
                          ),
                          const SizedBox(width: Space.s12),
                          Flexible(
                            child: Text(
                              _headerWords(item),
                              maxLines: 2,
                              style: e.small.tint(e.muted),
                            ),
                          ),
                        ],
                      ),
                      if (discard != null) ...[
                        const SizedBox(height: Space.s12),
                        Notice(text: _discardedLine(discard)),
                        if (discard.reason.isNotEmpty)
                          Text(discard.reason, style: e.body),
                      ],
                      const SizedBox(height: Space.s8),
                      Tabs(
                        tabs: _tabItems(item),
                        index: _tab,
                        spread: true,
                        onChanged: _selectTab,
                      ),
                    ],
                  ),
                ),
                const Hairline(),
                Padding(
                  padding: const EdgeInsets.all(Space.s16),
                  child: _tab == 0
                      ? _phoneOverview(context, item, asks)
                      : _tabContent(context),
                ),
              ],
            ),
          ),
        ),
        if (pinned.isNotEmpty) ActionBar(actions: pinned),
      ],
    );
  }

  /// One column: the Overview's main column, then the properties and what the
  /// item needs, last (O7).
  Widget _phoneOverview(
    BuildContext context,
    WorkItemView item,
    ItemAsks asks,
  ) {
    final e = Ember.of(context);
    Widget links(String label, List<(String, String)> items) => Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: Space.s16),
        Label(label),
        const SizedBox(height: Space.s4),
        Rows([
          for (final (id, title) in items)
            RowItem(
              name: title,
              description: '',
              onTap: widget.onOpenItem == null
                  ? null
                  : () => widget.onOpenItem!(id),
            ),
        ]),
      ],
    );
    const labels = Sizes.phonePropertyLabel;
    final overviewed = _overviewed;
    final usage = widget.usage;
    final hasUsage =
        usage != null &&
        (usage.kind == FactoryUsageKind.ready ||
            usage.kind == FactoryUsageKind.stale);
    final pull = widget.pulls.firstOrNull;
    final passed = item.checks
        .where((check) => check.state == WorkItemCheckState.passed)
        .length;
    final failed = item.checks.any(
      (check) => check.state == WorkItemCheckState.failed,
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (!overviewed) ..._warnings(context),
        ..._main(context, item, asks),
        const SizedBox(height: Space.s24),
        if (overviewed) ...[
          const Label('Properties'),
          const SizedBox(height: Space.s8),
        ],
        Row(
          children: [
            SizedBox(
              width: overviewed ? null : labels,
              child: Text('Priority', style: e.small.tint(e.muted)),
            ),
            const SizedBox(width: Space.s12),
            Expanded(
              child: Column(
                crossAxisAlignment: overviewed
                    ? CrossAxisAlignment.end
                    : CrossAxisAlignment.stretch,
                children: _priority(context, item),
              ),
            ),
          ],
        ),
        const SizedBox(height: Space.s8),
        PropertyList(
          labelWidth: labels,
          spread: overviewed,
          properties: overviewed
              ? _overviewProperties(context, item)
              : [
                  if (pull != null)
                    Property(
                      'PR',
                      [
                        '#${pull.number}${pull.draft ? ' draft' : ''}',
                        if (item.checks.isNotEmpty)
                          '$passed of ${item.checks.length} checks',
                      ].join(' \u00B7 '),
                      onTap: _openPr(context, pull),
                      tone: failed ? Status.failed : null,
                    ),
                  if (hasUsage)
                    Property(
                      'Spend',
                      usage.totalValue,
                      onTap: () => unawaited(_showUsage(usage)),
                    ),
                ],
        ),
        // A host that reports no usage is shown none; a read that failed says
        // so, with its retry.
        if (usage != null && usage.kind == FactoryUsageKind.error) ...[
          const SizedBox(height: Space.s12),
          _usageSection(context, usage),
        ],
        if (item.needs.isNotEmpty)
          links('Needs', [
            for (final need in item.needs) (need.id, need.title),
          ]),
        if (item.dependents.isNotEmpty)
          links('Needed by', [
            for (final each in item.dependents) (each.id, each.title),
          ]),
      ],
    );
  }

  /// The cost and time breakdown behind the Spend row.
  Future<void> _showUsage(FactoryUsageView usage) => Sheet.show<void>(
    context,
    Sheet(
      title: 'Spend',
      child: Builder(builder: (context) => _usageSection(context, usage)),
    ),
  );

  Widget _overview(
    BuildContext context,
    WorkItemView item,
    List<Widget> main,
  ) => LayoutBuilder(
    builder: (context, box) {
      final properties = _properties(context, item);
      final usage = widget.usage;
      // The cost and time breakdown is read across, so it stands under the
      // main column rather than in the narrow one.
      final column = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (!_overviewed) ..._warnings(context),
          ...main,
          // With the daemon's overview the Spend row opens it, as on a
          // phone; only a read that failed says so here, with its retry.
          if (usage != null &&
              (!_overviewed || usage.kind == FactoryUsageKind.error)) ...[
            const SizedBox(height: Space.s24),
            _usageSection(context, usage),
          ],
        ],
      );
      // Beside a list column (studio-work-layout W1) a 1440 window leaves
      // the page a little under `Layout.medium`, and the column still fits.
      if (box.maxWidth < Layout.narrow) {
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            column,
            const SizedBox(height: Space.s24),
            properties,
          ],
        );
      }
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(child: column),
          const SizedBox(width: Space.s32),
          SizedBox(width: Layout.propertyColumn, child: properties),
        ],
      );
    },
  );

  List<Widget> _warnings(BuildContext context) => [
    if (widget.warnings.isNotEmpty) ...[
      const Label('Warnings'),
      const SizedBox(height: Space.s4),
      for (final warning in widget.warnings)
        Text(warning, style: Ember.of(context).small),
      const SizedBox(height: Space.s16),
    ],
  ];

  /// The whole allowed rounds the approval froze, read from the settings row.
  int _allowanceOf(WorkItemView item) {
    for (final setting in item.settings) {
      if (setting.name != 'Rounds') continue;
      final match = RegExp(r'of (\d+)').firstMatch(setting.value);
      if (match != null) return int.parse(match.group(1)!);
      final plain = int.tryParse(setting.value);
      if (plain != null) return plain;
    }
    return item.roundCount == 0 ? 1 : item.roundCount;
  }

  /// What the Rounds property says. The repair line counts what the allowance
  /// bore against the allowance with every grant added, so "Repair 7 of 8"
  /// reads right after extra rounds were given; an item with no causes falls
  /// back to its rounds against what was approved.
  String _roundsValue(WorkItemView item) {
    final first = (item.roundLine ?? '').split(' · ').first.trim();
    if (RegExp(r'^Repair \d+ of \d+$').hasMatch(first)) return '$first used';
    final allowed = _allowanceOf(item);
    final used = item.roundCount;
    return used > allowed
        ? '$used rounds, $allowed allowed'
        : '$used of $allowed used';
  }

  /// The model the item's turn runs on, from its Now block's Route row.
  String? _modelOf(WorkItemView item) {
    for (final row in item.now) {
      if (row.name != 'Route') continue;
      final model = row.description.split(' \u00B7 ').first.trim();
      if (model.isNotEmpty) return model;
    }
    return null;
  }

  /// The heading of a running turn names its provider (model groups G6).
  ///
  /// Only the daemon's model-turn titles are rewritten: a working state that
  /// is not a turn (fixing checks, publishing, bringing the branch up to date)
  /// keeps its own words rather than claiming a provider is building.
  FactoryOverviewNow _nowHeading(
    WorkItemView item,
    FactoryOverviewNow happening,
  ) {
    if (happening.kind != 'working') return happening;
    final title = happening.title.trim();
    final RouteRole? role;
    if (title == 'Building the change' || title.startsWith('Building step ')) {
      role = RouteRole.implementer;
    } else if (title == 'Reviewing the change' ||
        RegExp(r'^Reviewing round \d+$').hasMatch(title)) {
      role = RouteRole.reviewer;
    } else {
      return happening;
    }
    final turn = item.turns
        .where(
          (t) =>
              t.role == role ||
              (role == RouteRole.reviewer &&
                  t.role == RouteRole.followUpReviewer),
        )
        .firstOrNull;
    if (turn == null) return happening;
    final provider = turn.provider.trim();
    if (provider.isEmpty) return happening;
    return FactoryOverviewNow(
      kind: happening.kind,
      title:
          '${role == RouteRole.reviewer ? 'Reviewing' : 'Building'} on '
          '$provider',
      detail: happening.detail,
      since: happening.since,
    );
  }

  /// Who builds and who reviews, with the default or the choice and its
  /// reason, and *Change* while a route can still change.
  List<Widget> _whoDoesTheWork(BuildContext context, WorkItemView item) {
    final e = Ember.of(context);
    const fixed = {'draft', 'stopping', 'stopped', 'closed', 'discarded'};
    final canChange =
        widget.onChangeModel != null &&
        !fixed.contains(item.state) &&
        item.revision > 0 &&
        !item.routeChangeBlocked;
    return [
      const Label('Who does the work'),
      const SizedBox(height: Space.s8),
      Box.flush(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, turn) in item.turns.indexed) ...[
              if (i > 0) const Hairline(),
              _turnRow(context, e, turn, canChange),
            ],
          ],
        ),
      ),
    ];
  }

  Widget _turnRow(
    BuildContext context,
    Ember e,
    WorkItemTurn turn,
    bool canChange,
  ) {
    final roleName =
        turn.role == RouteRole.reviewer ||
            turn.role == RouteRole.followUpReviewer
        ? 'Reviews'
        : 'Builds';
    final change = canChange
        ? Btn(
            'Change',
            semanticLabel:
                'Change who ${roleName == 'Builds' ? 'builds' : 'reviews'}',
            onTap: () => widget.onChangeModel!(turn.role, turn.follows),
          )
        : null;
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(roleName, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s2),
        Text(turn.value, style: e.strong),
        if (turn.reason.isNotEmpty) ...[
          const SizedBox(height: Space.s2),
          Text(turn.reason, style: e.small.tint(e.muted)),
        ],
      ],
    );
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          if (constraints.maxWidth < Layout.narrow) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                words,
                if (change != null) ...[
                  const SizedBox(height: Space.s8),
                  change,
                ],
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: words),
              if (change != null) ...[const SizedBox(width: Space.s12), change],
            ],
          );
        },
      ),
    );
  }

  /// The facts beside the daemon's overview: priority's row is the column's
  /// own, and the rounds and start are the header's and the Rounds section's.
  List<Property> _overviewProperties(BuildContext context, WorkItemView item) {
    final checks = checksFactOf(item.checks);
    final pull = widget.pulls.firstOrNull;
    final usage = widget.usage;
    return [
      if (pull != null)
        Property(
          'Pull request',
          '#${pull.number}${pull.draft ? ' draft' : ''}',
          onTap: _openPr(context, pull),
        ),
      if (item.checks.isNotEmpty)
        Property('Checks', checks.words, tone: checks.tone),
      if (usage != null &&
          (usage.kind == FactoryUsageKind.ready ||
              usage.kind == FactoryUsageKind.stale))
        Property(
          'Spend',
          usage.totalValue,
          onTap: () => unawaited(_showUsage(usage)),
        ),
      if (item.partOf.isNotEmpty) Property('Part of', item.partOf),
    ];
  }

  Widget _properties(BuildContext context, WorkItemView item) {
    final startedAt = item.createdAt;
    final who = item.activity.isEmpty
        ? 'you'
        : (item.activity.first.who == 'You' ? 'you' : item.activity.first.who);
    final usage = widget.usage;
    final hasUsage =
        usage != null &&
        (usage.kind == FactoryUsageKind.ready ||
            usage.kind == FactoryUsageKind.stale);
    final overviewed = _overviewed;
    final checks = checksFactOf(item.checks);
    return WorkItemProperties(
      spread: overviewed,
      properties: overviewed
          ? _overviewProperties(context, item)
          : [
              Property('Rounds', _roundsValue(item)),
              if (item.checks.isNotEmpty)
                Property('Checks', checks.words, tone: checks.tone),
              if (startedAt != null)
                Property(
                  'Started',
                  '${relativeAge(startedAt, _now)} ago by $who',
                ),
              if (hasUsage) Property('Spend', usage.totalValue),
              // A ready item's one-fact Now row is gone (D13): how many steps
              // are left for a person lives in the property column.
              if (item.state == 'ready' && item.leftForPerson.isNotEmpty)
                Property(
                  readyToMergeRowName,
                  leftForPersonCountWords(item.leftForPerson.length),
                ),
            ],
      neededBy: [
        for (final dependent in item.dependents)
          (dependent.title, () => widget.onOpenItem?.call(dependent.id)),
      ],
      needs: [
        for (final need in item.needs)
          (need.title, () => widget.onOpenItem?.call(need.id)),
      ],
      priority: Column(
        crossAxisAlignment: overviewed
            ? CrossAxisAlignment.end
            : CrossAxisAlignment.stretch,
        children: _priority(context, item),
      ),
    );
  }

  /// What the header says beside the stage marker: the stage's name and round
  /// from the record, or, with the daemon's overview, the round and how long
  /// ago the work began, and once it is over what it took.
  String _headerWords(WorkItemView item) {
    if (!_overviewed || item.state == 'discarded') return _stageWords(item);
    final rounds = widget.overview!.data?.rounds ?? const [];
    final count = item.roundCount;
    if (count == 0) return item.stageName;
    if (const {'ready', 'closed', 'merged'}.contains(item.state) &&
        rounds.isNotEmpty) {
      final total = rounds.fold<int>(
        0,
        (sum, round) => sum + roundWorkSeconds(round),
      );
      final said = rounds.length == 1 ? '1 round' : '${rounds.length} rounds';
      return total < 60
          ? said
          : '$said · ${durationWords(Duration(seconds: total))} of work';
    }
    final allowed = _allowanceOf(item);
    final round = count > allowed
        ? 'Round $count'
        : 'Round $count of up to $allowed';
    final began = rounds.isEmpty
        ? item.createdAt
        : overviewTime(rounds.last.startedAt);
    if (began == null) return round;
    final age = relativeAge(began, _now);
    return '$round · started ${age == 'now' ? 'just now' : '$age ago'}';
  }

  /// The meta line's stage: its name and the round it is on ("Implementing ·
  /// round 1 of 3"), without the end word the chip beside it already says.
  String _stageWords(WorkItemView item) {
    final name = item.stageName;
    final rounds = item.roundCount;
    if (rounds == 0 || item.state == 'discarded') return name;
    final allowed = _allowanceOf(item);
    return rounds > allowed
        ? '$name · round $rounds'
        : '$name · round $rounds of $allowed';
  }

  /// The header's two decisions and everything else it offers, which the
  /// desktop page draws at its top and a phone pins at its foot and under `⋯`.
  ({AskAction? primary, AskAction? secondary, List<MenuChoice> more})
  _headerActions(BuildContext context, WorkItemView item) {
    final asks = item.asks;
    final first = asks.isEmpty || item.itemHold != null ? null : asks.first;
    // The header takes the first ask's first two decisions from the one
    // builder the card draws from, so a press does what the card's would.
    final lifted = first == null
        ? const <model.AskAction>[]
        : _asks.lifted(first);
    AskAction? headerAction(int index) {
      if (first == null || index >= lifted.length) return null;
      final built = _asks.built(context, first, lifted[index]);
      return AskAction(
        built.label,
        primary: index == 0 && built.primary,
        note: built.note,
        onTap: built.onTap,
      );
    }

    final refused = item.itemHold?.refusal;
    // A menu entry a hold refuses stays in the menu and says why (D18).
    MenuChoice choice(String name, String explanation, VoidCallback onSelect) =>
        MenuChoice(
          name,
          refused ?? explanation,
          onSelect: refused == null ? onSelect : null,
        );
    final holds = widget.holds;
    final copy = <MenuChoice>[
      MenuChoice(
        'Copy ID',
        "The item's full ID",
        onSelect: () =>
            unawaited(Clipboard.setData(ClipboardData(text: item.id))),
      ),
      if (item.branch.trim().isNotEmpty)
        MenuChoice(
          'Copy branch name',
          item.branch,
          onSelect: () =>
              unawaited(Clipboard.setData(ClipboardData(text: item.branch))),
        ),
    ];
    final more = <MenuChoice>[
      if (item.state != 'discarded') ...[
        if (holds != null && item.canHold)
          MenuChoice(
            holdLabel,
            holdTip,
            onSelect: () => unawaited(
              showHoldSheet(context, HoldAsk.take, [holds], now: () => _now),
            ),
          ),
        if (widget.onSoftStart != null && item.canSoftStart)
          choice(
            softStartLabel,
            softStartNote,
            () => unawaited(widget.onSoftStart!()),
          ),
        if (widget.onSetEdges != null)
          choice(
            'Set needs',
            'What this order needs, and what it may not run alongside',
            widget.onSetEdges!,
          ),
        if (widget.onAskMarshal != null)
          MenuChoice(
            'Ask Marshal',
            'Talk about this item; nothing is sent until you do',
            onSelect: widget.onAskMarshal!,
          ),
        if (widget.onMove case final move?)
          for (final target in widget.moveTargets)
            MenuChoice(
              'Move to $target',
              'Moves the item to $target between rounds',
              onSelect: () => move(target),
            ),
        // The ready box stands for the completion card, so what the header
        // does not take from it is offered here.
        if (_readyStands(item))
          for (final action in _asks.allActions(context).skip(lifted.length))
            MenuChoice(
              action.label,
              action.note ?? 'Sends the work back instead of finishing it',
              onSelect: action.onTap,
            ),
        if (item.activity.isNotEmpty)
          MenuChoice(
            'Activity',
            'Everything that happened to this item',
            onSelect: () => unawaited(_showAllActivity()),
          ),
        if (widget.onOpenAudit != null)
          MenuChoice(
            'Changes to this item',
            'What changed about it, read from the log',
            onSelect: widget.onOpenAudit!,
          ),
      ],
      ...copy,
      if (item.state != 'discarded') ...[
        if (widget.onStop != null)
          choice(
            'Stop the work',
            'It keeps what it produced',
            () => _confirmStop(context),
          ),
        if (widget.onDiscard != null && item.state == 'draft')
          choice(
            discardDraftLabel,
            discardDraftTip,
            () => _confirmDiscard(context),
          ),
      ],
    ];
    return (primary: headerAction(0), secondary: headerAction(1), more: more);
  }

  /// The chip's word for the item's status.
  String _chip(WorkItemView item, Status status, {required bool discarded}) =>
      discarded
      ? 'Discarded'
      : item.mergePhase != null
      ? item.mergePhase!.words
      : item.stoppedByCause
      ? 'Stopped'
      : item.endWord ??
            switch (status) {
              Status.failed => 'Stopped',
              Status.needsYou => 'Needs you',
              Status.running => 'Running',
              Status.ready => 'Ready to merge',
              Status.idle => 'Queued',
            };

  Widget _header(
    BuildContext context,
    WorkItemView item, {
    bool discarded = false,
  }) {
    final status = _headerStatus(item);
    final stage = _headerWords(item);
    final overviewed = _overviewed;
    final actions = _headerActions(context, item);
    final pulls = widget.pulls;
    final pull = pulls.isEmpty ? null : pulls.first;
    final usage = widget.usage;
    final hasUsage =
        usage != null &&
        (usage.kind == FactoryUsageKind.ready ||
            usage.kind == FactoryUsageKind.stale);
    final spend = hasUsage ? usage.totalValue.split(' · ').first.trim() : null;
    return WorkItemHeader(
      project: projectName(item.projectRoot),
      onOpenWork: widget.onOpenWork,
      title: item.title,
      status: status,
      chip: _chip(item, status, discarded: discarded),
      primary: discarded ? null : actions.primary,
      secondary: discarded ? null : actions.secondary,
      more: actions.more,
      meta: WorkItemMeta(
        stage: StageMarker(
          stages: 5,
          current: item.stage.index,
          status: status,
          tooltip: stage,
        ),
        stageWords: stage,
        host: item.host.isEmpty ? null : item.host,
        // With the daemon's overview these are the properties' to say.
        model: overviewed ? null : _modelOf(item),
        pr: pull == null || overviewed
            ? null
            : 'PR #${pull.number}${pull.draft ? ' draft' : ''}',
        // The PR is a link (D11): the host's forge action when it supplies
        // one, else the Changes tab, which holds the pull request's card.
        onOpenPr: pull == null ? null : _openPr(context, pull),
        spend: overviewed ? null : spend,
      ),
    );
  }

  /// What tapping the meta line's PR opens (D11): the host's forge action
  /// when it supplies one, else the Changes tab, which holds the pull
  /// request's card.
  VoidCallback _openPr(BuildContext context, PullView pull) {
    final actions = widget.pullActionsFor?.call(context, pull);
    final onForge = actions?.openOnForge;
    return onForge ?? () => _selectTab(2);
  }

  /// Why a stopped or failed item with a cause stopped (D12), or null for a
  /// running item, a done one and a question, whose ask card is its question.
  AskReason? _reasonOf(WorkItemView item) {
    if (item.decisionKind == 'question') return null;
    final stopped =
        item.status == ThreadStatus.failed ||
        item.state == 'stopped' ||
        item.state == 'stopping';
    // A delivery choice is a completion ask, not a stop with a cause: its card
    // shows the bridge's sentence itself (D12).
    final caused =
        item.decisionKind.isNotEmpty &&
        item.decisionKind != 'delivery_decision';
    if (!stopped && !caused) return null;
    final copy = stopCopyOf(item.decisionKind, '');
    final sentence = item.decisionReason.isNotEmpty
        ? item.decisionReason
        : copy.explanation.isNotEmpty
        ? copy.explanation
        : copy.title;
    // The tone belongs to the item's own status (§9.2): a stopped item that
    // needs a person takes `attention`, and a failed one takes `failing`, so
    // the block matches the chip above it.
    return AskReason(
      status: _phone ? _rowStatus(item) : _headerStatus(item),
      heading: 'Why it stopped',
      sentence: sentence,
      generic: stopCopyOf('', '').title,
    );
  }

  /// The Why block, for an item that stopped with nobody's decision pending:
  /// one that waits on a person has the same words in its decision's box.
  Widget? _why(BuildContext context, WorkItemView item) {
    final reason = _reasonOf(item);
    if (reason == null) return null;
    return WhyBlock(
      status: reason.status,
      heading: reason.heading,
      sentence: reason.sentence,
    );
  }

  /// The item's rounds (design D7): the line summing what the rounds were
  /// spent on — "Repair 2 of 5 · 3 merges · 1 question" — and one row per
  /// round naming its causes, oldest first.
  List<Widget> _rounds(BuildContext context, WorkItemView item) {
    final e = Ember.of(context);
    final line = item.roundLine;
    return [
      Label(roundsLabel, count: item.roundCount),
      if (line != null) ...[
        const SizedBox(height: Space.s4),
        Text(line, style: e.small.tint(e.muted)),
      ],
      if (item.rounds.isNotEmpty) ...[
        const SizedBox(height: Space.s4),
        Rows([
          for (final round in item.rounds)
            RowItem(
              name: roundNumberWords(round.number),
              description: round.causesWords,
            ),
        ]),
      ],
    ];
  }

  /// The item's measured cost and time, by phase and journal fact (§7 states,
  /// partial gaps named in words): an estimate, never a billed total, and an
  /// unpriced model reads "Unpriced" rather than free.
  Widget _usageSection(BuildContext context, FactoryUsageView usage) {
    final e = Ember.of(context);
    void retry() => unawaited(widget.onRetryUsage?.call());
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Cost and time'),
        const SizedBox(height: Space.s4),
        Text(
          'micro-USD estimates over priced rows; not billed spend',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        switch (usage.kind) {
          FactoryUsageKind.loading => const StateMessage.loading(lines: 2),
          FactoryUsageKind.unavailable => StateMessage.unreadable(
            what: 'Usage',
            reason: usage.reason ?? 'This bridge does not report item usage.',
          ),
          FactoryUsageKind.error =>
            widget.onRetryUsage == null
                ? StateMessage.unreadable(
                    what: 'Usage',
                    reason: usage.failure ?? 'The usage read failed.',
                  )
                : StateMessage.error(
                    message: usage.failure ?? 'The usage read failed.',
                    retry: StateAction('Try again', onTap: retry),
                  ),
          FactoryUsageKind.empty => StateMessage.empty(
            message: 'No usage has been recorded for this item yet.',
            action: widget.onRetryUsage == null
                ? null
                : StateAction('Read the usage again', onTap: retry),
          ),
          FactoryUsageKind.stale || FactoryUsageKind.ready => Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (usage.kind == FactoryUsageKind.stale) ...[
                StateMessage.stale(age: usage.staleAge ?? 'unknown'),
                const SizedBox(height: Space.s8),
              ],
              Rows([
                RowItem(
                  name: 'Total',
                  description: usage.totalDescription,
                  value: usage.totalValue,
                ),
                for (final row in usage.rows)
                  RowItem(
                    name: row.name,
                    description: row.description,
                    value: row.value,
                  ),
              ]),
              if (usage.notes.isNotEmpty) ...[
                const SizedBox(height: Space.s8),
                const Pill('Partial data'),
                const SizedBox(height: Space.s4),
                for (final note in usage.notes) ...[
                  Text(note, style: e.small.tint(e.muted)),
                  const SizedBox(height: Space.s4),
                ],
              ],
            ],
          ),
        },
      ],
    );
  }

  /// Opens the whole history: the list the page used to end with.
  Future<void> _showAllActivity() => Sheet.show<void>(
    context,
    activitySheetFor(entries: widget.item.activity, now: _now),
  );

  /// The item's priority (factory queue priority D8): its own and effective
  /// tier in the shared picker, a read-only fact when the item is terminal,
  /// and — when a dependent's need raised the tier — a link to the donor.
  List<Widget> _priority(BuildContext context, WorkItemView item) {
    final info = item.priority;
    final canSet = item.canSetPriority && widget.onSetPriority != null;
    return [
      // In the 250-wide column the picker draws the tier's word alone, and the
      // line beneath names the donor: `· inherited` clipped the value mid-word
      // (D11's property column).
      PriorityPickerMenu(
        info: info,
        onSelect: canSet ? widget.onSetPriority : null,
        compact: true,
        orderOf: widget.orderOf,
        onOrder: widget.onOrder,
      ),
      if (info.inherited) ...[
        const SizedBox(height: Space.s6),
        PriorityInheritedLine(
          info: info,
          onOpenDonor: widget.onOpenItem == null
              ? null
              : (id) => widget.onOpenItem!(id),
        ),
      ],
    ];
  }

  Widget _tabContent(BuildContext context) => switch (_tab) {
    1 => _transcript(context),
    2 => _changes(context),
    3 => ChecksTab(item: widget.item, onAddToBacklog: widget.onAddToBacklog),
    _ => PlanTab(
      item: widget.item,
      onProposeChange: _refused ? null : widget.onProposeChange,
      onOpenItem: widget.onOpenItem,
      onRefreshSources: _refused ? null : widget.onRefreshSources,
    ),
  };

  /// The newest worker's transcript (D11): the Floor's parked-worker widget
  /// when the host can read one, or a state message when there is no worker.
  Widget _transcript(BuildContext context) {
    final workers = widget.item.workers;
    if (workers.isEmpty) {
      return const StateMessage.empty(message: 'No transcript yet');
    }
    final worker = workers.last;
    final build = widget.parkedTranscriptFor;
    if (build == null) {
      return const StateMessage.unreadable(
        what: 'The transcript',
        reason: 'This Studio cannot read a parked worker’s transcript.',
      );
    }
    final factory = widget.factory;
    // A transcript scrolls itself, so inside the page it needs a height.
    return SizedBox(
      height: math.max(
        Layout.inspector,
        MediaQuery.sizeOf(context).height * 2 / 3,
      ),
      child: FollowedWorker(
        key: ValueKey('worker-transcript:${worker.agentID}'),
        create: () => WorkerFollower(
          host: widget.item.host,
          id: worker.agentID,
          factory: factory,
          density: widget.density,
          store: build(widget.item.host, worker.agentID),
        ),
        builder: (context, follower) {
          final store = follower.store;
          final record = follower.record;
          final view = follower.view;
          final live = widget.liveTranscriptFor;
          final placed = (record?.item.placement?.name ?? '').trim();
          return ParkedTranscriptBody(
            store: store,
            view: view,
            density: widget.density,
            now: _now,
            host: placed.isEmpty ? widget.item.host : placed,
            what: 'The worker’s transcript',
            stateWord: storedStateWord(record),
            factory: factory,
            onOpenChanges: (_, _) => _selectTab(2),
            live: () => live != null && record != null
                ? live(
                    workerThreadOf(widget.item.host, record, _now),
                    workerWaitingWords(record),
                  )
                : Center(
                    child: StateMessage.empty(
                      message: 'The worker is running live.',
                      action: widget.onOpenWorker == null
                          ? null
                          : StateAction(
                              'Open worker',
                              onTap: () => widget.onOpenWorker!(worker),
                            ),
                    ),
                  ),
          );
        },
      ),
    );
  }

  /// The pull request cards' buttons, less the ones a hold refuses.
  PrActions Function(BuildContext, PullView)? get _pullActions {
    final build = widget.pullActionsFor;
    final refused = widget.item.itemHold?.refusal;
    if (build == null || refused == null) return build;
    return (context, pull) => PrActions(
      mergeNote: refused,
      openOnForge: build(context, pull).openOnForge,
    );
  }

  /// Today's Changes tab, then the pull request cards under a label (D11).
  Widget _changes(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      widget.changes ??
          const StateMessage.planned(
            name: 'The change',
            note: 'This Studio does not read a work item’s branch yet.',
          ),
      const SizedBox(height: Space.s16),
      // A pull request list carries its own label with its count; the empty
      // one is still under a label (D11).
      if (widget.pulls.isEmpty) ...[
        const Label('Pull requests'),
        const SizedBox(height: Space.s8),
      ],
      PullsTab(
        pulls: widget.pulls,
        now: _now,
        item: widget.item,
        actionsFor: _pullActions,
        onOpenItem: widget.onOpenItem,
      ),
      _picturesSection(context),
    ],
  );

  /// The item's Pictures part (pictures P5): the approved pictures, then the
  /// ready state at 390 and 1440 for each screen in the theme in force, and
  /// the rest behind *Show every state*. An item with none, or an older
  /// daemon, draws nothing at all.
  Widget _picturesSection(BuildContext context) {
    final model = widget.pictures;
    if (model == null) return const SizedBox.shrink();
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) => _picturesBody(context, model),
    );
  }

  Widget _picturesBody(BuildContext context, ItemPicturesModel model) {
    switch (model.kind) {
      case ItemPicturesKind.none:
        // An item with no pictures still says what the look found when the
        // worker made none (own screens V6); without a look it draws nothing.
        if (model.screensLine == null) return const SizedBox.shrink();
        break;
      case ItemPicturesKind.loading:
        return const Padding(
          padding: EdgeInsets.only(top: Space.s16),
          child: StateMessage.loading(lines: 3),
        );
      case ItemPicturesKind.error:
        return Padding(
          padding: const EdgeInsets.only(top: Space.s16),
          child: StateMessage.error(
            message: model.failure ?? 'The pictures could not be read.',
            retry: StateAction(
              'Try again',
              onTap: () => unawaited(model.read()),
            ),
          ),
        );
      case ItemPicturesKind.ready:
        break;
    }
    if (model.approved.isEmpty &&
        model.shots.isEmpty &&
        model.screensLine == null) {
      return const SizedBox.shrink();
    }
    final e = Ember.of(context);
    final theme = e.isDark ? 'dark' : 'light';
    final shots = model.shots;
    // A picture with a confirmed fault comes first, then the ready state at
    // 390 and 1440 in the theme in force.
    final faulted = [
      for (final shot in shots)
        if (model.faultOf(shot) != null) shot,
    ];
    final rest = [
      for (final shot in shots)
        if (model.faultOf(shot) == null) shot,
    ];
    final ready = [
      for (final shot in rest)
        if (shot.caseName == 'ready' &&
            (shot.width == 390 || shot.width == 1440) &&
            shot.theme == theme)
          shot,
    ];
    final shown = _showAllPictures
        ? [...faulted, ...rest]
        : [...faulted, ...ready];
    final hidden = shots.length - shown.length;
    final line = model.screensLine;
    return Padding(
      padding: const EdgeInsets.only(top: Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Label('Pictures'),
          const SizedBox(height: Space.s8),
          if (line != null) ...[
            Text(line, style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
          ],
          for (final picture in model.approved)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s12),
              child: PicturePair(
                after: _pictureTile(
                  model,
                  picture.sha256,
                  picture.about.isEmpty ? picture.name : picture.about,
                ),
                semanticLabel: '${picture.name}, approved picture',
              ),
            ),
          for (final shot in shown) ...[
            Padding(
              padding: EdgeInsets.only(
                bottom: model.faultOf(shot) == null ? Space.s12 : Space.s4,
              ),
              child: PicturePair(
                before: shot.before.isEmpty
                    ? null
                    : _pictureTile(model, shot.before, 'Before'),
                after: _pictureTile(model, shot.after, 'After'),
                semanticLabel:
                    '${shot.screen}, ${shot.caseName}, ${shot.width}, ${shot.theme}',
              ),
            ),
            if (model.faultOf(shot) case final fault?)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s12),
                child: Text(
                  fault.sure.isEmpty
                      ? fault.problem
                      : '${fault.problem} (${fault.sure})',
                  style: e.small.tint(e.warn),
                ),
              ),
          ],
          if (!_showAllPictures && hidden > 0)
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Show every state',
                onTap: () => setState(() => _showAllPictures = true),
              ),
            ),
        ],
      ),
    );
  }

  /// One picture side from the model's own state: the bytes, the failure with
  /// a retry, or loading.
  PictureTile _pictureTile(
    ItemPicturesModel model,
    String sha,
    String caption,
  ) {
    if (sha.isEmpty) return PictureTile(caption: caption, missing: true);
    final bytes = model.bytesOf(sha);
    if (bytes != null) return PictureTile(caption: caption, bytes: bytes);
    final failure = model.failureOf(sha);
    if (failure != null) {
      return PictureTile(
        caption: caption,
        failure: failure,
        onRetry: () => unawaited(model.retry(sha)),
      );
    }
    return PictureTile(
      caption: caption,
      loading: !model.isMissing(sha),
      missing: model.isMissing(sha),
    );
  }

  /// The status the header's chip and strip say: the item's own, except that
  /// a plan change waiting for the person is the item needing them whatever
  /// its worker is doing.
  Status _headerStatus(WorkItemView item) => item.stoppedByCause
      ? Status.failed
      : item.planChange?.awaitingPerson == true &&
            _status(item) == Status.running
      ? Status.needsYou
      : _status(item);

  /// The item's state as its row in Now and Work draws it: stopped, ready, or
  /// else what the page's header says.
  Status _rowStatus(WorkItemView item) =>
      item.listedReady ? Status.ready : _headerStatus(item);

  /// The item's status in the kit's vocabulary.
  static Status _status(WorkItemView item) => switch (item.status) {
    ThreadStatus.needsYou => Status.needsYou,
    ThreadStatus.running => Status.running,
    ThreadStatus.ready => Status.ready,
    ThreadStatus.failed => Status.failed,
    ThreadStatus.idle => Status.idle,
  };

  /// Stops the work after confirming it: the run ends, and what it produced
  /// stays. It is destructive, so the sheet names what is lost — the same
  /// sheet the Floor's item view puts in front of the same control.
  Future<void> _confirmStop(BuildContext context) async {
    if (!await confirmStopWork(context)) return;
    await widget.onStop?.call();
  }

  /// Discards a draft after confirming it, together with the drafts that need
  /// it (factory-authoring 1 §4.3).
  ///
  /// The set is this item plus every dependent that is itself a draft, so a
  /// chain goes in one all-or-nothing request (spec 1 D3). A dependent that is
  /// not a draft cannot travel with it: the sheet names it, and the primary is
  /// disabled with that reason, because an item left pointing at a discarded
  /// draft fails the moment it is approved (D2).
  Future<void> _confirmDiscard(BuildContext context) async {
    final ids = discardIdsOf(widget.item.id, widget.dependents);
    final reason = await Sheet.show<String>(
      context,
      discardSheetFor(itemID: widget.item.id, dependents: widget.dependents),
    );
    // null is the sheet being closed; '' is a discard with no note, which is
    // allowed because the reason is optional.
    if (reason == null) return;
    await widget.onDiscard?.call(ids, reason);
  }

  /// The line a discarded item's page leads with (factory-authoring 1 D4). The
  /// person's note is drawn under it rather than as a second line of the same
  /// notice, which the kit keeps behind a toggle.
  static String _discardedLine(FactoryDiscard discard) {
    final at = discard.at;
    final when = at == null ? '' : ' on ${exactTimeLabel(at)}';
    return 'Discarded$when by ${discard.who}';
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the factory again',
      onTap: widget.onRetry ?? () {},
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message: 'No work item here: it may have been closed elsewhere.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: 'The work item could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: widget.item.host,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.item.host,
        lastSeen: relativeAge(widget.item.lastActive, _now),
        action: retry,
      ),
      StateKind.stale => StateMessage.stale(
        age: relativeAge(widget.item.lastActive, _now),
      ),
      StateKind.planned => StateMessage.planned(
        name: 'Work item',
        note: 'Not built yet',
      ),
    };
  }
}
