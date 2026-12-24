// Where a work item stands in being merged: the one rule every list, count and
// page reads, so a merge in flight never moves a row (design-system.md §9).
//
// From the moment the merge is asked for until the item has settled as merged,
// it stays listed under Ready to merge. The bridge's status, the item and its
// completion record arrive at different moments, so nothing here lets one of
// them move the item on its own.

import '../client/contract.g.dart';
import 'work_item_model.dart' show completionReceiptOf, stoppedMergeOf;

/// How far a merge the person can see has got.
enum MergePhase {
  /// Asked for, and the factory is merging it.
  merging,

  /// Asked for, behind another merge on the same host.
  waiting,

  /// Merged: the row says so for a moment where it is.
  merged,

  /// Merged: the row is leaving Ready to merge.
  leaving,

  /// Merged: the row has just arrived under Merged today. It is no longer a
  /// merge to anyone but the list that draws the arrival.
  arrived;

  /// Whether the item is still listed where it was when the merge was asked
  /// for.
  bool get holds => this != arrived;

  /// What the row says while the phase holds it.
  String get words => switch (this) {
    merging => mergingWords,
    waiting => mergeWaitingWords,
    merged || leaving || arrived => mergedWords,
  };
}

const mergingWords = 'Merging\u2026';
const mergeWaitingWords = 'Waiting its turn to merge';
const mergedWords = 'Merged';

/// Whether the bridge is driving a merge of [item].
bool mergeBatchActive(FactoryItem item) =>
    item.completion?.batch?.state == 'active';

/// The phase that holds [item] where it is, or null when no merge does.
///
/// [known] is what the store knows beyond the item: a press whose answer has
/// not come back, a turn behind another merge, or a merge just confirmed. A
/// hold or a decision is the person's to answer, and wins over all of them.
MergePhase? mergePhaseOf(FactoryItem item, {MergePhase? known}) {
  if (item.hold != null || item.decision != null) return null;
  if (known != null) return known.holds ? known : null;
  return mergeBatchActive(item) ? MergePhase.merging : null;
}

/// Whether [item] is merged and its completion recorded, though it is not yet
/// closed: whatever the status beside it still says, nothing is left to do.
bool mergeLanded(FactoryItem item) {
  if (item.decision != null) return false;
  if (item.state != 'ready' && item.state != 'stopping') return false;
  final receipt = completionReceiptOf(item);
  return receipt != null && receipt.merged && receipt.complete;
}

/// Whether [item]'s pull request is merged, as far as its record says.
bool itemIsMerged(FactoryItem item) {
  final receipt = completionReceiptOf(item);
  if (receipt != null) return receipt.merged;
  return item.pRs.any((pr) => pr.state == 'merged');
}

/// Whether the merge the person asked for did not go through and is still
/// theirs to look at. A pull request whose head has moved since (a conflict
/// repaired) is ready to be tried again, not failed.
bool mergeFailed(FactoryItem item) {
  if (item.state != 'ready' || item.decision != null || item.hold != null) {
    return false;
  }
  final stopped = stoppedMergeOf(item);
  if (stopped == null) return false;
  final step = item.completion!.batch!.steps.firstWhere(
    (step) => step.number == stopped.number,
  );
  final head = item.pRs
      .where((pr) => pr.number == stopped.number)
      .lastOrNull
      ?.headSHA;
  return head == null || head.isEmpty || head == step.headSHA;
}

/// Whether [item]'s merge has not started because another one on its host has:
/// the bridge drives one step at a time.
bool mergeWaitsTurn(FactoryItem item, Iterable<FactoryItem> hostItems) {
  final batch = item.completion?.batch;
  if (batch == null || batch.state != 'active') return false;
  bool started(FactoryMergeBatch batch) =>
      batch.steps.any((step) => step.state != 'unattempted');
  if (started(batch)) return false;
  return hostItems.any((other) {
    final theirs = other.completion?.batch;
    return other.id != item.id &&
        theirs != null &&
        theirs.state == 'active' &&
        started(theirs);
  });
}

/// When [item] became ready, from its own journal: the time the bridge dates a
/// ready item's wait from, so a row keeps its place while its status says
/// something else.
DateTime? readySinceOf(FactoryItem item) {
  for (final event in item.history.reversed) {
    if (event.kind != 'effect_completed' || event.message != 'set_ready') {
      continue;
    }
    final at = DateTime.tryParse(event.at);
    return at != null && at.year > 1 ? at : null;
  }
  return null;
}
