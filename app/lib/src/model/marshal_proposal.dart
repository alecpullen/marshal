// The supervisor's proposal review (supervisor design D2, D3, D4; plan
// 06-proposals): one Factory submission resolved into the exact ordered set a
// person reviews and approves.
//
// Pure Dart — no widget, no socket, no display — so every rule here is a unit
// test (app/lib/src/model/README.md). Nothing here dispatches, polls or
// predicts a merge from need topology: it projects what a read already holds.
//
// Three identities are never joined by a bare id. A submission's own id is
// host-local to one daemon and one project, so it resolves only on its owning
// host instance, its canonical project and its own id; and a step's title is
// always the title the read stores for the item it names, never a title a
// coordinator wrote in preview text.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_priority.dart' show PriorityInfo;
import 'factory_store.dart' show FactoryStore;
import 'marshal_work.dart'
    show
        MarshalSubmission,
        MarshalWork,
        MarshalWorkCycle,
        MarshalWorkItem,
        MarshalWorkUnresolvedNeed;

/// Why a reviewed set cannot be approved as it stands (design D4, plan
/// 06-proposals task 1 step 9).
///
/// Each one is a fact about the read, not a guess about the scheduler: a
/// partial read says the set is not the whole membership, a missing
/// permission says this operator may not approve it here, a cycle says the
/// bridge refuses it, and a changed membership says the read no longer
/// describes the submission that was reviewed.
enum MarshalProposalBlocker {
  /// The read covers less than the submission's whole membership: a partial,
  /// limited or cached snapshot, or a member whose own record was not read.
  partialCoverage,

  /// This operator may not approve work on that host: the approval was not
  /// offered, or the host's grants do not allow it.
  missingPermission,

  /// The needs of the set hold a cycle, which the bridge refuses.
  cycle,

  /// The membership no longer matches the submission it was reviewed as: a
  /// declared size that does not match, a duplicate or out-of-range position,
  /// or a member whose record names another project.
  changedMembership,

  /// Nothing in the set is a stored draft any more: every member is already
  /// approved or has left the drafts.
  nothingToApprove,
}

/// What one blocker says, in plain words (design D4: a review names what is
/// wrong rather than leaving a disabled control unexplained).
extension MarshalProposalBlockerWords on MarshalProposalBlocker {
  String get words => switch (this) {
    MarshalProposalBlocker.partialCoverage =>
      'This read does not cover the whole submission, so the set cannot be '
          'approved yet.',
    MarshalProposalBlocker.missingPermission =>
      'You cannot approve work on this host from here.',
    MarshalProposalBlocker.cycle =>
      'These drafts need each other in a cycle, so the bridge refuses to '
          'approve them.',
    MarshalProposalBlocker.changedMembership =>
      'The submission’s membership changed since it was read, so this set is '
          'not the one that was reviewed.',
    MarshalProposalBlocker.nothingToApprove =>
      'No draft in this set is waiting for approval.',
  };
}

/// One step of a reviewed proposal: the item it names, at the version the
/// review read, with the edges it holds inside the set.
@immutable
class MarshalProposalStep {
  const MarshalProposalStep({
    required this.id,
    required this.title,
    required this.version,
    required this.state,
    required this.position,
    required this.priority,
    this.needs = const [],
    this.notAlongside = const [],
    this.externalNeeds = const [],
    this.recorded = true,
  });

  /// The item's id on its own daemon: host-local, never global.
  final String id;

  /// The title the read stores for the item. Never a title from preview
  /// text: a step renamed in a coordinator's message keeps its own name.
  final String title;

  /// The item's version when the review read it, or 0 when its record was
  /// not held at all ([recorded] false).
  final int version;

  /// The state the read recorded (draft, approved, queued, …).
  final String state;

  /// The item's place in its submission, from 1, or 0 when it carries none.
  final int position;

  /// The item's own and derived priority, as the bridge served it.
  final PriorityInfo priority;

  /// The ids inside this set that it needs, in the item's own order.
  final List<String> needs;

