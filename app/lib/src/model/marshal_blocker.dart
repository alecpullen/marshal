// The supervisor's blocker detail (supervisor design D4, plan 07-blocker):
// why one piece of work is blocked, and the exact actions the daemon offers.
//
// It joins one scoped MarshalWork item to the whole Factory record the store
// already holds, the pull request checks the PullsModel already read, and the
// pull request head recorded on the item through stable identities: the proven
// daemon alias, the project's root, the item's host-local id, the repository
// and the pull request number. A PR number alone is never an identity — two
// repositories may both hold a PR 559 — and a failure is current only when the
// observed head is the recorded one.
//
// Nothing here fetches or polls. A retry or reconciliation is an existing
// command on the FactoryStore, reviewed first and revalidated before it is
// dispatched. An unknown result is never retried again: it is reconciled.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart' show FactoryItem, FactoryItemStatus;
import '../client/transport.dart' show BridgeFailure, Unauthorized;
import 'age.dart';
import 'local_time.dart';
import 'factory_store.dart' show FactoryStore;
import 'fleet_store.dart' show describeFailure;
import 'marshal_work.dart'
    show MarshalReadiness, MarshalWork, MarshalWorkEdge, MarshalWorkItem;
import 'pulls_model.dart' show PullCheckState, PullCheckView, PullView;
import 'work_item_model.dart' show nextStepNote, retryNote;

/// What the observed pull request head says about the head recorded on the
/// item.
enum MarshalBlockerHead {
  /// The observed head is the recorded head: a failure on it is current.
  current,

  /// The observed head moved past the recorded one (a force-push while the
  /// work was open): a failure there is never reported as the recorded head's.
  moved,

  /// No matching pull request and recorded head could be compared: nothing is
  /// claimed about a current failure.
  unknown,
}

/// What blocks the work now, kept distinct so an unknown or moved head can
/// never read as a current failure.
enum MarshalBlockerState {
  /// A check failed on the recorded and observed head.
  failingCheck,

  /// The pull request head moved since the item recorded one.
  movedHead,

  /// No pull request and recorded head could be joined.
  unknownHead,

  /// The heads agree and no failed check is observed on the shared head.
  clear,
}

/// One check on the pull request's observed head, as a screen draws it.
@immutable
class MarshalBlockerCheck {
  const MarshalBlockerCheck({
    required this.name,
    required this.state,
    this.logTail,
    this.source,
  });

  final String name;
  final PullCheckState state;

  /// The tail of the failed check's log the detail route filled, or null when
  /// it carried none.
  final String? logTail;

  /// The check's verified http or https source, or null when the record
  /// carries no address this build may open.
  final Uri? source;

  @override
  String toString() => 'MarshalBlockerCheck($name, ${state.name})';
}

/// One work item that needs the blocked item (a reverse dependency link),
/// with why the dependency holds.
@immutable
class MarshalBlockerDependent {
  const MarshalBlockerDependent({
    required this.id,
    required this.instance,
    required this.projectId,
    required this.title,
    required this.reason,
    this.readiness = MarshalReadiness.unknown,
    this.waiting,
    this.missing = false,
  });

  /// The dependent item's host-local id on [instance].
  final String id;

  /// The proven daemon that owns the dependent item.
  final String instance;

  final String projectId;
  final String title;

  /// Why this item depends on the blocked work, or why the link is missing
  /// from this projection.
  final String reason;

  final MarshalReadiness readiness;

  /// The scheduler's waiting reason, when it has one.
  final String? waiting;

  /// Whether the projection does not hold the dependent item: it is named by
  /// the edge and not joined.
  final bool missing;

  @override
  String toString() => 'MarshalBlockerDependent($instance $id, $reason)';
}

/// The item retry the daemon offers, as the review names it before dispatch:
/// the host, project, item, decision and effect the person is confirming.
@immutable
class MarshalBlockerRetry {
  const MarshalBlockerRetry({
    required this.host,
    required this.projectId,
    required this.projectRoot,
    required this.itemId,
    required this.itemTitle,
    required this.decisionId,
    required this.decisionKind,
    required this.decisionReason,
    required this.effectId,
    required this.effectWords,
    required this.expectedVersion,
    required this.rounds,
    required this.merges,
    required this.reason,
  });

