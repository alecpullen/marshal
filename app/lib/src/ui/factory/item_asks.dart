import 'dart:async';

import '../../model/factory_store.dart';
import '../../model/item_overview_store.dart' show FactoryOverviewReview;
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/inbox_model.dart' as model;
import '../../model/merge_order.dart';
import '../../model/merge_target.dart';
import '../../model/stack_merge.dart';
import '../../model/model_choices.dart';
import '../../model/factory_hold.dart';
import '../../model/revision_model.dart' show PlanChangeView;
import '../../model/work_item_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import 'adopt_head_sheet.dart';
import 'convergence_card.dart';
import 'plan_change_card.dart';
import 'delivery_choice_sheet.dart';
import 'merge_run_sheet.dart';
import 'overview_sections.dart';
import 'stack_merge_sheet.dart';
import 'stack_progress_card.dart';
import 'reason_sheet.dart';
import 'recovery_form.dart';
import 'stop_confirm.dart';

/// A work item's asks, wired to the factory store the way the item's page wires
/// them (`WorkItemPlace`), for Now's pane and rows and for the palette (R7).
/// Both draw them from one `ItemAskController`, so a press does what the
/// page's does: the same confirmation, form and refusal.
ItemAsks nowItemAsks(
  FactoryStore store,
  WorkItemView view, {
  required BuildContext context,
  required DateTime now,
  required Future<void> Function(Future<Object?> Function() action) command,
  String? error,
  String? Function(String threadID)? planChangeThreadTitle,
  void Function(String threadID)? onOpenPlanChangeThread,
  String? insideThreadID,
  VoidCallback? onReview,
}) {
  final host = view.host;
  final id = view.id;
  final change = view.planChange;
  return ItemAsks(
    item: view,
    now: now,
    conflict: error ?? store.conflictOf(host, id),
    outcome: store.outcomeOf(host, id),
    drawsPlanChange: true,
    onAuthorizePlanChange: change == null
        ? null
        : (routing, strategy) => store.authorizeRevision(
            host,
            id,
            proposalId: change.id,
            proposalVersion: change.version,
            baseRevision: change.baseRevision,
            baseHash: change.baseHash,
            candidateHash: change.candidateHash,
            routing: routing,
            strategy: strategy,
          ),
    onRejectPlanChange: change == null
        ? null
        : () => store.rejectRevision(
            host,
            id,
            proposalId: change.id,
            proposalVersion: change.version,
          ),
    onWithdrawPlanChange: change == null
        ? null
        : () => store.withdrawRevision(
            host,
            id,
            proposalId: change.id,
            proposalVersion: change.version,
          ),
    onReproposePlanChange: change == null
        ? null
        : () => store.proposeRevision(
            host,
            id,
            plan: change.proposed,
            spec: change.proposedSpec,
            baseRevision: view.revision,
            baseHash: view.baseHash,
            reason: change.reason,
          ),
    planChangeThreadTitle: planChangeThreadTitle,
    onOpenPlanChangeThread: onOpenPlanChangeThread,
    insideThreadID: insideThreadID,
    onReview: onReview,
    onAnswer: (answer) => command(
      () => store.answerDecision(
        host,
        id,
        decisionID: view.decisionID,
        answer: answer,
      ),
    ),
    onRetryWork: (choice) => command(
      () => store.retry(
        host,
        id,
        reason: choice.note,
        rounds: choice.rounds,
        merges: choice.merges,
        implementerRoute: choice.route.isEmpty ? null : choice.route,
      ),
    ),
    onReconcile: ({bool stopped = false}) => command(
      () => store.reconcile(
        host,
        id,
        stoppedWorker: stopped ? view.workerID : null,
      ),
    ),
    onComplete: () => command(() => store.complete(host, id)),
    onMergeAndComplete: (runChoice) =>
        command(() => store.mergeAndComplete(host, id, runChoice: runChoice)),
    onReopen: () => command(() => store.reopen(host, id)),
    onDropNeed: (needID) => command(() => store.dropNeed(host, id, needID)),
    // Stopping from an ask takes the same confirmation the item's page does:
    // it is destructive either way (§9).
    onStop: () async {
      if (!await confirmStopWork(context)) return;
      await command(() => store.stopItem(host, id));
    },
    // Resume and Close are the item page's own: a paused item's row and pane
    // on Work and Now do what its page does (factory pause and close D1, D3).
    onResume: () => command(() => store.resumeItem(host, id)),
    onClose: (reason, closePR) => command(
      () => store.closeItem(host, id, reason: reason, closePR: closePR),
    ),
    // A refusal of these is the card's to say, in the bridge's words and
    // with the reason the person typed kept, so it is thrown to the card.
    onAccept: (reason) => store.accept(host, id, view.decisionID, reason),
    onAdoptHead: (reason) => store.adoptHead(host, id, view.decisionID, reason),
    onStopWorker: () => store.stopWorker(host, id, view.decisionID),
    onDeliveryChoice: (choice, brief) =>
        store.deliveryChoice(host, id, view.decisionID, choice, brief: brief),
    // The completion ask offers *Merge stack* on an item built on others (M11),
    // so Now's pane and rows open the same sheet the item page does.
    stackMergeFor: (itemID) => stackMergeModelFor(
      store,
      host,
      itemID,
      runChoiceOf: (target) => askMergeRunChoice(context, target),
    ),
    // While a stack runs the progress card speaks for the completion ask, as
    // the item's page draws it (M9): Now, the Work pane, the palette and a
    // talk draw the same card here.
    stackProgress: view.stackProgress,
    onStopStack: (stackID) => command(() async {
      final client = store.clientFor(host);
      if (client == null) return null;
      await client.stopFactoryStack(stackID);
      unawaited(store.refresh(host));
      return null;
    }),
  );
}

/// Why an item stopped, as the one box that also carries its decision says it.
@immutable
class AskReason {
  const AskReason({
    required this.status,
    required this.heading,
    required this.sentence,
    this.generic = '',
  });

  /// The tone: the item's own status, so the box matches the chip above it.
  final Status status;

  /// "Why it stopped".
  final String heading;

  /// The bridge's own words for the cause.
  final String sentence;

  /// The stop's generic title, which an ask titled with it adds nothing to.
  final String generic;
}

/// What the item waits on a person for, as the cards its thread pins at the
/// top (F6 decision 5, factory decision 7).
///
/// Each of the four asks states the consequence of every choice it offers: a
/// draft says what approving authorises, a decision takes the person's answer,
/// a failure carries the retry's settings inline, and a completion says
/// whether the work is done. An action taken shows as pending until the item
/// changes, and a version conflict leaves the action available with the reason
/// beside it — the person decides again on what is there now.
///
/// What the person is writing and what is in flight live in a
/// [WorkItemAskDraft], which the item's screen owns: the card is rebuilt by
/// every poll and unmounted by a worker drill-in, and neither may lose an
/// answer half typed.
class ItemAsks extends StatefulWidget {
  const ItemAsks({
    super.key,
    required this.item,
    required this.now,
    this.draft,
    this.conflict,
    this.outcome,
    this.models = const [],
    this.onReview,
    this.overviewReview,
    this.onSetReview,
    this.reviewSending = false,
    this.onReviewSendingChanged,
    this.onAnswer,
    this.onRetryWork,
    this.onReconcile,
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onProposeChange,
    this.onDropNeed,
    this.onStop,
    this.onResume,
    this.onClose,
    this.onAccept,
    this.onAdoptHead,
    this.onStopWorker,
    this.onDeliveryChoice,
    this.onOpenItem,
    this.stackMergeFor,
    this.stackProgress,
    this.onStopStack,
    this.omitCompletionAsk = false,
    this.controller,
    this.liftHeader = false,
    this.reason,
    this.drawsPlanChange = false,
    this.onAuthorizePlanChange,
    this.onRejectPlanChange,
    this.onWithdrawPlanChange,
    this.onReproposePlanChange,
    this.planChangeThreadTitle,
    this.onOpenPlanChangeThread,
    this.insideThreadID,
    this.quietPrimary = false,
  });

  /// Whether this card draws a waiting plan change itself. The item's own page
  /// and the Floor draw it above their asks, so they leave it to the page; Now
  /// and a thread draw it here, from the same one card.
  final bool drawsPlanChange;

  /// The plan change's commands, as the item's page sends them.
  final Future<void> Function(String routing, String strategy)?
  onAuthorizePlanChange;
  final Future<void> Function()? onRejectPlanChange;
  final Future<void> Function()? onWithdrawPlanChange;
  final Future<void> Function()? onReproposePlanChange;

  /// The title of a thread that proposed a plan change, by its id, and what
  /// opens that thread. Null draws the thread's name as plain text.
  final String? Function(String threadID)? planChangeThreadTitle;
  final void Function(String threadID)? onOpenPlanChangeThread;

  /// The thread whose page this card is drawn in, so the change it proposed
  /// names it without linking to the page the person is already on.
  final String? insideThreadID;

  /// The reason the item stopped, when it also waits on a person: the card
  /// then draws as one box with it (the kit's `WhyBlock`) and not as a second
  /// box repeating it. Null draws the card alone.
  final AskReason? reason;

  /// The shared state and decisions of the asks, when the item's screen keeps
  /// them: the page's header and this card then offer one builder of each
  /// ask's actions, and a typed answer, a form, a confirmation or a refusal
  /// outlives the card being unmounted. Null leaves the card owning its own
  /// for as long as it is drawn, and every callback below is read from it.
  /// With a controller, the screen binds it and the callbacks here are unused.
  final ItemAskController? controller;

