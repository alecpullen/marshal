// The supervisor's Work projection (supervisor design D2, plan 03-work-model):
// read-only, permission-filtered, and joined by canonical owner, project and
// typed identity. Nothing here polls, dispatches or predicts a merge from need
// topology: it projects the scoped item summaries and loaded details a caller
// already holds, beside the snapshot the stores already built.
//
// A Factory item id is host-local: the same id on two daemons is two items, so
// every identity here is qualified by the daemon instance the app proved.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'marshal_supervisor.dart'
    show
        MarshalDaemonIdentity,
        MarshalIdentityOf,
        MarshalScope,
        MarshalScopeEntry,
        SupervisorAssignment,
        SupervisorSnapshot;
import 'plan_progress.dart' show PlanTaskProgress, planOf, planTaskNumbers;
import 'queue_graph_layout.dart' show QueueGraphItem;
import 'queue_model.dart' show QueueRow;
import 'work_item_model.dart' show Stage, stageOf;

/// How one piece of Factory work in scope stands to this conversation.
enum MarshalWorkOwnership {
  /// A Factory submission verified as this conversation's own by creation
  /// provenance or explicit linkage.
  submission,

  /// Another Factory submission in scope.
  otherSubmission,

  /// A single item with no submission at all.
  single,
}

/// How ready one item is, from the scheduler's own evidence when that evidence
/// covers it.
///
/// Need topology never predicts dispatch: an item the queue does not name stays
/// [unknown] rather than runnable because nothing it needs is listed.
enum MarshalReadiness {
  /// Nothing covers the item: no queue row and no durable completion.
  unknown,

  /// A draft with nothing it needs: no dependencies at all.
  noDependencies,

  /// Approved, with no scheduler evidence that it was queued yet.
  approved,

  /// Queued by the scheduler, or waiting on a lane, a need, a partner, a disk,
  /// a slot, a provider, checks or the person.
  queued,

  /// The scheduler's evidence says it can run: it holds a lane and waits on
  /// nothing.
  runnable,

  /// A worker has started for the item's current step.
  workerStarted,

  /// Durable business completion evidence says the work is done.
  completed,
}

/// Which Work rows a screen displays. [all], [ready] and [waiting] only narrow
/// the displayed list; every other item stays reachable.
enum MarshalWorkFilter { all, ready, waiting }

/// The worker one item's journal names, with whether it belongs to the item's
/// current approval revision.
@immutable
class MarshalWorkWorker {
  const MarshalWorkWorker({
    required this.agentId,
    required this.sessionId,
    required this.role,
    required this.parked,
    this.approvalRevision,
    required this.stale,
  });

  final String agentId;
  final String sessionId;
  final String role;

  /// Whether the worker gave the item back with its checkout kept.
  final bool parked;

  /// The approval revision the worker was started under, or null when the
  /// journal recorded none (a record written before revisions were bound).
  final int? approvalRevision;

  /// Whether the worker came from an earlier approval revision than the one the
  /// item holds now. A stale worker is never counted as started for the item's
  /// current step.
  final bool stale;

  @override
  String toString() =>
      'MarshalWorkWorker($agentId, $role${stale ? ', stale' : ''})';
}

/// The durable business completion evidence one item carries, as the journal
/// recorded it.
///
/// Item state `closed` is not completion: only this says the work is done as
/// far as the person is concerned.
@immutable
class MarshalWorkCompletion {
  const MarshalWorkCompletion({
    required this.status,
    this.records = const [],
    this.stopState,
  });

  /// The journal's completion status ("complete", "open" or empty).
  final String status;

  /// The ids of the durable completion records that evidence it.
  final List<String> records;

  /// The journal's stop state ("requested", "stopped", "failed", "unknown")
  /// when it recorded one.
  final String? stopState;

  /// Whether durable completion evidence says the work is done.
  bool get complete => status == 'complete';

  @override
  String toString() => 'MarshalWorkCompletion($status)';
}

/// One piece of Factory work in the scope's Work view.
@immutable
class MarshalWorkItem {
  const MarshalWorkItem({
    required this.id,
    required this.instance,
    this.host = '',
    this.projectId = '',
    this.projectRoot = '',
    required this.title,
    required this.state,
    required this.stage,
    required this.ownership,
    this.submissionId = '',
    this.submissionTitle = '',
    this.position = 0,
    this.size = 0,
    required this.readiness,
    this.waiting,
    this.completion,
    required this.needs,
    required this.neededBy,
    required this.notAlongside,
    required this.unresolvedNeeds,
    required this.blockers,
    this.planHead = '',
    this.planTasks = const [],
    this.progress,
    this.worker,
    this.detail = false,
    this.updatedAt,
  });

  /// The item's id on its own daemon: host-local, never global.
  final String id;

  /// The proven daemon instance that owns the item.
  final String instance;

  /// The host alias the item was read under: display only.
  final String host;

  /// The project's canonical id on that daemon, when the scope named one.
  final String projectId;

  /// The project's root on that daemon: what matches the journal's edges.
  final String projectRoot;

  final String title;
  final String state;
  final Stage stage;
  final MarshalWorkOwnership ownership;

  /// The Factory submission the item belongs to, or empty for a single item.
  final String submissionId;
  final String submissionTitle;

  /// The item's place in its submission, from 1, or 0 for a single item.
  final int position;

  /// The submission's declared size, or 0 for a single item.
  final int size;

  /// How ready the item is, from the scheduler's evidence where it covers it.
  final MarshalReadiness readiness;

  /// The scheduler's waiting reason (`lane`, `need`, `not_alongside`, `disk`,
  /// `slot`, `provider`, `ci`, `person`), or null when it is not waiting.
  final String? waiting;

  /// The durable business completion evidence, or null when the journal
  /// carries none.
  final MarshalWorkCompletion? completion;

