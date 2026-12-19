import '../client/contract.g.dart';

/// What changed on a work item between [before], the copy a person pressed a
/// button on, and [after], the item as the bridge holds it now, in words for
/// that person. It is the answer to "this changed while you were deciding":
/// said as what happened, so the screen that is now showing the live item does
/// not leave the person to work out why their button did nothing.
///
/// It answers null when nothing in the item it can name differs, or when there
/// is no [before] to compare to; the caller says the general words then.
String? changeWords(FactoryItem? before, FactoryItem after) {
  if (before == null) return _stateWords(after);
  if (before.state != after.state) return _stateWords(after);
  final was = before.decision;
  final now = after.decision;
  if (was != null && now == null) return 'The decision was already answered.';
  if (was?.id != now?.id && now != null) {
    return 'It now needs a different decision.';
  }
  if (_criteriaWords(before) != _criteriaWords(after)) {
    return 'The acceptance verification changed.';
  }
  final done = _complete(after);
  if (done != _complete(before)) {
    return done ? 'It was marked complete.' : 'It was reopened.';
  }
  final batch = after.completion?.batch;
  if (batch != null &&
      batch.state == 'active' &&
      before.completion?.batch?.id != batch.id) {
    return 'A merge is already under way.';
  }
  if (after.pRs.length != before.pRs.length) {
    return 'Its pull request changed.';
  }
  if (_ocrMovement(before) != _ocrMovement(after)) {
    return 'The review comparison changed.';
  }
  return null;
}

/// The OCR repair range and comparison as the item holds them, in a comparable
/// form, so a movement said as what changed never changes the gate.
String _ocrMovement(FactoryItem item) {
  if (item.rounds.isEmpty) return '';
  final run = item.rounds.last.ocrRun;
  if (run == null) return '';
  final c = run.comparison;
  return [
    run.ocrBaseSHA ?? '',
    run.ocrHeadSHA ?? '',
    c?.state ?? '',
    c?.beforeSessionID ?? '',
    c?.afterSessionID ?? '',
    '${c?.new_?.length ?? 0}',
    '${c?.persisting?.length ?? 0}',
    '${c?.resolved?.length ?? 0}',
    '${c?.notReviewed?.length ?? 0}',
  ].join(':');
}

bool _complete(FactoryItem item) => item.completion?.status == 'complete';

/// The acceptance evidence as the item holds it, in a comparable form: the
/// criterion, verdict and candidate identity of each recorded evaluation, so a
/// result that became current, stale or different is said as what changed.
String _criteriaWords(FactoryItem item) => [
  for (final ev in item.verification ?? const <FactoryCriterionEvidence>[])
    '${ev.id}:${ev.verdict ?? ''}:${ev.headSHA ?? ''}:${ev.treeSHA ?? ''}:'
        '${ev.approvalRevision ?? 0}:${ev.profileDigest ?? ''}:${ev.caseID ?? ''}',
].join(',');

/// Where the item is now, as the thing that happened to it.
String _stateWords(FactoryItem item) {
  final merged = item.pRs.isNotEmpty && item.pRs.last.state == 'merged';
  return switch (item.state) {
    'closed' => merged ? 'It was merged and closed.' : 'It was closed.',
    'stopped' => 'It was stopped.',
    // A discarded draft did not close and was not stopped: it never ran, and
    // the person threw it away (factory-authoring 1 D1).
    'discarded' => 'It was discarded.',
    'stopping' => 'It is stopping.',
    'ready' => 'It is ready to finish.',
    'checking' => 'It moved to checks.',
    'reviewing' => 'It moved to review.',
    'implementing' || 'repairing' => 'It went back to implementing.',
    'needs_input' => 'It now needs you.',
    'recovering' => 'It is recovering.',
    'queued' => 'It was queued.',
    'draft' => 'It is a draft again.',
    _ => 'It is now ${item.state}.',
  };
}