  /// The ids inside this set it may not run alongside, kept apart from
  /// [needs].
  final List<String> notAlongside;

  /// The needs that name no item of this set: an external need, shown in
  /// words and never followed from here.
  final List<String> externalNeeds;

  /// Whether the read held this item's own record, which is what its
  /// [version] was read from.
  final bool recorded;

  /// Whether the item is still a stored draft: the one state the review can
  /// approve.
  bool get draft => state == 'draft';

  /// Whether the item was approved already and has left the drafts. A
  /// discarded draft is in no list, so it never resolves here at all.
  bool get alreadyApproved => !draft && state != 'discarded';

  @override
  String toString() =>
      'MarshalProposalStep($id, $state${draft ? '' : ', not a draft'})';
}

/// The exact set a person reviewed: the ordered item ids, each at the version
/// it was reviewed at, on one host and one canonical project (design D4).
///
/// It is what an approval is sent for, and what a later read is compared
/// against: a recheck that answers anything else is a changed set, refused
/// rather than approved.
@immutable
class MarshalReviewedSet {
  const MarshalReviewedSet({
    required this.host,
    required this.instance,
    this.projectId = '',
    this.projectRoot = '',
    required this.orderedIds,
    required this.versions,
  });

  /// The host alias the person reviewed the set under: display only.
  final String host;

  /// The proven daemon instance that owns the items.
  final String instance;

  /// The project's canonical id on that daemon, when the scope named one.
  final String projectId;

  /// The project's root on that daemon: what the read is matched on when
  /// there is no canonical id.
  final String projectRoot;

  /// The item ids in the exact order the review approved them: prerequisites
  /// first, as the review ordered them.
  final List<String> orderedIds;

  /// The version each id was reviewed at.
  final Map<String, int> versions;

  /// How many items the reviewed set holds.
  int get count => orderedIds.length;

  /// The canonical project this set belongs to: its id when the scope named
  /// one, else its root.
  String get project => projectId.isEmpty ? projectRoot : projectId;

  /// Whether [id] is part of the reviewed set.
  bool contains(String id) => versions.containsKey(id);

  /// The version [id] was reviewed at, or null when it is not in the set.
  int? versionOf(String id) => versions[id];

  /// What the reviewed set is, in words: its count, its host and its project.
  String get words {
    final where = project.isEmpty ? host : '$host · $project';
    final noun = count == 1 ? 'draft' : 'drafts';
    return '$count reviewed $noun on $where';
  }

  /// Whether [other] reviews the same set: one host instance, one canonical
  /// project, the same ids in the same order, each at the same version.
  bool sameAs(MarshalReviewedSet other) {
    if (instance != other.instance) return false;
    if (project.isNotEmpty &&
        other.project.isNotEmpty &&
        project != other.project) {
      return false;
    }
    if (orderedIds.length != other.orderedIds.length) return false;
    for (var i = 0; i < orderedIds.length; i++) {
      final id = orderedIds[i];
      if (id != other.orderedIds[i]) return false;
      if (versions[id] != other.versions[id]) return false;
    }
    return true;
  }

  /// What [fresh] no longer matches, in words: an id added, an id gone, an
  /// id at another version or in another place in the order. Empty when
  /// [fresh] reviews this same set.
  ///
  /// The words name item ids alone: a review says which item moved and never
  /// claims what a later status means.
  List<String> differencesFrom(MarshalReviewedSet fresh) => [
    if (instance != fresh.instance)
      'the set is on another host now'
    else ...[
      if (project.isNotEmpty &&
          fresh.project.isNotEmpty &&
          project != fresh.project)
        'the set is in another project now',
      for (final id in orderedIds)
        if (!fresh.contains(id))
          '$id is no longer in the set'
        else if (fresh.versionOf(id) != versions[id])
          '$id is at version ${fresh.versionOf(id)}, '
              'not ${versions[id]}',
      for (final id in fresh.orderedIds)
        if (!contains(id)) '$id joined the set',
      if (orderedIds.length == fresh.orderedIds.length &&
          orderedIds.isNotEmpty &&
          [
                for (final id in fresh.orderedIds)
                  if (contains(id)) id,
              ].join('\u0000') !=
              [
                for (final id in orderedIds)
                  if (fresh.contains(id)) id,
              ].join('\u0000'))
        'the order changed',
    ],
  ];