  /// The items this one needs, in the item's own order, restricted to items
  /// present in this projection on the same owner and project.
  final List<String> needs;

  /// The items that need this one, the reverse edges of [needs].
  final List<String> neededBy;

  /// The items this one may not run alongside, resolved on the same owner and
  /// project: kept apart from [needs].
  final List<String> notAlongside;

  /// The needs that named no item in this projection on the same owner and
  /// project: unresolved external needs.
  final List<String> unresolvedNeeds;

  /// What holds the item back now: its scheduler wait, its unresolved needs
  /// and its direct needs that are not durably complete.
  final List<String> blockers;

  /// The first line of the plan that is not a heading (a summary list carries
  /// this without the plan text).
  final String planHead;

  /// The plan's `## Task N` numbers (a summary list carries this without the
  /// plan text).
  final List<int> planTasks;

  /// How far the implementer is through the plan's tasks, when the plan has
  /// tasks to count.
  final PlanTaskProgress? progress;

  /// The journal's worker, when it names one.
  final MarshalWorkWorker? worker;

  /// Whether the item's whole record was loaded rather than only a summary.
  final bool detail;

  final DateTime? updatedAt;

  /// What makes two rows one: the proven daemon, the project and the
  /// host-local id. A need's target is never joined by id alone.
  String get key =>
      '$instance\u0000${projectId.isEmpty ? projectRoot : projectId}\u0000$id';

  /// Whether durable business completion evidence says the work is done.
  /// State `closed` alone is not completion.
  bool get completed => completion?.complete ?? false;

  /// Whether the item closed without durable business completion evidence.
  bool get closedWithoutCompletion => state == 'closed' && !completed;

  /// Whether the journal's worker belongs to an earlier approval revision.
  bool get staleWorker => worker?.stale ?? false;

  /// Whether the scheduler's evidence says the item can proceed now.
  bool get ready =>
      blockers.isEmpty &&
      switch (readiness) {
        MarshalReadiness.noDependencies ||
        MarshalReadiness.approved ||
        MarshalReadiness.runnable ||
        MarshalReadiness.workerStarted => true,
        _ => false,
      };

  /// Whether the item waits rather than proceeding, and is not complete.
  bool get waitingNow => !completed && !ready;

  /// Whether the item passes a display filter.
  bool passes(MarshalWorkFilter filter) => switch (filter) {
    MarshalWorkFilter.all => true,
    MarshalWorkFilter.ready => ready,
    MarshalWorkFilter.waiting => waitingNow,
  };

  @override
  String toString() => 'MarshalWorkItem($instance $id, ${ownership.name})';
}

/// One need edge: [to] needs [from]. Both ids are host-local to [instance],
/// within one project.
@immutable
class MarshalWorkEdge {
  const MarshalWorkEdge({
    required this.from,
    required this.to,
    required this.instance,
    required this.projectId,
  });

  /// The item that is needed (the prerequisite).
  final String from;

  /// The item that needs it.
  final String to;

  final String instance;
  final String projectId;

  @override
  bool operator ==(Object other) =>
      other is MarshalWorkEdge &&
      other.from == from &&
      other.to == to &&
      other.instance == instance &&
      other.projectId == projectId;

  @override
  int get hashCode => Object.hash(from, to, instance, projectId);

  @override
  String toString() => 'MarshalWorkEdge($instance $from>$to)';
}

/// One not-alongside exclusion, kept apart from the need edges: [a] and [b] may
/// not run alongside each other, and the relation is symmetric.
@immutable
class MarshalWorkExclusion {
  const MarshalWorkExclusion({
    required this.a,
    required this.b,
    required this.instance,
    required this.projectId,
  });

  /// The lexicographically earlier id, so one pair is one value.
  final String a;

  /// The lexicographically later id.
  final String b;

  final String instance;
  final String projectId;

  @override
  bool operator ==(Object other) =>
      other is MarshalWorkExclusion &&
      other.a == a &&
      other.b == b &&
      other.instance == instance &&
      other.projectId == projectId;

  @override
  int get hashCode => Object.hash(a, b, instance, projectId);

  @override
  String toString() => 'MarshalWorkExclusion($instance $a|$b)';
}

/// One need that named no item in this projection on the same owner and
/// project: the target is not here, so it stays unresolved rather than
/// invented.
@immutable
class MarshalWorkUnresolvedNeed {
  const MarshalWorkUnresolvedNeed({
    required this.itemId,
    required this.needId,
    required this.instance,
    required this.projectId,
  });

  /// The item that needs it.
  final String itemId;

  /// The id the item's need names, on no item here.
  final String needId;

  final String instance;
  final String projectId;

  @override
  bool operator ==(Object other) =>
      other is MarshalWorkUnresolvedNeed &&
      other.itemId == itemId &&
      other.needId == needId &&
      other.instance == instance &&
      other.projectId == projectId;

  @override
  int get hashCode => Object.hash(itemId, needId, instance, projectId);

  @override
  String toString() =>
      'MarshalWorkUnresolvedNeed($instance $itemId needs $needId)';
}

/// One cycle in the need graph, on one owner and project.
@immutable
class MarshalWorkCycle {
  const MarshalWorkCycle({
    required this.items,
    required this.instance,
    required this.projectId,
  });

  /// The item ids on the cycle, in edge order (the last needs the first).
  final List<String> items;

  final String instance;
  final String projectId;

  @override
  String toString() => 'MarshalWorkCycle($instance ${items.join('>')})';
}

/// One submission an operator attached explicitly to this conversation (D3):
/// the daemon, the project and the submission's own id.
///
/// An explicit link is typed identity, never a bare id: a submission id is
/// scoped to one project on one daemon, so joining by id alone could attach
/// another project's submission.
@immutable
class MarshalSubmissionLink {
  const MarshalSubmissionLink({
    required this.instance,
    required this.projectId,
    required this.id,
  });

