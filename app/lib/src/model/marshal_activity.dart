// The supervisor's scoped Activity projection (supervisor design D2, plan
// 03-work-model): timestamped assignment changes, authoritative Factory and PR
// events, approvals, questions and recovery outcomes, for one scope.
//
// It reads no host and fetches nothing: it projects only the accessible audit
// records, item history, assignment result revisions and PR observations the
// caller already holds, filters them to the scope the Work projection resolved,
// and deduplicates by origin plus durable event identity or typed revision.
// A row is a record for the Activity view, never a chat message.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'age.dart' show relativeAge;
import 'audit_log_model.dart'
    show
        AuditFieldChange,
        AuditRow,
        AuditSubject,
        AuditTitles,
        ShortIds,
        auditRowOf;
import 'marshal_model.dart' show MarshalAssignment, MarshalAssignmentState;
import 'marshal_supervisor.dart' show MarshalScope;
import 'marshal_work.dart' show MarshalWork, MarshalWorkItem;
import 'place.dart';
import 'work_item_model.dart' show activitySentence, whoActed;

/// Where one activity row came from.
enum MarshalActivityOrigin {
  /// A host's audit record (`GET /api/audit`).
  audit,

  /// One event of a Factory item's journal.
  item,

  /// One revision of an assignment's observed result.
  assignment,

  /// One pull request observation.
  pull,
}

/// One timestamped row of the Activity view.
@immutable
class MarshalActivity {
  const MarshalActivity({
    required this.id,
    required this.origin,
    required this.kind,
    required this.text,
    this.detail = '',
    this.who = '',
    required this.at,
    this.age,
    this.ageWords,
    this.host = '',
    this.instance = '',
    this.project = '',
    this.projectId = '',
    this.projectRoot = '',
    this.itemId = '',
    this.assignmentId = '',
    this.submissionId = '',
    this.pullId = '',
    this.revision,
    this.place,
    this.linkReason,
    this.observed = false,
    this.refused = false,
    this.reason = '',
    this.changes = const [],
  });

  /// What makes two rows one: the origin plus its durable event id or typed
  /// revision. A repeated poll and one event observed twice are one row.
  final String id;

  final MarshalActivityOrigin origin;

  /// What kind of change: a journal event's kind, a factory command's kind,
  /// an assignment's state, or `observation`/`pull`.
  final String kind;

  /// The words a person reads: the audit log's or the journal's wording.
  final String text;

  /// The detail beside the words: the daemon's route, a message, or a pull
  /// request's URL.
  final String detail;

  /// Who did it, in words: an audit actor or the journal's role.
  final String who;

  /// The source timestamp, or null when the source gave none.
  final DateTime? at;

  /// How long ago, or null when there is no source timestamp.
  final Duration? age;

  /// The relative age in the design system's words, or null when missing.
  final String? ageWords;

  /// The host alias the row was read under: display only.
  final String host;

  /// The proven daemon instance that owns the row, or empty when unproven.
  final String instance;

  /// The project the row names, when it names one.
  final String project;

  /// The project's canonical id on that daemon, when the scope named one.
  final String projectId;

  /// The project's root on that daemon, when the source named one.
  final String projectRoot;

  /// The Factory item the row names, or empty.
  final String itemId;

  /// The assignment the row names, or empty.
  final String assignmentId;

  /// The submission the row's item belongs to, or empty.
  final String submissionId;

  /// The pull request the row names, or empty.
  final String pullId;

  /// The typed revision: a journal event's durable sequence or an
  /// assignment's result revision. Null for an observation or an audit record.
  final int? revision;

  /// Where the row opens: a daemon-provided place or a validated existing
  /// destination. Null when no accessible destination exists.
  final Place? place;

  /// Why the row cannot open a destination, when it cannot: a
  /// noninteractive row shows this reason instead of a link.
  final String? linkReason;

  /// Whether this is a current observation shown because the event history
  /// was missing, never a synthetic event.
  final bool observed;

  /// Whether the record was refused.
  final bool refused;

  /// Why it was refused, in the daemon's words.
  final String reason;

  /// The fields a settings write changed (audit D8), each with its value only
  /// when the field is on the allowlist: redacted content carries the field
  /// name alone.
  final List<AuditFieldChange> changes;

  /// Whether the row opens a source destination.
  bool get linked => place != null;

  /// Whether the row is a current observation rather than a recorded event.
  bool get isObservation => observed;

