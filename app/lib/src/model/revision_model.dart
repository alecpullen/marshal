import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;
import 'work_item_model.dart' show isHistoricalItem;

export '../client/contract.g.dart'
    show
        FactoryAcceptanceCriterion,
        FactoryResolvedAcceptanceCriterion,
        FactoryVerificationProfileView;

/// A plan revision being written (F6 decision 6, F6 plan 1 task 5): the plan
/// that was approved, the plan as it is proposed, and what sending it did.
///
/// A proposal names the revision and hash it was written against, so one made
/// against a plan that has since moved is refused instead of silently
/// rebasing. The model holds no transport: the screen hands it the one call it
/// makes, and the store builds the command.
class RevisionModel extends ChangeNotifier {
  RevisionModel({
    required this.approved,
    required this.spec,
    required this.baseRevision,
    required this.baseHash,
    required this.submit,
    this.activeCriteria = const [],
    this.profiles = const [],
    this.submitWithCriteria,
  }) : proposal = approved,
       _criteria = [
         for (final criterion in activeCriteria)
           FactoryAcceptanceCriterion(
             id: criterion.id,
             assertion: criterion.assertion,
             profile: criterion.profile,
             caseID: criterion.caseID,
             mode: criterion.mode,
           ),
       ];

  /// The plan that is in force, which the proposal is shown against.
  final String approved;

  /// The specification the proposal carries unchanged.
  final String spec;

  /// The approved revision and its hash: what the proposal names as its base.
  final int baseRevision;
  final String baseHash;

  /// Sends the proposal. The screen supplies it, so the model never touches a
  /// client (F1's boundary).
  final Future<void> Function(String plan) submit;

  /// Sends the proposal together with the acceptance criteria it changes. When
  /// the criteria did not move, [submit] is the one call made, so a route that
  /// does not carry criteria still receives the request it always did.
  final Future<void> Function(
    String plan,
    List<FactoryAcceptanceCriterion> criteria,
  )?
  submitWithCriteria;

  /// The criteria the active approval froze, which the proposal is shown
  /// against.
  final List<FactoryResolvedAcceptanceCriterion> activeCriteria;

  /// The host-advertised verification profiles a case or mode may select from.
  final List<FactoryVerificationProfileView> profiles;

  /// The plan as it is proposed.
  String proposal;

  final List<FactoryAcceptanceCriterion> _criteria;

  bool _sending = false;
  String? _error;
  bool _disposed = false;

  /// The criteria as they would be approved if this proposal activates.
  List<FactoryAcceptanceCriterion> get proposedCriteria =>
      List.unmodifiable(_criteria);

  /// The host-advertised profile named [name], or null when there is none.
  FactoryVerificationProfileView? profileNamed(String name) {
    for (final profile in profiles) {
      if (profile.name == name) return profile;
    }
    return null;
  }

  /// Whether [profileName] can run a required criterion: the host advertised
  /// it and reports it available. Until execution capability exists only
  /// observation is accepted in drafts and approval refuses required criteria
  /// that cannot run.
  bool canUseRequiredMode(String profileName) =>
      profileNamed(profileName)?.available ?? false;

  /// Whether the proposal says anything the approved plan does not.
  bool get changed => proposal.trim() != approved.trim() || criteriaChanged;

  /// Whether the proposed criteria differ from the approved ones in any field
  /// a person reviews: identity, assertion, profile, case or mode.
  bool get criteriaChanged {
    if (_criteria.length != activeCriteria.length) return true;
    for (var n = 0; n < _criteria.length; n++) {
      final next = _criteria[n];
      final current = activeCriteria[n];
      if (next.id != current.id ||
          next.assertion != current.assertion ||
          next.profile != current.profile ||
          next.caseID != current.caseID ||
          next.mode != current.mode) {
        return true;
      }
    }
    return false;
  }

  /// The active criterion [id], or null when the approval froze none by that
  /// id.
  FactoryResolvedAcceptanceCriterion? activeCriterion(String id) {
    for (final criterion in activeCriteria) {
      if (criterion.id == id) return criterion;
    }
    return null;
  }

  /// Whether the proposal is being sent.
  bool get sending => _sending;

  /// Why the last send failed, in the bridge's own words.
  String? get error => _error;

  /// Whether it can be sent: it must say something, and something different.
  bool get canSend => changed && proposal.trim().isNotEmpty && !_sending;

