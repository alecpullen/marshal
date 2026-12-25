import '../client/contract.g.dart';

/// Why a work item's Merge and complete is drawn disabled: the item holds no
/// open pull request at a reviewed identity for the bridge to merge.
const noMergeTargetNote =
    'This work item has no open pull request at a reviewed head to merge yet';

/// The run choices a merge can record about the item's own run, in the bridge's
/// words (web/bridge/factory_completion_batch.go).
///
/// The item page asks which one the person means whenever the run is active at
/// the moment of Merge, and offers stopping first: a merge finishes a reviewed
/// item, so a run that keeps going is the answer that has to be chosen rather
/// than assumed (factory reliability, finding 3). The bridge refuses a batch
/// that leaves an active run undecided, so a merge with no active run records
/// none at all.
const mergeRunStop = 'request_stop';
const mergeRunContinue = 'continue';

/// Why a merge of an item whose run is still working is not sent: the person
/// has not said what happens to that run, and the bridge refuses a batch that
/// leaves an active run undecided.
const noMergeRunChoiceNote =
    'This work item\u2019s run is still working: say whether the merge stops it';

/// The reviewed pull request a work item's merge names (F6 decision 5).
///
/// It is the identity the bridge checks the batch against: the forge's id for
/// the pull request (or the node id, which GitHub also gives), the head
/// someone reviewed, and the base it lands on.
class MergeTarget {
  const MergeTarget({
    required this.repoID,
    required this.number,
    required this.nodeID,
    required this.forgeID,
    required this.headSHA,
    required this.baseRef,
  });

  final String repoID;
  final int number;
  final String nodeID;

  /// The forge's own id for the pull request, which is what the bridge keys a
  /// reviewed merge by. It is empty only for a record that carries a node id
  /// alone.
  final String forgeID;
  final String headSHA;
  final String baseRef;

  @override
  String toString() => 'MergeTarget($repoID#$number $headSHA → $baseRef)';
}

/// The pull request [item]'s merge names, or null when it holds none.
///
/// The item's own record is the only place a reviewed identity lives: a pull
/// request's forge id, `nodeId`, `headSha` and `baseRef` read together from one
/// linked entry, never assembled from separate observations, so a merge cannot
/// name a head the item never linked. The repo is the item's own configured
/// one, which is what the bridge compares a reviewed step against.
///
/// It is null when no linked pull request is open, non-draft, and complete
/// enough to name — the bridge refuses a pull request with no identity (400)
/// and a review that no longer describes its pull request (409), so a surface
/// with no identity disables the control instead of posting something that must
/// fail.
MergeTarget? mergeTargetOf(FactoryItem item) {
  final repoID = item.repoID.trim();
  if (repoID.isEmpty) return null;
  for (final pr in item.pRs) {
    if (pr.state != 'open' || pr.draft) continue;
    final forgeID = (pr.forgeID ?? '').trim();
    final nodeID = pr.nodeID.trim();
    if ((forgeID.isEmpty && nodeID.isEmpty) ||
        pr.headSHA.trim().isEmpty ||
        pr.baseRef.trim().isEmpty) {
      continue;
    }
    return MergeTarget(
      repoID: repoID,
      number: pr.number,
      nodeID: nodeID,
      forgeID: forgeID,
      headSHA: pr.headSHA,
      baseRef: pr.baseRef,
    );
  }
  return null;
}

/// The steps that start or continue a worker's turn: the work the bridge hands
/// to an agent, which is the only thing a merge has to account for.
///
/// Every other step the bridge journals — park, set_ready, set_draft, publish,
/// seed, create_pr, restack, update, stack — moves the item between turns or
/// tidies its pull request. One of those being prepared is a step waiting for
/// the scheduler, not a run anybody is in, so it is not listed here.
const turnEffectKinds = {'spawn', 'resume', 'implement', 'review'};

/// Whether [item]'s own run is still active, judged from what the item holds:
/// the bridge's `factoryBatchRunActive` (web/bridge/factory_completion_batch.go),
/// so the app names the run choice the bridge will demand instead of posting a
/// command it answers 409.
///
/// A run is active while a worker is in a turn, judged by the effects alone:
/// one of [turnEffectKinds] is dispatched. A step merely prepared waits for the
/// scheduler and is nobody's turn yet — the merge of a reviewed item usually
/// finds the park and set_ready steps that follow its review prepared, and
/// neither is work a person has to decide about (factory reliability, finding
/// 3).
bool runActiveOfItem(FactoryItem item) {
  if (item.state == 'draft' ||
      item.state == 'discarded' ||
      item.state == 'closed' ||
      item.state == 'stopped') {
    return false;
  }
  for (final effect in item.effects) {
    if (effect.status != 'dispatched') continue;
    if (!turnEffectKinds.contains(effect.kind)) continue;
    return true;
  }
  return false;
}
