import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_store.dart';

/// What a factory worker's transcript is about, read from its work item and
/// never from the prompt's text (docs/studio-transcripts T7, T16).
@immutable
class FactoryJob {
  const FactoryJob({
    required this.itemID,
    required this.host,
    required this.title,
    this.sentence,
    this.plan = '',
    this.spec = '',
    this.round,
    this.findings,
  });

  final String itemID;
  final String host;

  /// "Review R6, round 1".
  final String title;

  /// What the role does, in one sentence; null for a role this build has no
  /// words for.
  final String? sentence;

  /// The approved plan, and the spec beside it; empty when the item has none.
  final String plan;
  final String spec;

  /// The round [title] names, or null when the worker's turns were in more
  /// than one.
  final int? round;

  /// The findings the item's round recorded for this worker's review, or null
  /// when no round holds one.
  final List<JobFinding>? findings;
}

/// One recorded finding of a review.
@immutable
class JobFinding {
  const JobFinding({
    required this.severity,
    required this.title,
    this.detail = '',
    this.file = '',
  });

  /// `blocking`, `should-fix` or `nit`.
  final String severity;
  final String title;
  final String detail;

  /// The file and line, or empty when the finding names none.
  final String file;

  /// Whether a repair has to answer it: every severity but a nit.
  bool get mustFix => severity != 'nit';
}

/// The heading a review's findings give its answer, counted by severity:
/// "2 blocking · 1 should be fixed · 6 nits", leaving out a count of zero.
/// With neither a blocking nor a should-fix finding it says "Nothing must be
/// fixed" beside the nits.
String findingsHeading(List<JobFinding> findings) {
  var blocking = 0;
  var shouldFix = 0;
  var nits = 0;
  for (final finding in findings) {
    if (finding.severity == 'blocking') {
      blocking++;
    } else if (finding.severity == 'nit') {
      nits++;
    } else {
      shouldFix++;
    }
  }
  return [
    if (blocking == 0 && shouldFix == 0)
      'Nothing must be fixed'
    else ...[
      if (blocking > 0) '$blocking blocking',
      if (shouldFix > 0) '$shouldFix should be fixed',
    ],
    if (nits > 0) nits == 1 ? '1 nit' : '$nits nits',
  ].join(' · ');
}

/// The effect kinds that are a turn of a worker.
const _turnKinds = {'spawn', 'resume', 'implement', 'describe', 'review'};

/// The item's short name: what stands before the first colon when that is one
/// short word ("R6"), else the whole title.
String _shortName(String title) {
  final colon = title.indexOf(':');
  if (colon <= 0) return title;
  final head = title.substring(0, colon);
  return head.length <= 12 && !head.contains(' ') ? head : title;
}

/// The job of the worker whose agent or session id is [session] on [item], or
/// null when the item holds no such worker.
FactoryJob? factoryJobOf(FactoryItem item, String host, String session) {
  final worker = item.workers
      .where((w) => w.sessionID == session || w.agentID == session)
      .lastOrNull;
  if (worker == null) return null;
  final turns = [
    for (final effect in item.effects)
      if (_turnKinds.contains(effect.kind) &&
          (effect.id == worker.spawnEffectID ||
              effect.worker?.agentID == worker.agentID))
        effect,
  ];
  final rounds = {
    for (final effect in turns)
      if (effect.round > 0) effect.round,
  };
  final round = rounds.length == 1 ? rounds.single : null;

  List<JobFinding>? findings;
  final reviews = {
    for (final effect in turns)
      if (effect.kind == 'review') effect.id,
  };
  for (final each in item.rounds) {
    final review = each.review;
    if (review == null ||
        review.outcome != 'complete' ||
        !reviews.contains(review.operationID)) {
      continue;
    }
    findings = [
      for (final finding in review.findings)
        JobFinding(
          severity: finding.severity,
          title: finding.title,
          detail: (finding.body ?? '').trim().split('\n').first,
          file: [
            if ((finding.path ?? '').isNotEmpty) finding.path!,
            if ((finding.path ?? '').isNotEmpty && (finding.line ?? 0) > 0)
              '${finding.line}',
          ].join(':'),
        ),
    ];
  }

  final name = _shortName(item.title.trim().isEmpty ? item.id : item.title);
  final (verb, sentence) = switch (worker.role) {
    'reviewer' => (
      'Review',
      'Check the finished change against its approved plan and report what '
          'must be fixed.',
    ),
    'implementer' => (
      'Implement',
      'Carry out the approved plan on the item’s branch.',
    ),
    'planner' => ('Plan', 'Write the plan for this item.'),
    _ => (worker.role, null),
  };
  final approval = item.approvals.lastOrNull;
  return FactoryJob(
    itemID: item.id,
    host: host,
    title: ['$verb $name', if (round != null) 'round $round'].join(', '),
    sentence: sentence,
    plan: approval?.plan ?? item.draft.plan,
    spec: approval?.spec ?? item.draft.spec,
    round: round,
    findings: findings,
  );
}

/// The item among [factory]'s that holds the worker [session] names, as its
/// host and id, or null when none does.
({String host, String id})? factoryItemOfWorker(
  FactoryStore factory,
  String session,
) {
  if (session.isEmpty) return null;
  for (final host in factory.hosts) {
    for (final item in factory.items(host: host)) {
      if (item.workers.any(
        (w) => w.sessionID == session || w.agentID == session,
      )) {
        return (host: host, id: item.id);
      }
    }
  }
  return null;
}