  /// Replaces the proposed plan.
  void change(String plan) {
    if (plan == proposal) return;
    proposal = plan;
    _error = null;
    notifyListeners();
  }

  /// Changes the mode of one criterion. A required mode is only kept when the
  /// host reports that criterion's profile available.
  void setCriterionMode(String id, String mode) {
    final at = _criteria.indexWhere((criterion) => criterion.id == id);
    if (at < 0) return;
    final current = _criteria[at];
    var next = mode;
    if (next == 'required' && !canUseRequiredMode(current.profile)) {
      next = 'observe';
    }
    if (current.mode == next) return;
    _criteria[at] = FactoryAcceptanceCriterion(
      id: current.id,
      assertion: current.assertion,
      profile: current.profile,
      caseID: current.caseID,
      mode: next,
    );
    _error = null;
    notifyListeners();
  }

  /// Changes the stable case of one criterion.
  void setCriterionCase(String id, String caseID) {
    final at = _criteria.indexWhere((criterion) => criterion.id == id);
    if (at < 0) return;
    final current = _criteria[at];
    if (current.caseID == caseID) return;
    _criteria[at] = FactoryAcceptanceCriterion(
      id: current.id,
      assertion: current.assertion,
      profile: current.profile,
      caseID: caseID,
      mode: current.mode,
    );
    _error = null;
    notifyListeners();
  }