  /// The proven daemon instance the submission belongs to.
  final String instance;

  /// The project's canonical id, or its root when the caller names that.
  final String projectId;

  /// The submission's own id on that daemon and project.
  final String id;

  @override
  bool operator ==(Object other) =>
      other is MarshalSubmissionLink &&
      other.instance == instance &&
      other.projectId == projectId &&
      other.id == id;

  @override
  int get hashCode => Object.hash(instance, projectId, id);

  @override
  String toString() => 'MarshalSubmissionLink($instance $projectId $id)';
}

/// One Factory submission in scope, grouped by owner, project and its own id.
///
/// A submission is never identified by an assignment's `IntakeID`, an
/// assignment's own id or a backlog entry: those are different identities.
@immutable
class MarshalSubmission {
  const MarshalSubmission({
    required this.id,
    required this.instance,
    this.host = '',
    this.projectId = '',
    this.projectRoot = '',
    required this.title,
    required this.members,
    required this.declaredSize,
    required this.countedSize,
    required this.incomplete,
    this.duplicatePositions = const [],
    required this.verified,
    required this.linked,
    this.unverifiedReason,
    this.unresolvedNeeds = const [],
    this.cycles = const [],
  });

  /// The submission's own id on that daemon and project.
  final String id;

  /// The proven daemon instance that owns the submission.
  final String instance;

  final String host;
  final String projectId;
  final String projectRoot;

  /// What the submission was called when it was made.
  final String title;

  /// Its members, ordered by position and then by id.
  final List<MarshalWorkItem> members;

  /// The size the submission refs declared.
  final int declaredSize;

  /// The members counted live (not discarded).
  final int countedSize;

  /// Whether the membership is incomplete: a size mismatch, a duplicate or
  /// out-of-range position, or a gap in 1..size.
  final bool incomplete;

  /// The positions more than one member claims.
  final List<int> duplicatePositions;

  /// Whether this submission is verified as this conversation's own: created by
  /// the current session (verified creation provenance) or linked explicitly.
  final bool verified;

  /// Whether it was linked explicitly rather than verified by provenance.
  final bool linked;

  /// Why it could not be verified as this conversation's, or null.
  final String? unverifiedReason;

  /// The needs of its members that name no item here.
  final List<MarshalWorkUnresolvedNeed> unresolvedNeeds;

  /// The need cycles that name a member of this submission.
  final List<MarshalWorkCycle> cycles;

  /// What makes two submissions one: the owner, the project and the
  /// submission's own id.
  String get key =>
      '$instance\u0000${projectId.isEmpty ? projectRoot : projectId}'
      '\u0000$id';

  /// The submission's position, from 1, or 0 when it has no members.
  int get position => members.isEmpty ? 0 : members.first.position;

  /// Its members as order-graph items, for [layoutQueueGraph]. One
  /// submission is one project on one daemon, so its item ids are unique.
  List<QueueGraphItem> get graphItems => List.unmodifiable([
    for (final member in members)
      QueueGraphItem(
        id: member.id,
        needs: member.needs,
        notAlongside: member.notAlongside,
      ),
  ]);

  @override
  String toString() =>
      'MarshalSubmission($id, ${members.length} members'
      '${incomplete ? ', incomplete' : ''})';
}

/// The Work projection for one scope: this conversation's own work, observed
/// links and verified submissions, separated from other Factory work in scope.
@immutable
class MarshalWork {
  const MarshalWork({
    required this.scope,
    required this.observedAt,
    required this.ownedAssignments,
    required this.observedLinks,
    required this.submissions,
    required this.items,
    required this.needs,
    required this.notAlongside,
    required this.unresolvedNeeds,
    required this.cycles,
    required this.partial,
    required this.limited,
    required this.cachedOnly,
    this.readFailure,
    this.assignmentsFailure,
    this.assignmentsAt,
  });

  final MarshalScope scope;

  /// When the projection was built: the timestamp a screen shows.
  final DateTime observedAt;

  /// This conversation's own assignments in scope, never an observed link.
  final List<SupervisorAssignment> ownedAssignments;

  /// Assignments that link a thread that was already running: context, never
  /// work this conversation owns.
  final List<SupervisorAssignment> observedLinks;

  /// Every Factory submission in scope, by owner, project and its own id.
  final List<MarshalSubmission> submissions;

  /// Every item in scope, deduplicated by owner, project and id.
  final List<MarshalWorkItem> items;

  /// Every resolved need edge: `from` is needed by `to`.
  final List<MarshalWorkEdge> needs;

  /// Every not-alongside exclusion, kept apart from the need edges.
  final List<MarshalWorkExclusion> notAlongside;

  /// Every need that names no item here on the same owner and project.
  final List<MarshalWorkUnresolvedNeed> unresolvedNeeds;

  /// Every cycle in the need graph.
  final List<MarshalWorkCycle> cycles;

  /// Whether this covers less than the scope's whole work (a partial read, an
  /// incomplete submission, an unresolved need, a limit or a cached answer).
  final bool partial;

  /// Whether the snapshot was limited (`SupervisorSnapshot.limited`).
  final bool limited;

  /// Whether the answer could not be refreshed (`SupervisorSnapshot.cachedOnly`).
  final bool cachedOnly;

  final String? readFailure;
  final String? assignmentsFailure;
  final DateTime? assignmentsAt;

  /// The submissions verified as this conversation's own: created by the
  /// current session (verified creation provenance) or linked explicitly.
  List<MarshalSubmission> get verifiedSubmissions => List.unmodifiable([
    for (final submission in submissions)
      if (submission.verified) submission,
  ]);

  /// The Factory submissions in scope that are not this conversation's own.
  List<MarshalSubmission> get otherSubmissions => List.unmodifiable([
    for (final submission in submissions)
      if (!submission.verified) submission,
  ]);