  /// Whether the page's header takes the first ask's first two actions, so
  /// the card leaves them out and each decision is offered once. A question's
  /// choices are never taken: they stay with the question.
  final bool liftHeader;

  /// Whether the page already has its main button elsewhere — a hold's
  /// *Release…* leading the page (W2) — so these asks drop the primary
  /// emphasis and keep every action offered.
  final bool quietPrimary;

  final WorkItemView item;

  /// What a relative age is measured against.
  final DateTime now;

  /// The person's unsaved work, when the item's screen keeps it. Null leaves
  /// the cards owning their own, which lasts as long as they are drawn.
  final WorkItemAskDraft? draft;

  /// The bridge's refusal of the last action, in its own words: a conflict is
  /// not an error the person made.
  final String? conflict;

  /// What a command the bridge took but that changed nothing said
  /// (factory-legibility D5), or null when the item moved. It is a fact, not
  /// an error, so it is drawn muted rather than in the error colour.
  final String? outcome;

  /// The models the host serves, for the retry's picker. Empty leaves the
  /// current model the only choice, which is what an unreadable list is worth
  /// (factory decision 7).
  final List<ModelChoice> models;

  /// Approves a draft and starts it.
  final VoidCallback? onReview;

  /// The item's Review part, shown on the draft's approval card.
  final FactoryOverviewReview? overviewReview;

  /// Chooses whether the review is skipped when everything passes.
  final Future<void> Function(bool skipIfClean)? onSetReview;

  /// Whether a change to the review choice is already being sent, and who to
  /// tell while this card's switch sends one: the page keeps one answer so the
  /// approval waits for a change sent from either switch.
  final bool reviewSending;
  final ValueChanged<bool>? onReviewSendingChanged;

  /// Answers the decision with the person's words.
  final Future<void> Function(String answer)? onAnswer;

  /// Retries the failure with the settings the person chose.
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;

  /// Reconciles an item whose outcome is not known, attesting the worker has
  /// stopped when [stopped].
  final Future<void> Function({bool stopped})? onReconcile;

  /// Says the work counts as done.
  final Future<void> Function()? onComplete;

  /// Merges the reviewed pull request and completes the item, carrying the run
  /// choice the person picked: [mergeRunStop] or [mergeRunContinue] while the
  /// run is active, and empty when nothing is in a turn to decide about.
  final Future<void> Function(String runChoice)? onMergeAndComplete;

  /// Reopens a completed item.
  final Future<void> Function()? onReopen;

  /// Starts a plan revision (F6 plan 1, task 5).
  final VoidCallback? onProposeChange;

  /// Drops one of the item's needs: how a failed need, a base the needs no
  /// longer share, or a pull request the forge cannot move is answered
  /// (factory-queue decision 3). The need is the decision's own, read from the
  /// item rather than from its prose.
  final Future<void> Function(String needID)? onDropNeed;

  /// Pauses the work, after the confirmation the screen shows.
  final Future<void> Function()? onStop;

  /// Continues a paused item (factory pause and close D1). Null on a host
  /// that cannot resume it, which draws no such action.
  final Future<void> Function()? onResume;

  /// Ends the work, with the reason the person gives and whether to close the
  /// pull request too (factory pause and close D3). Null on a host that cannot
  /// close, which draws no such action.
  final Future<void> Function(String reason, bool closePR)? onClose;

  /// Accepts the findings the item stopped on, with the reason the person
  /// gives: the answer design C5 gives a stop on known findings. It names the
  /// decision the item is blocked on itself, since that is the item's own
  /// record and not the sheet's.
  final Future<void> Function(String reason)? onAccept;

  /// Adopts the head the item's pull request stands on now, with the reason the
  /// person gives: how an ownership conflict a hand rebase left is answered
  /// (`web/bridge/factory_adopt_head.go`). It names the decision the item is
  /// blocked on itself, as the acceptance does.
  final Future<void> Function(String reason)? onAdoptHead;

  /// Stops the runtime of the item's worker and records it stopped: the answer
  /// to an unknown outcome whose attestation the bridge refuses because a
  /// runtime is still live (`web/bridge/factory_stop_worker.go`). It names the
  /// decision the item is blocked on itself, as the adoption does, and a
  /// refusal is thrown here so the card says it in the bridge's words.
  final Future<void> Function()? onStopWorker;

  /// Says what the continued run does once its delivery pull request merged,
  /// with the person's brief when the choice takes one
  /// (`web/bridge/factory_controller.go`): finish here, keep going in a new
  /// pull request, or hand over to a new item. It names the decision the item
  /// is blocked on itself, as the adoption does.
  final Future<void> Function(String choice, String brief)? onDeliveryChoice;

  /// Opens another work item, as the attention list opens one: the merge a
  /// ready item waits for is one tap away, and the card never names a need a
  /// person cannot reach (factory reliability 10). Null on a host that cannot
  /// navigate, which draws no such action.
  final void Function(String itemID)? onOpenItem;

  /// Builds the sheet's model for an item's stack: the preview, the style and
  /// the press. Null offers no stack action.
  final StackMergeModel Function(String itemID)? stackMergeFor;

  /// Where a stack merge stands, drawn above the asks on surfaces that do not
  /// draw the progress card themselves (Now, the Work pane, the palette and a
  /// talk): the item's page draws its own card and leaves this null.
  final StackProgress? stackProgress;

  /// Ends the stack for what has not been sent (M10), from the card's button.
  final Future<void> Function(String stackID)? onStopStack;

  /// Whether the completion ask is hidden because a stack merge is running
  /// and the progress card speaks for it; every other ask stays drawn.
  final bool omitCompletionAsk;

  @override
  State<ItemAsks> createState() => _ItemAsksState();
}

/// What the notice above a stop's raw reason leads with: the raw reason
/// itself sits behind its *Details* disclosure (factory decision cards R3).
const factorySaidLine = 'The factory’s own words';

/// What the attesting confirmation says is lost: the worker that is still
/// running, and the work it is doing.
const workerStoppedLoss =
    'If it is still running, its work and the next attempt will collide.';

/// What the stop-and-confirm says: what ends, what is kept, and what the
/// factory will not do. A turn that is running is never ended by it.
const stopWorkerLoss =
    'The worker’s process ends and the factory records it as stopped. Its '
    'checkout, its saved transcript and the item’s record are kept, and the work '
    'resumes from them when you retry. If the worker is in the middle of a '
    'turn nothing is stopped.';

/// What a close asks, and what it does: the item ends and cannot be reopened
/// (factory pause and close D3).
const closeWorkTitle = 'End this work?';
const closeWorkBody =
    'The item is closed and cannot be reopened. Its branch and its pull '
    'request stay.';
const closeReasonHint = 'Why this work is ending';
const closeReasonRequired = 'A close needs a reason';
const closePRLabel = 'Also close the pull request';
const closePRSelectedLabel = 'Closing the pull request too';
const closePRExplains =
    'The reason is commented on the pull request and it is closed.';

class _ItemAsksState extends State<ItemAsks> {
  ItemAskController? _own;

  ItemAskController get _controller =>
      widget.controller ?? (_own ??= ItemAskController(draft: widget.draft));

  @override
  void dispose() {
    _own?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // A controller the screen keeps is bound by the screen; the card's own is
    // bound to what this widget was given.
    if (widget.controller == null) _controller.bind(widget);
    return ListenableBuilder(
      listenable: _controller,
      builder: (context, _) => _controller.view(context),
    );
  }
}

/// What the item's asks do, and what the person has begun on them: the one
/// builder of every ask's actions, which the card draws and the page's header
/// lifts, so the two cannot differ.
///
/// It depends neither on the card being mounted nor on which item object the
/// screen holds: the screen keeps one for its life and [bind]s it to each new
/// item and set of callbacks. What the person typed, what is in flight, the
/// open forms and confirmations, and the refusals the bridge gave all live
/// here, so a tab change or a store refresh loses none of them.
class ItemAskController extends ChangeNotifier {
  ItemAskController({WorkItemAskDraft? draft, this.onNeedsCard}) {
    _adopt(draft);
  }

  /// Asks the screen to show the card, for what a header action leaves there:
  /// a confirmation to read, a form to fill or a refusal.
  VoidCallback? onNeedsCard;

  late ItemAsks _w;
  bool _bound = false;
  bool _disposed = false;
  bool get _alive => !_disposed;

  /// The person's unsaved work.
  WorkItemAskDraft get draft => _draft;

  /// Whether a screen has bound it yet.
  bool get isBound => _bound;

  /// The item the controller is bound to.
  WorkItemView get item => _w.item;

  void _set(VoidCallback change) {
    change();
    if (!_disposed) notifyListeners();
  }

  void _toCard() => onNeedsCard?.call();

  /// Binds the controller to the item and callbacks the screen now holds. It
  /// never notifies: it runs while the screen is building.
  void bind(ItemAsks config) {
    final old = _bound ? _w : null;
    _w = config;
    _bound = true;
    if (old == null) {
      _choice = RecoveryChoice(note: _initialNote);
    } else {
      if (config.draft != null && !identical(_draft, config.draft)) {
        _release();
        _adopt(config.draft);
      }
      // A new version has answered whatever was in flight, and with it any
      // refusal the card was explaining. The form follows the status too: an
      // item that moved on is drawn from its new status, not from a form the
      // person opened for the one before (factory-legibility D4).
      if (old.item.version != config.item.version) {
        _acceptError = null;
        _adoptError = null;
        _retryError = null;
        _deliveryError = null;
        _stopError = null;
        _closeError = null;
        _changing = false;
        _closing = null;
      }
    }
    _draft.settle(config.item.version);
  }