  @override
  String toString() =>
      'MarshalActivity(${origin.name}, $kind, $at, ${place == null ? 'no link' : 'linked'})';
}

/// One host's accessible audit records, with the daemon the app proved for
/// that alias.
@immutable
class MarshalAuditSource {
  const MarshalAuditSource({
    required this.host,
    required this.instance,
    this.records = const [],
    this.partial = false,
    this.unavailable,
  });

  /// The alias the host was read under.
  final String host;

  /// The proven daemon instance: an audit record's host is never guessed from
  /// its alias.
  final String instance;

  /// The records the app may read from that host's audit log.
  final List<AuditRecord> records;

  /// Whether the read covered less than the host's whole log.
  final bool partial;

  /// Why this source could not be read, when it could not: an unavailable
  /// remote source still marks the history partial rather than silent.
  final String? unavailable;

  @override
  String toString() =>
      'MarshalAuditSource($host${unavailable == null ? '' : ', unavailable'})';
}

/// One observation of an assignment's result revision, as the daemon
/// reported it: the assignment, its typed revision and when it was observed.
@immutable
class MarshalAssignmentRevision {
  const MarshalAssignmentRevision({
    required this.assignment,
    required this.instance,
    this.host = '',
    this.projectId = '',
    this.projectRoot = '',
    required this.revision,
    this.at,
    this.place,
  });

  final MarshalAssignment assignment;

  /// The proven daemon instance that owns the assignment.
  final String instance;

  final String host;
  final String projectId;
  final String projectRoot;

  /// The typed revision of the assignment's observed result: two revisions of
  /// one assignment are two rows and a repeated poll of one is one.
  final int revision;

  /// When this revision was observed, or null when the source gave none.
  final DateTime? at;

  /// Where the daemon said it opens, when it provided one.
  final Place? place;

  /// What makes two observations of one revision one row.
  String get key => '$instance\u0000${assignment.id}\u0000$revision';

  @override
  String toString() => 'MarshalAssignmentRevision($instance $key)';
}

/// One pull request observation, with the host and daemon instance it was
/// read from.
@immutable
class MarshalPullObservation {
  const MarshalPullObservation({
    required this.record,
    required this.instance,
    this.host = '',
    this.place,
  });

  final PullRecord record;

  /// The proven daemon instance that read it.
  final String instance;

  final String host;

  /// Where the daemon said it opens, when it provided one.
  final Place? place;

  @override
  String toString() => 'MarshalPullObservation($instance #${record.number})';
}

/// The scoped event history for one scope, sorted newest first.
@immutable
class MarshalActivityHistory {
  const MarshalActivityHistory({
    required this.rows,
    required this.partial,
    required this.limited,
    required this.cachedOnly,
    required this.missingAges,
    this.failure,
    this.unavailable = const [],
    required this.observedAt,
  });

  /// Every row, newest first, with a deterministic tie break. A historical
  /// row stays historical: its wording and timestamp are its own, whatever
  /// fresh status a referenced destination now has.
  final List<MarshalActivity> rows;

  /// Whether the history covers less than the scope's whole activity: a partial
  /// read, a source that failed or was partial, an incomplete submission or
  /// a missing event history shown as a current observation.
  final bool partial;

  /// Whether the snapshot was limited.
  final bool limited;

  /// Whether the snapshot could not be refreshed.
  final bool cachedOnly;

  /// Whether any row's source timestamp (and so its age) is missing.
  final bool missingAges;

  /// Why the history is partial, in the app's words, or null.
  final String? failure;

  /// The sources that could not be read, in the app's words.
  final List<String> unavailable;

  /// When the history was built: the timestamp a screen shows.
  final DateTime observedAt;

  /// The rows that name one item on one daemon, in timeline order.
  List<MarshalActivity> forItem(String instance, String itemId) =>
      List.unmodifiable([
        for (final row in rows)
          if (row.instance == instance && row.itemId == itemId) row,
      ]);

  /// The rows that name one assignment on one daemon, in timeline order.
  List<MarshalActivity> forAssignment(String instance, String assignmentId) =>
      List.unmodifiable([
        for (final row in rows)
          if (row.instance == instance && row.assignmentId == assignmentId) row,
      ]);

  /// The rows that name one pull request on one daemon.
  List<MarshalActivity> forPull(String instance, String pullId) =>
      List.unmodifiable([
        for (final row in rows)
          if (row.instance == instance && row.pullId == pullId) row,
      ]);

