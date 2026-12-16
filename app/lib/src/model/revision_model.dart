import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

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
  }) : proposal = approved;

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

  /// The plan as it is proposed.
  String proposal;

  bool _sending = false;
  String? _error;
  bool _disposed = false;

  /// Whether the proposal is being sent.
  bool get sending => _sending;

  /// Why the last send failed, in the bridge's own words.
  String? get error => _error;

  /// Whether the proposal says anything the approved plan does not.
  bool get changed => proposal.trim() != approved.trim();

  /// Whether it can be sent: it must say something, and something different.
  bool get canSend => changed && proposal.trim().isNotEmpty && !_sending;

  /// Replaces the proposed plan.
  void change(String plan) {
    if (plan == proposal) return;
    proposal = plan;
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
      await submit(proposal);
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
      );
    }
    return null;
  }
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