  /// The host alias whose daemon holds the item: what the existing retry
  /// command names.
  final String host;

  final String projectId;
  final String projectRoot;
  final String itemId;
  final String itemTitle;

  /// The exact decision the daemon's retry answers.
  final String decisionId;
  final String decisionKind;
  final String decisionReason;

  /// The effect the decision names.
  final String effectId;

  /// What continuing does, when the daemon named the next step.
  final String effectWords;

  /// The item version the review read: the confirmation sends nothing when
  /// the item moved past it.
  final int expectedVersion;

  /// How many more rounds this retry grants: one only when the allowance is
  /// spent and the daemon says a retry must grant one.
  final int rounds;

  /// How many more conflict merges this retry grants: one only at the merge
  /// cap.
  final int merges;

  /// The note the existing retry records as why the work goes on.
  final String reason;

  @override
  String toString() =>
      'MarshalBlockerRetry($host $itemId/$decisionId → $effectId)';
}

/// The reconciliation the daemon offers for an unknown outcome or a recovery
/// decision.
@immutable
class MarshalBlockerReconcile {
  const MarshalBlockerReconcile({
    required this.host,
    required this.projectId,
    required this.projectRoot,
    required this.itemId,
    required this.itemTitle,
    required this.decisionId,
    required this.decisionKind,
    required this.decisionReason,
    required this.effectId,
    required this.effectWords,
    required this.expectedVersion,
  });

  final String host;
  final String projectId;
  final String projectRoot;
  final String itemId;
  final String itemTitle;
  final String decisionId;
  final String decisionKind;
  final String decisionReason;
  final String effectId;
  final String effectWords;
  final int expectedVersion;

  @override
  String toString() => 'MarshalBlockerReconcile($host $itemId/$decisionId)';
}

/// One blocker for one work item, joined from the scoped projection and the
/// stores the caller already holds.
@immutable
class MarshalBlocker {
  const MarshalBlocker({
    required this.itemId,
    required this.instance,
    required this.host,
    required this.projectId,
    required this.projectRoot,
    required this.title,
    required this.state,
    required this.head,
    required this.repo,
    required this.number,
    required this.recordedHeadSha,
    required this.observedHeadSha,
    this.failingCheck,
    this.failureTail,
    this.at,
    this.ageWords,
    this.dependents = const [],
    this.retry,
    this.reconcile,
    this.actionReason,
    this.pullHost = '',
  });

  /// The blocked item's host-local id on [instance].
  final String itemId;

  /// The proven daemon that owns the item.
  final String instance;

  /// The host alias the item was read under.
  final String host;

  final String projectId;
  final String projectRoot;
  final String title;

  /// What blocks the work now.
  final MarshalBlockerState state;

  /// What the observed head says about the recorded head.
  final MarshalBlockerHead head;

  /// The repository and number the pull request is identified by on [host]:
  /// a number alone is never an identity.
  final String repo;
  final int number;

  /// The head recorded on the item's own pull request, when it has one.
  final String recordedHeadSha;

  /// The head the pull request's checks were observed on, when one matched.
  final String observedHeadSha;

  /// The failing check on the current head, or null when there is no current
  /// failure (a moved or unknown head, or a clear head).
  final MarshalBlockerCheck? failingCheck;

  /// The available failure tail, from the pull request detail or the failing
  /// check, or null when neither carried one.
  final String? failureTail;

  /// When the evidence last changed, or null when no source gave a time.
  final DateTime? at;

  /// [at] as a relative age against the caller's clock.
  final String? ageWords;

  /// The work items that need this one, each with its reason.
  final List<MarshalBlockerDependent> dependents;

  /// The item retry the daemon offers, when it is eligible and the outcome
  /// is a known failure.
  final MarshalBlockerRetry? retry;