  @override
  String toString() =>
      'MarshalActivityHistory(${rows.length} rows'
      '${partial ? ', partial' : ''})';
}

/// Builds one scope's Activity history from [work], loaded item [details],
/// accessible [audit] records, assignment result revisions and pull
/// [pulls] observations.
///
/// It fetches nothing: every source is already held by a store, [details] are
/// the items a screen loaded whole (never every item's history), and an audit
/// source is filtered to the scope's projects and daemons so unrelated host
/// audit data never shows. [now] is the clock relative ages are measured by.
MarshalActivityHistory buildMarshalActivity({
  required MarshalWork work,
  Iterable<FactoryItem> details = const [],
  Iterable<MarshalAuditSource> audit = const [],
  Iterable<MarshalAssignmentRevision> assignments = const [],
  Iterable<MarshalPullObservation> pulls = const [],
  AuditTitles titles = const ShortIds(),
  DateTime Function()? now,
}) {
  final clock = now ?? DateTime.now;
  final observedAt = clock();
  final scope = work.scope;
  final rows = <MarshalActivity>[];
  final seen = <String>{};
  final unavailable = <String>[];
  var partial = work.partial || work.limited || work.cachedOnly;
  var missingAges = false;

  void addUnavailable(String words) {
    final trimmed = words.trim();
    if (trimmed.isEmpty) return;
    partial = true;
    if (!unavailable.contains(trimmed)) unavailable.add(trimmed);
  }

  void addRow({
    required String id,
    required MarshalActivityOrigin origin,
    required String kind,
    required String text,
    String detail = '',
    String who = '',
    DateTime? at,
    String host = '',
    String instance = '',
    String project = '',
    String projectId = '',
    String projectRoot = '',
    String itemId = '',
    String assignmentId = '',
    String submissionId = '',
    String pullId = '',
    int? revision,
    Place? place,
    String? linkReason,
    bool observed = false,
    bool refused = false,
    String reason = '',
    List<AuditFieldChange> changes = const [],
  }) {
    final age = at == null ? null : _ageOf(at, observedAt);
    if (at == null || age == null) missingAges = true;
    if (!seen.add(id)) return;
    rows.add(
      MarshalActivity(
        id: id,
        origin: origin,
        kind: kind,
        text: text,
        detail: detail,
        who: who,
        at: at,
        age: age,
        ageWords: at == null ? null : relativeAge(at, observedAt),
        host: host,
        instance: instance,
        project: project,
        projectId: projectId,
        projectRoot: projectRoot,
        itemId: itemId,
        assignmentId: assignmentId,
        submissionId: submissionId,
        pullId: pullId,
        revision: revision,
        place: place,
        linkReason: linkReason,
        observed: observed,
        refused: refused,
        reason: reason,
        changes: List.unmodifiable(changes),
      ),
    );
  }

  // Accessible audit records, filtered to the scope's daemons and projects
  // and worded with the Settings Audit section's own table.
  for (final source in audit) {
    final instance = source.instance.trim();
    final host = source.host.trim();
    final reason = (source.unavailable ?? '').trim();
    if (reason.isNotEmpty) {
      addUnavailable(reason);
      continue;
    }
    if (instance.isEmpty) {
      addUnavailable(
        host.isEmpty
            ? 'An audit source could not be identified'
            : 'The daemon on $host could not be identified',
      );
      continue;
    }
    if (!scope.coversInstance(instance)) {
      // Another daemon's audit log: never shown in a scope that does not
      // cover that daemon.
      continue;
    }
    if (source.partial) partial = true;
    for (final record in source.records) {
      if (!_auditInScope(work, instance, record)) continue;
      final row = auditRowOf(record, titles: titles, now: clock);
      final at = _parseTime(record.ts);
      final (place, linkReason) = _auditDestination(work, instance, host, row);
      final itemId = row.subject == AuditSubject.item ? row.subjectId : '';
      final item = itemId.isEmpty ? null : work.itemOf(instance, itemId);
      final project = (record.project ?? '').trim();
      final projectId = _projectIdOf(scope, instance, project);
      final route = (record.route ?? '').trim();
      final recordKind = (record.kind ?? '').trim();
      final method = (record.method ?? '').trim();
      final kind = recordKind.isNotEmpty
          ? recordKind
          : (method.isEmpty ? 'audit' : method);
      final id =
          'audit\u0000$instance\u0000${record.ts}\u0000$route'
          '\u0000${record.requestID ?? ''}\u0000${row.who}'
          '\u0000${row.what}\u0000${row.subject.name}'
          '\u0000${row.subjectId}\u0000${record.item ?? ''}'
          '\u0000$project\u0000${record.status}\u0000$kind'
          '\u0000${row.detail}';
      addRow(
        id: id,
        origin: MarshalActivityOrigin.audit,
        kind: kind,
        text: row.what,
        detail: row.detail,
        who: row.who,
        at: at,
        host: host.isEmpty ? _aliasOf(scope, instance) : host,
        instance: instance,
        project: project,
        projectId: projectId,
        projectRoot: project,
        itemId: itemId,
        submissionId: item?.submissionId ?? '',
        place: place,
        linkReason: linkReason,
        refused: row.refused,
        reason: row.reason,
        changes: row.changes,
      );
    }
  }

  // A loaded item's journal: only details whose item is in accessible scope,
  // deduplicated by the durable event sequence.
  final itemsWithHistory = <String>{};
  for (final detail in details) {
    final workItem = _workItemOfDetail(work, detail);
    if (workItem == null) continue;
    final instance = workItem.instance;
    final host = workItem.host;
    final place = _itemPlace(scope, workItem);
    final key = '$instance\u0000${workItem.id}';
    for (final event in detail.history) {
      itemsWithHistory.add(key);
      final at = _parseTime(event.at);
      final message = event.message.trim();
      final sentence = activitySentence(detail, event);
      final text = sentence ?? (message.isEmpty ? event.kind : message);
      final detailText = sentence != null && message.isNotEmpty
          ? message
          : event.kind;
      addRow(
        id: 'item\u0000$instance\u0000${workItem.id}\u0000${event.sequence}',
        origin: MarshalActivityOrigin.item,
        kind: event.kind,
        text: text,
        detail: detailText,
        who: whoActed(detail, event),
        at: at,
        host: host,
        instance: instance,
        project: workItem.projectRoot,
        projectId: workItem.projectId,
        projectRoot: workItem.projectRoot,
        itemId: workItem.id,
        submissionId: workItem.submissionId,
        revision: event.sequence,
        place: place,
      );
    }
  }

  // An item whose event history was not loaded: surface the current
  // observation as an observation, never as a synthetic event on a quiet
  // refresh (the same state at the same time keeps the same row).
  for (final item in work.items) {
    final key = '${item.instance}\u0000${item.id}';
    if (itemsWithHistory.contains(key)) continue;
    partial = true;
    final at = item.updatedAt;
    final id =
        'item\u0000observation\u0000${item.instance}\u0000${item.id}'
        '\u0000${item.state}\u0000${item.stage.name}'
        '\u0000${at?.toIso8601String() ?? ''}\u0000${item.waiting ?? ''}';
    addRow(
      id: id,
      origin: MarshalActivityOrigin.item,
      kind: 'observation',
      text: '${item.title} is ${item.state}',
      detail: item.waiting ?? '',
      at: at,
      host: item.host,
      instance: item.instance,
      project: item.projectRoot,
      projectId: item.projectId,
      projectRoot: item.projectRoot,
      itemId: item.id,
      submissionId: item.submissionId,
      observed: true,
      place: _itemPlace(scope, item),
    );
  }

  // Assignment result revisions: one row per typed revision, so two revisions
  // of one assignment are two rows and a repeated poll is one.
  final assignmentsWithRevisions = <String>{};
  for (final revision in assignments) {
    final instance = revision.instance.trim();
    if (instance.isEmpty) {
      addUnavailable(
        'The daemon of an assignment revision could not be identified',
      );
      continue;
    }
    if (!scope.coversInstance(instance)) continue;
    final assignment = revision.assignment;
    if (!_assignmentInScope(work, instance, assignment.projectId)) continue;
    assignmentsWithRevisions.add('$instance\u0000${assignment.id}');
    final host = revision.host.trim().isEmpty
        ? _aliasOf(scope, instance)
        : revision.host.trim();
    final at = revision.at ?? assignment.observedAt ?? assignment.updatedAt;
    final projectId = assignment.projectId.trim();
    final projectRoot = revision.projectRoot.trim().isEmpty
        ? _rootOf(scope, instance, projectId)
        : revision.projectRoot.trim();
    final place =
        revision.place ??
        _assignmentPlace(
          work,
          instance: instance,
          host: host,
          projectId: projectId,
        );
    final failed =
        assignment.state == MarshalAssignmentState.failed ||
        assignment.state == MarshalAssignmentState.expired;
    addRow(
      id:
          'assignment\u0000$instance\u0000${assignment.id}'
          '\u0000${revision.revision}',
      origin: MarshalActivityOrigin.assignment,
      kind: assignment.state.name,
      text: _assignmentText(assignment),
      detail: (assignment.failure ?? '').trim(),
      at: at,
      host: host,
      instance: instance,
      project: projectRoot,
      projectId: projectId,
      projectRoot: projectRoot,
      assignmentId: assignment.id,
      revision: revision.revision,
      place: place,
      linkReason: place == null ? 'Its project is outside this scope' : null,
      refused: failed,
      reason: assignment.reason ?? '',
    );
  }

  // A current assignment with no observed result revision: surface it as a
  // current observation, never a synthetic revision.
  for (final entry in [...work.ownedAssignments, ...work.observedLinks]) {
    final instance = entry.instance.trim();
    if (instance.isEmpty) continue;
    if (!scope.coversInstance(instance)) continue;
    final assignment = entry.assignment;
    if (!_assignmentInScope(work, instance, assignment.projectId)) continue;
    final key = '$instance\u0000${assignment.id}';
    if (assignmentsWithRevisions.contains(key)) continue;
    partial = true;
    final host = assignment.host.trim().isEmpty
        ? _aliasOf(scope, instance)
        : assignment.host.trim();
    final at = assignment.observedAt ?? assignment.updatedAt;
    final projectId = assignment.projectId.trim();
    final projectRoot = _rootOf(scope, instance, projectId);
    final place = _assignmentPlace(
      work,
      instance: instance,
      host: host,
      projectId: projectId,
    );
    final failed =
        assignment.state == MarshalAssignmentState.failed ||
        assignment.state == MarshalAssignmentState.expired;
    addRow(
      id:
          'assignment\u0000observation\u0000$instance\u0000${assignment.id}'
          '\u0000${assignment.state.name}'
          '\u0000${at?.toIso8601String() ?? ''}'
          '\u0000${assignment.failure ?? ''}'
          '\u0000${assignment.reason ?? ''}',
      origin: MarshalActivityOrigin.assignment,
      kind: assignment.state.name,
      text: _assignmentText(assignment),
      detail: (assignment.failure ?? '').trim(),
      at: at,
      host: host,
      instance: instance,
      project: projectRoot,
      projectId: projectId,
      projectRoot: projectRoot,
      assignmentId: assignment.id,
      place: place,
      linkReason: place == null ? 'Its project is outside this scope' : null,
      observed: true,
      refused: failed,
      reason: assignment.reason ?? '',
    );
  }

  // Pull request observations in scope: repeated polls at the same revision
  // collapse into one row, and an observation on a project outside the scope
  // is never shown as this scope's activity.
  for (final observation in pulls) {
    final record = observation.record;
    final instance = observation.instance.trim();
    if (instance.isEmpty) {
      addUnavailable(
        'The daemon of a pull request observation could not be identified',
      );
      continue;
    }
    if (!scope.coversInstance(instance)) continue;
    final projectRoot = record.projectRoot.trim();
    if (!scope.hostLocal && !_coversProject(scope, instance, projectRoot)) {
      continue;
    }
    final host = observation.host.trim().isEmpty
        ? _aliasOf(scope, instance)
        : observation.host.trim();
    final updated = record.updatedAt;
    final at = updated > 0
        ? DateTime.fromMillisecondsSinceEpoch(updated, isUtc: true).toLocal()
        : null;
    final place = observation.place ?? _pullPlace(scope, instance, projectRoot);
    final projectId = _projectIdOf(scope, instance, projectRoot);
    final unavailableChecks = (record.unavailable ?? '').trim();
    final itemId = (record.factoryItem ?? '').trim();
    final item = itemId.isEmpty ? null : work.itemOf(instance, itemId);
    addRow(
      id:
          'pull\u0000$instance\u0000${record.repoID}\u0000${record.number}'
          '\u0000${record.headSHA}\u0000${record.state.wire}\u0000$updated',
      origin: MarshalActivityOrigin.pull,
      kind: 'pull',
      text: _pullText(record),
      detail: unavailableChecks.isNotEmpty ? unavailableChecks : record.url,
      at: at,
      host: host,
      instance: instance,
      project: projectRoot,
      projectId: projectId,
      projectRoot: projectRoot,
      itemId: itemId,
      submissionId: item?.submissionId ?? '',
      pullId: record.id,
      place: place,
      linkReason: place == null ? 'Its project is outside this scope' : null,
    );
  }

  // Newest first, with a deterministic tie break for equal timestamps; a row
  // whose source timestamp is missing sorts last rather than as no time.
  rows.sort((a, b) {
    final at = a.at;
    final bt = b.at;
    if (at != null && bt != null) {
      final byTime = bt.compareTo(at);
      if (byTime != 0) return byTime;
    } else if (at != null) {
      return -1;
    } else if (bt != null) {
      return 1;
    }
    final byOrigin = a.origin.index.compareTo(b.origin.index);
    if (byOrigin != 0) return byOrigin;
    final byInstance = a.instance.compareTo(b.instance);
    if (byInstance != 0) return byInstance;
    final byId = a.id.compareTo(b.id);
    if (byId != 0) return byId;
    final byKind = a.kind.compareTo(b.kind);
    if (byKind != 0) return byKind;
    return a.text.compareTo(b.text);
  });

  return MarshalActivityHistory(
    rows: List.unmodifiable(rows),
    partial: partial,
    limited: work.limited,
    cachedOnly: work.cachedOnly,
    missingAges: missingAges,
    failure: unavailable.isNotEmpty ? unavailable.first : work.readFailure,
    unavailable: List.unmodifiable(unavailable),
    observedAt: observedAt,
  );
}