  /// Sends the proposal. A failure keeps the text so it can be corrected and
  /// sent again.
  Future<void> send() async {
    if (!canSend) return;
    _sending = true;
    _error = null;
    notifyListeners();
    try {
      if (criteriaChanged && submitWithCriteria != null) {
        await submitWithCriteria!(proposal, proposedCriteria);
      } else {
        await submit(proposal);
      }
    } catch (error) {
      _error = describeFailure(error);
    } finally {
      _sending = false;
      if (!_disposed) notifyListeners();
    }
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// One plan change on the item (plan change review plan, D6): the plan in
/// force, the plan proposed as it would replace it, and what the person is
/// being asked to decide.
///
/// It is read from the item the page already holds — the journal carries every
/// proposal — so a card never costs a second read, and a proposal the bridge
/// has not named still shows. [planChangeOf] picks the one proposal still in
/// play: one the person already answered is history, and a plan change that is
/// authorized but not yet applied says so rather than claiming to wait.
@immutable
class PlanChangeView {
  const PlanChangeView({
    required this.id,
    required this.version,
    required this.baseRevision,
    required this.baseHash,
    required this.candidateHash,
    required this.status,
    required this.assessmentState,
    this.assessment,
    required this.createdBy,
    required this.createdAt,
    required this.approved,
    required this.proposed,
    this.approvedSpec = '',
    this.proposedSpec = '',
    this.reason = '',
  });

  /// The proposal's id: what every revision command names.
  final String id;

  /// The version an authorization, rejection or withdrawal names, so a
  /// command from a stale card is refused rather than applied to a proposal
  /// that moved.
  final int version;

  /// The approved revision the candidate was written against, and its hash.
  final int baseRevision;
  final String baseHash;

  /// The hash binding the exact candidate bytes.
  final String candidateHash;

  /// The proposal's own word for where it is: proposed,
  /// awaiting_authorization or authorized.
  final String status;

  /// How the assessment ended: not_requested, pending, assessing, assessed,
  /// unavailable, uncertain or failed.
  final String assessmentState;

  /// The planner's judgement, when one was recorded. The shipped daemon wires
  /// no planner, so a proposal's assessment is `unavailable` and the person
  /// chooses the routing and the strategy themselves.
  final FactoryRevisionAssessment? assessment;

  /// Who proposed the change, and when.
  final String createdBy;
  final DateTime? createdAt;

  /// The plan in force, and the plan as it is proposed.
  final String approved;
  final String proposed;

  /// The specification in force, and the specification as it is proposed.
  final String approvedSpec;
  final String proposedSpec;

  /// Why the change is proposed, in one or two sentences, empty when nobody
  /// said. It is shown to the person and never part of the candidate hash.
  final String reason;

  /// The thread that proposed the change, when a thread did
  /// (`thread:<id>`).
  String? get proposedByThreadId {
    const prefix = 'thread:';
    final who = createdBy.trim();
    if (!who.startsWith(prefix)) return null;
    final id = who.substring(prefix.length).trim();
    return id.isEmpty ? null : id;
  }

  /// The changed lines of the specification, or empty when it did not change.
  String get specDiff => planChangeDiff(approvedSpec, proposedSpec);

  /// Whether the person still has this change to decide.
  bool get awaitingPerson =>
      status == 'proposed' || status == 'awaiting_authorization';

  /// Whether the person authorized it and the running work has not reached
  /// its safe boundary yet: the change applies at the item's next step.
  bool get authorizedNotApplied => status == 'authorized';

  /// The changed lines between the approved plan and the proposed one, as a
  /// unified diff, or empty when they say the same thing.
  String get diff => planChangeDiff(approved, proposed);

  /// What the assessment says, in words. An assessment that never ran — which
  /// is every proposal on a daemon with no planner — reads as "not assessed"
  /// rather than as a judgement nobody made.
  String get assessmentWords =>
      planAssessmentWords(assessmentState, assessment);

  /// The routing the assessment recommends, or null when there is none to
  /// follow: an assessment that never ran recommends nothing, and the person's
  /// own default stands.
  String? get recommendedRouting =>
      assessmentState == 'assessed' ? assessment?.recommendation : null;

  /// The strategy the assessment recommends, under the same rule.
  String? get recommendedStrategy =>
      assessmentState == 'assessed' ? assessment?.strategy : null;

  /// One line about where the change stands, and what the person is asked.
  String get stateWords => switch (status) {
    'authorized' => 'Authorized; it applies at the item’s next step',
    'proposed' || 'awaiting_authorization' => 'Waiting for you',
    _ => 'Proposed',
  };

  /// The proposal still in play on [item], or null when the item has none.
  ///
  /// The newest proposal that is proposed, awaiting authorization or
  /// authorized is the one being asked about: a rejected, superseded,
  /// activated or followed-up proposal is history, and the page's Plan tab
  /// lists every one of them.
  static PlanChangeView? of(FactoryItem item) {
    final approval = item.approvals.isEmpty ? null : item.approvals.last;
    final proposals = item.proposals ?? const <FactoryRevisionProposal>[];
    for (var n = proposals.length - 1; n >= 0; n--) {
      final proposal = proposals[n];
      switch (proposal.status) {
        case 'proposed' || 'awaiting_authorization' || 'authorized':
          break;
        default:
          continue;
      }
      return PlanChangeView(
        id: proposal.id,
        version: proposal.version,
        baseRevision: proposal.baseRevision,
        baseHash: proposal.baseHash,
        candidateHash: proposal.candidateHash,
        status: proposal.status,
        assessmentState: proposal.assessmentState,
        assessment: proposal.assessment,
        createdBy: proposal.createdBy,
        createdAt: DateTime.tryParse(proposal.createdAt),
        // The plan in force is the active approval's, which a draft that was
        // never approved reads from its own text.
        approved: approval?.plan ?? item.draft.plan,
        proposed: proposal.plan,
        approvedSpec: approval?.spec ?? item.draft.spec,
        proposedSpec: proposal.spec,
        reason: (proposal.reason ?? '').trim(),
      );
    }
    return null;
  }
}

/// The plan change on one item that waits for the person's authorization: who
/// proposed it, and when.
typedef PlanChangeWaiting = ({String createdBy, DateTime? createdAt});

/// The plan change still waiting for the person on [item], or null. It is the
/// one rule the Floor's card and its *Waiting on you* row both read.
///
/// The journal's own proposals answer when [item] carries them, so a change
/// the person just authorized, rejected or withdrew stops waiting at once,
/// before the next status read. A list reads summaries, which leave the
/// proposals out: there the bridge's [status] names the pending change.
PlanChangeWaiting? planChangeWaitingOn(
  FactoryItem item,
  FactoryItemStatus? status,
) {
  if (isHistoricalItem(item)) return null;
  final pending = status?.pendingRevision;
  final proposals = item.proposals ?? const <FactoryRevisionProposal>[];
  // A pending change the journal at hand does not hold is newer than it.
  if (pending != null && !proposals.any((each) => each.id == pending.id)) {
    return (
      createdBy: pending.createdBy ?? '',
      createdAt: DateTime.tryParse(pending.createdAt),
    );
  }
  final change = PlanChangeView.of(item);
  if (change == null || !change.awaitingPerson) return null;
  return (createdBy: change.createdBy, createdAt: change.createdAt);
}

/// The changed lines between [approved] and [proposed], as the unified diff the
/// kit's `DiffView` draws.
///
/// The change is one block: the lines the two plans share at each end are the
/// context, and what lies between them is what the person is deciding about.
/// A plan that says what the approved one says has no changed lines at all.
String planChangeDiff(String approved, String proposed) {
  final before = _planLines(approved);
  final after = _planLines(proposed);
  var head = 0;
  while (head < before.length &&
      head < after.length &&
      before[head] == after[head]) {
    head++;
  }
  var tail = 0;
  while (tail < before.length - head &&
      tail < after.length - head &&
      before[before.length - 1 - tail] == after[after.length - 1 - tail]) {
    tail++;
  }
  final removed = before.sublist(head, before.length - tail);
  final added = after.sublist(head, after.length - tail);
  if (removed.isEmpty && added.isEmpty) return '';
  final diff = StringBuffer()
    ..writeln(
      '@@ -${head + 1},${removed.length} +${head + 1},${added.length} @@',
    );
  for (final line in removed) {
    diff.writeln('-$line');
  }
  for (final line in added) {
    diff.writeln('+$line');
  }
  return diff.toString();
}

/// The lines of a plan, without the final newline's empty line.
List<String> _planLines(String text) {
  final lines = text.split('\n');
  if (lines.isNotEmpty && lines.last.isEmpty) lines.removeLast();
  return lines;
}

/// What an assessment state says in words (plan change review plan, task 2),
/// with the recommendation beside it when a planner did judge the change.
///
/// The shipped daemon has no plan-revision planner, so a proposal's assessment
/// ends `unavailable`: it reads as "not assessed" and the person chooses the
/// routing and the strategy themselves.
String planAssessmentWords(
  String state,
  FactoryRevisionAssessment? assessment,
) {
  switch (state) {
    case 'assessed':
      final recommendation = _routingWords(assessment?.recommendation ?? '');
      final strategy = _strategyWords(assessment?.strategy ?? '');
      final words = [
        if (recommendation.isNotEmpty) recommendation,
        if (strategy.isNotEmpty) strategy,
      ].join(', ');
      return words.isEmpty ? 'Assessed' : 'Assessed: $words';
    case 'pending' || 'assessing':
      return 'Being assessed';
    case 'failed':
      return 'The assessment failed';
    case 'uncertain':
      return 'The assessment did not finish';
    default:
      // not_requested and unavailable are the same answer to a person: nobody
      // has judged this change, so there is nothing to defer to.
      return 'Not assessed';
  }
}

/// The routing an authorization defaults to when the assessment recommends
/// nothing: amend the running work, at a safe point.
const planChangeDefaultRouting = 'amend';
const planChangeDefaultStrategy = 'wait_safe';

/// What a routing means, in one sentence (plan change review plan, task 3):
/// each choice the person can make says what it does.
String planRoutingSentence(String routing) => switch (routing) {
  'amend' =>
    'Amend: the running work takes the new plan at its next safe point.',
  'follow_up' =>
    'Follow up: the running work keeps this plan, and the change becomes its '
        'own draft.',
  _ => '',
};

/// What a strategy means, in one sentence.
String planStrategySentence(String strategy) => switch (strategy) {
  'wait_safe' => 'Wait for a safe point: nothing is interrupted mid-turn.',
  'interrupt' =>
    'Interrupt the turn: the worker stops and picks up the new plan.',
  'hold' => 'Hold the change: it waits until the work is idle.',
  _ => '',
};

/// The short label of a routing, for a choice row.
String planRoutingLabel(String routing) => switch (routing) {
  'amend' => 'Amend',
  'follow_up' => 'Follow up',
  _ => routing,
};

/// The short label of a strategy, for a choice row.
String planStrategyLabel(String strategy) => switch (strategy) {
  'wait_safe' => 'Wait for a safe point',
  'interrupt' => 'Interrupt',
  'hold' => 'Hold',
  _ => strategy,
};

String _routingWords(String routing) => switch (routing) {
  'amend' => 'amends the work',
  'follow_up' => 'becomes a follow-up',
  _ => '',
};

String _strategyWords(String strategy) => switch (strategy) {
  'wait_safe' => 'waits for a safe point',
  'interrupt' => 'interrupts the turn',
  'hold' => 'holds until idle',
  _ => '',
};