  @override
  bool operator ==(Object other) =>
      other is MarshalReviewedSet && sameAs(other);

  /// The same fields [sameAs] compares, so `a == b` implies equal hashes: an
  /// unnamed project is a wildcard there, so it cannot be hashed here.
  @override
  int get hashCode => Object.hash(
    instance,
    Object.hashAll(orderedIds),
    Object.hashAll([for (final id in orderedIds) versions[id]]),
  );

  @override
  String toString() => 'MarshalReviewedSet($words)';
}

/// One reviewed Factory submission: its ordered steps, their edges, priorities
/// and exclusions, what it needs from outside the set, and why it cannot be
/// approved as it stands (design D2, D4; plan 06-proposals).
///
/// The review offers exactly [approvable] — the stored drafts in [orderedIds]
/// order, at [versions] — and never widens itself to another draft the host
/// holds.
@immutable
class MarshalProposal {
  const MarshalProposal({
    required this.host,
    required this.instance,
    this.projectId = '',
    this.projectRoot = '',
    required this.submissionId,
    required this.title,
    required this.steps,
    required this.externalNeeds,
    required this.cycles,
    required this.blockers,
    required this.partial,
    this.observedAt,
    this.preview = '',
  });

  /// The host alias the submission was read under: display only.
  final String host;

  /// The proven daemon instance that owns the submission.
  final String instance;

  /// The project's canonical id on that daemon, when the scope named one.
  final String projectId;

  /// The project's root on that daemon: what the journal's edges name.
  final String projectRoot;

  /// The submission's own id on that daemon and project.
  final String submissionId;

  /// What the submission was called when it was made.
  final String title;

  /// Every member, ordered so a need comes before what needs it, with the
  /// submission's own order kept where nothing orders them.
  final List<MarshalProposalStep> steps;

  /// Every need of the set that names no member of it: an external need,
  /// named in words and never followed from here.
  final List<MarshalWorkUnresolvedNeed> externalNeeds;

  /// Every cycle in the set's needs.
  final List<MarshalWorkCycle> cycles;

  /// Why the set cannot be approved as it stands, empty when it can.
  final List<MarshalProposalBlocker> blockers;

  /// Whether the read covered less than the whole submission.
  final bool partial;

  /// When the read this proposal was resolved from was made.
  final DateTime? observedAt;

  /// The coordinator's own preview text for this work, when it wrote one
  /// before submitting plans. Discussion material only: nothing in a review
  /// is resolved from it, and an actionable proposal exists only for recorded
  /// drafts (design D3).
  final String preview;

  /// The canonical project this submission belongs to: its id when the scope
  /// named one, else its root.
  String get project => projectId.isEmpty ? projectRoot : projectId;

  /// The exact ordered item ids the review holds, prerequisites first.
  List<String> get orderedIds =>
      List.unmodifiable([for (final step in steps) step.id]);

  /// The version each reviewed item stands at in this read.
  Map<String, int> get versions =>
      Map.unmodifiable({for (final step in steps) step.id: step.version});

  /// The stored drafts the review could approve, in [orderedIds] order.
  List<MarshalProposalStep> get approvable => List.unmodifiable([
    for (final step in steps)
      if (step.draft) step,
  ]);

  /// The members that were approved already and cannot be approved again.
  List<MarshalProposalStep> get alreadyApproved => List.unmodifiable([
    for (final step in steps)
      if (step.alreadyApproved) step,
  ]);

  /// The members that may not run alongside another, in words: both titles,
  /// once each pair.
  List<String> get exclusionWords {
    final byId = {for (final step in steps) step.id: step};
    final seen = <String>{};
    final words = <String>[];
    for (final step in steps) {
      for (final other in step.notAlongside) {
        final pair = step.id.compareTo(other) <= 0
            ? '${step.id}\u0000$other'
            : '$other\u0000${step.id}';
        if (!seen.add(pair)) continue;
        final a = byId[step.id]?.title ?? step.id;
        final b = byId[other]?.title ?? other;
        words.add('$a is not alongside $b');
      }
    }
    return words;
  }