/// Whether an audit record is in the scope's accessible projects and
/// daemons. A record that names no project and no item is host-scoped and
/// belongs to a host-local scope only, never to a project-filtered one.
bool _auditInScope(MarshalWork work, String instance, AuditRecord record) {
  final scope = work.scope;
  if (!scope.coversInstance(instance)) return false;
  final project = (record.project ?? '').trim();
  if (project.isNotEmpty) {
    return scope.hostLocal || _coversProject(scope, instance, project);
  }
  final item = (record.item ?? '').trim();
  if (item.isNotEmpty) {
    if (work.itemOf(instance, item) != null) return true;
    return scope.hostLocal;
  }
  return scope.hostLocal;
}

/// Where one audit record opens: a validated existing item or project
/// destination when it is accessible, and a noninteractive reason otherwise.
(Place?, String?) _auditDestination(
  MarshalWork work,
  String instance,
  String host,
  AuditRow row,
) {
  final scope = work.scope;
  switch (row.subject) {
    case AuditSubject.item:
      final item = work.itemOf(instance, row.subjectId);
      if (item == null) {
        return (null, 'Its item is not in accessible scope');
      }
      return (_itemPlace(scope, item), null);
    case AuditSubject.project:
      final root = row.subjectId.trim();
      if (root.isEmpty) {
        return (null, 'Its project is not in accessible scope');
      }
      if (!scope.hostLocal && !_coversProject(scope, instance, root)) {
        return (null, 'Its project is outside this scope');
      }
      final projectId = _projectIdOf(scope, instance, root);
      final alias = host.isEmpty ? _aliasOf(scope, instance) : host;
      return (
        Place(
          PlaceKind.project,
          host: alias.isEmpty || alias == scope.servingHost ? null : alias,
          id: projectId.isNotEmpty ? projectId : root,
        ),
        null,
      );
    case AuditSubject.session:
    case AuditSubject.agent:
    case AuditSubject.host:
    case AuditSubject.none:
      return (null, 'It has no destination open in this conversation');
  }
}