  /// The single items in scope that no submission groups: still reachable.
  List<MarshalWorkItem> get singleItems => List.unmodifiable([
    for (final item in items)
      if (item.ownership == MarshalWorkOwnership.single) item,
  ]);

  /// One item, or null when this projection holds no such item.
  MarshalWorkItem? itemOf(String instance, String id) {
    for (final item in items) {
      if (item.instance == instance && item.id == id) return item;
    }
    return null;
  }

  /// One submission, or null when this projection holds none with that id on
  /// that owner and project.
  MarshalSubmission? submissionOf(
    String instance,
    String id, {
    String projectId = '',
    String projectRoot = '',
  }) {
    final project = projectId.isEmpty ? projectRoot : projectId;
    for (final submission in submissions) {
      if (submission.instance != instance || submission.id != id) continue;
      final key = submission.projectId.isEmpty
          ? submission.projectRoot
          : submission.projectId;
      if (project.isEmpty || key == project) return submission;
    }
    return null;
  }

  /// The direct needs of one item: the prerequisite edges that arrive at it.
  List<MarshalWorkEdge> needsOf(String instance, String id) =>
      List.unmodifiable([
        for (final edge in needs)
          if (edge.instance == instance && edge.to == id) edge,
      ]);

  /// The reverse edges of one item: the direct dependents that need it.
  List<MarshalWorkEdge> dependentsOf(String instance, String id) =>
      List.unmodifiable([
        for (final edge in needs)
          if (edge.instance == instance && edge.from == id) edge,
      ]);

  /// The displayed list under one filter. The filter narrows only the list a
  /// screen draws; [items] stays whole.
  List<MarshalWorkItem> filter(MarshalWorkFilter filter) => List.unmodifiable([
    for (final item in items)
      if (item.passes(filter)) item,
  ]);

  /// Whether this is a complete, fresh answer with nothing waiting.
  bool get complete =>
      !partial &&
      !limited &&
      !cachedOnly &&
      readFailure == null &&
      unresolvedNeeds.isEmpty &&
      cycles.isEmpty;
}