  /// Whether the review may approve its set as it stands: nothing blocks it
  /// and it holds at least one stored draft.
  bool get canApprove => blockers.isEmpty && approvable.isNotEmpty;

  /// The reviewed set the exact [ids] choose, in this review's order and at
  /// the versions it read. An id this review does not hold is left out, so a
  /// selection can never widen the review.
  MarshalReviewedSet reviewedSetOf(Iterable<String>? ids) {
    final chosen = ids?.toSet();
    final ordered = [
      for (final step in steps)
        if (step.draft && (chosen == null || chosen.contains(step.id))) step.id,
    ];
    return MarshalReviewedSet(
      host: host,
      instance: instance,
      projectId: projectId,
      projectRoot: projectRoot,
      orderedIds: List.unmodifiable(ordered),
      versions: Map.unmodifiable({for (final id in ordered) id: versions[id]!}),
    );
  }

  /// The set this review offers as it stands: every stored draft, in order.
  MarshalReviewedSet get reviewedSet => reviewedSetOf(null);

  @override
  String toString() =>
      'MarshalProposal($submissionId, ${steps.length} steps'
      '${blockers.isEmpty ? '' : ', blocked'})';
}

/// The item records a [FactoryStore] already holds for one submission: the
/// versions and stored titles the review reads. The wire type stays behind
/// this boundary, so a screen resolves a proposal and never names a record.
///
/// A record held for another project is left out: the same host-local id in
/// another project is another item.
List<FactoryItem> proposalDetailsOf(
  FactoryStore store,
  MarshalSubmission submission, {
  String host = '',
}) {
  final alias = submission.host.trim().isEmpty
      ? host.trim()
      : submission.host.trim();
  if (alias.isEmpty) return const [];
  final members = {for (final member in submission.members) member.id};
  final found = <String, FactoryItem>{};
  for (final item in store.items(host: alias)) {
    if (item.projectRoot.isNotEmpty &&
        submission.projectRoot.isNotEmpty &&
        item.projectRoot != submission.projectRoot) {
      continue;
    }
    final inSubmission = item.submission?.id == submission.id;
    if (!inSubmission && !members.contains(item.id)) continue;
    found.putIfAbsent(item.id, () => item);
  }
  return List.unmodifiable(found.values);
}

/// What the items a read holds no longer match about a reviewed set: the ids
/// the review approved that left the drafts, moved to another version, or left
/// the read altogether, and — when the recheck read them — the authority and
/// the freshness the review was approved under (plan 06-proposals task 2 step 3).
///
/// Empty when every reviewed id is still a stored draft at the version it was
/// reviewed at, the operator may still approve work on that host and the work
/// was read again: that is the only answer an approval may be sent on. The
/// words name item ids and versions alone, never a claim about what a later
/// state means.
///
/// [canApprove] is whether the operator may approve work on that host now,
/// read again when the recheck supplies it; false refuses the set. [readFailure]
/// is why the work could not be read again, as the bridge worded it; null is a
/// read that answered.
List<String> reviewedSetChanges(
  MarshalReviewedSet reviewed,
  Iterable<FactoryItem> items, {
  bool canApprove = true,
  String? readFailure,
}) {
  final byId = <String, FactoryItem>{};
  for (final item in items) {
    if (item.id.isEmpty) continue;
    if (item.projectRoot.isNotEmpty &&
        reviewed.projectRoot.isNotEmpty &&
        item.projectRoot != reviewed.projectRoot) {
      // Another project's item with the same local id is another item.
      continue;
    }
    byId.putIfAbsent(item.id, () => item);
  }
  final changes = <String>[
    if (!canApprove) 'you cannot approve work on this host from here',
    if (readFailure != null && readFailure.trim().isNotEmpty)
      'the work could not be read again: ${readFailure.trim()}',
  ];
  for (final id in reviewed.orderedIds) {
    final item = byId[id];
    if (item == null) {
      changes.add('$id is no longer in the read');
      continue;
    }
    if (item.state != 'draft') {
      changes.add('$id is ${item.state}, not a draft');
    } else if (item.version != reviewed.versionOf(id)) {
      changes.add(
        '$id is at version ${item.version}, '
        'not ${reviewed.versionOf(id)}',
      );
    }
  }
  return changes;
}

