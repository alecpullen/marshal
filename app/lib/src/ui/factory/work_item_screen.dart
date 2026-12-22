import 'dart:async';

import '../../model/age.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_usage_model.dart';
import '../../model/inbox_model.dart' as model;
import '../../model/merge_target.dart' show noMergeTargetNote;
import '../../model/model_choices.dart';
import '../../model/nav_model.dart' show projectName;
import '../../model/parked_transcript_store.dart';
import '../../model/plan_progress.dart' show PlanTaskState;
import '../../model/pulls_model.dart';
import '../../model/thread_ref.dart';
import '../../model/thread_view_state.dart' show Density;
import '../../model/work_item_model.dart';
import '../floor/parked_transcript_body.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import 'activity_block.dart';
import 'agents_tab.dart';
import 'convergence_card.dart';
import 'merge_run_sheet.dart';
import 'item_asks.dart';
import 'checks_tab.dart';
import 'plan_change_card.dart';
import 'plan_tab.dart';
import 'priority_control.dart';
import 'reason_sheet.dart';
import 'recovery_form.dart';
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
    required this.item,
    this.state,
    this.now,
    this.pulls = const [],
    this.changes,
    this.center,
    this.onBack,
    this.onRetry,
    this.conflict,
    this.outcome,
    this.onApprove,
    this.onAnswer,
    this.onRetryWork,
    this.onReconcile,
    this.models = const [],
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onStop,
    this.onDiscard,
    this.dependents = const [],
    this.onDropNeed,
    this.onSetPriority,
    this.onOpenItem,
    this.onOpenWorker,
    this.onProposeChange,
    this.onRefreshSources,
    this.onSetEdges,
    this.onOpenAudit,
    this.onAddToBacklog,
    this.pullActionsFor,
    this.onAccept,
    this.onAdoptHead,
    this.onSoftStart,
    this.onStopWorker,
    this.onDeliveryChoice,
    this.workerAsks = const [],
    this.onAnswerWorkerAsk,
    this.usage,
    this.onRetryUsage,
    this.onAuthorizePlanChange,
    this.onRejectPlanChange,
    this.onWithdrawPlanChange,
    this.onReproposePlanChange,
    this.parkedTranscriptFor,
    this.density = Density.comfortable,
  });

  final WorkItemView item;

  /// Reads the newest worker's stored transcript, the way the Floor reads a
  /// parked worker's (D11). Null leaves the transcript tab saying this
  /// Studio cannot read one rather than drawing an empty one.
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;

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
  final Future<void> Function()? onApprove;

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

  /// Stops the work, after the confirmation the header's menu opens.
  final Future<void> Function()? onStop;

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

  /// Answers a worker's request, the way the inbox answers one. Null leaves the
  /// card drawn without a control that would do nothing.
  final AnswerAsk? onAnswerWorkerAsk;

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

  @override
  State<WorkItemScreen> createState() => _WorkItemScreenState();
}

class _WorkItemScreenState extends State<WorkItemScreen> {
  int _tab = 0;

  /// What the person has typed on an ask and what is in flight. It lives here
  /// rather than in the cards so a poll, or a worker drill-in that swaps the
  /// body out and back, does not lose it.
  final _askDraft = WorkItemAskDraft();

  /// The card's state, so the header runs the same decision the card offers.
  final _asks = GlobalKey<ItemAsksState>();

  /// The reason the person typed when accepting the open findings, kept after
  /// a refusal so deciding again costs no retyping.
  String _acceptReason = '';

  @override
  void initState() {
    super.initState();
    // The version this screen opened on is already answered: settling it first
    // keeps the first rebuild from clearing a command that is in flight.
    _askDraft.settle(widget.item.version);
    // A typed answer enables the header's decision as well as the card's, and a
    // command in flight disables the header's action at once.
    _askDraft.answer.addListener(_typed);
    _askDraft.addListener(_typed);
  }