/// Builds the Work projection for [snapshot] from the scoped item [summaries]
/// and loaded [details].
///
/// It reads no host: every item comes from what the caller already holds. A
/// detail is the item's whole record (with its journal); a summary may omit
/// that history, so a creation provenance can be verified only from the events
/// the record actually carries.
///
/// A submission is associated with this conversation only through a verified
/// creation provenance naming [sessionId] on the item's journal, or through
/// [linked], a submission an operator attached explicitly as typed identity.
/// An assignment's `IntakeID`, an assignment's own id and a backlog entry id
/// are different identities and never make a submission this conversation's.
Future<MarshalWork> buildMarshalWork({
  required SupervisorSnapshot snapshot,
  Iterable<FactoryItem> summaries = const [],
  Iterable<FactoryItem> details = const [],
  String sessionId = '',
  Iterable<MarshalSubmissionLink> linked = const [],
  Map<(String, String), FactoryWorkerProgress> progress = const {},
  MarshalIdentityOf? identityOf,
}) async {
  final scope = snapshot.scope;
  final owners = _OwnerIndex(snapshot, identityOf);

  // The item records, merged by canonical owner, project and id: a loaded
  // detail is the whole record, beside the summary the list sent.
  final records = <String, _ItemRecord>{};
  Future<void> include(FactoryItem item, {required bool detail}) async {
    final instance = await owners.instanceOf(item.hostID);
    if (instance.isEmpty) return;
    final entry = owners.entryFor(instance, item.projectRoot);
    // A project-filtered scope never widens to an item on a project it does
    // not name; a host-local scope takes every readable project of its
    // daemon, as the snapshot's totals do.
    if (entry == null && !scope.hostLocal) return;
    final projectId = entry?.projectId ?? '';
    final record = _ItemRecord(
      item: item,
      instance: instance,
      host: entry?.host ?? item.hostID,
      projectId: projectId,
      projectKey: projectId.isEmpty ? item.projectRoot : projectId,
      detail: detail,
    );
    final existing = records[record.key];
    if (existing == null || _preferRecord(record, existing)) {
      records[record.key] = record;
    }
  }

  for (final item in summaries) {
    await include(item, detail: false);
  }
  for (final item in details) {
    await include(item, detail: true);
  }

  final ordered = records.values.toList()
    ..sort((a, b) {
      final byInstance = a.instance.compareTo(b.instance);
      if (byInstance != 0) return byInstance;
      final byProject = a.projectKey.compareTo(b.projectKey);
      if (byProject != 0) return byProject;
      return a.item.id.compareTo(b.item.id);
    });

  // Lookup by owner and host-local id: a need names a host-local id, so it
  // is joined only on the same owner and then the same project.
  final byOwnerAndId = <String, _ItemRecord>{};
  for (final record in ordered) {
    byOwnerAndId.putIfAbsent(
      '${record.instance}\u0000${record.item.id}',
      () => record,
    );
  }

  // Both needs and reverse edges, plus not-alongside exclusions kept apart.
  final edges = <MarshalWorkEdge>[];
  final edgeKeys = <String>{};
  final exclusions = <MarshalWorkExclusion>[];
  final exclusionKeys = <String>{};
  final unresolved = <MarshalWorkUnresolvedNeed>[];
  final unresolvedKeys = <String>{};
  final needsOf = <String, List<String>>{};
  final neededBy = <String, List<String>>{};
  final notAlongsideOf = <String, List<String>>{};
  final unresolvedOf = <String, List<String>>{};

  for (final record in ordered) {
    final item = record.item;
    final key = record.key;
    final needs = <String>[];
    for (final need in item.needs ?? const <String>[]) {
      final target = byOwnerAndId['${record.instance}\u0000$need'];
      if (target != null && target.projectKey == record.projectKey) {
        if (needs.contains(need)) continue;
        needs.add(need);
        final edge = MarshalWorkEdge(
          from: need,
          to: item.id,
          instance: record.instance,
          projectId: record.projectKey,
        );
        if (edgeKeys.add(
          '${record.instance}\u0000${record.projectKey}\u0000$need'
          '\u0000${item.id}',
        )) {
          edges.add(edge);
        }
        if (!(neededBy[target.key] ?? const <String>[]).contains(item.id)) {
          neededBy.putIfAbsent(target.key, () => <String>[]).add(item.id);
        }
        continue;
      }
      // The unresolved need is kept apart: `needs` names only targets present
      // in this projection on the same owner and project.
      final external = MarshalWorkUnresolvedNeed(
        itemId: item.id,
        needId: need,
        instance: record.instance,
        projectId: record.projectKey,
      );
      if (unresolvedKeys.add(
        '${record.instance}\u0000${record.projectKey}\u0000${item.id}'
        '\u0000$need',
      )) {
        unresolved.add(external);
      }
      if (!(unresolvedOf[key] ?? const <String>[]).contains(need)) {
        unresolvedOf.putIfAbsent(key, () => <String>[]).add(need);
      }
    }
    needsOf[key] = needs;

    final alongside = <String>[];
    for (final other in item.notAlongside ?? const <String>[]) {
      if (other == item.id) continue;
      final target = byOwnerAndId['${record.instance}\u0000$other'];
      if (target == null || target.projectKey != record.projectKey) continue;
      final (a, b) = item.id.compareTo(other) <= 0
          ? (item.id, other)
          : (other, item.id);
      final exclusion = MarshalWorkExclusion(
        a: a,
        b: b,
        instance: record.instance,
        projectId: record.projectKey,
      );
      if (exclusionKeys.add(
        '${record.instance}\u0000${record.projectKey}\u0000$a\u0000$b',
      )) {
        exclusions.add(exclusion);
      }
      if (!alongside.contains(other)) alongside.add(other);
    }
    notAlongsideOf[key] = alongside;
  }

  // A need only counts as satisfied once its target is durably complete; it
  // is never satisfied by the topology alone.
  final completedKeys = <String>{
    for (final record in ordered)
      if (record.item.completion?.status == 'complete') record.key,
  };

  // Cycles over the need edges alone: a not-alongside pair is not a need, and
  // a cycle never hangs the projection.
  final cycles = <MarshalWorkCycle>[];
  final cycleKeys = <String>{};
  final byGroup = <String, List<MarshalWorkEdge>>{};
  for (final edge in edges) {
    byGroup
        .putIfAbsent('${edge.instance}\u0000${edge.projectId}', () => [])
        .add(edge);
  }
  final groups = byGroup.keys.toList()..sort();
  for (final group in groups) {
    final separator = group.indexOf('\u0000');
    final instance = group.substring(0, separator);
    final projectId = group.substring(separator + 1);
    final outgoing = <String, List<String>>{};
    for (final edge in byGroup[group]!) {
      outgoing.putIfAbsent(edge.from, () => <String>[]).add(edge.to);
    }
    for (final list in outgoing.values) {
      list.sort();
    }
    final nodes = outgoing.keys.toList()..sort();
    final state = <String, int>{};
    final stack = <String>[];
    void visit(String node) {
      state[node] = 1;
      stack.add(node);
      for (final next in outgoing[node] ?? const <String>[]) {
        final mark = state[next] ?? 0;
        if (mark == 0) {
          visit(next);
        } else if (mark == 1) {
          final start = stack.lastIndexOf(next);
          if (start < 0) continue;
          final items = stack.sublist(start);
          final sortedIds = [...items]..sort();
          final key =
              '$instance\u0000$projectId\u0000${sortedIds.join('\u0000')}';
          if (!cycleKeys.add(key)) continue;
          final cycle = MarshalWorkCycle(
            items: List.unmodifiable(items),
            instance: instance,
            projectId: projectId,
          );
          cycles.add(cycle);
        }
      }
      stack.removeLast();
      state[node] = 2;
    }

    for (final node in nodes) {
      if ((state[node] ?? 0) == 0) visit(node);
    }
  }

  // The queue's own evidence, from the host queues the snapshot already read.
  final queueRows = <String, QueueRow>{};
  final queueRead = <String>{};
  for (final lanes in [
    for (final owner in snapshot.capacity.owners) owner,
    for (final host in snapshot.hosts)
      if (host.lanes != null) host.lanes!,
  ]) {
    if (lanes.read) queueRead.add(lanes.instance);
    for (final row in lanes.rows) {
      queueRows.putIfAbsent('${lanes.instance}\u0000${row.itemID}', () => row);
    }
  }

  // The submissions: one call's plans grouped by owner, project and id, with
  // their own membership checks.
  final groupsOfSubmissions = <String, List<_ItemRecord>>{};
  for (final record in ordered) {
    final reference = record.item.submission;
    if (reference == null) continue;
    final key =
        '${record.instance}\u0000${record.projectKey}'
        '\u0000${reference.id}';
    groupsOfSubmissions.putIfAbsent(key, () => []).add(record);
  }
  final linkedKeys = {
    for (final link in linked)
      '${link.instance}\u0000${link.projectId}\u0000${link.id}',
  };
  final submissionInfo = <String, _SubmissionInfo>{};
  final groupKeys = groupsOfSubmissions.keys.toList()..sort();
  for (final key in groupKeys) {
    final members = [...groupsOfSubmissions[key]!]
      ..sort((a, b) {
        final ap = a.item.submission?.position ?? 0;
        final bp = b.item.submission?.position ?? 0;
        final byPosition = ap.compareTo(bp);
        if (byPosition != 0) return byPosition;
        return a.item.id.compareTo(b.item.id);
      });
    final first = members.first;
    final instance = first.instance;
    final projectId = first.projectKey;
    final reference = first.item.submission!;
    final id = reference.id;
    final declaredSizes = <int>{
      for (final member in members) member.item.submission?.size ?? 0,
    };
    final declaredSize = declaredSizes.reduce((a, b) => a > b ? a : b);
    final countedSize = members
        .where((member) => member.item.state != 'discarded')
        .length;
    final positions = <int>[];
    final seenPositions = <int>{};
    final duplicatePositions = <int>[];
    for (final member in members) {
      final position = member.item.submission?.position ?? 0;
      if (!seenPositions.add(position)) {
        if (!duplicatePositions.contains(position)) {
          duplicatePositions.add(position);
        }
        continue;
      }
      positions.add(position);
    }
    duplicatePositions.sort();
    final unique = positions.toSet();
    final expected = <int>{
      for (var position = 1; position <= declaredSize; position++) position,
    };
    final incomplete =
        declaredSizes.length > 1 ||
        declaredSize <= 0 ||
        countedSize != declaredSize ||
        duplicatePositions.isNotEmpty ||
        unique.any((position) => position < 1 || position > declaredSize) ||
        unique.length != expected.length ||
        !unique.containsAll(expected);
    String title = reference.title.trim();
    if (title.isEmpty) {
      for (final member in members) {
        final candidate = member.item.submission?.title.trim() ?? '';
        if (candidate.isNotEmpty) {
          title = candidate;
          break;
        }
      }
    }
    if (title.isEmpty) title = id;
    var byProvenance = false;
    // A provenance on whichever record is held: a detail carries the whole
    // journal, and a summary may carry its tail. A creation event is the one
    // the journal writes when the draft is made.
    for (final member in members) {
      if (!_createdBy(
        member.item,
        sessionId,
        member.projectId,
        member.instance,
      )) {
        continue;
      }
      byProvenance = true;
      break;
    }
    final explicit = linkedKeys.contains('$instance\u0000$projectId\u0000$id');
    final verified = byProvenance || explicit;
    final unresolvedNeeds = [
      for (final external in unresolved)
        if (members.any(
          (member) =>
              member.instance == external.instance &&
              member.projectKey == external.projectId &&
              member.item.id == external.itemId,
        ))
          external,
    ];
    final submissionCycles = [
      for (final cycle in cycles)
        if (cycle.instance == instance &&
            cycle.projectId == projectId &&
            members.any((member) => cycle.items.contains(member.item.id)))
          cycle,
    ];
    submissionInfo[key] = _SubmissionInfo(
      id: id,
      instance: instance,
      host: first.host,
      projectId: first.projectId,
      projectKey: projectId,
      projectRoot: first.item.projectRoot,
      title: title,
      members: members,
      declaredSize: declaredSize,
      countedSize: countedSize,
      incomplete: incomplete,
      duplicatePositions: List.unmodifiable(duplicatePositions),
      verified: verified,
      linked: explicit,
      unverifiedReason: verified
          ? null
          : sessionId.trim().isNotEmpty
          ? 'Its creation provenance does not name this session'
          : 'Its creation provenance was not loaded for this session',
      unresolvedNeeds: List.unmodifiable(unresolvedNeeds),
      cycles: List.unmodifiable(submissionCycles),
    );
  }

  // One work item per record, with ownership, readiness, blockers and progress.
  final built = <String, MarshalWorkItem>{};
  for (final record in ordered) {
    final item = record.item;
    final reference = item.submission;
    final submission = reference == null
        ? null
        : submissionInfo['${record.instance}\u0000${record.projectKey}'
              '\u0000${reference.id}'];
    final ownership = reference == null
        ? MarshalWorkOwnership.single
        : (submission?.verified ?? false)
        ? MarshalWorkOwnership.submission
        : MarshalWorkOwnership.otherSubmission;
    final worker = _workerOf(item);
    final completion = item.completion == null
        ? null
        : MarshalWorkCompletion(
            status: item.completion!.status,
            records: List.unmodifiable([
              for (final entry
                  in item.completion!.records ??
                      const <FactoryCompletionRecord>[])
                entry.id,
            ]),
            stopState: item.completion!.stopState,
          );
    final completed = completion?.complete ?? false;
    final row = queueRows['${record.instance}\u0000${item.id}'];
    final readiness = _readinessOf(
      item,
      row: row,
      queueRead: queueRead.contains(record.instance),
      completed: completed,
      worker: worker,
    );
    final List<String> needs = List<String>.unmodifiable(
      needsOf[record.key] ?? const <String>[],
    );
    final List<String> needed = List<String>.unmodifiable(
      neededBy[record.key] ?? const <String>[],
    );
    final List<String> notAlongside = List<String>.unmodifiable(
      notAlongsideOf[record.key] ?? const <String>[],
    );
    final List<String> external = List<String>.unmodifiable(
      unresolvedOf[record.key] ?? const <String>[],
    );
    final blockers = <String>[];
    final waiting = row?.waiting?.trim();
    if (waiting != null && waiting.isNotEmpty) blockers.add(waiting);
    for (final need in external) {
      if (!blockers.contains(need)) blockers.add(need);
    }
    for (final need in needs) {
      final target = byOwnerAndId['${record.instance}\u0000$need'];
      if (target == null) continue;
      if (completedKeys.contains(target.key)) continue;
      if (!blockers.contains(need)) blockers.add(need);
    }
    // A summary list carries its plan reduced to the head and task numbers,
    // which the list read hydrates as the plan text of the draft and the
    // latest approval, so both come from the plan the record holds.
    final plan = planOf(item);
    final numbers = planTaskNumbers(plan);
    final tasks = numbers;
    final head = _planHeadOf(plan);
    final read = progress[(record.instance, item.id)];
    final taskProgress = _taskProgressOf(tasks, read);
    built[record.key] = MarshalWorkItem(
      id: item.id,
      instance: record.instance,
      host: record.host,
      projectId: record.projectId,
      projectRoot: item.projectRoot,
      title: item.title.trim().isEmpty ? item.id : item.title.trim(),
      state: item.state,
      stage: stageOf(item),
      ownership: ownership,
      submissionId: reference?.id ?? '',
      submissionTitle: submission?.title ?? reference?.title ?? '',
      position: reference?.position ?? 0,
      size: submission?.declaredSize ?? reference?.size ?? 0,
      readiness: readiness,
      waiting: waiting == null || waiting.isEmpty ? null : waiting,
      completion: completion,
      needs: needs,
      neededBy: needed,
      notAlongside: notAlongside,
      unresolvedNeeds: external,
      blockers: List.unmodifiable(blockers),
      planHead: head,
      planTasks: List.unmodifiable(tasks),
      progress: taskProgress,
      worker: worker,
      detail: record.detail,
      updatedAt: DateTime.tryParse(item.updatedAt),
    );
  }

  // The submissions, with their member items as built.
  final submissions = <MarshalSubmission>[];
  for (final key in groupKeys) {
    final info = submissionInfo[key]!;
    submissions.add(
      MarshalSubmission(
        id: info.id,
        instance: info.instance,
        host: info.host,
        projectId: info.projectId,
        projectRoot: info.projectRoot,
        title: info.title,
        members: List.unmodifiable([
          for (final member in info.members) built[member.key]!,
        ]),
        declaredSize: info.declaredSize,
        countedSize: info.countedSize,
        incomplete: info.incomplete,
        duplicatePositions: info.duplicatePositions,
        verified: info.verified,
        linked: info.linked,
        unverifiedReason: info.unverifiedReason,
        unresolvedNeeds: info.unresolvedNeeds,
        cycles: info.cycles,
      ),
    );
  }

  final items = [for (final record in ordered) built[record.key]!];
  final assignments = snapshot.assignments;
  final incompleteMembership = submissions.any(
    (submission) => submission.incomplete,
  );
  final partial =
      snapshot.partial ||
      snapshot.limited ||
      snapshot.cachedOnly ||
      incompleteMembership ||
      unresolved.isNotEmpty;

  return MarshalWork(
    scope: scope,
    observedAt: snapshot.observedAt,
    ownedAssignments: List.unmodifiable([
      for (final assignment in assignments)
        if (!assignment.observed) assignment,
    ]),
    observedLinks: List.unmodifiable([
      for (final assignment in assignments)
        if (assignment.observed) assignment,
    ]),
    submissions: List.unmodifiable(submissions),
    items: List.unmodifiable(items),
    needs: List.unmodifiable(edges),
    notAlongside: List.unmodifiable(exclusions),
    unresolvedNeeds: List.unmodifiable(unresolved),
    cycles: List.unmodifiable(cycles),
    partial: partial,
    limited: snapshot.limited,
    cachedOnly: snapshot.cachedOnly,
    readFailure: snapshot.readFailure,
    assignmentsFailure: snapshot.assignmentsFailure,
    assignmentsAt: snapshot.assignmentsAt,
  );
}