  /// The reconciliation the daemon offers for a recovery decision whose
  /// outcome is unknown.
  final MarshalBlockerReconcile? reconcile;

  /// Why no item retry or reconciliation is offered, in plain words, or null
  /// when one is offered or the item holds no decision at all.
  final String? actionReason;

  /// The host alias whose pull request matched, or empty when none did.
  final String pullHost;

  /// Whether the current head carries the failure: never true for a moved or
  /// unknown head.
  bool get currentFailure => state == MarshalBlockerState.failingCheck;

  /// The pull request's display identity: `repo#number`.
  String get pullId => repo.isEmpty ? '' : '$repo#$number';

  /// What the blocker status says, in one line.
  String get statusWords => switch (state) {
    MarshalBlockerState.failingCheck =>
      'Checks failing: ${failingCheck?.name ?? 'a check'}',
    MarshalBlockerState.movedHead =>
      'The pull request head moved since the recorded head',
    MarshalBlockerState.unknownHead =>
      'The pull request head is unknown, so a failure is not current',
    MarshalBlockerState.clear =>
      'No failed check is observed on the current head',
  };

  /// Whether a verified source exists to open for the failing check.
  bool get canOpenCheck => failingCheck?.source != null;

  @override
  String toString() =>
      'MarshalBlocker($instance $itemId, ${state.name}, ${head.name})';
}

/// How a reviewed retry or reconciliation ended.
enum MarshalBlockerOutcome {
  /// The reviewed target is no longer what the item holds: nothing was sent.
  stale,

  /// The bridge answered a version conflict: nothing changed.
  conflict,

  /// The daemon refused the action's authority.
  denied,

  /// The bridge refused the command: nothing changed.
  refused,

  /// The command's result is not known: reconcile before retrying again.
  uncertain,

  /// The existing item retry was accepted and the item moved.
  retried,

  /// The existing reconciliation was accepted and the item moved.
  reconciled,
}

/// What one confirmation answered: the outcome and the words a screen shows.
@immutable
class MarshalBlockerResult {
  const MarshalBlockerResult({required this.outcome, required this.words});

  final MarshalBlockerOutcome outcome;
  final String words;

  /// Whether an uncertain result must be reconciled before any further retry.
  bool get needsReconciliation => outcome == MarshalBlockerOutcome.uncertain;

  @override
  String toString() => 'MarshalBlockerResult(${outcome.name}, $words)';
}