  /// The person's unsaved work: the screen's when it keeps one, so a poll or a
  /// worker drill-in does not lose it.
  late WorkItemAskDraft _draft;
  bool _ownsDraft = false;

  /// What the retry's fields hold now: the card's one action sends them.
  RecoveryChoice _choice = const RecoveryChoice();

  /// The reason the person typed for a close, kept after a refusal so
  /// deciding again costs no retyping (factory pause and close D3).
  final _closeReason = TextEditingController();

  /// The ask whose Close form is open, or null: pressing Close asks for the
  /// reason and whether to close the pull request before anything is sent.
  String? _closing;

  /// Whether the pull request is closed with the item: the form's own choice,
  /// off unless the person turns it on.
  bool _closePR = false;

  /// The bridge's refusal of the last close, in its own words (§7).
  String? _closeError;

  /// Whether the form has reported its fields, so a form drawn again opens
  /// with what the person typed and not with its defaults.
  bool _formTouched = false;

  /// Whether the person asked for the rounds and profile form on a card the
  /// status did not make one (factory-legibility D4): the allowance is not
  /// spent, so a retry is one click and changing it is an explicit choice.
  bool _changing = false;

  /// The ask whose attestation is waiting for the person to confirm it.
  String? _attesting;

  /// The ask whose stop-and-confirm is waiting for the person to confirm it.
  String? _stopping;

  /// The bridge's refusal of the last stop, in its own words: the worker was
  /// in the middle of a turn, or the runtime would not confirm it ended.
  String? _stopError;

  /// The bridge's refusal of the last acceptance, in its own words (design
  /// C5).
  String? _acceptError;

  /// The bridge's refusal of the last retry, in its own words (design D7).
  String? _retryError;

  /// The reason the person typed for an acceptance, kept after a refusal so
  /// deciding again costs no retyping.
  String _acceptReason = '';

  /// The bridge's refusal of the last adoption, in its own words.
  String? _adoptError;

  /// The reason the person typed for an adoption.
  String _adoptReason = '';

  /// The bridge's refusal of a delivery choice, in its own words.
  String? _deliveryError;

  /// Sends again the delivery choice the bridge last refused, with the brief
  /// it carried, so deciding again costs no retyping.
  VoidCallback? _deliveryAgain;

  /// The brief the person typed for a delivery choice, kept after the sheet
  /// closed so deciding again costs no retyping.
  String _deliveryBrief = '';

  /// What the retry's fields open with: the stop's recommended brief when
  /// the factory recommended a retry with one, else the bridge's suggested
  /// instruction, else `Continue` (factory decision cards R1).
  String get _initialNote {
    final explain = _w.item.explain;
    if (explain != null) {
      final reason = stopExplainRetryReason(explain);
      if (reason.isNotEmpty) return reason;
    }
    return _w.item.retryBrief.isEmpty ? 'Continue' : _w.item.retryBrief;
  }

  void _adopt(WorkItemAskDraft? draft) {
    _draft = draft ?? WorkItemAskDraft();
    _ownsDraft = draft == null;
    _draft.addListener(_changed);
    _draft.answer.addListener(_changed);
  }

  void _release() {
    _draft.removeListener(_changed);
    _draft.answer.removeListener(_changed);
    if (_ownsDraft) _draft.dispose();
  }