/// Whether one record is newer than another for the same identity: a higher
/// version wins, and on one version a loaded detail is the whole record.
bool _preferRecord(_ItemRecord candidate, _ItemRecord existing) {
  if (candidate.item.version != existing.item.version) {
    return candidate.item.version > existing.item.version;
  }
  if (candidate.detail != existing.detail) return candidate.detail;
  return candidate.item.updatedAt.compareTo(existing.item.updatedAt) >= 0;
}

/// Whether [item]'s journal proves [sessionId] created it on [projectId].
///
/// The journal writes a `create` event with the principal's provenance when a
/// draft is made. A summary list may omit that history, so nothing here can
/// prove a creation it does not carry. The provenance's project must be the
/// item's own project when both name one, and its daemon instance must be
/// the item's when it names one.
bool _createdBy(
  FactoryItem item,
  String sessionId,
  String projectId,
  String instance,
) {
  final session = sessionId.trim();
  if (session.isEmpty) return false;
  for (final event in item.history) {
    if (event.kind != 'create') continue;
    final provenance = event.provenance;
    if (provenance == null) continue;
    if ((provenance.sessionID ?? '').trim() != session) continue;
    final provenanceProject = provenance.projectID.trim();
    final project = projectId.trim();
    if (provenanceProject.isNotEmpty &&
        project.isNotEmpty &&
        provenanceProject != project) {
      continue;
    }
    final provenanceInstance = (provenance.instanceID ?? '').trim();
    final owner = instance.trim();
    if (provenanceInstance.isNotEmpty &&
        owner.isNotEmpty &&
        provenanceInstance != owner) {
      continue;
    }
    return true;
  }
  return false;
}