  void _typed() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    _askDraft.answer.removeListener(_typed);
    _askDraft.removeListener(_typed);
    _askDraft.dispose();
    super.dispose();
  }

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final state = widget.state;
    final center = widget.center;
    if (center != null) {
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
                Tabs(
                  tabs: _tabItems(item),
                  index: _tab,
                  onChanged: (index) => setState(() => _tab = index),
                ),
                const SizedBox(height: Space.s12),
                if (_tab == 0)
                  _overview(context, item, const [])
                else
                  _tabContent(context),
              ],
            ),
          ),
        ),
      );
    }
    return _page(
      context,
      item,
      state,
      main: [
        // The Why region leads when the item waits on a person, has stopped
        // or has failed (D12).
        if (_why(context, item) case final why?) ...[
          why,
          const SizedBox(height: Space.s16),
        ],
        // One stop is freezing this many queued items (blast radius design
        // D2): the card says so concisely beside the stage.
        if (item.blockingQueuedLabel.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(
            item.blockingQueuedLabel,
            style: Ember.of(context).small.tint(Ember.of(context).warn),
          ),
        ],
        if (widget.onSoftStart != null && item.canSoftStart) ...[
          const SizedBox(height: Space.s8),
          Text(
            softStartNote,
            style: Ember.of(context).small.tint(Ember.of(context).muted),
          ),
        ],
        if (widget.workerAsks.isNotEmpty) ...[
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
        if (item.planChange case final change?) ...[
          const SizedBox(height: Space.s16),
          PlanChangeCard(
            change: change,
            now: _now,
            itemStopped: item.asks.isNotEmpty || item.decisionKind.isNotEmpty,
            onAuthorize: widget.onAuthorizePlanChange,
            onReject: widget.onRejectPlanChange,
            onWithdraw: widget.onWithdrawPlanChange,
            onRepropose: widget.onReproposePlanChange,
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
        if (item.asks.isNotEmpty ||
            item.completionReceipt != null ||
            (widget.conflict?.isNotEmpty ?? false) ||
            (widget.outcome?.isNotEmpty ?? false)) ...[
          const SizedBox(height: Space.s16),
          ItemAsks(
            key: _asks,
            item: item,
            now: _now,
            draft: _askDraft,
            conflict: widget.conflict,
            outcome: widget.outcome,
            onApprove: widget.onApprove,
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
            liftedAskID: item.asks.isEmpty ? null : item.asks.first.id,
            liftedLabels: [
              for (final action in _headerActions(item).take(2)) action.label,
            ],
            // Stopping from an ask takes the same confirmation the header's
            // menu does: it is destructive either way (§9).
            onStop: widget.onStop == null ? null : () => _confirmStop(context),
          ),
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
              RowItem(name: step, description: ''),
          ]),
        ],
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
    );
  }

  /// One list of tabs: Overview first, then the inspector views (D11).
  int? _changesCount() => widget.pulls.isEmpty ? null : widget.pulls.length;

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
              Tabs(
                tabs: _tabItems(item),
                index: _tab,
                onChanged: (index) => setState(() => _tab = index),
              ),
              const SizedBox(height: Space.s12),
              _tab == 0 ? _overview(context, item, main) : _tabContent(context),
            ],
          ),
        ),
      ),
    );
  }

  Widget _overview(
    BuildContext context,
    WorkItemView item,
    List<Widget> main,
  ) => LayoutBuilder(
    builder: (context, box) {
      final properties = _properties(context, item);
      final column = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: main,
      );
      if (box.maxWidth < Layout.medium) {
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

  /// The model the item's turn runs on, from its Now block's Route row.
  String? _modelOf(WorkItemView item) {
    for (final row in item.now) {
      if (row.name != 'Route') continue;
      final model = row.description.split(' · ').first.trim();
      if (model.isNotEmpty) return model;
    }
    return null;
  }

  Widget _properties(BuildContext context, WorkItemView item) {
    final passed = item.checks
        .where((check) => check.state == WorkItemCheckState.passed)
        .length;
    final failed = item.checks
        .where((check) => check.state == WorkItemCheckState.failed)
        .length;
    final startedAt = item.createdAt;
    final who = item.activity.isEmpty
        ? 'you'
        : (item.activity.first.who == 'You' ? 'you' : item.activity.first.who);
    final usage = widget.usage;
    final hasUsage =
        usage != null &&
        (usage.kind == FactoryUsageKind.ready ||
            usage.kind == FactoryUsageKind.stale);
    return WorkItemProperties(
      properties: [
        Property('Rounds', '${item.roundCount} of ${_allowanceOf(item)} used'),
        Property('Branch', item.branch, mono: true),
        if (item.checks.isNotEmpty)
          Property(
            'Checks',
            '$passed of ${item.checks.length} passed',
            tone: failed > 0 ? Status.failed : Status.ready,
          ),
        if (startedAt != null)
          Property('Started', '${relativeAge(startedAt, _now)} ago by $who'),
        if (hasUsage) Property('Spend', usage.totalValue),
        // A ready item's one-fact Now row is gone (D13): how many steps are
        // left for a person lives in the property column.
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
      // A discarded item's page shows the reason once, under its notice, so
      // the property column leaves the history out (factory-authoring 1 D4).
      activity: item.state == 'discarded'
          ? const []
          : item.activity.reversed.take(latestActivityCount).toList(),
      onAllActivity: () => unawaited(_showAllActivity()),
      now: _now,
      priority: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: _priority(context, item),
      ),
      spend: usage == null ? null : _usageSection(context, usage),
    );
  }

  /// The item's decision actions the page's header offers (D11): the first two
  /// of the first ask's actions, with an acceptance led first for a stop on
  /// known findings (design C5).
  List<model.AskAction> _headerActions(WorkItemView item) {
    final asks = item.asks;
    if (asks.isEmpty) return const [];
    final first = asks.first;
    final convergence = item.convergence;
    final accept =
        convergence != null &&
        first.kind == model.AskKind.recovery &&
        widget.onAccept != null &&
        !first.actions.any((action) => action.label == acceptLabel);
    return <model.AskAction>[
      if (accept) model.AskAction(acceptLabel, primary: convergence.canAccept),
      ...first.actions,
    ];
  }

  Widget _header(
    BuildContext context,
    WorkItemView item, {
    bool discarded = false,
  }) {
    final status = _status(item);
    final stage = item.stageWords;
    final asks = item.asks;
    final first = asks.isEmpty ? null : asks.first;
    final actions = _headerActions(item);
    AskAction? lifted(model.AskAction? action, {required bool primary}) {
      if (action == null) return null;
      final asks = _asks.currentState;
      final built = asks != null && identical(asks.widget.item, item)
          ? asks.builtAction(context, first!, action)
          : null;
      if (built != null) {
        return AskAction(
          built.label,
          primary: primary && built.primary,
          note: built.note,
          onTap: built.onTap,
        );
      }
      final decision = _decide(context, first!, action);
      return AskAction(
        action.label,
        primary: primary && action.primary,
        note: decision.note ?? action.note,
        onTap: decision.onTap,
      );
    }

    final more = <MenuChoice>[
      if (widget.onSoftStart != null && item.canSoftStart)
        MenuChoice(
          softStartLabel,
          softStartNote,
          onSelect: () => unawaited(widget.onSoftStart!()),
        ),
      if (widget.onSetEdges != null)
        MenuChoice(
          'Set needs',
          'What this order needs, and what it may not run alongside',
          onSelect: widget.onSetEdges!,
        ),
      if (widget.onOpenAudit != null)
        MenuChoice(
          'Changes to this item',
          'What changed about it, read from the log',
          onSelect: widget.onOpenAudit!,
        ),
      if (widget.onStop != null)
        MenuChoice(
          'Stop the work',
          'It keeps what it produced',
          onSelect: () => _confirmStop(context),
        ),
      if (widget.onDiscard != null && item.state == 'draft')
        MenuChoice(
          discardDraftLabel,
          discardDraftTip,
          onSelect: () => _confirmDiscard(context),
        ),
    ];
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
      id: item.id,
      title: item.title,
      status: status,
      chip: discarded
          ? 'Discarded'
          : item.endWord ??
                switch (status) {
                  Status.failed => 'Stopped',
                  Status.needsYou => 'Needs you',
                  Status.running => 'Running',
                  Status.ready => 'Ready',
                  Status.idle => 'Queued',
                },
      primary: discarded
          ? null
          : lifted(actions.isEmpty ? null : actions.first, primary: true),
      secondary: discarded
          ? null
          : lifted(actions.length > 1 ? actions[1] : null, primary: false),
      more: discarded ? const [] : more,
      meta: WorkItemMeta(
        stage: StageMarker(
          stages: 5,
          current: item.stage.index,
          status: status,
          tooltip: stage,
        ),
        stageWords: stage,
        host: item.host.isEmpty ? null : item.host,
        model: _modelOf(item),
        pr: pull == null
            ? null
            : 'PR #${pull.number}${pull.draft ? ' draft' : ''}',
        // The PR is a link (D11): the host's forge action when it supplies
        // one, else the Changes tab, which holds the pull request's card.
        onOpenPr: pull == null ? null : _openPr(context, pull),
        spend: spend,
      ),
    );
  }

  /// What tapping the meta line's PR opens (D11): the host's forge action
  /// when it supplies one, else the Changes tab, which holds the pull
  /// request's card.
  VoidCallback _openPr(BuildContext context, PullView pull) {
    final actions = widget.pullActionsFor?.call(context, pull);
    final onForge = actions?.openOnForge;
    return onForge ?? () => setState(() => _tab = 2);
  }

  /// What one ask action does from the header when the card is not yet
  /// mounted: the same decision the card makes, or the reason it is drawn
  /// disabled.
  ({VoidCallback? onTap, String? note}) _decide(
    BuildContext context,
    model.Ask ask,
    model.AskAction action,
  ) {
    final item = widget.item;
    final pending = _askDraft.isPending(ask.id);
    final merging =
        ask.kind == model.AskKind.completion && item.activeMerge != null;
    ({VoidCallback? onTap, String? note}) noTap(String? note) =>
        (onTap: null, note: note);
    if (merging) return noTap(mergeActiveNote);
    switch (ask.kind) {
      case model.AskKind.approvalDraft:
        if (action.label.toLowerCase().startsWith('approve')) {
          return widget.onApprove == null
              ? noTap(null)
              : (onTap: () => unawaited(widget.onApprove!()), note: null);
        }
        return (onTap: widget.onProposeChange, note: null);
      case model.AskKind.decision:
        if (action.kind == model.AskActionKind.option) {
          final index = ask.actions.indexWhere((a) => identical(a, action));
          final choices = item.questionChoices;
          if (index < 0 || index >= choices.length) return noTap(null);
          final choice = choices[index];
          return widget.onAnswer == null
              ? noTap(null)
              : (onTap: () => unawaited(widget.onAnswer!(choice)), note: null);
        }
        if (_askDraft.answer.text.trim().isEmpty) {
          return noTap('Type your answer first');
        }
        return pending || widget.onAnswer == null
            ? noTap(null)
            : (
                onTap: () {
                  final answer = _askDraft.answer.text.trim();
                  if (answer.isEmpty) return;
                  unawaited(widget.onAnswer!(answer));
                },
                note: null,
              );
      case model.AskKind.completion:
        if (action.label == acceptLabel && item.convergence != null) {
          final blocker = item.convergence?.acceptBlocker;
          if (blocker != null) return noTap(blocker);
          return pending || widget.onAccept == null
              ? noTap(null)
              : (
                  onTap: () {
                    final state = _asks.currentState;
                    if (state != null && identical(state.widget.item, item)) {
                      state.acceptFromHeader(context, ask);
                    } else {
                      unawaited(_acceptFromHeader(context, ask));
                    }
                  },
                  note: null,
                );
        }
        if (action.kind == model.AskActionKind.open) {
          final need = item.mergeOrder.first;
          if (need == null) return noTap(null);
          return (
            onTap: widget.onOpenItem == null
                ? null
                : () => widget.onOpenItem!(need.id),
            note: null,
          );
        }
        switch (action.label) {
          case 'Complete':
            return widget.onComplete == null
                ? noTap(null)
                : (onTap: () => unawaited(widget.onComplete!()), note: null);
          case 'Merge and complete':
            if (item.merge == null) return noTap(noMergeTargetNote);
            final order = item.mergeOrder.mergeNote;
            if (order != null && order.isNotEmpty) return noTap(order);
            return widget.onMergeAndComplete == null
                ? noTap(null)
                : (
                    onTap: () => unawaited(_mergeFromHeader(context, ask)),
                    note: null,
                  );
          case 'Reopen':
            return pending || widget.onReopen == null
                ? noTap(null)
                : (onTap: () => unawaited(widget.onReopen!()), note: null);
          default:
            return noTap(null);
        }
      case model.AskKind.recovery:
        if (action.label == acceptLabel && item.convergence != null) {
          final blocker = item.convergence?.acceptBlocker;
          if (blocker != null) return noTap(blocker);
          return pending || widget.onAccept == null
              ? noTap(null)
              : (
                  onTap: () {
                    final state = _asks.currentState;
                    if (state != null && identical(state.widget.item, item)) {
                      state.acceptFromHeader(context, ask);
                    } else {
                      unawaited(_acceptFromHeader(context, ask));
                    }
                  },
                  note: null,
                );
        }
        switch (action.label) {
          case retryLabel:
          case keepWaitingLabel:
            return pending || widget.onRetryWork == null
                ? noTap(null)
                : (
                    onTap: () {
                      // The card owns the refusal it shows: a header action
                      // runs through the card's state when it is mounted, so
                      // a refused retry reads beneath the card rather than
                      // being thrown at the page.
                      final state = _asks.currentState;
                      if (state != null && identical(state.widget.item, item)) {
                        state.actFromHeader(context, ask, action);
                      } else {
                        unawaited(widget.onRetryWork!(const RecoveryChoice()));
                      }
                    },
                    note: null,
                  );
          case checkAgainLabel:
          case continueLabel:
            return pending || widget.onReconcile == null
                ? noTap(null)
                : (onTap: () => unawaited(widget.onReconcile!()), note: null);
          case dropNeedLabel:
            return pending || widget.onDropNeed == null
                ? noTap(null)
                : (
                    onTap: () =>
                        unawaited(widget.onDropNeed!(item.decisionNeedID)),
                    note: null,
                  );
          case stopLabel:
            return widget.onStop == null
                ? noTap(null)
                : (onTap: () => _confirmStop(context), note: null);
          case workerStoppedLabel:
            return pending || widget.onReconcile == null
                ? noTap(null)
                : (
                    onTap: () => unawaited(widget.onReconcile!(stopped: true)),
                    note: null,
                  );
          case stopWorkerLabel:
            return pending || widget.onStopWorker == null
                ? noTap(null)
                : (onTap: () => unawaited(widget.onStopWorker!()), note: null);
          case finishHereLabel:
          case newPullRequestLabel:
          case handOverLabel:
            final choice = deliveryChoiceOf(action.label);
            return pending || widget.onDeliveryChoice == null || choice == null
                ? noTap(null)
                : (
                    onTap: () =>
                        unawaited(widget.onDeliveryChoice!(choice, '')),
                    note: null,
                  );
          default:
            return noTap(null);
        }
      default:
        return noTap(null);
    }
  }

  /// Merges and completes from the header when the card is not mounted,
  /// asking what happens to an active run first.
  Future<void> _mergeFromHeader(BuildContext context, model.Ask ask) async {
    final merge = widget.onMergeAndComplete;
    final target = widget.item.merge;
    if (merge == null || target == null) return;
    if (_askDraft.isPending(ask.id)) return;
    var choice = '';
    if (widget.item.runActive) {
      final stop = await Sheet.show<bool>(
        context,
        mergeRunSheet(
          number: target.number,
          base: target.baseRef,
          onStop: () => Navigator.maybePop(context, true),
          onKeepGoing: () => Navigator.maybePop(context, false),
        ),
      );
      if (!mounted || stop == null) return;
      choice = mergeRunChoiceOf(stop);
    }
    _askDraft.begin(ask.id);
    try {
      await merge(choice);
    } catch (_) {
      // The card keeps the bridge's words; from here the action stays open.
    } finally {
      _askDraft.end(ask.id);
    }
  }

  /// Accepts the open findings from the header when the card is not mounted.
  Future<void> _acceptFromHeader(BuildContext context, model.Ask ask) async {
    final convergence = widget.item.convergence;
    final accept = widget.onAccept;
    if (convergence == null || accept == null) return;
    if (_askDraft.isPending(ask.id)) return;
    final reason = await Sheet.show<String>(
      context,
      Sheet(
        title: acceptSheetTitle,
        child: AcceptSheet(
          findings: convergence.findings.length,
          reason: _acceptReason,
        ),
      ),
    );
    if (reason == null || !mounted) return;
    _acceptReason = reason;
    _askDraft.begin(ask.id);
    try {
      await accept(reason);
    } catch (_) {
      // The card shows the bridge's refusal in its own words.
    } finally {
      _askDraft.end(ask.id);
    }
  }

  /// The Why block a stopped or failed item with a cause leads with (D12),
  /// or null for a running item, a done one and a question, whose ask card is
  /// its question.
  Widget? _why(BuildContext context, WorkItemView item) {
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
    return WhyBlock(
      status: _status(item),
      heading: 'Why it stopped',
      sentence: sentence,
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

  /// The item's history (factory-legibility D6): with [latest] the newest few
  /// entries, newest first, and the whole list behind [showAllActivityLabel]
  /// when there are more; without it, every entry, which is what the sheet
  /// shows.
  ///
  /// It is [ActivityBlock], the same widget the Floor's item view draws, so the
  /// two surfaces cannot word or space a history differently.
  Widget _activity({bool latest = false}) => ActivityBlock(
    entries: widget.item.activity,
    now: _now,
    latest: latest,
    onShowAll: latest ? () => unawaited(_showAllActivity()) : null,
  );

  /// Opens the whole history: the list the page used to end with.
  Future<void> _showAllActivity() =>
      Sheet.show<void>(context, Sheet(title: 'Activity', child: _activity()));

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
      onProposeChange: widget.onProposeChange,
      onOpenItem: widget.onOpenItem,
      onRefreshSources: widget.onRefreshSources,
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
    return _WorkerTranscript(
      key: ValueKey('worker-transcript:${worker.agentID}:${worker.sessionID}'),
      build: () => build(widget.item.host, worker.agentID),
      density: widget.density,
      now: _now,
      host: widget.item.host,
      live: () => StateMessage.empty(
        message: 'The worker is running live.',
        action: widget.onOpenWorker == null
            ? null
            : StateAction(
                'Open worker',
                onTap: () => widget.onOpenWorker!(worker),
              ),
      ),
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
        actionsFor: widget.pullActionsFor,
        onOpenItem: widget.onOpenItem,
      ),
    ],
  );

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

/// Owns the read of one worker's stored transcript for the life of the tab
/// (D11): the Floor's parked-worker widget, with its store disposed when the
/// worker changes.
class _WorkerTranscript extends StatefulWidget {
  const _WorkerTranscript({
    super.key,
    required this.build,
    required this.density,
    required this.now,
    required this.host,
    required this.live,
  });

  final ParkedTranscriptStore Function() build;
  final Density density;
  final DateTime now;
  final String host;
  final Widget Function() live;

  @override
  State<_WorkerTranscript> createState() => _WorkerTranscriptState();
}

class _WorkerTranscriptState extends State<_WorkerTranscript> {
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
    what: 'The worker’s transcript',
    live: widget.live,
  );
}