/// The notice a host gives a reviewed set that names another host, or null
/// when [reviewed] belongs to [host] (plan 06-proposals task 2): a set is one
/// host's own, so a similarly named one is never retargeted at this host.
String? reviewedSetOnHost(MarshalReviewedSet reviewed, String host) {
  final alias = reviewed.host.trim();
  if (alias.isEmpty || alias == host.trim()) return null;
  return 'That reviewed set is on another host.';
}

/// Resolves one submission's proposal from what the read already holds: its
/// verified membership, the detail records [store] keeps for its items, and
/// the read's own limits (plan 06-proposals task 1 steps 2 and 3).
///
/// Returns null when the submission is not verified as this conversation's
/// own: only its recorded drafts are a proposal a person can approve.
MarshalProposal? resolveSubmissionProposal({
  required MarshalWork work,
  required MarshalSubmission submission,
  FactoryStore? store,
  String host = '',
  bool partial = false,
  bool canApprove = true,
  String preview = '',
  DateTime? now,
}) {
  if (!submission.verified) return null;
  final alias = submission.host.trim().isEmpty
      ? host.trim()
      : submission.host.trim();
  return resolveMarshalProposal(
    work: work,
    instance: submission.instance,
    submissionId: submission.id,
    host: alias,
    projectId: submission.projectId,
    projectRoot: submission.projectRoot,
    details: store == null
        ? const []
        : proposalDetailsOf(store, submission, host: host),
    partial: partial,
    canApprove: canApprove,
    preview: preview,
    now: now,
  );
}

/// The coordinator's own preview of work it has not submitted as drafts:
/// discussion material, never a set to approve (design D3).
///
/// An agent may discuss a plan without creating it, and a proposal is
/// actionable only for recorded drafts: text parsed from an assistant message
/// never becomes one, so this carries no ids, no versions and no action.
@immutable
class MarshalProposalPreview {
  const MarshalProposalPreview({
    required this.host,
    required this.text,
    this.projectId = '',
    this.projectRoot = '',
    this.note = '',
    this.at,
  });

  /// The host alias the preview was written about.
  final String host;

  /// The text the coordinator wrote: shown as it was written, never parsed
  /// into a work item.
  final String text;

  /// The canonical project the discussion was about, when one was named.
  final String projectId;

  /// The project's root, when one was named.
  final String projectRoot;

  /// What the preview is, in the author's own words: why it was kept as
  /// material rather than submitted.
  final String note;

  /// When the preview was written, when the read records it.
  final DateTime? at;

  /// A preview is never actionable: this is always false, and it is why the
  /// review draws it apart from the stored drafts.
  bool get actionable => false;
}