/// Joins [item] to the Factory record, the matching pull request and its
/// checks, and the reverse dependency links of [work].
MarshalBlocker buildMarshalBlocker({
  required MarshalWork work,
  required MarshalWorkItem item,
  Iterable<PullView> pulls = const [],
  FactoryStore? factory,
  String host = '',
  DateTime? now,
}) {
  final clock = now ?? DateTime.now();
  final alias = host.trim().isNotEmpty ? host.trim() : item.host.trim();
  final stored = factory == null || alias.isEmpty
      ? null
      : factory.byId(alias, item.id);
  final detail =
      stored == null ||
          (item.projectRoot.isNotEmpty &&
              stored.projectRoot != item.projectRoot)
      ? null
      : stored;
  final status = factory == null || alias.isEmpty
      ? null
      : factory.statusOf(alias, item.id);

  final matched = _matchPull(detail, pulls, alias);
  final pull = matched?.view;
  final recordedHead = matched?.recordedHead ?? '';
  final observedHead = pull?.headSha.trim() ?? '';

  final MarshalBlockerHead head;
  if (pull == null || recordedHead.isEmpty || observedHead.isEmpty) {
    head = MarshalBlockerHead.unknown;
  } else if (recordedHead != observedHead) {
    head = MarshalBlockerHead.moved;
  } else {
    head = MarshalBlockerHead.current;
  }

  PullCheckView? failed;
  if (head == MarshalBlockerHead.current && pull != null) {
    for (final check in pull.checks) {
      if (check.state != PullCheckState.failed) continue;
      failed = check;
      break;
    }
  }
  final MarshalBlockerCheck? failingCheck = failed == null
      ? null
      : MarshalBlockerCheck(
          name: failed.name,
          state: failed.state,
          logTail: _nonEmpty(failed.logTail),
          source: _verifiedSource(failed.url),
        );
  final failureTail = failingCheck == null
      ? null
      : _nonEmpty(pull?.failureTail) ?? _nonEmpty(failed?.logTail);

  final MarshalBlockerState state = switch (head) {
    MarshalBlockerHead.unknown => MarshalBlockerState.unknownHead,
    MarshalBlockerHead.moved => MarshalBlockerState.movedHead,
    MarshalBlockerHead.current =>
      failingCheck == null
          ? MarshalBlockerState.clear
          : MarshalBlockerState.failingCheck,
  };

  final at = pull?.updatedAt ?? item.updatedAt;
  final ageWords = at == null ? null : relativeAge(at, clock);

  final dependents = _dependentsOf(work, item);

  final decision = detail?.decision;
  final actions = status?.actions ?? const <String>[];
  MarshalBlockerRetry? retry;
  MarshalBlockerReconcile? reconcile;
  String? actionReason;

  if (detail != null && decision != null && alias.isNotEmpty) {
    final effectWords =
        nextStepNote(status?.next ?? '', status?.nextRound ?? 0) ?? '';
    if (decision.kind == 'recovery') {
      if (actions.contains('reconcile')) {
        reconcile = MarshalBlockerReconcile(
          host: alias,
          projectId: item.projectId,
          projectRoot: detail.projectRoot,
          itemId: item.id,
          itemTitle: _titleOf(item),
          decisionId: decision.id,
          decisionKind: decision.kind,
          decisionReason: localTimesIn(decision.reason),
          effectId: decision.effectID,
          effectWords: effectWords,
          expectedVersion: detail.version,
        );
      } else {
        actionReason = _noActionReason(status, 'a reconciliation');
      }
    } else if (actions.contains('retry')) {
      retry = MarshalBlockerRetry(
        host: alias,
        projectId: item.projectId,
        projectRoot: detail.projectRoot,
        itemId: item.id,
        itemTitle: _titleOf(item),
        decisionId: decision.id,
        decisionKind: decision.kind,
        decisionReason: localTimesIn(decision.reason),
        effectId: decision.effectID,
        effectWords: effectWords,
        expectedVersion: detail.version,
        rounds: (status?.retryNeedsRounds ?? false) ? 1 : 0,
        merges: (status?.retryNeedsMerges ?? false) ? 1 : 0,
        reason: retryNote,
      );
    } else {
      actionReason = _noActionReason(status, 'a retry');
    }
  } else if (detail != null && decision == null) {
    actionReason = 'The item holds no decision to retry.';
  } else if (detail == null && factory != null) {
    actionReason = 'The item’s whole record is not loaded yet.';
  }

  return MarshalBlocker(
    itemId: item.id,
    instance: item.instance,
    host: alias,
    projectId: item.projectId,
    projectRoot: item.projectRoot,
    title: _titleOf(item),
    state: state,
    head: head,
    repo: detail?.repoID ?? '',
    number: matched?.number ?? 0,
    recordedHeadSha: recordedHead,
    observedHeadSha: observedHead,
    failingCheck: failingCheck,
    failureTail: failureTail,
    at: at,
    ageWords: ageWords,
    dependents: dependents,
    retry: retry,
    reconcile: reconcile,
    actionReason: actionReason,
    pullHost: pull?.host.trim() ?? '',
  );
}

