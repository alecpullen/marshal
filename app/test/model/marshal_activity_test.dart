import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/audit_log_model.dart';
import 'package:marshal_app/src/model/marshal_activity.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/place.dart';

import 'support.dart';

/// The supervisor's Activity projection (supervisor design D2, plan
/// 03-work-model): scoped event history from accessible audit events, item
/// history, assignment result revisions and PR observations.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  MarshalScopeEntry entryOf({
    String instance = 'd-a',
    String host = 'alpha',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
  }) => MarshalScopeEntry(
    instance: instance,
    host: host,
    projectId: projectId,
    projectRoot: projectRoot,
  );

  SupervisorSnapshot snapshotOf({required List<MarshalScopeEntry> entries}) =>
      SupervisorSnapshot(
        scope: MarshalScope(
          servingHost: 'alpha',
          servingInstance: 'd-a',
          kind: MarshalScopeKind.task,
          taskId: 't-1',
          hostLocal: false,
          entries: List.unmodifiable(entries),
          unresolved: const [],
        ),
        observedAt: now,
        readAt: now,
        age: Duration.zero,
        attention: const [],
        sources: const [],
        hosts: const [],
        assignments: const [],
        assignmentsAt: now,
        assignmentsFailure: null,
        totals: const SupervisorFactoryTotals(
          running: 0,
          queued: 0,
          waiting: 0,
          blocked: 0,
          inReview: 0,
        ),
        capacity: const SupervisorCapacity(
          occupied: 0,
          known: 0,
          hostWide: false,
          owners: [],
        ),
        allClear: false,
        partial: false,
        limited: false,
        cachedOnly: false,
        readFailure: null,
      );

  /// One work item as a test writes one.
  FactoryItem itemOf({
    required String id,
    String host = 'alpha',
    String project = '/home/u/alpha',
    String title = 'Work item',
    String state = 'draft',
    int version = 1,
    List<FactoryEvent> history = const [],
    FactorySubmissionRef? submission,
    FactoryApproval? approval,
    DateTime? updatedAt,
  }) {
    final json = factoryItem(
      id: id,
      title: title,
      state: state,
      project: project,
      version: version,
      history: history,
      submission: submission,
      approvals: approval == null ? const [] : [approval],
    ).toJson();
    json['hostId'] = host;
    if (updatedAt != null) json['updatedAt'] = updatedAt.toIso8601String();
    return FactoryItem.fromJson(json);
  }

  /// One scope's Work projection, from the scope entries and the item records.
  Future<MarshalWork> workOf({
    required List<MarshalScopeEntry> entries,
    List<FactoryItem> summaries = const [],
    List<FactoryItem> details = const [],
  }) => buildMarshalWork(
    snapshot: snapshotOf(entries: entries),
    summaries: summaries,
    details: details,
  );

  /// One audit record as GET /api/audit answers it.
  AuditRecord auditOf({
    String ts = '2026-11-17T11:55:00Z',
    String actorName = 'alice',
    String actorKind = 'person',
    String surface = 'web',
    String method = 'POST',
    String route = 'POST /api/factory/items/{id}/commands',
    Map<String, String> ids = const {'id': 'w-1'},
    String? project = '/home/u/alpha',
    String? item = 'w-1',
    String? kind = 'approve',
    int status = 200,
    String? reason,
    String? requestID,
    List<Map<String, Object?>>? changes,
  }) => AuditRecord.fromJson({
    'ts': ts,
    'actor': {'kind': actorKind, 'name': actorName},
    'surface': surface,
    'method': method,
    'route': route,
    'ids': ids,
    'project': ?project,
    'item': ?item,
    'kind': ?kind,
    'status': status,
    'reason': ?reason,
    'requestId': ?requestID,
    'changes': ?changes,
  });

  /// One pull request record as GET /api/pulls answers it.
  PullRecord pullOf({
    String id = 'acme/widgets#42',
    int number = 42,
    String title = 'Quiet capture mode',
    String state = 'failing',
    String projectRoot = '/home/u/alpha',
    String headSHA = 'head-1',
    required int updatedAt,
    String? unavailable,
  }) => PullRecord.fromJson({
    'id': id,
    'repoId': 'acme/widgets',
    'projectRoot': projectRoot,
    'number': number,
    'url': 'https://forge.example/acme/widgets/pull/$number',
    'title': title,
    'headRef': 'agent/quiet-capture',
    'baseRef': 'main',
    'headSha': headSHA,
    'draft': false,
    'additions': 12,
    'deletions': 3,
    'origin': 'agent',
    'state': state,
    'checks': const [],
    'reviews': '',
    'checksUnavailable': ?unavailable,
    'observedAt': updatedAt,
    'updatedAt': updatedAt,
  });

  group('activity history', () {
    test('repeated polls and a quiet refresh do not add a row', () async {
      final entries = [entryOf()];
      final work = await workOf(
        entries: entries,
        summaries: [itemOf(id: 'w-1')],
      );

      final first = buildMarshalActivity(work: work, now: () => now);
      expect(first.rows, hasLength(1));
      final observation = first.rows.single;
      expect(observation.observed, isTrue);
      expect(observation.origin, MarshalActivityOrigin.item);
      expect(observation.kind, 'observation');
      expect(observation.text, 'Work item is draft');
      expect(observation.place?.kind, PlaceKind.floor);
      expect(observation.place?.floorItem?.id, 'w-1');
      expect(first.partial, isTrue);

      // A quiet refresh with the same observation adds no synthetic event.
      final second = buildMarshalActivity(
        work: await workOf(
          entries: entries,
          summaries: [itemOf(id: 'w-1')],
        ),
        now: () => now,
      );
      expect(second.rows.map((row) => row.id), [observation.id]);

      // The loaded event history arrives: the observation becomes the
      // recorded event instead of a synthetic one beside it.
      final detail = itemOf(
        id: 'w-1',
        history: [
          factoryEvent(
            1,
            'factory_restart_recovered',
            'the daemon restarted',
            at: '2026-11-17T11:30:00Z',
          ),
        ],
      );
      final withHistory = buildMarshalActivity(
        work: work,
        details: [detail],
        now: () => now,
      );
      expect(withHistory.rows, hasLength(1));
      final event = withHistory.rows.single;
      expect(event.observed, isFalse);
      expect(event.revision, 1);
      expect(event.text, 'Recovered after a restart');
      expect(event.detail, 'the daemon restarted');
      expect(event.age, const Duration(minutes: 30));
      expect(event.ageWords, '30m');
      expect(withHistory.partial, isFalse);

      // Building again with the same loaded detail is not a second event.
      final again = buildMarshalActivity(
        work: work,
        details: [detail],
        now: () => now,
      );
      expect(again.rows.map((row) => row.id), [event.id]);
    });

    test('two revisions of one assignment are two rows and a repeat of '
        'one is one', () async {
      final work = await workOf(entries: [entryOf()]);
      const running = MarshalAssignment(
        id: 'as-1',
        projectId: 'p-a',
        projectName: 'Alpha',
        state: MarshalAssignmentState.running,
      );
      const failed = MarshalAssignment(
        id: 'as-1',
        projectId: 'p-a',
        projectName: 'Alpha',
        state: MarshalAssignmentState.failed,
        failure: 'the worker stopped',
      );
      final first = MarshalAssignmentRevision(
        assignment: running,
        instance: 'd-a',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        revision: 1,
        at: DateTime.utc(2026, 11, 17, 11),
      );
      final second = MarshalAssignmentRevision(
        assignment: failed,
        instance: 'd-a',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        revision: 2,
        at: DateTime.utc(2026, 11, 17, 11, 30),
        place: const Place(PlaceKind.marshal, id: 't-1'),
      );

      final history = buildMarshalActivity(
        work: work,
        assignments: [first, first, second],
        now: () => now,
      );

      expect(history.rows, hasLength(2));
      final rows = history.forAssignment('d-a', 'as-1');
      expect(rows, hasLength(2));
      expect(rows.map((row) => row.revision), [2, 1]);
      expect(rows.first.kind, 'failed');
      expect(rows.first.refused, isTrue);
      expect(
        rows.first.text,
        'Assignment to Alpha is failed: the worker stopped',
      );
      expect(rows.last.refused, isFalse);
      expect(rows.last.text, 'Assignment to Alpha is running');
      expect(rows.first.place, const Place(PlaceKind.marshal, id: 't-1'));
      expect(rows.last.place?.kind, PlaceKind.marshal);
      expect(rows.last.place?.id, 't-1');
      expect(history.partial, isFalse);
    });

    test('equal timestamps sort deterministically', () async {
      final work = await workOf(entries: [entryOf()]);
      final approve = auditOf(kind: 'approve');
      final retry = auditOf(kind: 'retry');
      final source = MarshalAuditSource(
        host: 'alpha',
        instance: 'd-a',
        records: [approve, retry],
      );

      final first = buildMarshalActivity(
        work: work,
        audit: [source],
        now: () => now,
      );
      final second = buildMarshalActivity(
        work: work,
        audit: [source],
        now: () => now,
      );

      expect(first.rows, hasLength(2));
      final at = DateTime.tryParse('2026-11-17T11:55:00Z')!.toLocal();
      expect(first.rows.every((row) => row.at == at), isTrue);
      expect(first.rows.map((row) => row.kind), ['approve', 'retry']);
      expect(second.rows.map((row) => row.id), first.rows.map((row) => row.id));
    });

    test('an unavailable remote source marks partial coverage', () async {
      final work = await workOf(entries: [entryOf()]);
      final history = buildMarshalActivity(
        work: work,
        audit: const [
          MarshalAuditSource(
            host: 'beta',
            instance: 'd-b',
            partial: true,
            unavailable: 'The host on beta did not answer',
          ),
        ],
        now: () => now,
      );

      expect(history.rows, isEmpty);
      expect(history.partial, isTrue);
      expect(history.unavailable, ['The host on beta did not answer']);
      expect(history.failure, 'The host on beta did not answer');
    });

    test('a single event observed twice is one row', () async {
      final detail = itemOf(
        id: 'w-1',
        history: [
          factoryEvent(
            1,
            'factory_restart_recovered',
            'the daemon restarted',
            at: '2026-11-17T11:30:00Z',
          ),
        ],
      );
      final work = await workOf(entries: [entryOf()], details: [detail]);

      final history = buildMarshalActivity(
        work: work,
        details: [detail, detail],
        now: () => now,
      );

      expect(history.rows, hasLength(1));
      final row = history.rows.single;
      expect(row.origin, MarshalActivityOrigin.item);
      expect(row.revision, 1);
    });

    test('redacted content keeps only the field name', () async {
      final record = auditOf(
        kind: 'approve',
        changes: const [
          {'field': 'apiKey'},
          {'field': 'lanes', 'value': '16'},
        ],
      );
      final work = await workOf(entries: [entryOf()]);

      final history = buildMarshalActivity(
        work: work,
        audit: [
          MarshalAuditSource(host: 'alpha', instance: 'd-a', records: [record]),
        ],
        now: () => now,
      );

      final row = history.rows.single;
      expect(row.changes, hasLength(2));
      expect(row.changes.first.field, 'apiKey');
      expect(row.changes.first.value, isNull);
      expect(row.changes.first.line, 'apiKey');
      expect(row.changes.last.line, 'lanes → 16');
    });

    test('an inaccessible destination shows a noninteractive row with a '
        'reason', () async {
      final entries = [entryOf()];
      final record = auditOf(ids: const {'id': 'w-9'}, item: 'w-9');
      final work = await workOf(
        entries: entries,
        summaries: [itemOf(id: 'w-1')],
      );

      final history = buildMarshalActivity(
        work: work,
        audit: [
          MarshalAuditSource(host: 'alpha', instance: 'd-a', records: [record]),
        ],
        now: () => now,
      );

      final row = history.rows.singleWhere(
        (row) => row.origin == MarshalActivityOrigin.audit,
      );
      expect(row.place, isNull);
      expect(row.linked, isFalse);
      expect(row.linkReason, 'Its item is not in accessible scope');

      // With the item in accessible work, the validated Floor destination is
      // shown instead of a reason.
      final accessibleWork = await workOf(
        entries: entries,
        summaries: [
          itemOf(id: 'w-1'),
          itemOf(id: 'w-9'),
        ],
      );
      final accessible = buildMarshalActivity(
        work: accessibleWork,
        audit: [
          MarshalAuditSource(host: 'alpha', instance: 'd-a', records: [record]),
        ],
        now: () => now,
      );

      final linked = accessible.rows.singleWhere(
        (row) => row.origin == MarshalActivityOrigin.audit,
      );
      expect(linked.linked, isTrue);
      expect(linked.linkReason, isNull);
      expect(linked.place?.kind, PlaceKind.floor);
      expect(linked.place?.floorItem?.id, 'w-9');
    });

    test('audit wording is the Settings Audit wording and unrelated host '
        'data never shows', () async {
      final record = auditOf(kind: 'approve');
      final work = await workOf(
        entries: [entryOf()],
        summaries: [itemOf(id: 'w-1')],
      );

      final history = buildMarshalActivity(
        work: work,
        audit: [
          MarshalAuditSource(
            host: 'alpha',
            instance: 'd-a',
            records: [record, record],
          ),
        ],
        now: () => now,
      );

      final auditRows = history.rows
          .where((row) => row.origin == MarshalActivityOrigin.audit)
          .toList();
      expect(auditRows, hasLength(1), reason: 'a repeated poll is one row');
      final row = auditRows.single;
      final expected = auditRowOf(record, now: () => now);
      expect(row.text, expected.what);
      expect(row.who, expected.who);
      expect(row.detail, expected.detail);
      expect(row.at, expected.at);
      expect(row.refused, expected.refused);
      expect(row.place?.kind, PlaceKind.floor);

      // Unrelated host audit data and a project outside the scope never show.
      final outOfScope = auditOf(project: '/home/u/other');
      final unrelated = buildMarshalActivity(
        work: work,
        audit: [
          MarshalAuditSource(host: 'other', instance: 'd-z', records: [record]),
          MarshalAuditSource(
            host: 'alpha',
            instance: 'd-a',
            records: [outOfScope],
          ),
        ],
        now: () => now,
      );
      expect(
        unrelated.rows.where(
          (row) => row.origin == MarshalActivityOrigin.audit,
        ),
        isEmpty,
      );
    });

    test('pull request observations link, dedupe and sort', () async {
      final updated = DateTime.utc(2026, 11, 17, 11, 40).millisecondsSinceEpoch;
      final record = pullOf(updatedAt: updated);
      final work = await workOf(entries: [entryOf()]);
      final observation = MarshalPullObservation(
        record: record,
        instance: 'd-a',
        host: 'alpha',
      );

      final history = buildMarshalActivity(
        work: work,
        pulls: [observation, observation],
        now: () => now,
      );

      expect(history.rows, hasLength(1));
      final row = history.rows.single;
      expect(row.origin, MarshalActivityOrigin.pull);
      expect(row.pullId, 'acme/widgets#42');
      expect(row.text, 'Pull request #42: Quiet capture mode — failing');
      expect(row.place?.kind, PlaceKind.pulls);
      expect(row.at, DateTime.utc(2026, 11, 17, 11, 40).toLocal());
      expect(row.age, const Duration(minutes: 20));
      expect(history.partial, isFalse);

      // A quiet refresh of the same record is the same row.
      final refreshed = buildMarshalActivity(
        work: work,
        pulls: [observation],
        now: () => now,
      );
      expect(refreshed.rows.map((row) => row.id), [row.id]);

      // A new observation is another row and sorts newest first.
      final movedRecord = PullRecord.fromJson({
        ...record.toJson(),
        'state': 'ready',
        'updatedAt': DateTime.utc(2026, 11, 17, 11, 50).millisecondsSinceEpoch,
      });
      final moved = buildMarshalActivity(
        work: work,
        pulls: [
          observation,
          MarshalPullObservation(
            record: movedRecord,
            instance: 'd-a',
            host: 'alpha',
          ),
        ],
        now: () => now,
      );
      expect(moved.rows, hasLength(2));
      expect(moved.rows.first.text, contains('ready'));

      // A pull request on a project outside the scope is not shown.
      final outside = buildMarshalActivity(
        work: work,
        pulls: [
          MarshalPullObservation(
            record: PullRecord.fromJson({
              ...record.toJson(),
              'projectRoot': '/home/u/other',
            }),
            instance: 'd-a',
            host: 'alpha',
          ),
        ],
        now: () => now,
      );
      expect(outside.rows, isEmpty);
    });

    test('a missing source timestamp marks a missing age', () async {
      final detail = itemOf(
        id: 'w-1',
        history: [
          factoryEvent(
            1,
            'factory_restart_recovered',
            'the daemon restarted',
            at: '',
          ),
        ],
      );
      final work = await workOf(entries: [entryOf()], details: [detail]);

      final history = buildMarshalActivity(
        work: work,
        details: [detail],
        now: () => now,
      );

      expect(history.rows, hasLength(1));
      final row = history.rows.single;
      expect(row.at, isNull);
      expect(row.age, isNull);
      expect(row.ageWords, isNull);
      expect(history.missingAges, isTrue);
      expect(history.partial, isFalse);
    });
  });
}