/// The item a loaded detail record belongs to, when it is in scope.
MarshalWorkItem? _workItemOfDetail(MarshalWork work, FactoryItem detail) {
  final host = detail.hostID.trim();
  for (final item in work.items) {
    if (item.id != detail.id) continue;
    if (host.isEmpty) {
      if (item.instance == work.scope.servingInstance) return item;
    } else if (item.host == host || item.instance == host) {
      return item;
    }
  }
  for (final entry in work.scope.entries) {
    if (entry.projectRoot != detail.projectRoot) continue;
    if (host.isNotEmpty && entry.host != host && entry.instance != host) {
      continue;
    }
    final item = work.itemOf(entry.instance, detail.id);
    if (item != null) return item;
  }
  return null;
}

/// The existing Floor destination of one accessible item.
Place _itemPlace(MarshalScope scope, MarshalWorkItem item) =>
    Place.floorWithItem(
      item.host == scope.servingHost ? '' : item.host,
      item.id,
    );

/// The existing Pull requests destination, when its project is in scope.
Place? _pullPlace(MarshalScope scope, String instance, String projectRoot) {
  if (!scope.hostLocal && !_coversProject(scope, instance, projectRoot)) {
    return null;
  }
  return const Place(PlaceKind.pulls);
}

/// The Marshal destination of the conversation, when the assignment's project
/// is in scope.
Place? _assignmentPlace(
  MarshalWork work, {
  required String instance,
  required String host,
  required String projectId,
}) {
  if (!_assignmentInScope(work, instance, projectId)) return null;
  final scope = work.scope;
  final task = scope.taskId.trim();
  return Place(
    PlaceKind.marshal,
    host: host.isEmpty || host == scope.servingHost ? null : host,
    id: task.isEmpty ? null : task,
  );
}

