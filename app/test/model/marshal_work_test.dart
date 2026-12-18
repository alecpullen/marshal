import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/plan_progress.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import 'support.dart';

/// The supervisor's Work projection (supervisor design D2, plan 03-work-model):
/// the submission graph, its canonical owner and project join, its membership
/// checks, completion evidence and the scheduler's readiness.
void main() {
  final now = DateTime.utc(2026, 11, 17, 4);

  /// One scope entry a task recorded.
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

  /// One coherent snapshot for a scope, with nothing else wired.
  SupervisorSnapshot snapshotOf({
    required List<MarshalScopeEntry> entries,
    List<SupervisorHost> hosts = const [],
    List<SupervisorAssignment> assignments = const [],
    String servingHost = 'alpha',
    String servingInstance = 'd-a',
    MarshalScopeKind kind = MarshalScopeKind.task,
    String taskId = 't-1',
    bool hostLocal = false,
    bool partial = false,
    bool limited = false,
    bool cachedOnly = false,
    String? readFailure,
    List<SupervisorLanes> owners = const [],
  }) => SupervisorSnapshot(
    scope: MarshalScope(
      servingHost: servingHost,
      servingInstance: servingInstance,
      kind: kind,
      taskId: taskId,
      hostLocal: hostLocal,
      entries: List.unmodifiable(entries),
      unresolved: const [],
    ),
    observedAt: now,
    readAt: now,
    age: Duration.zero,
    attention: const [],
    sources: const [],
    hosts: List.unmodifiable(hosts),
    assignments: List.unmodifiable(assignments),
    assignmentsAt: now,
    assignmentsFailure: null,
    totals: const SupervisorFactoryTotals(
      running: 0,
      queued: 0,
      waiting: 0,
      blocked: 0,
      inReview: 0,
    ),
    capacity: SupervisorCapacity(
      occupied: 0,
      known: 0,
      hostWide: false,
      owners: List.unmodifiable(owners),
    ),
    allClear: false,
    partial: partial,
    limited: limited,
    cachedOnly: cachedOnly,
    readFailure: readFailure,
  );

  /// One host the snapshot covers, with its queue when a test wires one.
  SupervisorHost hostOf(
    String host,
    String instance, {
    SupervisorLanes? lanes,
  }) => SupervisorHost(
    host: host,
    instance: instance,
    reach: HostReach.live,
    lastContact: now,
    sources: const [],
    lanes: lanes,
  );

  /// One queue row for an item, as the host queue already read it.
  QueueRow queueRowOf(FactoryItem item, {String? waiting, bool lane = false}) =>
      QueueRow(
        entry: FactoryQueueEntry(itemID: item.id, lane: lane, waiting: waiting),
        item: item,
        on: const [],
      );

  /// One queue read with its lanes and rows.
  SupervisorLanes lanesOf(
    String host,
    String instance, {
    bool read = true,
    List<QueueRow> rows = const [],
    int occupied = 1,
    int known = 2,
  }) => SupervisorLanes(
    host: host,
    instance: instance,
    occupied: occupied,
    known: known,
    read: read,
    rows: List.unmodifiable(rows),
  );

  /// One work item as a test writes one.
  FactoryItem itemOf({
    required String id,
    String host = 'alpha',
    String project = '/home/u/alpha',
    String title = 'Work item',
    String state = 'draft',
    String stage = '',
    int version = 1,
    List<String> needs = const [],
    List<String> notAlongside = const [],
    FactorySubmissionRef? submission,
    FactoryApproval? approval,
    List<FactoryWorker> workers = const [],
    List<FactoryEvent> history = const [],
    FactoryCompletion? completion,
    String? backlogEntryID,
    String plan = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  }) {
    final json = factoryItem(
      id: id,
      title: title,
      state: state,
      stage: stage,
      project: project,
      version: version,
      plan: plan,
      needs: needs,
      notAlongside: notAlongside,
      submission: submission,
      approvals: approval == null ? const [] : [approval],
      workers: workers,
      history: history,
      completion: completion,
    ).toJson();
    json['hostId'] = host;
    if (backlogEntryID != null) json['backlogEntryId'] = backlogEntryID;
    return FactoryItem.fromJson(json);
  }

  /// One submission ref a call's plan carries.
  FactorySubmissionRef submissionOf(
    String id, {
    int position = 1,
    int size = 1,
    String? title,
  }) => FactorySubmissionRef(
    id: id,
    title: title ?? 'Submission $id',
    position: position,
    size: size,
  );

  /// A `create` event whose provenance names a session, when one made it.
  FactoryEvent createEvent({
    String session = 's-1',
    String project = 'p-a',
    String? instance,
  }) => FactoryEvent.fromJson({
    ...factoryEvent(1, 'create', 'draft created').toJson(),
    'provenance': {
      'clientId': 'c-1',
      'projectId': project,
      'action': 'createDraft',
      'requestId': 'r-1',
      'sessionId': session,
      'instanceId': ?instance,
    },
  });

  /// A worker started under one approval revision.
  FactoryWorker workerOf({
    String agentId = 'agent-1',
    int? approvalRevision,
    bool parked = false,
  }) {
    final json = factoryWorker(agentId: agentId, parked: parked).toJson();
    if (approvalRevision != null) {
      json['approvalRevision'] = approvalRevision;
    }
    return FactoryWorker.fromJson(json);
  }

  group('submission graph', () {
    test('nine items keep three dependency-free drafts and three direct '
        'needs of 05', () async {
      final snapshot = snapshotOf(entries: [entryOf()]);
      final needs = <String, List<String>>{
        '01': const [],
        '02': const [],
        '03': const ['01'],
        '04': const [],
        '05': const ['02', '03', '04'],
        '06': const ['05'],
        '07': const ['06'],
        '08': const ['07'],
        '09': const ['08'],
      };
      final items = [
        for (var i = 1; i <= 9; i++)
          itemOf(
            id: i.toString().padLeft(2, '0'),
            submission: submissionOf('sub-1', position: i, size: 9),
            needs: needs[i.toString().padLeft(2, '0')]!,
          ),
      ];

      final work = await buildMarshalWork(
        snapshot: snapshot,
        summaries: items,
        linked: const [
          MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
        ],
      );

      expect(work.items, hasLength(9));
      expect(work.needs, hasLength(8));
      expect(work.unresolvedNeeds, isEmpty);
      expect(work.cycles, isEmpty);
      expect(work.notAlongside, isEmpty);
      expect(work.partial, isFalse);

      final submission = work.submissionOf('d-a', 'sub-1', projectId: 'p-a')!;
      expect(submission.members.map((member) => member.id), [
        '01',
        '02',
        '03',
        '04',
        '05',
        '06',
        '07',
        '08',
        '09',
      ]);
      expect(submission.verified, isTrue);
      expect(submission.incomplete, isFalse);
      expect(submission.declaredSize, 9);
      expect(submission.countedSize, 9);
      expect(work.verifiedSubmissions, hasLength(1));
      expect(work.otherSubmissions, isEmpty);
      expect(work.singleItems, isEmpty);

      // Three dependency-free drafts: 01, 02 and 04 have nothing they need.
      final drafts = work.items
          .where((item) => item.needs.isEmpty)
          .map((item) => item.id)
          .toList();
      expect(drafts, ['01', '02', '04']);
      final noDependencies = work.items
          .where((item) => item.readiness == MarshalReadiness.noDependencies)
          .map((item) => item.id)
          .toList();
      expect(noDependencies, ['01', '02', '04']);

      // Three direct needs for 05, and its reverse edges.
      expect(work.needsOf('d-a', '05').map((edge) => edge.from).toList(), [
        '02',
        '03',
        '04',
      ]);
      expect(work.itemOf('d-a', '05')!.needs, ['02', '03', '04']);
      expect(work.itemOf('d-a', '03')!.needs, ['01']);
      expect(work.itemOf('d-a', '01')!.neededBy, ['03']);
      expect(work.dependentsOf('d-a', '02').map((edge) => edge.to), ['05']);
      expect(work.itemOf('d-a', '09')!.neededBy, isEmpty);

      // The submission graph draws the same nine plans for the order layout.
      expect(submission.graphItems, hasLength(9));
      expect(
        submission.graphItems.singleWhere((item) => item.id == '05').needs,
        ['02', '03', '04'],
      );
    });

    test(
      'unknown readiness is never predicted from the needs topology',
      () async {
        final snapshot = snapshotOf(entries: [entryOf()]);
        final items = [
          itemOf(id: '01'),
          itemOf(id: '02', state: 'implementing', needs: const ['01']),
        ];

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: items,
        );

        final item = work.itemOf('d-a', '02')!;
        expect(
          item.readiness,
          MarshalReadiness.unknown,
          reason: 'no scheduler evidence covers the item',
        );
        expect(item.ready, isFalse);
        expect(
          work.filter(MarshalWorkFilter.ready).map((row) => row.id),
          isNot(contains('02')),
        );
        expect(work.filter(MarshalWorkFilter.all), hasLength(2));

        // The queue was read for the host and does not name the item: its next
        // move is still unknown rather than predicted from its needs.
        final host = hostOf('alpha', 'd-a', lanes: lanesOf('alpha', 'd-a'));
        final readWork = await buildMarshalWork(
          snapshot: snapshotOf(entries: [entryOf()], hosts: [host]),
          summaries: items,
        );
        expect(
          readWork.itemOf('d-a', '02')!.readiness,
          MarshalReadiness.unknown,
        );
      },
    );

    test(
      'incomplete membership is marked and makes the projection partial',
      () async {
        final snapshot = snapshotOf(entries: [entryOf()]);
        final items = [
          itemOf(
            id: '01',
            submission: submissionOf('sub-1', position: 1, size: 3),
          ),
          itemOf(
            id: '03',
            submission: submissionOf('sub-1', position: 3, size: 3),
          ),
        ];

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: items,
          linked: const [
            MarshalSubmissionLink(
              instance: 'd-a',
              projectId: 'p-a',
              id: 'sub-1',
            ),
          ],
        );

        final submission = work.submissions.single;
        expect(submission.declaredSize, 3);
        expect(submission.countedSize, 2);
        expect(submission.incomplete, isTrue);
        expect(work.partial, isTrue);
        expect(work.complete, isFalse);
      },
    );

    test(
      'a duplicate position is reported and makes the membership incomplete',
      () async {
        final snapshot = snapshotOf(entries: [entryOf()]);
        final items = [
          itemOf(
            id: '01',
            submission: submissionOf('sub-1', position: 1, size: 2),
          ),
          itemOf(
            id: '02',
            submission: submissionOf('sub-1', position: 1, size: 2),
          ),
        ];

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: items,
          linked: const [
            MarshalSubmissionLink(
              instance: 'd-a',
              projectId: 'p-a',
              id: 'sub-1',
            ),
          ],
        );

        final submission = work.submissions.single;
        expect(submission.duplicatePositions, [1]);
        expect(submission.incomplete, isTrue);
      },
    );

    test('a stale worker is not counted as started', () async {
      final snapshot = snapshotOf(entries: [entryOf()]);
      final items = [
        itemOf(
          id: '01',
          state: 'implementing',
          approval: factoryApproval(revision: 2),
          workers: [workerOf(approvalRevision: 1)],
        ),
        itemOf(
          id: '02',
          state: 'implementing',
          approval: factoryApproval(revision: 2),
          workers: [workerOf(agentId: 'agent-2', approvalRevision: 2)],
        ),
      ];

      final work = await buildMarshalWork(snapshot: snapshot, summaries: items);

      final stale = work.itemOf('d-a', '01')!;
      expect(stale.staleWorker, isTrue);
      expect(stale.worker!.stale, isTrue);
      expect(stale.worker!.approvalRevision, 1);
      expect(stale.readiness, isNot(MarshalReadiness.workerStarted));
      expect(stale.readiness, MarshalReadiness.approved);

      final fresh = work.itemOf('d-a', '02')!;
      expect(fresh.staleWorker, isFalse);
      expect(fresh.readiness, MarshalReadiness.workerStarted);
    });

    test(
      'the same host-local id on two daemons is two items and two submissions',
      () async {
        final snapshot = snapshotOf(
          entries: [
            entryOf(),
            entryOf(
              instance: 'd-b',
              host: 'beta',
              projectId: 'p-b',
              projectRoot: '/home/u/alpha',
            ),
          ],
          servingHost: 'alpha',
          servingInstance: 'd-a',
        );
        final items = [
          itemOf(
            id: 'w-1',
            host: 'alpha',
            submission: submissionOf('sub-1', position: 1, size: 1),
            needs: const ['w-2'],
          ),
          itemOf(
            id: 'w-1',
            host: 'beta',
            submission: submissionOf('sub-1', position: 1, size: 1),
          ),
          itemOf(id: 'w-2', host: 'beta'),
        ];

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: items,
        );

        expect(work.items, hasLength(3));
        final first = work.itemOf('d-a', 'w-1')!;
        final second = work.itemOf('d-b', 'w-1')!;
        expect(first.instance, 'd-a');
        expect(second.instance, 'd-b');
        expect(first.key, isNot(second.key));

        // The same submission id on two daemons and projects is two
        // submissions, never joined by id alone.
        expect(work.submissionOf('d-a', 'sub-1', projectId: 'p-a'), isNotNull);
        expect(work.submissionOf('d-b', 'sub-1', projectId: 'p-b'), isNotNull);
        expect(work.submissions, hasLength(2));

        // The need on d-a never resolves to d-b's item: it stays an
        // unresolved external need rather than joining across daemons, and it
        // is not reported as an in-scope need.
        expect(work.needs, isEmpty);
        expect(first.needs, isEmpty);
        expect(work.unresolvedNeeds, hasLength(1));
        expect(work.unresolvedNeeds.single.itemId, 'w-1');
        expect(work.unresolvedNeeds.single.needId, 'w-2');
        expect(work.unresolvedNeeds.single.instance, 'd-a');
        expect(first.unresolvedNeeds, ['w-2']);
      },
    );

    test('a submission is this conversation’s only by verified provenance or explicit linkage', () async {
      final snapshot = snapshotOf(entries: [entryOf()]);
      final items = [
        itemOf(
          id: '01',
          submission: submissionOf('sub-1'),
          history: [createEvent(session: 's-1')],
        ),
        itemOf(
          id: '02',
          submission: submissionOf('sub-2'),
          history: [createEvent(session: 's-other')],
        ),
        itemOf(
          id: '03',
          submission: submissionOf('sub-3'),
          history: [factoryEvent(1, 'create', 'draft created')],
        ),
        itemOf(
          id: '04',
          submission: submissionOf('sub-4'),
          history: [createEvent(session: 's-1', instance: 'd-b')],
        ),
        itemOf(id: '05'),
      ];

      final work = await buildMarshalWork(
        snapshot: snapshot,
        summaries: items,
        sessionId: 's-1',
      );

      expect(work.verifiedSubmissions.map((submission) => submission.id), [
        'sub-1',
      ]);
      expect(work.otherSubmissions.map((submission) => submission.id), [
        'sub-2',
        'sub-3',
        'sub-4',
      ]);
      expect(
        work.itemOf('d-a', '01')!.ownership,
        MarshalWorkOwnership.submission,
      );
      expect(
        work.itemOf('d-a', '02')!.ownership,
        MarshalWorkOwnership.otherSubmission,
      );
      expect(
        work.itemOf('d-a', '03')!.ownership,
        MarshalWorkOwnership.otherSubmission,
      );
      // A `create` event on another daemon reusing this session id never
      // verifies the submission as this conversation's.
      expect(
        work.itemOf('d-a', '04')!.ownership,
        MarshalWorkOwnership.otherSubmission,
      );
      expect(work.itemOf('d-a', '05')!.ownership, MarshalWorkOwnership.single);
      expect(work.singleItems.map((item) => item.id), ['05']);
      expect(
        work.submissionOf('d-a', 'sub-2', projectId: 'p-a')!.unverifiedReason,
        isNotNull,
      );

      // An explicit linkage is typed identity: the same id on another project
      // never makes this submission this conversation's.
      final wrongProject = await buildMarshalWork(
        snapshot: snapshot,
        summaries: items,
        sessionId: 's-1',
        linked: const [
          MarshalSubmissionLink(instance: 'd-a', projectId: 'p-z', id: 'sub-2'),
        ],
      );
      expect(
        wrongProject.otherSubmissions.map((submission) => submission.id),
        contains('sub-2'),
      );

      final explicit = await buildMarshalWork(
        snapshot: snapshot,
        summaries: items,
        sessionId: 's-1',
        linked: const [
          MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-2'),
        ],
      );
      final linked = explicit.submissionOf('d-a', 'sub-2', projectId: 'p-a')!;
      expect(linked.verified, isTrue);
      expect(linked.linked, isTrue);
      expect(
        explicit.verifiedSubmissions.map((submission) => submission.id),
        containsAll(['sub-1', 'sub-2']),
      );
    });

    test('missing provenance is not verified and an intake or assignment id is not a submission', () async {
      final items = [
        // A summary that omits its journal cannot prove a creation.
        itemOf(
          id: '01',
          submission: submissionOf('sub-1'),
          backlogEntryID: 'sub-1',
        ),
        // A single item named by a backlog entry is still a single item.
        itemOf(id: '02', backlogEntryID: 'sub-1'),
      ];
      final assignments = [
        SupervisorAssignment(
          assignment: const MarshalAssignment(
            id: 'sub-1',
            projectId: 'p-a',
            state: MarshalAssignmentState.running,
          ),
          instance: 'd-a',
        ),
      ];

      final work = await buildMarshalWork(
        snapshot: snapshotOf(entries: [entryOf()], assignments: assignments),
        summaries: items,
        sessionId: 's-1',
      );

      expect(work.verifiedSubmissions, isEmpty);
      expect(work.otherSubmissions.map((submission) => submission.id), [
        'sub-1',
      ]);
      expect(work.submissions, hasLength(1));
      expect(work.itemOf('d-a', '02')!.ownership, MarshalWorkOwnership.single);
      expect(work.singleItems.map((item) => item.id), ['02']);
      expect(work.ownedAssignments.single.assignment.id, 'sub-1');
      expect(work.observedLinks, isEmpty);
    });

    test('closed without business completion is not completed', () async {
      final snapshot = snapshotOf(entries: [entryOf()]);
      final items = [
        itemOf(id: '01', state: 'closed'),
        itemOf(
          id: '02',
          state: 'closed',
          completion: FactoryCompletion.fromJson(const {'status': 'open'}),
        ),
        itemOf(
          id: '03',
          state: 'closed',
          completion: FactoryCompletion.fromJson(const {'status': 'complete'}),
        ),
      ];

      final work = await buildMarshalWork(snapshot: snapshot, summaries: items);

      final first = work.itemOf('d-a', '01')!;
      expect(first.completed, isFalse);
      expect(first.closedWithoutCompletion, isTrue);
      expect(first.readiness, isNot(MarshalReadiness.completed));

      final second = work.itemOf('d-a', '02')!;
      expect(second.completed, isFalse);
      expect(second.closedWithoutCompletion, isTrue);

      final third = work.itemOf('d-a', '03')!;
      expect(third.completed, isTrue);
      expect(third.closedWithoutCompletion, isFalse);
      expect(third.readiness, MarshalReadiness.completed);
    });

    test('a cycle in the need graph is reported without hanging', () async {
      final snapshot = snapshotOf(entries: [entryOf()]);
      final items = [
        itemOf(id: '01', needs: const ['02']),
        itemOf(id: '02', needs: const ['01']),
        itemOf(id: '03', needs: const ['01']),
        itemOf(id: '04', notAlongside: const ['05']),
        itemOf(id: '05', notAlongside: const ['04']),
      ];

      final work = await buildMarshalWork(snapshot: snapshot, summaries: items);

      expect(work.cycles, hasLength(1));
      expect(work.cycles.single.items.toSet(), {'01', '02'});
      expect(work.cycles.single.instance, 'd-a');
      expect(work.cycles.single.projectId, 'p-a');
      expect(work.complete, isFalse);

      // The exclude pair is one exclusion, symmetric and never a need.
      expect(work.notAlongside, hasLength(1));
      expect(work.notAlongside.single.a, '04');
      expect(work.notAlongside.single.b, '05');
      expect(work.itemOf('d-a', '04')!.notAlongside, ['05']);
      expect(work.needsOf('d-a', '04'), isEmpty);
      expect(work.dependentsOf('d-a', '04'), isEmpty);
      expect(work.cycles.single.items, isNot(contains('04')));
    });

    test(
      'owned assignments, observed links and progress stay separated',
      () async {
        final snapshot = snapshotOf(
          entries: [entryOf()],
          assignments: const [
            SupervisorAssignment(
              assignment: MarshalAssignment(
                id: 'as-1',
                projectId: 'p-a',
                state: MarshalAssignmentState.running,
              ),
              instance: 'd-a',
            ),
            SupervisorAssignment(
              assignment: MarshalAssignment(
                id: 'as-2',
                projectId: 'p-a',
                state: MarshalAssignmentState.linked,
              ),
              instance: 'd-a',
            ),
          ],
        );
        final item = itemOf(id: '01', state: 'implementing');
        final progress = <(String, String), FactoryWorkerProgress>{
          ('d-a', '01'): FactoryWorkerProgress.fromJson(const {
            'itemId': '01',
            'known': true,
            'tasksDone': [1],
          }),
        };

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: [item],
          progress: progress,
        );

        expect(work.ownedAssignments.single.assignment.id, 'as-1');
        expect(work.observedLinks.single.assignment.id, 'as-2');
        final row = work.itemOf('d-a', '01')!;
        expect(row.progress, const PlanTaskProgress(total: 2, done: 1));
        expect(row.planTasks, [1, 2]);
        expect(row.planHead, 'Read the item.');
      },
    );

    test(
      'scheduler readiness and display filters use queue evidence',
      () async {
        final queuedItem = itemOf(
          id: '01',
          state: 'queued',
          submission: submissionOf('sub-1', position: 1, size: 3),
        );
        final runnableItem = itemOf(
          id: '02',
          state: 'implementing',
          submission: submissionOf('sub-1', position: 2, size: 3),
        );
        final draftItem = itemOf(
          id: '03',
          submission: submissionOf('sub-1', position: 3, size: 3),
        );
        final heldItem = itemOf(
          id: '04',
          state: 'implementing',
          submission: submissionOf('sub-1', position: 4, size: 4),
        );
        final snapshot = snapshotOf(
          entries: [entryOf()],
          hosts: [
            hostOf(
              'alpha',
              'd-a',
              lanes: lanesOf(
                'alpha',
                'd-a',
                rows: [
                  queueRowOf(queuedItem, waiting: 'lane'),
                  queueRowOf(runnableItem, lane: true),
                  // The scheduler holds this item out of a lane without a
                  // waiting reason: it is queued, never predicted runnable.
                  queueRowOf(heldItem),
                ],
              ),
            ),
          ],
        );

        final work = await buildMarshalWork(
          snapshot: snapshot,
          summaries: [queuedItem, runnableItem, draftItem, heldItem],
          linked: const [
            MarshalSubmissionLink(
              instance: 'd-a',
              projectId: 'p-a',
              id: 'sub-1',
            ),
          ],
        );

        expect(work.itemOf('d-a', '01')!.readiness, MarshalReadiness.queued);
        expect(work.itemOf('d-a', '02')!.readiness, MarshalReadiness.runnable);
        expect(
          work.itemOf('d-a', '03')!.readiness,
          MarshalReadiness.noDependencies,
        );
        expect(work.itemOf('d-a', '04')!.readiness, MarshalReadiness.queued);
        final ready = work.filter(MarshalWorkFilter.ready);
        expect(ready.map((item) => item.id), containsAll(['02', '03']));
        expect(ready.map((item) => item.id), isNot(contains('01')));
        expect(ready.map((item) => item.id), isNot(contains('04')));
        final waiting = work.filter(MarshalWorkFilter.waiting);
        expect(waiting.map((item) => item.id), containsAll(['01', '04']));
        // A filter narrows only the displayed list: the projection keeps all.
        expect(work.items, hasLength(4));
      },
    );
  });
}