/// Revalidates the reviewed retry against the factory's current record and
/// dispatches the existing retry only when the target is still the one that
/// was reviewed.
Future<MarshalBlockerResult> confirmMarshalBlockerRetry({
  required FactoryStore factory,
  required MarshalBlockerRetry review,
}) async {
  final FactoryItem current;
  try {
    current = await factory.read(review.host, review.itemId);
  } on Unauthorized {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.denied,
      words: 'The daemon refused to read this item.',
    );
  } catch (error) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The item could not be re-read before confirming, so nothing was '
          'sent. ${describeFailure(error)}',
    );
  }
  if (current.projectRoot != review.projectRoot) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The reviewed item is no longer in that project.',
    );
  }
  if (current.version != review.expectedVersion) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The item changed before you confirmed. Review the retry again.',
    );
  }
  final decision = current.decision;
  if (decision == null ||
      decision.id != review.decisionId ||
      decision.effectID != review.effectId) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The decision changed before you confirmed. Review it again.',
    );
  }
  final status = factory.statusOf(review.host, review.itemId);
  if (status != null &&
      status.actions != null &&
      !status.actions!.contains('retry')) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The daemon no longer offers a retry for this item.',
    );
  }
  try {
    await factory.retry(
      review.host,
      review.itemId,
      reason: review.reason,
      rounds: review.rounds,
      merges: review.merges,
    );
  } on Unauthorized {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.denied,
      words: 'The daemon refused this action.',
    );
  } on BridgeFailure catch (failure) {
    if (failure.status == 409) {
      final words =
          factory.conflictOf(review.host, review.itemId) ??
          describeFailure(failure);
      return MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.conflict,
        words: words,
      );
    }
    if (failure.status >= 400 && failure.status < 500) {
      return MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.refused,
        words: describeFailure(failure),
      );
    }
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The retry may have reached the daemon. Reconcile before retrying '
          'again.',
    );
  } on StateError catch (error) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: describeFailure(error),
    );
  } catch (error) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The retry may have reached the daemon. Reconcile before retrying '
          'again. ${describeFailure(error)}',
    );
  }
  final conflict = factory.conflictOf(review.host, review.itemId);
  if (conflict != null) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.conflict,
      words: conflict,
    );
  }
  return const MarshalBlockerResult(
    outcome: MarshalBlockerOutcome.retried,
    words: 'Retry sent to the factory.',
  );
}

/// Revalidates a reconciliation against the factory's current record and
/// dispatches the existing reconciliation for an unknown outcome.
Future<MarshalBlockerResult> reconcileMarshalBlockerOutcome({
  required FactoryStore factory,
  required MarshalBlockerReconcile review,
  String? stoppedWorker,
}) async {
  final FactoryItem current;
  try {
    current = await factory.read(review.host, review.itemId);
  } on Unauthorized {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.denied,
      words: 'The daemon refused to read this item.',
    );
  } catch (error) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The item could not be re-read before checking, so nothing was '
          'sent. ${describeFailure(error)}',
    );
  }
  if (current.projectRoot != review.projectRoot) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The reviewed item is no longer in that project.',
    );
  }
  if (current.version != review.expectedVersion) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The item changed before you confirmed. Check it again.',
    );
  }
  final decision = current.decision;
  if (decision == null ||
      decision.id != review.decisionId ||
      decision.effectID != review.effectId) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The decision changed before you confirmed. Check it again.',
    );
  }
  final status = factory.statusOf(review.host, review.itemId);
  if (status != null &&
      status.actions != null &&
      !status.actions!.contains('reconcile')) {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.stale,
      words: 'The daemon no longer offers a check again for this item.',
    );
  }
  try {
    await factory.reconcile(
      review.host,
      review.itemId,
      stoppedWorker: stoppedWorker,
    );
  } on Unauthorized {
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.denied,
      words: 'The daemon refused this action.',
    );
  } on BridgeFailure catch (failure) {
    if (failure.status == 409) {
      final words =
          factory.conflictOf(review.host, review.itemId) ??
          describeFailure(failure);
      return MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.conflict,
        words: words,
      );
    }
    if (failure.status >= 400 && failure.status < 500) {
      return MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.refused,
        words: describeFailure(failure),
      );
    }
    return const MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The check may have reached the daemon. Check again before '
          'deciding what happened.',
    );
  } catch (error) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.uncertain,
      words:
          'The check may have reached the daemon. Check again before '
          'deciding what happened. ${describeFailure(error)}',
    );
  }
  final conflict = factory.conflictOf(review.host, review.itemId);
  if (conflict != null) {
    return MarshalBlockerResult(
      outcome: MarshalBlockerOutcome.conflict,
      words: conflict,
    );
  }
  return const MarshalBlockerResult(
    outcome: MarshalBlockerOutcome.reconciled,
    words: 'The factory read the item again.',
  );
}

