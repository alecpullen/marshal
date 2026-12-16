import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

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