/// The worker [item]'s journal names, with whether it belongs to an earlier
/// approval revision than the item's current one.
MarshalWorkWorker? _workerOf(FactoryItem item) {
  if (item.workers.isEmpty) return null;
  final worker = item.workers.last;
  final current = item.approvals.isEmpty ? null : item.approvals.last.revision;
  final revision = worker.approvalRevision;
  final stale = revision != null && current != null && revision != current;
  return MarshalWorkWorker(
    agentId: worker.agentID,
    sessionId: worker.sessionID,
    role: worker.role,
    parked: worker.parked,
    approvalRevision: revision,
    stale: stale,
  );
}

/// The first line of a plan that is not a heading, trimmed and cut to 240
/// characters, as a summary list writes it (`planHead`).
String _planHeadOf(String plan) {
  for (final line in plan.split('\n')) {
    final trimmed = line.trim();
    if (trimmed.isEmpty || trimmed.startsWith('#')) continue;
    return trimmed.length <= 240 ? trimmed : trimmed.substring(0, 240);
  }
  return '';
}

/// How far an implementer is through [tasks], from the bridge's [read] of its
/// commits, or null when the plan has no tasks to count.
PlanTaskProgress? _taskProgressOf(
  List<int> tasks,
  FactoryWorkerProgress? read,
) {
  if (tasks.isEmpty) return null;
  if (read == null || !read.known) {
    return PlanTaskProgress(total: tasks.length);
  }
  final named = (read.tasksDone ?? const <int>[]).toSet();
  return PlanTaskProgress(
    total: tasks.length,
    done: tasks.where(named.contains).length,
  );
}