  void _changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _release();
    _closeReason.dispose();
    super.dispose();
  }

  /// Whether [ask] is a question: its choices stay with it, in the order
  /// given, and the header takes none of them (spec D12).
  bool _keepsChoices(model.Ask ask) =>
      ask.kind == model.AskKind.decision &&
      ask.actions.any((action) => action.kind == model.AskActionKind.option);

  /// The actions of the first ask the page's header takes: the first two of
  /// what the card would draw, led by an acceptance for a stop on known
  /// findings, and none of a question's choices.
  List<model.AskAction> lifted(model.Ask ask) {
    if (!_w.liftHeader) return const [];
    if (isStackFinish(ask)) return const [];
    final asks = _genericAsks;
    if (asks.isEmpty || asks.first.id != ask.id) return const [];
    if (_keepsChoices(ask)) return const [];
    final explain = stopExplainOf(_w.item, ask.id);
    if (explain != null) {
      return _explainActions(ask, explain).take(2).toList();
    }
    return _actions(ask).take(2).toList();
  }

  /// One ask's action, built exactly as the card draws it: its label, its
  /// disabled note and its callback, so the page's header offers the same
  /// decision once.
  AskAction built(BuildContext context, model.Ask ask, model.AskAction action) {
    final pending = _draft.isPending(ask.id);
    final merging =
        ask.kind == model.AskKind.completion && _w.item.mergePhase != null;
    return _action(context, ask, action, !pending && !merging);
  }

  /// The first two decisions of [ask], built as the card draws them, for a
  /// list row that offers them inline (Now, Studio redesign D6). Empty for a
  /// question, whose choices stay with it, so the row offers *Answer* instead.
  /// A press does what the card's would: the confirmation, the form, the
  /// pending state and the refusal are the controller's, and [onNeedsCard]
  /// asks the screen to show where they are drawn.
  List<AskAction> rowActions(BuildContext context, model.Ask ask) {
    if (_keepsChoices(ask)) return const [];
    return _listed(context, ask, _actions(ask).take(2));
  }

  /// The choices of a question a phone row has room for under its sentence
  /// (D16): one or two, or none when there are more.
  List<AskAction> choiceActions(BuildContext context, model.Ask ask) {
    if (!_keepsChoices(ask)) return const [];
    final choices = [
      for (final action in _actions(ask))
        if (action.kind == model.AskActionKind.option) action,
    ];
    return choices.length > 2 ? const [] : _listed(context, ask, choices);
  }

  List<AskAction> _listed(
    BuildContext context,
    model.Ask ask,
    Iterable<model.AskAction> actions,
  ) {
    final rows = <AskAction>[];
    for (final (index, action) in actions.indexed) {
      final card = built(context, ask, action);
      final tap = card.onTap;
      rows.add(
        AskAction(
          card.label,
          primary: index == 0 && card.primary,
          destructive: card.destructive,
          note: card.note,
          needsTap: _needsTap(action, card.label),
          onTap: tap == null
              ? null
              : () {
                  tap();
                  _toCard();
                },
        ),
      );
    }
    return rows;
  }

  /// What a full swipe may run: what can be undone, or only opens a form or a
  /// confirmation. Anything else needs its button tapped (D17).
  static bool _needsTap(model.AskAction action, String label) =>
      // A question's answer goes back to the worker and ends nothing.
      action.kind != model.AskActionKind.option && !_reversible.contains(label);

  static const _reversible = {
    retryLabel,
    checkAgainLabel,
    resumeLabel,
    stopLabel,
    closeLabel,
    changeRetryLabel,
    changeMergeRetryLabel,
    workerStoppedLabel,
    stopWorkerLabel,
    keepWaitingLabel,
    acceptLabel,
    adoptHeadLabel,
  };

  /// Every action the item's asks admit right now, in the asks' order and
  /// each ask's own order, a question's choices among them: the palette lists
  /// these (R7), and a phone's long press shows them. Each is built exactly as the
  /// card builds it — through [_action], so its confirmation, form, pending
  /// state and refusal are the controller's — and [onNeedsCard] still asks
  /// the screen to show where the confirmation or the form is drawn.
  List<AskAction> allActions(BuildContext context) {
    final out = <AskAction>[];
    for (final ask in _w.item.asks) {
      final pending = _draft.isPending(ask.id);
      final merging =
          ask.kind == model.AskKind.completion && _w.item.mergePhase != null;
      final enabled = !pending && !merging;
      for (final action in _actions(ask)) {
        final card = _action(context, ask, action, enabled);
        final tap = card.onTap;
        out.add(
          AskAction(
            card.label,
            primary: card.primary,
            destructive: card.destructive,
            note: card.note,
            needsTap: _needsTap(action, card.label),
            onTap: tap == null
                ? null
                : () {
                    tap();
                    _toCard();
                  },
          ),
        );
      }
    }
    return out;
  }

  Future<void> _run(String id, Future<void> Function() action) async {
    if (_draft.isPending(id)) return;
    _draft.begin(id);
    try {
      await action();
    } catch (_) {
      // The store keeps the bridge's words for a conflict; anything else is
      // the host's to say. Either way the action stays available.
    } finally {
      _draft.end(id);
    }
  }

  /// The plan change card, when this card draws a waiting change itself. It is
  /// the one card the item's page and the Floor draw, with the same commands,
  /// so approving it in a thread or on Now sends the same request.
  Widget _planChangeCard(BuildContext context, PlanChangeView change) {
    final threadID = change.proposedByThreadId;
    final title = threadID == null
        ? null
        : _w.planChangeThreadTitle?.call(threadID);
    final open = threadID == null ? null : _w.onOpenPlanChangeThread;
    return PlanChangeCard(
      change: change,
      now: _w.now,
      itemStopped: _w.item.asks.isNotEmpty || _w.item.decisionKind.isNotEmpty,
      threadTitle: title,
      insideThread: threadID != null && _w.insideThreadID == threadID,
      onOpenThread: open == null || threadID == null
          ? null
          : () => open(threadID),
      onAuthorize: _w.onAuthorizePlanChange,
      onReject: _w.onRejectPlanChange,
      onWithdraw: _w.onWithdrawPlanChange,
      onRepropose: _w.onReproposePlanChange,
      onRetry: change.authorizedNotApplied && _w.onRetryWork != null
          ? () => _run(change.id, () async {
              await _w.onRetryWork!(const RecoveryChoice());
            })
          : null,
    );
  }

  /// The cards, the receipt and the refusals of the last action.
  Widget view(BuildContext context) {
    // A plan change is drawn by its one card, not also as a generic ask: the
    // item's page and the Floor draw it above their asks, and Now and a thread
    // draw it here. A summary item carries no proposals, so there is no card
    // to draw; its generic ask stays, as it was before the card.
    final asks = _genericAsks;
    final change = _drawsPlanChangeCard ? _w.item.planChange : null;
    final receipt = asks.isEmpty ? _w.item.completionReceipt : null;
    final conflict = _w.conflict;
    final outcome = _w.outcome;
    final hasConflict = conflict != null && conflict.isNotEmpty;
    final hasOutcome = outcome != null && outcome.isNotEmpty;
    final stack = _shownStack;
    final hasBody =
        hasConflict ||
        hasOutcome ||
        asks.isNotEmpty ||
        change != null ||
        receipt != null;
    if (!hasBody && stack == null) return const SizedBox.shrink();
    // A refusal for order is the bridge's sentence about branches; the Studio
    // says it with the needs the item records, and keeps the bridge's own
    // words below them (factory reliability 10).
    final refusal = hasConflict
        ? mergeOrderRefusalOf(conflict, _w.item.mergeOrder)
        : null;
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (stack != null) ...[
          StackProgressCard(
            progress: stack,
            onOpenItem: _w.onOpenItem,
            onStop:
                stack.state == StackProgressState.running &&
                    _w.onStopStack != null
                ? () => unawaited(_w.onStopStack!(stack.id))
                : null,
          ),
          if (hasBody) const SizedBox(height: Space.s16),
        ],
        if (hasConflict) ...[
          Text(refusal?.words ?? conflict, style: e.small.tint(e.err)),
          if (refusal != null) ...[
            const SizedBox(height: Space.s2),
            Text(refusal.bridge, style: e.small.tint(e.muted)),
          ],
          if (hasOutcome ||
              asks.isNotEmpty ||
              change != null ||
              receipt != null)
            const SizedBox(height: Space.s8),
        ],
        // A command the bridge took but that changed nothing says so, muted:
        // it is a fact about the answer, not a failure (factory-legibility D5).
        if (hasOutcome) ...[
          Text(outcome, style: e.small.tint(e.muted)),
          if (asks.isNotEmpty || change != null || receipt != null)
            const SizedBox(height: Space.s8),
        ],
        if (change != null) ...[
          _planChangeCard(context, change),
          const SizedBox(height: Space.s16),
        ],
        for (final ask in asks) ...[
          _card(context, ask),
          const SizedBox(height: Space.s8),
        ],
        if (receipt != null) _receipt(context, receipt),
      ],
    );
  }

  Widget _receipt(BuildContext context, CompletionReceipt receipt) {
    final e = Ember.of(context);
    return Box(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: Space.s2),
            child: Icon(
              Glyphs.checkmark_circle_fill,
              size: Sizes.iconInline,
              color: e.ok,
            ),
          ),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(receipt.title, style: e.bodyStrong.tint(e.ok)),
                if (receipt.detail.isNotEmpty) ...[
                  const SizedBox(height: Space.s2),
                  Text(receipt.detail, style: e.small.tint(e.muted)),
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _card(BuildContext context, model.Ask ask) {
    final pending = _draft.isPending(ask.id);
    final merging =
        ask.kind == model.AskKind.completion && _w.item.mergePhase != null;
    final enabled = !pending && !merging;
    final waiting = relativeAgeWords(_w.now, ask.since);
    final body = ask.body.trim();
    final convergence = _convergenceOf(ask);
    final explain = stopExplainOf(_w.item, ask.id);
    final order = explain == null ? _mergeOrderOf(ask) : null;
    final orderDetail = order == null || isStackFinish(ask)
        ? null
        : _mergeOrderDetail(order);
    // The answer field is the card's own, inside its border and ahead of the
    // action it enables (§5): a field drawn under the card asks for an answer
    // outside the room the question was given.
    final answerField =
        explain == null &&
            ask.kind == model.AskKind.decision &&
            _w.item.decisionKind != 'finding_dispute' &&
            _w.item.decisionKind != 'checks_cannot_report'
        ? Field(
            label: 'Your answer',
            controller: _draft.answer,
            hint: 'In your own words',
            // The answer action is drawn disabled until there are words, so
            // the card is rebuilt as the person types.
            onChanged: (_) => _set(() {}),
          )
        : null;
    // The findings sit between the reason and the answers, and the answer
    // field follows them: a person deciding readiness sees what they are
    // accepting before they accept (design C5). The merges a finish waits for
    // sit there for the same reason: they are what the answer is read
    // against, and each one opens its own item (factory reliability 10).
    //
    // A stop the bridge explained keeps its raw reason behind the notice's
    // Details disclosure (factory decision cards R3), so the reason is not
    // read above the disclosure.
    final raw = explain == null ? '' : explain.detail.trim();
    final detailParts = <Widget>[
      if (ask.kind == model.AskKind.approvalDraft &&
          _w.overviewReview != null) ...[
        OverviewReview(
          review: _w.overviewReview!,
          onChanged: _w.onSetReview,
          busy: _w.reviewSending,
          onSendingChanged: _w.onReviewSendingChanged,
        ),
      ],
      if (convergence != null) ConvergenceFindings(view: convergence),
      if (explain != null) ...[
        if (raw.isNotEmpty) Notice(text: '$factorySaidLine\n$raw'),
      ] else ...[
        ?orderDetail,
        ?answerField,
      ],
    ];
    final detail = detailParts.isEmpty
        ? null
        : _stacked(detailParts, Space.s12);
    final offered = explain != null
        ? _explainActions(ask, explain)
        : _actions(ask);
    final actions = [
      for (final action in offered.skip(lifted(ask).length))
        _action(context, ask, action, enabled),
    ];
    final e = Ember.of(context);
    // What follows the decision's buttons, each with the gap above it: the
    // stopped item's blast radius (blast radius design D2), then the bridge's
    // refusals in its own words, each with the one thing that clears it —
    // deciding again (design C5, D7, §7) — and the confirmations.
    final retryAsk = offered
        .where((action) => action.label == retryLabel)
        .firstOrNull;
    final before = <({Widget widget, double gap})>[
      if (_w.item.blockingQueuedLabel.isNotEmpty)
        (
          widget: Text(
            _w.item.blockingQueuedLabel,
            style: e.small.tint(e.warn),
          ),
          gap: Space.s8,
        ),
      if (convergence != null && _acceptError != null)
        (
          widget: StateMessage.error(
            message: _acceptError!,
            retry: StateAction('Try again', onTap: () => _accept(context, ask)),
          ),
          gap: Space.s8,
        ),
      if (_retryError != null &&
          ask.kind == model.AskKind.recovery &&
          retryAsk != null)
        (
          widget: StateMessage.error(
            message: _retryError!,
            retry: StateAction(
              'Try again',
              onTap: () => _act(context, ask, retryAsk),
            ),
          ),
          gap: Space.s8,
        ),
      if (_offersAdopt(ask) && _adoptError != null)
        (
          // The bridge re-read the pull request and would not take this head,
          // so the person decides again on what it reported (§7).
          widget: StateMessage.error(
            message: _adoptError!,
            retry: StateAction(
              'Try again',
              onTap: () => _adoptHead(context, ask),
            ),
          ),
          gap: Space.s8,
        ),
      if (_deliveryError != null)
        (
          widget: StateMessage.error(
            message: _deliveryError!,
            retry: StateAction(
              'Try again',
              onTap: _deliveryAgain ?? () => _finishHere(ask),
            ),
          ),
          gap: Space.s8,
        ),
    ];
    final after = <({Widget widget, double gap})>[
      if (_attesting == ask.id)
        (
          widget: ConfirmAction(
            question: 'Attest that the worker has stopped?',
            loss: workerStoppedLoss,
            confirmLabel: workerStoppedLabel,
            onConfirm: () => _attest(ask),
            onCancel: () => _set(() => _attesting = null),
          ),
          gap: Space.s8,
        ),
      if (_stopping == ask.id)
        (
          widget: ConfirmAction(
            question: 'Stop the worker and record it stopped?',
            loss: stopWorkerLoss,
            confirmLabel: stopWorkerLabel,
            onConfirm: () => _stopWorker(ask),
            onCancel: () => _set(() => _stopping = null),
          ),
          gap: Space.s8,
        ),
      if (_stopError != null &&
          ask.actions.any((action) => action.label == stopWorkerLabel))
        (
          widget: StateMessage.error(
            message: _stopError!,
            retry: StateAction(
              'Try again',
              onTap: () => _set(() {
                _stopError = null;
                _stopping = ask.id;
              }),
            ),
          ),
          gap: Space.s8,
        ),
      if (pending && !merging)
        (widget: Text('Sending…', style: e.small.tint(e.muted)), gap: Space.s4),
    ];
    // The retry's fields belong to the one ask that retries; a failure that
    // only reconciles has no command that carries them (factory decision 7).
    final form = _showsForm(ask)
        ? RecoveryForm(
            models: _w.models,
            enabled: enabled,
            limit: _limit(),
            initialNote: _initialNote,
            // A form drawn again, after a tab change, opens with what the
            // person typed rather than with its defaults.
            initial: _formTouched ? _choice : null,
            onChanged: (choice) => _set(() {
              _choice = choice;
              _formTouched = true;
            }),
          )
        : null;
    // The Close form, drawn in place as the retry's is: the reason and
    // whether to close the pull request (factory pause and close D3).
    final closeForm = _closing == ask.id
        ? _closeForm(context, ask, enabled)
        : null;
    final reason = _w.reason;
    final lead = reason == null ? null : _leadOf(ask, reason);
    if (explain == null && reason != null && lead != null) {
      // The item stopped for a cause and waits on a person: one box says the
      // reason and carries the decision, rather than two boxes saying it
      // twice. What the card carried that the reason does not stays in it.
      final extra = <Widget>[
        for (final paragraph in lead.paragraphs)
          Text(paragraph, style: e.small.tint(e.muted)),
        ...detailParts,
        ?form,
        ?closeForm,
      ];
      final footer = [...before, ...after];
      return WhyBlock(
        status: reason.status,
        heading: reason.heading,
        sentence: lead.sentence,
        excerpt: lead.excerpt,
        waiting: waiting,
        detail: extra.isEmpty ? null : _stacked(extra, Space.s12),
        actions: actions,
        footer: footer.isEmpty
            ? null
            : _stacked([for (final each in footer) each.widget], Space.s8),
      );
    }
    // A stop the bridge explained is told plainly through the one card it
    // always had (factory decision cards R3): what happened is the title, the
    // wait or the tried list is the body, the cause is a pill beside the wait,
    // the recommend is the one primary action, and the raw reason sits behind
    // the notice's Details disclosure. Its form, confirmations, refusals and
    // pending state are the card's own and stay below it.
    final explained = explain == null ? '' : stopExplainBody(explain);
    // A repository the factory cannot read is told with the project's token
    // guidance even when the bridge serves an explanation: the served card's
    // sentence names no token, and its body is only the wait or tried list.
    final repositoryCopy = _w.item.repositoryUnreadableStop
        ? stopCopyOf(_w.item.decisionKind, _w.item.stopCause)
        : null;
    final repositoryBody = repositoryCopy == null
        ? null
        : [
            repositoryCopy.explanation,
            if (explained.isNotEmpty) explained,
          ].join('\n\n');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        AskCard(
          kind: _kind(ask.kind),
          placement: AskPlacement.thread,
          // A stop on known findings is titled with the reason the bridge
          // stopped the work, and the findings below it are read against that.
          title: explain != null
              ? repositoryCopy?.title ?? explain.what
              : convergence == null
              ? ask.title
              : convergenceHeadline(_w.item.decisionKind),
          body: explain != null
              ? repositoryBody ?? (explained.isEmpty ? null : explained)
              : body.isEmpty
              ? null
              : body,
          cause: explain?.cause,
          detail: detail,
          waiting: waiting,
          actions: actions,
          // A held item is not waiting on the person.
          quiet: _w.item.itemHold != null,
        ),
        for (final each in before) ...[SizedBox(height: each.gap), each.widget],
        if (form != null) ...[const SizedBox(height: Space.s12), form],
        if (closeForm != null) ...[
          const SizedBox(height: Space.s12),
          closeForm,
        ],
        for (final each in after) ...[SizedBox(height: each.gap), each.widget],
      ],
    );
  }

  /// [children] one above the next with [gap] between them.
  Widget _stacked(List<Widget> children, double gap) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    mainAxisSize: MainAxisSize.min,
    children: [
      for (var i = 0; i < children.length; i++) ...[
        if (i > 0) SizedBox(height: gap),
        children[i],
      ],
    ],
  );

  /// Whether this card draws the waiting plan change as its own card. A
  /// summary item carries no proposals, so there is nothing to draw and its
  /// generic plan-change ask stays, as it was before the card existed.
  bool get _drawsPlanChangeCard =>
      _w.drawsPlanChange && _w.item.planChange != null;

  /// The stack progress this card draws above the asks, or null: the item's
  /// page draws its own card and binds no [ItemAsks.stackProgress].
  StackProgress? get _shownStack {
    final stack = _w.stackProgress;
    if (stack == null || _w.item.state == 'closed') return null;
    return stack;
  }

  /// The item's asks apart from a waiting plan change, which its own card
  /// draws and which never says why the item stopped. A controller that draws
  /// the card itself but has no proposals to draw keeps the generic ask.
  List<model.Ask> get _genericAsks => [
    for (final ask in _w.item.asks)
      if ((ask.kind != model.AskKind.planChange ||
              (_w.drawsPlanChange && _w.item.planChange == null)) &&
          !((_w.omitCompletionAsk ||
                  _shownStack?.state == StackProgressState.running) &&
              ask.kind == model.AskKind.completion))
        ask,
  ];

  /// Whether the card of the item's first ask is the one box that also says
  /// why the item stopped, so the page draws no second box for the reason.
  bool absorbsReason() {
    final reason = _w.reason;
    final asks = _genericAsks;
    if (reason == null || asks.isEmpty) return false;
    // A stop the bridge explained is drawn in its decision's card, which says
    // what happened and keeps the raw reason behind Details: the reason is
    // not drawn a second time as its own box.
    if (stopExplainOf(_w.item, asks.first.id) != null) return true;
    return !_keepsChoices(asks.first);
  }

  /// What the one box says when [ask] is also the item's reason for stopping,
  /// or null when the card stands alone.
  ///
  /// The sentence is the ask's own title when it explains more than the
  /// bridge's words do, and the bridge's words are then the evidence, in
  /// mono; otherwise the bridge's words are the sentence. The ask's body
  /// keeps every paragraph that does not repeat them.
  ({String sentence, String? excerpt, List<String> paragraphs})? _leadOf(
    model.Ask ask,
    AskReason reason,
  ) {
    // Only the item's own first ask is its reason: any other is its own card.
    final asks = _genericAsks;
    if (asks.isEmpty || asks.first.id != ask.id) return null;
    if (_keepsChoices(ask)) return null;
    final said = reason.sentence.trim();
    final title = _convergenceOf(ask) == null
        ? ask.title.trim()
        : convergenceHeadline(_w.item.decisionKind);
    bool repeats(String text) {
      final a = text.trim().toLowerCase();
      final b = said.toLowerCase();
      return a.isEmpty || (b.isNotEmpty && (a == b || a.contains(b)));
    }

    final explains =
        title.isNotEmpty && title != reason.generic && !repeats(title);
    final paragraphs = [
      for (final paragraph in ask.body.split(RegExp(r'\n\s*\n|\n')))
        if (paragraph.trim().isNotEmpty && !repeats(paragraph))
          paragraph.trim(),
    ];
    if (explains) {
      return (
        sentence: title,
        excerpt: said.isEmpty || said == title ? null : said,
        paragraphs: paragraphs,
      );
    }
    return (sentence: said, excerpt: null, paragraphs: paragraphs);
  }

  /// Whether [ask] is the one whose card shows the rounds and profile form:
  /// the ask a failure builds, when the bridge says the allowance or the
  /// merge cap is spent, or the person asked to change them
  /// (factory-legibility D4, design D3, D7).
  ///
  /// A retry that is not about a limit takes no form: the card's one action
  /// sends it at once.
  bool _showsForm(model.Ask ask) =>
      ask.kind == model.AskKind.recovery &&
      ask.actions.any((action) => action.label == retryLabel) &&
      (_w.item.retryNeedsRounds || _w.item.retryNeedsMerges || _changing);

  /// The Close form, drawn in place beneath the card: the reason, whether to
  /// close the pull request, and the one primary action, drawn disabled with
  /// its reason until there are words (design-system.md §7, §9). It is the
  /// retry form's own shape, never a second component.
  Widget _closeForm(BuildContext context, model.Ask ask, bool enabled) {
    final e = Ember.of(context);
    final sending = _draft.isPending(ask.id);
    final ready = _closeReason.text.trim().isNotEmpty;
    final button = Btn.primary(
      closeLabel,
      onTap: enabled && !sending && ready ? () => _close(ask) : null,
    );
    final error = _closeError;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(closeWorkTitle, style: e.bodyStrong),
        const SizedBox(height: Space.s4),
        Text(closeWorkBody, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s12),
        Field(
          label: reasonLabel,
          controller: _closeReason,
          hint: closeReasonHint,
          enabled: enabled && !sending,
          onChanged: (_) => _set(() {}),
          onSubmitted: (_) => _close(ask),
        ),
        const SizedBox(height: Space.s8),
        Btn(
          _closePR ? closePRSelectedLabel : closePRLabel,
          icon: _closePR ? Glyphs.checkmark : null,
          onTap: sending ? null : () => _set(() => _closePR = !_closePR),
        ),
        const SizedBox(height: Space.s4),
        Text(closePRExplains, style: e.small.tint(e.muted)),
        if (error != null) ...[
          const SizedBox(height: Space.s12),
          StateMessage.error(
            message: error,
            retry: StateAction('Try again', onTap: () => _close(ask)),
          ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            ready || sending
                ? button
                : Tip(message: closeReasonRequired, child: button),
            Btn('Cancel', onTap: () => _set(() => _closing = null)),
          ],
        ),
        if (sending) ...[
          const SizedBox(height: Space.s4),
          Text('Sending…', style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  /// Closes the item with the reason the person typed and whether they chose
  /// to close the pull request too (factory pause and close D3). A refusal is
  /// the bridge's own words, kept beneath the form with the reason still in
  /// place (§7).
  void _close(model.Ask ask) {
    final close = _w.onClose;
    if (close == null) return;
    final reason = _closeReason.text.trim();
    if (reason.isEmpty) return;
    final closePR = _closePR;
    _run(ask.id, () async {
      _set(() => _closeError = null);
      try {
        await close(reason, closePR);
        if (!_alive) return;
        _set(() {
          _closing = null;
          _closePR = false;
          _closeReason.clear();
        });
      } catch (error) {
        if (_alive) _set(() => _closeError = describeFailure(error));
      }
    });
  }

  /// Which limit the retry [ask] extends: the conflict-merge cap when the
  /// bridge says a retry must grant merges, else the repair allowance
  /// (design D3, D7).
  RetryLimit _limit() => _extendsMerges ? RetryLimit.merges : RetryLimit.rounds;

  /// Whether the retry extends the conflict-merge cap: the bridge says so, or
  /// the item is stopped at the cap, where the person asking to change the
  /// limit means merges and a rounds form would grant the wrong thing.
  bool get _extendsMerges =>
      _w.item.retryNeedsMerges || _w.item.decisionKind == 'merge_cap';

  /// What the retry sends. A form that adds merges opens with one merge and no
  /// round, so a retry pressed before a field changes still sends the limit
  /// that ran out (design D3, D7).
  RecoveryChoice _sentChoice() {
    final choice = _choice;
    if (_limit() != RetryLimit.merges || choice.merges > 0) return choice;
    return RecoveryChoice(
      route: choice.route,
      rounds: 0,
      merges: 1,
      note: choice.note,
    );
  }

  /// Whether [ask] is the one that offers an adoption: the ownership conflict,
  /// whose head a person may have rebased by hand (factory decision 7).
  static bool _offersAdopt(model.Ask ask) =>
      ask.actions.any((action) => action.label == adoptHeadLabel);

  /// Whether this host can take an action labelled [label]: an adoption and
  /// the three delivery choices are sent through callbacks the host may not
  /// have wired, and every other action is the card's own.
  bool _hostCanTake(String label) {
    // *Merge stack (N)* opens a sheet the host may not have wired: a card that
    // cannot open it draws no action that would do nothing (§7).
    if (label.startsWith('Merge stack (')) return _w.stackMergeFor != null;
    return switch (label) {
      adoptHeadLabel => _w.onAdoptHead != null,
      stopWorkerLabel => _w.onStopWorker != null,
      resumeLabel => _w.onResume != null,
      closeLabel => _w.onClose != null,
      finishHereLabel ||
      newPullRequestLabel ||
      handOverLabel => _w.onDeliveryChoice != null,
      _ => true,
    };
  }

  /// Whether this host can open another item. A card on a host that cannot
  /// navigate draws no action that opens one, rather than one that would do
  /// nothing (§7), as it draws no adoption it cannot take.
  bool _hostCanOpen(model.AskAction action) =>
      action.kind != model.AskActionKind.open || _w.onOpenItem != null;

  /// Stops the worker's runtime and records it stopped, once the person
  /// confirmed what ends and what is kept. A refusal is the bridge's own
  /// answer — the worker is mid-turn, or its stop could not be confirmed — so
  /// it is shown beneath the card rather than claimed as done.
  void _stopWorker(model.Ask ask) {
    _set(() {
      _stopping = null;
      _stopError = null;
    });
    _run(ask.id, () async {
      try {
        await _w.onStopWorker?.call();
      } catch (error) {
        if (_alive) {
          _set(() => _stopError = describeFailure(error));
          _toCard();
        }
      }
    });
  }

  /// Attests that the worker has stopped, once the person confirmed the loss.
  void _attest(model.Ask ask) {
    _set(() => _attesting = null);
    _run(ask.id, () async {
      await _w.onReconcile?.call(stopped: true);
    });
  }

  /// Opens the confirmation sheet for the item's ready stack (factory-merge-
  /// stack M3, M11–M12). The model is the screen's, which knows how to read the
  /// preview and send the press; the sheet closes itself when the daemon takes
  /// it.
  Future<void> _openStackMerge(BuildContext context) async {
    final build = _w.stackMergeFor;
    if (build == null) return;
    final model = build(_w.item.id);
    try {
      await showStackMergeSheet(context, model);
    } finally {
      model.dispose();
    }
  }

  /// Merges the reviewed pull request, asking first what happens to the item's
  /// own run while it is still working (factory reliability, finding 3).
  ///
  /// Stopping is offered first, so a run that keeps going is the person's
  /// choice rather than the app's: the bridge refuses a batch that leaves an
  /// active run undecided, and a merge that carried no choice is a command it
  /// answers 409. Closing the sheet without choosing sends nothing.
  Future<void> _mergeAndComplete(BuildContext context, model.Ask ask) async {
    final merge = _w.onMergeAndComplete;
    final target = _w.item.merge;
    if (merge == null) return;
    if (target == null) return;
    if (_draft.isPending(ask.id)) return;
    var choice = '';
    if (_w.item.runActive) {
      final stop = await Sheet.show<bool>(
        context,
        mergeRunSheet(
          number: target.number,
          base: target.baseRef,
          onStop: () => Navigator.maybePop(context, true),
          onKeepGoing: () => Navigator.maybePop(context, false),
        ),
      );
      if (!_alive || stop == null) return;
      choice = mergeRunChoiceOf(stop);
    }
    await _run(ask.id, () => merge(choice));
  }

  /// One action of [ask]: offered while nothing is in flight, and drawn
  /// disabled with its reason when the item cannot take it.
  ///
  /// A completion's merge needs the reviewed identity the item holds, a
  /// decision's answer needs words, a retry needs a round and a note, and an
  /// acceptance needs the bridge's own rules to allow it. With none of them,
  /// the action is drawn disabled and says why rather than offering a control
  /// that would do nothing or a command the bridge would refuse
  /// (web/bridge/factory_completion_batch.go).
  /// Whether [label] is an action that ends, discards or approves work: the
  /// ones the palette and the `a` key must not take without the confirmation
  /// their own surface gives them (R7).
  static bool _isDestructive(String label) =>
      label == stopLabel ||
      label == closeLabel ||
      label == stopWorkerLabel ||
      label == acceptLabel ||
      label == adoptHeadLabel ||
      label == 'Merge and complete';

  /// Why a hold on the item refuses [action], or null when it does not
  /// (factory hold D6, D7): anyone but the holder is refused every change, and
  /// the holder whatever would start the factory. An action that only opens
  /// something changes nothing.
  String? _heldNote(model.AskAction action) {
    final hold = _w.item.itemHold;
    if (hold == null || action.kind == model.AskActionKind.open) return null;
    if (!hold.mine) return hold.refusal;
    final starts = switch (action.label) {
      retryLabel ||
      keepWaitingLabel ||
      changeRetryLabel ||
      changeMergeRetryLabel ||
      workerStoppedLabel ||
      acceptLabel => true,
      final label => label.toLowerCase().startsWith('approve'),
    };
    return starts ? releaseFirstNote : null;
  }

  AskAction _action(
    BuildContext context,
    model.Ask ask,
    model.AskAction action,
    bool enabled,
  ) {
    final heldNote = _heldNote(action);
    final blocked =
        ask.kind == model.AskKind.completion &&
        action.label == _mergeLabel &&
        _w.item.merge == null;
    // The merge the bridge would refuse for order: the pull request lands in
    // a need's branch until that need has merged, so the control is drawn
    // disabled with the sentence that says what brings it, as the one with no
    // identity is (factory reliability 10).
    final orderNote =
        ask.kind == model.AskKind.completion &&
            action.label == _mergeLabel &&
            _w.item.merge != null
        ? _w.item.mergeOrder.mergeNote
        : null;
    // "Drop this need" needs a need to drop: a decision that names none, on an
    // item that lists no needs, leaves nothing for the command to take.
    final noNeed =
        action.label == dropNeedLabel && _w.item.decisionNeedID.isEmpty;
    final unanswered =
        ask.kind == model.AskKind.decision &&
        action.kind == model.AskActionKind.reply &&
        _draft.answer.text.trim().isEmpty;
    final problem = _showsForm(ask) && action.label == retryLabel
        ? retryProblem(_sentChoice(), limit: _limit())
        : null;
    // What the bridge would say if this acceptance were sent, when it would
    // refuse: the card says it before the person decides, never after (§7).
    final unaccepted = action.label == acceptLabel
        ? _convergenceOf(ask)?.acceptBlocker
        : null;
    final blocked0 =
        heldNote != null || blocked || orderNote != null || unaccepted != null;
    return AskAction(
      action.label,
      primary: action.primary && !_w.quietPrimary,
      destructive: _isDestructive(action.label),
      onTap: enabled && !blocked0 && !noNeed && !unanswered && problem == null
          ? () => _act(context, ask, action)
          : null,
      note:
          heldNote ??
          (!enabled
              ? 'Sending…'
              : orderNote ??
                    (blocked
                        ? noMergeTargetNote
                        : unaccepted ??
                              (noNeed
                                  ? 'This decision names no need to drop'
                                  : unanswered
                                  ? _emptyAnswerNote
                                  // The model's own note says what the action does
                                  // next (factory-legibility D3).
                                  : problem ?? action.note))),
    );
  }

  /// The bridge's action kinds the recovery card can send: the kinds `_act`
  /// answers. An admitted kind the Studio cannot dispatch is left out rather
  /// than drawn as a control that does nothing (§7).
  static const _explainKinds = {
    'retry',
    'stop',
    'resume',
    'close',
    'reconcile',
    'drop_need',
    'adopt_head',
    'recover',
    'stop_worker',
    'accept',
  };

  /// The actions a stop's explain card offers: the explain's command kinds the
  /// Studio can actually send (factory decision cards R3). The host's own
  /// filters and the form's own exclusions apply as they do to any ask, and a
  /// kind this card has no branch for is not drawn (§7).
  List<model.AskAction> _explainActions(model.Ask ask, FactoryExplain explain) {
    final convergence = _convergenceOf(ask);
    return [
      for (final action in stopExplainActions(explain))
        if (_explainKinds.contains(action.actionKind) &&
            _hostCanTake(action.label) &&
            _hostCanOpen(action) &&
            (action.actionKind != 'accept' ||
                (convergence != null && _w.onAccept != null)) &&
            !(_closing == ask.id && action.label == closeLabel))
          action,
    ];
  }

  /// What a stop on known findings offers (design C5): accept and mark ready,
  /// the retry, and stop — and nothing else. The retry is the model's own:
  /// with rounds left it opens the form and sends what it holds, and with none
  /// left it is one click that grants nothing, beside the action that opens
  /// the form for a person who wants to change rounds or model
  /// (factory-legibility D4).
  ///
  /// Every other ask keeps the actions the model built for it, less the ones
  /// this host cannot take.
  List<model.AskAction> _actions(model.Ask ask) {
    // A host that cannot adopt or cannot answer a delivery choice draws none
    // of those actions: a control that would do nothing is worse than one
    // fewer answer (§7), as with the acceptance.
    final offered = [
      for (final action in ask.actions)
        if (_hostCanTake(action.label) && _hostCanOpen(action)) action,
    ];
    final convergence = _convergenceOf(ask);
    final actions = convergence == null
        ? offered
        : <model.AskAction>[
            // A host that cannot accept draws no acceptance: a control that
            // would do nothing is worse than one fewer answer (§7).
            if (_w.onAccept != null)
              model.AskAction(acceptLabel, primary: convergence.canAccept),
            // The retry is the second answer here, so it is never the card's
            // one primary: accept is, or nothing is while the bridge would
            // refuse it.
            for (final action in offered)
              model.AskAction(
                action.label,
                kind: action.kind,
                note: action.note,
              ),
            const model.AskAction(stopLabel),
          ];
    // The Close form is showing, so the action that opens it has nothing
    // left to do: pressing Close again asks nothing new (factory pause and
    // close D3, design D7's pattern).
    if (_closing == ask.id) {
      return [
        for (final action in actions)
          if (action.label != closeLabel) action,
      ];
    }
    // The form is showing, so the action that opens it has nothing left to
    // do (factory-legibility D4).
    if (!_showsForm(ask)) return actions;
    final opens = _extendsMerges ? changeMergeRetryLabel : changeRetryLabel;
    return [
      for (final action in actions)
        if (action.label != opens) action,
    ];
  }

  /// The convergence view [ask] is the card of, or null when the ask is not a
  /// stop on known findings (design C5).
  ConvergenceView? _convergenceOf(model.Ask ask) =>
      ask.kind == model.AskKind.recovery ? _w.item.convergence : null;

  /// The items whose merges come before this finish, or null when the ask is
  /// not the one a ready item waits on or nothing comes first.
  ///
  /// It is the card's `detail`: a person reading why Merge and complete is
  /// drawn disabled sees which work lands first, and each name opens that
  /// item (factory reliability 10).
  MergeOrder? _mergeOrderOf(model.Ask ask) {
    if (ask.kind != model.AskKind.completion) return null;
    final order = _w.item.mergeOrder;
    return order.blocked ? order : null;
  }

  /// The merges that come first, one `Rows` row each, opening their item.
  Widget _mergeOrderDetail(MergeOrder order) {
    final open = _w.onOpenItem;
    return Rows([
      for (final need in order.needs)
        RowItem(
          name: need.title.isEmpty ? need.shortID : need.title,
          description: 'Its merge comes before this work',
          value: need.shortID,
          onTap: open == null ? null : () => open(need.id),
        ),
    ]);
  }

  /// Asks the person why the findings may ship, and accepts them with that
  /// reason (design C5).
  ///
  /// A refusal is the bridge's own answer — its rules refused the acceptance —
  /// so it is shown in its own words beneath the card that carries the findings,
  /// and the reason the person typed is offered again when they try once more.
  Future<void> _accept(BuildContext context, model.Ask ask) async {
    final convergence = _convergenceOf(ask);
    final accept = _w.onAccept;
    if (convergence == null || accept == null) return;
    if (_draft.isPending(ask.id)) return;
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
    if (reason == null || !_alive) return;
    _acceptReason = reason;
    await _run(ask.id, () async {
      _set(() => _acceptError = null);
      try {
        await accept(reason);
      } catch (error) {
        if (_alive) {
          _set(() => _acceptError = describeFailure(error));
          _toCard();
        }
      }
    });
  }

  /// The label the completion ask gives its merge.
  static const _mergeLabel = 'Merge and complete';

  /// Asks the person why this head is theirs, and adopts it with that reason
  /// (`web/bridge/factory_adopt_head.go`).
  ///
  /// A refusal is the bridge's own answer — it re-read the pull request from
  /// the forge and would not take this head — so it is shown in its own words
  /// beneath the card, and the reason the person typed is offered again when
  /// they try once more.
  Future<void> _adoptHead(BuildContext context, model.Ask ask) async {
    final adopt = _w.onAdoptHead;
    if (adopt == null) return;
    if (_draft.isPending(ask.id)) return;
    final reason = await Sheet.show<String>(
      context,
      Sheet(
        title: adoptHeadSheetTitle,
        child: AdoptHeadSheet(reason: _adoptReason),
      ),
    );
    if (reason == null || !_alive) return;
    _adoptReason = reason;
    await _run(ask.id, () async {
      _set(() => _adoptError = null);
      try {
        await adopt(reason);
      } catch (error) {
        if (_alive) {
          _set(() => _adoptError = describeFailure(error));
          _toCard();
        }
      }
    });
  }

  /// Ends the run here, the one delivery choice that needs no brief: it is
  /// sent at once, and a refusal is the bridge's own words beneath the card,
  /// as a refused adoption's is.
  Future<void> _finishHere(model.Ask ask) async {
    final choice = deliveryChoiceOf(finishHereLabel);
    if (choice == null) return;
    await _sendFromCard(ask, choice, '');
  }

  /// Sends a delivery choice from the card as its pending command, and says
  /// a refusal there in the bridge's words with the same choice offered
  /// again (§7): finish, which the card sends itself, or the choice the
  /// sheet sent whose refusal landed after the sheet closed.
  Future<void> _sendFromCard(model.Ask ask, String choice, String brief) async {
    await _run(ask.id, () async {
      _set(() {
        _deliveryError = null;
        _deliveryAgain = null;
      });
      try {
        await _w.onDeliveryChoice?.call(choice, brief);
      } catch (error) {
        if (!_alive) return;
        _set(() {
          _deliveryError = describeFailure(error);
          _deliveryAgain = () => _sendFromCard(ask, choice, brief);
        });
        _toCard();
      }
    });
  }

  /// Asks for the brief a new pull request or a new item starts with, and
  /// sends the choice with it (`web/bridge/factory_controller.go`).
  ///
  /// The sheet sends the choice itself and stays open until the bridge has
  /// answered, so the sending is shown there, where the person is; a refusal
  /// is shown there too, in the bridge's words, with the brief kept.
  Future<void> _deliveryChoice(
    BuildContext context,
    model.Ask ask,
    String label,
  ) async {
    final choice = deliveryChoiceOf(label);
    if (choice == null || _w.onDeliveryChoice == null) return;
    if (_draft.isPending(ask.id)) return;
    await Sheet.show<void>(
      context,
      Sheet(
        title: deliverySheetTitle(label),
        child: DeliveryChoiceSheet(
          label: label,
          brief: _deliveryBrief,
          onSend: (brief) => _sendDelivery(ask, choice, brief),
        ),
      ),
    );
  }

  /// Sends a delivery choice as the card's pending command, so the card shows
  /// `Sending…` until the bridge answers whether or not the sheet that sent
  /// it is still open. A refusal is thrown for the sheet to say; should the
  /// sheet have closed by then, the card says it instead, since a refusal
  /// that shows nowhere reads as a choice taken (§7).
  Future<void> _sendDelivery(model.Ask ask, String choice, String brief) async {
    _deliveryBrief = brief;
    _draft.begin(ask.id);
    // A new attempt clears what the card said of the last one; a sheet still
    // open says its own refusal where the person is.
    if (_deliveryError != null) {
      _set(() {
        _deliveryError = null;
        _deliveryAgain = null;
      });
    }
    try {
      await _w.onDeliveryChoice?.call(choice, brief);
    } catch (error) {
      if (_alive) {
        _set(() {
          _deliveryError = describeFailure(error);
          _deliveryAgain = () => _sendFromCard(ask, choice, brief);
        });
        _toCard();
      }
      rethrow;
    } finally {
      _draft.end(ask.id);
    }
  }

  /// Why a decision's answer is drawn disabled: an answer with nothing in it is
  /// not worth a round trip.
  static const _emptyAnswerNote = 'Type your answer first';

  /// The label of the choice [action] answers with, read from the item's
  /// choices by the action's position among the ask's actions
  /// (factory-question-choices C6).
  ///
  /// The ask draws one option action per choice, in the worker's order, before
  /// the reply, so the position is the match. The action's own label is not
  /// used: a recommended choice's drawn label carries its suffix and the answer
  /// the worker reads must not.
  String? _choiceOf(model.Ask ask, model.AskAction action) {
    final choices = _w.item.questionChoices;
    // The action drawn is the model's own, so identity places it; equal labels
    // fall back to the first match, which is the position the card drew.
    var index = ask.actions.indexWhere((each) => identical(each, action));
    if (index < 0) index = ask.actions.indexOf(action);
    if (index < 0 || index >= choices.length) return null;
    return choices[index];
  }

  /// What one action does. A retry sends the fields its form holds.
  void _act(BuildContext context, model.Ask ask, model.AskAction action) {
    switch (ask.kind) {
      case model.AskKind.approvalDraft:
        // A draft is read before it is approved: its page approves it (I1).
        _w.onReview?.call();
      case model.AskKind.decision:
        // A choice is one tap: its own label is the answer the worker reads,
        // so nothing is typed (factory-question-choices C4, C6). The label is
        // read from the item's choices by the action's position, because the
        // drawn label of a recommended choice carries its suffix and the sent
        // answer must not.
        if (action.kind == model.AskActionKind.option) {
          // A finding dispute's and an unreportable-check decision's choices
          // are their own labels, so the label is sent as it is drawn; a
          // question's option is read from the item's choices by the action's
          // position.
          final choice =
              _w.item.decisionKind == 'finding_dispute' ||
                  _w.item.decisionKind == 'checks_cannot_report'
              ? action.label
              : _choiceOf(ask, action);
          if (choice == null) return;
          _run(ask.id, () async {
            await _w.onAnswer?.call(choice);
          });
          return;
        }
        final answer = _draft.answer.text.trim();
        if (answer.isEmpty) return;
        _run(ask.id, () async {
          await _w.onAnswer?.call(answer);
        });
      case model.AskKind.completion:
        // The card's open action names the merge that comes first: it opens
        // that item and posts nothing, as the attention list opens a row. The
        // item is the first the order names, which is the one the action's
        // label carries (factory reliability 10).
        if (action.kind == model.AskActionKind.open) {
          final need = _w.item.mergeOrder.first;
          if (need != null) _w.onOpenItem?.call(need.id);
          return;
        }
        if (action.label.startsWith('Merge stack (')) {
          unawaited(_openStackMerge(context));
          return;
        }
        switch (action.label) {
          case 'Complete':
            _run(ask.id, () async {
              await _w.onComplete?.call();
            });
          case 'Merge and complete':
            unawaited(_mergeAndComplete(context, ask));
          default:
            _run(ask.id, () async {
              await _w.onReopen?.call();
            });
        }
      case model.AskKind.recovery:
        // A failure is retried, an unknown outcome reconciled, a need that
        // cannot be met dropped or the item stopped, and an attestation
        // confirmed before it is sent (factory decisions 3 and 7). A stop on
        // known findings accepts them, which asks for a reason first (design
        // C5).
        switch (action.label) {
          case acceptLabel:
            unawaited(_accept(context, ask));
          case adoptHeadLabel:
            unawaited(_adoptHead(context, ask));
          // A delivery choice is finished here at once, or asks for its brief
          // in the sheet that sends it (web/bridge/factory_controller.go).
          case finishHereLabel:
            unawaited(_finishHere(ask));
          case newPullRequestLabel:
          case handOverLabel:
            unawaited(_deliveryChoice(context, ask, action.label));
          // A retry and a wait are one click when the form is not showing:
          // they grant no round, and the note says why the work goes on
          // (factory-legibility D4). When it is showing, its fields are sent.
          case retryLabel:
          case keepWaitingLabel:
            // The retry carries the stop's recommended brief when one was
            // served, and the Studio's own note otherwise (factory decision
            // cards R1).
            final explain = _w.item.explain;
            final prefill = explain == null
                ? ''
                : stopExplainRetryReason(explain);
            final choice = _showsForm(ask)
                ? _sentChoice()
                : RecoveryChoice(
                    rounds: 0,
                    note: prefill.isEmpty ? retryNote : prefill,
                  );
            _run(ask.id, () async {
              if (_alive) _set(() => _retryError = null);
              try {
                await _w.onRetryWork?.call(choice);
              } catch (error) {
                if (_alive) {
                  _set(() => _retryError = describeFailure(error));
                  _toCard();
                }
              }
            });
          // The person asked for the rounds and profile form, or the merges
          // and profile form at the merge cap: it appears in place of the
          // action, and nothing is sent (D4, design D3, D7).
          case changeRetryLabel:
          case changeMergeRetryLabel:
            _set(() => _changing = true);
            _toCard();
          case checkAgainLabel:
          case continueLabel:
            _run(ask.id, () async {
              await _w.onReconcile?.call();
            });
          case dropNeedLabel:
            final need = _w.item.decisionNeedID;
            if (need.isEmpty) return;
            _run(ask.id, () async {
              await _w.onDropNeed?.call(need);
            });
          case stopLabel:
            _run(ask.id, () async {
              await _w.onStop?.call();
            });
          // Resume is one click: a paused item continues where its newest
          // effect left it (factory pause and close D1).
          case resumeLabel:
            _run(ask.id, () async {
              await _w.onResume?.call();
            });
          // Close is the one manual end, and it asks for the reason and
          // whether to close the pull request first (factory pause and close
          // D3). The form is drawn in place, as the retry's is.
          case closeLabel:
            _set(() => _closing = ask.id);
            _toCard();
          case workerStoppedLabel:
            _set(() => _attesting = ask.id);
            _toCard();
          case stopWorkerLabel:
            _set(() => _stopping = ask.id);
            _toCard();
          default:
            return;
        }
      case model.AskKind.planChange:
        // The one action opens the item's Plan change card, which is the same
        // navigation action the item's other asks use (revision visibility
        // D1).
        if (action.kind == model.AskActionKind.open) {
          _w.onOpenItem?.call(_w.item.id);
        }
        return;
      case model.AskKind.approval:
      case model.AskKind.question:
      case model.AskKind.intake:
      case model.AskKind.pull:
      case model.AskKind.reviewDraft:
      case model.AskKind.network:
      case model.AskKind.budgetPaused:
      case model.AskKind.plans:
        return;
    }
  }

  /// A work item's four asks are drawn with the kit's existing kinds (F6):
  /// the card's title and body say what is being decided.
  static AskKind _kind(model.AskKind kind) => switch (kind) {
    model.AskKind.approvalDraft => AskKind.approval,
    model.AskKind.decision => AskKind.decision,
    model.AskKind.recovery => AskKind.decision,
    model.AskKind.completion => AskKind.decision,
    model.AskKind.planChange => AskKind.decision,
    model.AskKind.approval => AskKind.approval,
    model.AskKind.question => AskKind.question,
    model.AskKind.intake => AskKind.intake,
    model.AskKind.pull => AskKind.pull,
    model.AskKind.reviewDraft => AskKind.review,
    model.AskKind.network => AskKind.network,
    model.AskKind.budgetPaused => AskKind.budgetPaused,
    model.AskKind.plans => AskKind.decision,
  };
}

/// How long ago [since] was, against [now], in the design system's short form.
String relativeAgeWords(DateTime now, DateTime since) {
  final delta = now.difference(since);
  if (delta.inMinutes < 1) return 'now';
  if (delta.inMinutes < 60) return '${delta.inMinutes}m';
  if (delta.inHours < 24) return '${delta.inHours}h';
  return '${delta.inDays}d';
}

/// The person's unsaved work on an item's asks: what they are typing and
/// which commands are in flight.
///
/// It belongs to the item's screen rather than to the card that draws an
/// ask: a worker drill-in rebuilds the body, and the answer being typed must
/// still be there on the way back.
class WorkItemAskDraft extends ChangeNotifier {
  /// The words being written for a decision or a recovery.
  final TextEditingController answer = TextEditingController();

  final Set<String> _pending = {};
  int _version = -1;
  bool _disposed = false;

  /// Whether [askID]'s command is in flight.
  bool isPending(String askID) => _pending.contains(askID);

  /// Acknowledges a command at once (design-system.md §7).
  void begin(String askID) {
    if (_pending.add(askID) && !_disposed) notifyListeners();
  }

  /// The command has finished: it is no longer pending.
  ///
  /// A command can outlive the screen that started it — the person leaves the
  /// item while an answer is sending — so this never notifies a draft that has
  /// already been disposed.
  void end(String askID) {
    if (_pending.remove(askID) && !_disposed) notifyListeners();
  }

  /// Forgets what was in flight when the item itself moved: a new version has
  /// answered it. It does not notify, because it runs while the item's widget
  /// is already rebuilding.
  void settle(int version) {
    if (_version == version) return;
    _version = version;
    _pending.clear();
  }

  @override
  void dispose() {
    _disposed = true;
    answer.dispose();
    super.dispose();
  }
}