/// Whether an assignment's project is in accessible scope.
bool _assignmentInScope(MarshalWork work, String instance, String projectId) {
  if (instance.isEmpty) return false;
  final scope = work.scope;
  if (!scope.coversInstance(instance)) return false;
  if (scope.hostLocal) return true;
  final project = projectId.trim();
  if (project.isEmpty) return false;
  return scope.covers(instance, project);
}

/// The project's canonical id in the scope, when an entry names that project
/// by root or id.
String _projectIdOf(MarshalScope scope, String instance, String project) {
  final trimmed = project.trim();
  if (trimmed.isEmpty) return '';
  for (final entry in scope.entries) {
    if (entry.instance != instance) continue;
    if (entry.projectRoot == trimmed || entry.projectId == trimmed) {
      return entry.projectId;
    }
  }
  return '';
}

/// Whether a project is in the scope on that daemon.
bool _coversProject(MarshalScope scope, String instance, String project) =>
    _projectIdOf(scope, instance, project).isNotEmpty;

/// The project's root in the scope, when the entry named one.
String _rootOf(MarshalScope scope, String instance, String projectId) {
  final trimmed = projectId.trim();
  if (trimmed.isEmpty) return '';
  for (final entry in scope.entries) {
    if (entry.instance == instance && entry.projectId == trimmed) {
      return entry.projectRoot;
    }
  }
  return '';
}