/// The scheduler's readiness for [item], from the queue evidence when it
/// covers the item and the item's own recorded state otherwise.
///
/// A draft with no needs has no dependencies; an approved item with no
/// scheduler evidence is approved; a queue row that is waiting is queued and
/// one that holds a lane and waits on nothing is runnable; a non-stale worker
/// is started; and nothing covers an active item the queue does not name, so
/// its readiness is unknown rather than predicted from its needs.
MarshalReadiness _readinessOf(
  FactoryItem item, {
  required QueueRow? row,
  required bool queueRead,
  required bool completed,
  required MarshalWorkWorker? worker,
}) {
  if (completed) return MarshalReadiness.completed;
  if (worker != null && !worker.stale && !worker.parked) {
    return MarshalReadiness.workerStarted;
  }
  final hasApproval = item.approvals.isNotEmpty;
  final hasNeeds = (item.needs ?? const <String>[]).isNotEmpty;
  if (row != null) {
    final waiting = (row.waiting ?? '').trim();
    if (waiting.isNotEmpty) return MarshalReadiness.queued;
    if (row.lane) return MarshalReadiness.runnable;
    // The scheduler holds the item out of a lane for a reason this read does
    // not name, so it is queued rather than predicted runnable.
    return MarshalReadiness.queued;
  }
  if (item.state == 'draft' && !hasNeeds && !hasApproval) {
    return MarshalReadiness.noDependencies;
  }
  if (item.state == 'queued') return MarshalReadiness.queued;
  if (hasApproval) return MarshalReadiness.approved;
  // Whether the queue was read and does not name this item or was not read at
  // all, the scheduler's next move is not known: an active item is never
  // predicted from its needs.
  return MarshalReadiness.unknown;
}

/// One item record as the projection holds it, with the daemon that owns it.
class _ItemRecord {
  const _ItemRecord({
    required this.item,
    required this.instance,
    required this.host,
    required this.projectId,
    required this.projectKey,
    required this.detail,
  });

  final FactoryItem item;
  final String instance;
  final String host;
  final String projectId;
  final String projectKey;
  final bool detail;

  String get key => '$instance\u0000$projectKey\u0000${item.id}';
}

/// The verified membership of one submission.
class _SubmissionInfo {
  const _SubmissionInfo({
    required this.id,
    required this.instance,
    required this.host,
    required this.projectId,
    required this.projectKey,
    required this.projectRoot,
    required this.title,
    required this.members,
    required this.declaredSize,
    required this.countedSize,
    required this.incomplete,
    required this.duplicatePositions,
    required this.verified,
    required this.linked,
    required this.unverifiedReason,
    required this.unresolvedNeeds,
    required this.cycles,
  });

  final String id;
  final String instance;
  final String host;
  final String projectId;
  final String projectKey;
  final String projectRoot;
  final String title;
  final List<_ItemRecord> members;
  final int declaredSize;
  final int countedSize;
  final bool incomplete;
  final List<int> duplicatePositions;
  final bool verified;
  final bool linked;
  final String? unverifiedReason;
  final List<MarshalWorkUnresolvedNeed> unresolvedNeeds;
  final List<MarshalWorkCycle> cycles;
}

/// Resolves a host alias to the daemon instance the app proved, and a project
/// root on that daemon to its scope entry.
class _OwnerIndex {
  _OwnerIndex(this.snapshot, this.identityOf) {
    for (final entry in snapshot.scope.entries) {
      _instances[entry.host] = entry.instance;
      _instances[entry.instance] = entry.instance;
    }
    for (final host in snapshot.hosts) {
      _instances.putIfAbsent(host.host, () => host.instance);
      _instances.putIfAbsent(host.instance, () => host.instance);
    }
    final servingHost = snapshot.scope.servingHost;
    if (servingHost.isNotEmpty && snapshot.scope.servingInstance.isNotEmpty) {
      _instances.putIfAbsent(servingHost, () => snapshot.scope.servingInstance);
    }
  }

  final SupervisorSnapshot snapshot;
  final MarshalIdentityOf? identityOf;
  final _instances = <String, String>{};
  final _resolved = <String, Future<String>>{};

  /// The proven daemon instance [hostAlias] reaches, or empty when it was not
  /// proven. A host this build cannot prove never widens to every daemon.
  Future<String> instanceOf(String hostAlias) async {
    var alias = hostAlias.trim();
    if (alias.isEmpty) alias = snapshot.scope.servingHost.trim();
    final known = _instances[alias];
    if (known != null) return known;
    final read = identityOf;
    if (read == null) return '';
    return _resolved.putIfAbsent(alias, () async {
      final MarshalDaemonIdentity identity;
      try {
        identity = await read(alias);
      } catch (_) {
        return '';
      }
      if (!identity.proven) return '';
      _instances[alias] = identity.instance;
      return identity.instance;
    });
  }

  /// The scope entry that names [projectRoot] on [instance], or null when the
  /// scope does not cover that project.
  MarshalScopeEntry? entryFor(String instance, String projectRoot) {
    for (final entry in snapshot.scope.entries) {
      if (entry.instance == instance && entry.projectRoot == projectRoot) {
        return entry;
      }
    }
    return null;
  }
}