/// Resolves one verified Factory submission into a reviewable proposal, on its
/// owning host, its canonical project and its own id (plan 06-proposals task 1
/// step 2).
///
/// Returns null when this read does not hold that submission: another host
/// instance carrying the same id, another project carrying the same id, an id
/// no submission in [work] names, or a submission that is not verified as this
/// conversation's own. A submission's id is host-local, so none of those is
/// this submission.
///
/// [details] are the whole item records the caller already holds — the ones
/// `FactoryStore` keeps for the items it read — which is where each step's
/// version and its stored title come from. [priorities] are the derived
/// priorities the caller read from the bridge's status when it served them; a
/// step the map does not name reads its own stored tier.
///
/// [partial] is the read's own limit (`MarshalWork.partial`, a limited or
/// cached answer): it makes the coverage partial and disables approval.
/// [canApprove] is whether this operator may approve work on that host at
/// all; false is the missing-permission blocker.
MarshalProposal? resolveMarshalProposal({
  required MarshalWork work,
  required String instance,
  required String submissionId,
  String host = '',
  String projectId = '',
  String projectRoot = '',
  Iterable<FactoryItem> details = const [],
  Map<String, PriorityInfo> priorities = const {},
  bool partial = false,
  bool canApprove = true,
  String preview = '',
  DateTime? now,
}) {
  if (instance.isEmpty || submissionId.isEmpty) return null;
  final submission = work.submissionOf(
    instance,
    submissionId,
    projectId: projectId,
    projectRoot: projectRoot,
  );
  // Another host, or another project, carrying the same id: not this
  // submission. An unverified submission is another conversation's own, so it
  // is not this conversation's proposal either.
  if (submission == null || !submission.verified) return null;
  if (submission.instance != instance) return null;

  final alias = host.trim().isEmpty
      ? (submission.host.trim().isEmpty ? instance : submission.host.trim())
      : host.trim();

  final records = <String, FactoryItem>{};
  for (final detail in details) {
    if (detail.id.isEmpty) continue;
    if (detail.projectRoot.isNotEmpty &&
        submission.projectRoot.isNotEmpty &&
        detail.projectRoot != submission.projectRoot) {
      // Another project's item with the same local id is another item.
      continue;
    }
    records.putIfAbsent(detail.id, () => detail);
  }

  final members = {for (final member in submission.members) member.id: member};
  final ids = members.keys.toSet();
  final ordered = _orderedMembers(submission.members, ids);

  var missingRecord = false;
  var foreignProject = false;
  final steps = <MarshalProposalStep>[];
  final external = <MarshalWorkUnresolvedNeed>[];
  final externalKeys = <String>{};

  void noteExternal(String itemId, String needId) {
    if (externalKeys.add('$itemId\u0000$needId')) {
      external.add(
        MarshalWorkUnresolvedNeed(
          itemId: itemId,
          needId: needId,
          instance: submission.instance,
          projectId: submission.projectId,
        ),
      );
    }
  }

  for (final member in ordered) {
    final detail = records[member.id];
    if (detail == null) missingRecord = true;
    final heldTitle = (detail?.title ?? '').trim();
    final memberTitle = member.title.trim();
    // The stored record's own title, never one from preview text.
    final title = heldTitle.isNotEmpty
        ? heldTitle
        : (memberTitle.isNotEmpty ? memberTitle : member.id);
    final state = (detail?.state ?? '').trim().isEmpty
        ? member.state
        : detail!.state.trim();
    if (detail != null &&
        submission.projectRoot.isNotEmpty &&
        detail.projectRoot.isNotEmpty &&
        detail.projectRoot != submission.projectRoot) {
      foreignProject = true;
    }
    final needsIn = <String>[];
    final externalHere = <String>[];
    for (final need in member.needs) {
      if (need == member.id) continue;
      if (ids.contains(need)) {
        if (!needsIn.contains(need)) needsIn.add(need);
      } else {
        if (!externalHere.contains(need)) externalHere.add(need);
        noteExternal(member.id, need);
      }
    }
    final alongsideIn = <String>[];
    for (final other in member.notAlongside) {
      if (other == member.id || !ids.contains(other)) continue;
      if (!alongsideIn.contains(other)) alongsideIn.add(other);
    }
    steps.add(
      MarshalProposalStep(
        id: member.id,
        title: title,
        version: detail?.version ?? 0,
        state: state,
        position: member.position,
        priority:
            priorities[member.id] ??
            PriorityInfo.fromWire(priority: detail?.priority),
        needs: List.unmodifiable(needsIn),
        notAlongside: List.unmodifiable(alongsideIn),
        externalNeeds: List.unmodifiable(externalHere),
        recorded: detail != null,
      ),
    );
  }

  for (final need in submission.unresolvedNeeds) {
    if (need.itemId.isEmpty || need.needId.isEmpty) continue;
    noteExternal(need.itemId, need.needId);
  }

  final cycleItems = _cycles(
    ids,
    {for (final step in steps) step.id: step},
    instance: submission.instance,
    projectId: submission.projectId,
  );
  final cycles = <MarshalWorkCycle>[];
  final cycleKeys = <String>{};
  for (final cycle in [...submission.cycles, ...cycleItems]) {
    final key = [...cycle.items]..sort();
    if (cycleKeys.add(key.join('\u0000'))) cycles.add(cycle);
  }

  final draftless = steps.where((step) => step.draft).isEmpty;
  final blockers = <MarshalProposalBlocker>[
    if (partial || missingRecord || submission.unresolvedNeeds.isNotEmpty)
      MarshalProposalBlocker.partialCoverage,
    if (!canApprove) MarshalProposalBlocker.missingPermission,
    if (cycles.isNotEmpty) MarshalProposalBlocker.cycle,
    if (submission.incomplete || foreignProject)
      MarshalProposalBlocker.changedMembership,
    if (draftless) MarshalProposalBlocker.nothingToApprove,
  ];

  return MarshalProposal(
    host: alias,
    instance: submission.instance,
    projectId: submission.projectId,
    projectRoot: submission.projectRoot,
    submissionId: submission.id,
    title: submission.title.trim().isEmpty
        ? submission.id
        : submission.title.trim(),
    steps: List.unmodifiable(steps),
    externalNeeds: List.unmodifiable(external),
    cycles: List.unmodifiable(cycles),
    blockers: List.unmodifiable(blockers),
    partial: partial || missingRecord,
    observedAt: now ?? work.observedAt,
    preview: preview,
  );
}