/// The pull request and recorded head that match [detail] on [host].
///
/// A host-local pull request number is matched only within its host, project,
/// repository and number: two repositories both holding PR 559 are two pull
/// requests.
({PullView view, String recordedHead, int number})? _matchPull(
  FactoryItem? detail,
  Iterable<PullView> pulls,
  String host,
) {
  if (detail == null) return null;
  for (final view in pulls) {
    if (view.projectRoot != detail.projectRoot) continue;
    if (view.repo != detail.repoID) continue;
    final viewHost = view.host.trim();
    if (viewHost.isNotEmpty && host.isNotEmpty && viewHost != host) continue;
    for (final pr in detail.pRs) {
      if (pr.number != view.number) continue;
      return (view: view, recordedHead: pr.headSHA.trim(), number: pr.number);
    }
  }
  return null;
}

/// The reverse dependency links of [item] inside [work]'s own project.
List<MarshalBlockerDependent> _dependentsOf(
  MarshalWork work,
  MarshalWorkItem item,
) {
  final project = item.projectId.isEmpty ? item.projectRoot : item.projectId;
  final out = <MarshalBlockerDependent>[];
  for (final MarshalWorkEdge edge in work.dependentsOf(
    item.instance,
    item.id,
  )) {
    if (edge.projectId != project) continue;
    final other = _itemOf(work, edge.instance, edge.to, edge.projectId);
    if (other == null) {
      out.add(
        MarshalBlockerDependent(
          id: edge.to,
          instance: edge.instance,
          projectId: edge.projectId,
          title: edge.to,
          reason: 'Not in this scope’s work (missing graph member)',
          missing: true,
        ),
      );
      continue;
    }
    final reason = item.completed
        ? 'This item is complete'
        : other.completed
        ? 'Already complete'
        : other.waiting != null
        ? 'Waiting on ${other.waiting}'
        : 'Needs this item to finish';
    out.add(
      MarshalBlockerDependent(
        id: other.id,
        instance: other.instance,
        projectId: other.projectId,
        title: _titleOf(other),
        reason: reason,
        readiness: other.readiness,
        waiting: other.waiting,
      ),
    );
  }
  return List.unmodifiable(out);
}

/// One work item in [work]'s projection, joined by its owner, project and
/// host-local id.
MarshalWorkItem? _itemOf(
  MarshalWork work,
  String instance,
  String id,
  String projectId,
) {
  for (final item in work.items) {
    if (item.instance != instance || item.id != id) continue;
    final key = item.projectId.isEmpty ? item.projectRoot : item.projectId;
    if (projectId.isEmpty || key == projectId) return item;
  }
  return null;
}

String _titleOf(MarshalWorkItem item) =>
    item.title.trim().isEmpty ? item.id : item.title.trim();

String? _nonEmpty(String? value) {
  final text = value?.trim() ?? '';
  return text.isEmpty ? null : text;
}

Uri? _verifiedSource(String? raw) {
  final text = raw?.trim() ?? '';
  if (text.isEmpty) return null;
  final uri = Uri.tryParse(text);
  if (uri == null || !uri.isAbsolute) return null;
  if (uri.scheme != 'http' && uri.scheme != 'https') return null;
  if (uri.host.trim().isEmpty) return null;
  return uri;
}

String _noActionReason(FactoryItemStatus? status, String action) {
  if (status == null) {
    return 'The daemon has not said which actions this item offers.';
  }
  if (status.actions == null) {
    return 'This daemon does not list the actions this item offers.';
  }
  return 'The daemon does not offer $action for this item.';
}