/// The host alias of one daemon in the scope, or empty.
String _aliasOf(MarshalScope scope, String instance) {
  for (final entry in scope.entries) {
    if (entry.instance == instance) return entry.host;
  }
  return '';
}

/// What an assignment change reads as: its state, then its failure or reason.
String _assignmentText(MarshalAssignment assignment) {
  final state = switch (assignment.state) {
    MarshalAssignmentState.dispatching => 'dispatching',
    MarshalAssignmentState.pending => 'pending',
    MarshalAssignmentState.running => 'running',
    MarshalAssignmentState.linked => 'linked',
    MarshalAssignmentState.failed => 'failed',
    MarshalAssignmentState.expired => 'expired',
    MarshalAssignmentState.stopped => 'stopped',
  };
  final base = 'Assignment to ${assignment.name} is $state';
  final failureText = (assignment.failure ?? '').trim();
  if (failureText.isNotEmpty) return '$base: $failureText';
  final reason = (assignment.reason ?? '').trim();
  if (reason.isNotEmpty) return '$base: $reason';
  return base;
}

/// What one pull request observation reads as.
String _pullText(PullRecord record) {
  final title = record.title.trim();
  final head = title.isEmpty ? '' : ': $title';
  final unavailable = (record.unavailable ?? '').trim();
  if (unavailable.isNotEmpty) {
    return 'Pull request #${record.number}$head — checks unavailable: '
        '$unavailable';
  }
  final state = record.state.wire.replaceAll('_', ' ');
  return 'Pull request #${record.number}$head — $state';
}

/// One source timestamp, or null when it is absent or unreadable: an unknown
/// time is shown as missing, never as a fabricated date.
DateTime? _parseTime(String? raw) {
  final trimmed = raw?.trim() ?? '';
  if (trimmed.isEmpty) return null;
  return DateTime.tryParse(trimmed)?.toLocal();
}

/// How long ago [at] was, never negative.
Duration _ageOf(DateTime at, DateTime now) {
  final age = now.difference(at);
  return age.isNegative ? Duration.zero : age;
}