/// The submission's members ordered so a need inside the set comes before what
/// needs it, keeping the submission's own order where nothing orders them
/// (plan 06-proposals task 2: the approval order is prerequisites first).
///
/// A need outside the set never orders it: it is another item's work, not part
/// of this set. A cycle falls back to the submission's order rather than
/// looping, and the bridge is what refuses it.
List<MarshalWorkItem> _orderedMembers(
  List<MarshalWorkItem> members,
  Set<String> ids,
) {
  // A member id repeated in the submission is one member here: the order holds
  // each id once, so a duplicate can never stall the loop.
  final unique = <MarshalWorkItem>[];
  final seenIds = <String>{};
  for (final member in members) {
    if (!seenIds.add(member.id)) continue;
    unique.add(member);
  }
  final placed = <String>{};
  final order = <MarshalWorkItem>[];
  while (order.length < unique.length) {
    var progressed = false;
    for (final member in unique) {
      if (placed.contains(member.id)) continue;
      final waiting = member.needs.any(
        (need) =>
            need != member.id && ids.contains(need) && !placed.contains(need),
      );
      if (waiting) continue;
      order.add(member);
      placed.add(member.id);
      progressed = true;
    }
    if (progressed) continue;
    for (final member in unique) {
      if (placed.add(member.id)) order.add(member);
    }
  }
  return order;
}

/// Every cycle in the set's own needs, each once, in a deterministic order.
List<MarshalWorkCycle> _cycles(
  Set<String> ids,
  Map<String, MarshalProposalStep> steps, {
  required String instance,
  required String projectId,
}) {
  final found = <MarshalWorkCycle>[];
  final seen = <String>{};
  final ordered = ids.toList()..sort();
  for (final start in ordered) {
    final path = <String>[start];
    void walk(String at) {
      for (final need in steps[at]?.needs ?? const <String>[]) {
        if (!ids.contains(need)) continue;
        final index = path.indexOf(need);
        if (index >= 0) {
          final cycle = path.sublist(index);
          final key = [...cycle]..sort();
          if (seen.add(key.join('\u0000'))) {
            found.add(
              MarshalWorkCycle(
                items: List.unmodifiable([...cycle, need]),
                instance: instance,
                projectId: projectId,
              ),
            );
          }
          continue;
        }
        path.add(need);
        walk(need);
        path.removeLast();
      }
    }

    walk(start);
  }
  return found;
}
