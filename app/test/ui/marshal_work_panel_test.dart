import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show AuditRecord, FactoryItem;
import 'package:marshal_app/src/client/host.dart' show HostRegistry, HostSpec;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/marshal_activity.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/ui/kit/kit.dart' show Label;
import 'package:marshal_app/src/ui/marshal/activity_panel.dart';
import 'package:marshal_app/src/ui/marshal/supervisor_panel.dart';
import 'package:marshal_app/src/ui/marshal/work_panel.dart';

import '../model/support.dart';
import '../support/kit.dart';

/// The supervisor's Work and Activity views (supervisor design D2, plan
/// 05-panel task 2): owned, observed and other work drawn apart, submission
/// expansion and the All/Ready/Waiting filter, the needs and unlocks graph,
/// the bounded detail hold, and the scoped event list with its limits, ages,
/// filters and focus return.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  MarshalScope scopeOf() => MarshalScope(
    servingHost: 'alpha',
    servingInstance: 'd-a',
    kind: MarshalScopeKind.task,
    taskId: 't-1',
    hostLocal: false,
    entries: const [
      MarshalScopeEntry(
        instance: 'd-a',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
      ),
    ],
    unresolved: const [],
  );

  /// One work item as a test writes one.
  MarshalWorkItem itemOf({
    required String id,
    String title = 'Work item',
    String state = 'draft',
    Stage stage = Stage.plan,
    MarshalWorkOwnership ownership = MarshalWorkOwnership.single,
    String submissionId = '',
    String submissionTitle = '',
    int position = 0,
    int size = 0,
    MarshalReadiness readiness = MarshalReadiness.noDependencies,
    String? waiting,
    MarshalWorkCompletion? completion,
    List<String> needs = const [],
    List<String> neededBy = const [],
    List<String> unresolvedNeeds = const [],
    List<String> blockers = const [],
    MarshalWorkWorker? worker,
    String host = 'alpha',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
    String instance = 'd-a',
  }) => MarshalWorkItem(
    id: id,
    instance: instance,
    host: host,
    projectId: projectId,
    projectRoot: projectRoot,
    title: title,
    state: state,
    stage: stage,
    ownership: ownership,
    submissionId: submissionId,
    submissionTitle: submissionTitle,
    position: position,
    size: size,
    readiness: readiness,
    waiting: waiting,
    completion: completion,
    needs: needs,
    neededBy: neededBy,
    notAlongside: const [],
    unresolvedNeeds: unresolvedNeeds,
    blockers: blockers,
    worker: worker,
    detail: true,
  );

  /// One submission of [members].
  MarshalSubmission submissionOf({
    String id = 'sub-1',
    String title = 'Submission one',
    List<MarshalWorkItem> members = const [],
    int declaredSize = 1,
    int countedSize = 1,
    bool incomplete = false,
    bool verified = true,
    bool linked = false,
    String? unverifiedReason,
    List<MarshalWorkUnresolvedNeed> unresolvedNeeds = const [],
    List<MarshalWorkCycle> cycles = const [],
  }) => MarshalSubmission(
    id: id,
    instance: 'd-a',
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: title,
    members: members,
    declaredSize: declaredSize,
    countedSize: countedSize,
    incomplete: incomplete,
    verified: verified,
    linked: linked,
    unverifiedReason: unverifiedReason,
    unresolvedNeeds: unresolvedNeeds,
    cycles: cycles,
  );

  MarshalWorkEdge edgeOf(String from, String to) =>
      MarshalWorkEdge(from: from, to: to, instance: 'd-a', projectId: 'p-a');

  /// One scope's Work projection, from the fixtures it is written with.
  MarshalWork workOf({
    List<SupervisorAssignment> owned = const [],
    List<SupervisorAssignment> observed = const [],
    List<MarshalSubmission> submissions = const [],
    List<MarshalWorkItem> items = const [],
    List<MarshalWorkEdge> needs = const [],
    List<MarshalWorkUnresolvedNeed> unresolvedNeeds = const [],
    List<MarshalWorkCycle> cycles = const [],
    bool partial = false,
    bool limited = false,
    bool cachedOnly = false,
    String? readFailure,
    String? assignmentsFailure,
  }) => MarshalWork(
    scope: scopeOf(),
    observedAt: now,
    ownedAssignments: owned,
    observedLinks: observed,
    submissions: submissions,
    items: items,
    needs: needs,
    notAlongside: const [],
    unresolvedNeeds: unresolvedNeeds,
    cycles: cycles,
    partial: partial,
    limited: limited,
    cachedOnly: cachedOnly,
    readFailure: readFailure,
    assignmentsFailure: assignmentsFailure,
    assignmentsAt: now,
  );

  /// One assignment the conversation dispatched or an observed link.
  SupervisorAssignment assignmentOf({
    String id = 'as-1',
    String projectId = 'p-a',
    String projectName = 'Alpha',
    String host = '',
    MarshalAssignmentState state = MarshalAssignmentState.running,
    String? threadId,
    String? failure,
    String? reason,
  }) => SupervisorAssignment(
    assignment: MarshalAssignment(
      id: id,
      projectId: projectId,
      projectName: projectName,
      host: host,
      state: state,
      threadId: threadId,
      failure: failure,
      reason: reason,
      updatedAt: now,
      observedAt: now,
    ),
    instance: host.isEmpty ? 'd-a' : 'd-b',
  );

  /// One Activity row as the projection words it.
  MarshalActivity activityOf({
    required String id,
    MarshalActivityOrigin origin = MarshalActivityOrigin.assignment,
    String kind = 'running',
    String text = 'Assignment to Alpha is running',
    String detail = '',
    String who = '',
    String? ageWords = '3m',
    String host = 'alpha',
    Place? place,
    String? linkReason,
  }) => MarshalActivity(
    id: id,
    origin: origin,
    kind: kind,
    text: text,
    detail: detail,
    who: who,
    at: now.subtract(const Duration(minutes: 3)),
    ageWords: ageWords,
    host: host,
    instance: 'd-a',
    place: place,
    linkReason: linkReason,
  );

  MarshalActivityHistory historyOf(
    List<MarshalActivity> rows, {
    bool partial = false,
    bool limited = false,
    bool cachedOnly = false,
    bool missingAges = false,
    String? failure,
    List<String> unavailable = const [],
  }) => MarshalActivityHistory(
    rows: rows,
    partial: partial,
    limited: limited,
    cachedOnly: cachedOnly,
    missingAges: missingAges,
    failure: failure,
    unavailable: unavailable,
    observedAt: now,
  );

  /// One who-did-what audit record, as GET /api/audit answers it.
  AuditRecord recordOf({
    String ts = '2026-11-17T11:55:00Z',
    String kind = 'approve',
    String summary = 'approved the plan',
    String project = '/home/u/alpha',
  }) => AuditRecord.fromJson({
    'ts': ts,
    'actor': {'kind': 'person', 'name': 'alice'},
    'surface': 'web',
    'method': 'POST',
    'route': 'POST /api/factory/items/{id}/commands',
    'ids': {'id': '05'},
    'project': project,
    'item': '05',
    'kind': kind,
    'status': 200,
    'summary': summary,
  });

  /// The uppercase text a [Label] draws.
  Finder labelText(String text) => find.text(text.toUpperCase());

  group('the Work view', () {
    testWidgets('owned, observed and other work are drawn apart', (
      tester,
    ) async {
      final work = workOf(
        owned: [
          assignmentOf(id: 'as-1', projectName: 'Alpha', threadId: 'th-1'),
        ],
        observed: [
          assignmentOf(
            id: 'as-2',
            projectName: 'Linked',
            state: MarshalAssignmentState.linked,
            threadId: 'th-2',
          ),
        ],
        submissions: [
          submissionOf(
            id: 'sub-own',
            title: 'Own submission',
            members: [
              itemOf(
                id: '01',
                title: 'Own plan',
                ownership: MarshalWorkOwnership.submission,
                submissionId: 'sub-own',
                submissionTitle: 'Own submission',
                position: 1,
                size: 1,
              ),
            ],
          ),
          submissionOf(
            id: 'sub-other',
            title: 'Other submission',
            verified: false,
            members: [
              itemOf(
                id: '02',
                title: 'Other plan',
                ownership: MarshalWorkOwnership.otherSubmission,
                submissionId: 'sub-other',
                submissionTitle: 'Other submission',
                position: 1,
                size: 1,
              ),
            ],
          ),
        ],
        items: [itemOf(id: '03', title: 'Single item')],
      );

      await pumpKit(
        tester,
        WorkPanel(work: work, host: 'alpha', now: now),
        height: 2400,
      );
      await tester.pump();

      final labels = tester
          .widgetList<Label>(find.byType(Label))
          .map((label) => label.text)
          .toList();
      expect(
        labels,
        containsAll(['Your work', 'Observed links', 'Other Factory work']),
      );
      expect(find.text('Alpha'), findsOneWidget);
      expect(find.text('Linked'), findsOneWidget);
      expect(find.text('Own submission'), findsOneWidget);
      expect(find.text('Other submission'), findsOneWidget);
      expect(find.text('Single item'), findsOneWidget);

      double y(Finder finder) => tester.getTopLeft(finder).dy;
      // This conversation's own work leads, the observed links are context
      // beneath it, and other Factory work follows.
      expect(y(find.text('Alpha')), lessThan(y(labelText('Observed links'))));
      expect(
        y(find.text('Own submission')),
        lessThan(y(labelText('Observed links'))),
      );
      expect(y(labelText('Observed links')), lessThan(y(find.text('Linked'))));
      expect(
        y(find.text('Linked')),
        lessThan(y(labelText('Other Factory work'))),
      );
      expect(
        y(labelText('Other Factory work')),
        lessThan(y(find.text('Other submission'))),
      );
      expect(
        y(find.text('Other submission')),
        lessThan(y(find.text('Single item'))),
      );
    });

    testWidgets('a submission expands and the filter narrows only the list', (
      tester,
    ) async {
      final work = workOf(
        submissions: [
          submissionOf(
            title: 'Three plans',
            declaredSize: 3,
            countedSize: 3,
            members: [
              itemOf(
                id: '01',
                title: 'Ready plan',
                ownership: MarshalWorkOwnership.submission,
                submissionId: 'sub-1',
                position: 1,
                size: 3,
                readiness: MarshalReadiness.runnable,
              ),
              itemOf(
                id: '02',
                title: 'Waiting plan',
                ownership: MarshalWorkOwnership.submission,
                submissionId: 'sub-1',
                position: 2,
                size: 3,
                readiness: MarshalReadiness.queued,
                waiting: 'lane',
              ),
              itemOf(
                id: '03',
                title: 'Done plan',
                ownership: MarshalWorkOwnership.submission,
                submissionId: 'sub-1',
                position: 3,
                size: 3,
                readiness: MarshalReadiness.completed,
                completion: const MarshalWorkCompletion(
                  status: 'complete',
                  records: ['r-1'],
                ),
              ),
            ],
          ),
        ],
      );

      await pumpKit(
        tester,
        WorkPanel(work: work, host: 'alpha', now: now),
        height: 2400,
      );
      await tester.pump();

      // A submission's members are held until it is expanded.
      expect(find.text('Show items'), findsOneWidget);
      expect(find.text('Ready plan'), findsNothing);
      await tester.tap(find.text('Show items'));
      await tester.pump();
      expect(find.text('Hide items'), findsOneWidget);
      expect(find.text('Ready plan'), findsOneWidget);
      expect(find.text('Waiting plan'), findsOneWidget);
      expect(find.text('Done plan'), findsOneWidget);

      // Waiting narrows the displayed list alone, and the submission stays
      // expanded across the filter change.
      await tester.tap(find.text('Waiting'));
      await tester.pump();
      expect(find.text('Waiting plan'), findsOneWidget);
      expect(find.text('Ready plan'), findsNothing);
      expect(find.text('Done plan'), findsNothing);
      expect(find.text('Hide items'), findsOneWidget);

      // Ready is the items the scheduler can run now: the waiting one and the
      // completed one are not in it.
      await tester.tap(find.text('Ready'));
      await tester.pump();
      expect(find.text('Ready plan'), findsOneWidget);
      expect(find.text('Waiting plan'), findsNothing);
      expect(find.text('Done plan'), findsNothing);

      await tester.tap(find.text('All'));
      await tester.pump();
      expect(find.text('Ready plan'), findsOneWidget);
      expect(find.text('Waiting plan'), findsOneWidget);
      expect(find.text('Done plan'), findsOneWidget);

      // The submission the view draws is never narrowed by its filter.
      expect(work.submissions.single.members, hasLength(3));
    });

    testWidgets(
      'a row carries stage, priority, worker, host, completion and PR evidence',
      (tester) async {
        final factory = _TrackingFactory(
          HostRegistry(discovery: () async => const <HostSpec>[]),
          details: {
            ('alpha', '05'): factoryItem(
              id: '05',
              priority: 'high',
              prs: [factoryPR(number: 412)],
            ),
          },
        );
        addTearDown(factory.dispose);

        final work = workOf(
          items: [
            itemOf(
              id: '05',
              title: 'Ship the panel',
              stage: Stage.implement,
              readiness: MarshalReadiness.runnable,
              completion: const MarshalWorkCompletion(
                status: 'complete',
                records: ['r-1', 'r-2'],
              ),
              worker: const MarshalWorkWorker(
                agentId: 'agent-7',
                sessionId: 's-7',
                role: 'implementer',
                parked: false,
                stale: false,
              ),
            ),
          ],
        );

        await pumpKit(
          tester,
          WorkPanel(work: work, host: 'alpha', now: now, factory: factory),
          height: 2400,
        );
        await tester.pump();

        expect(
          find.text(
            'Implement · High · implementer · on alpha · completed · '
            'PRs: #412 open',
          ),
          findsOneWidget,
        );
        expect(find.text('Completed'), findsOneWidget);

        // The detail keeps the same evidence beside the plan and the progress.
        await tester.tap(find.text('Ship the panel'));
        await tester.pump();
        expect(find.text('Stage'), findsOneWidget);
        expect(find.text('Implement'), findsOneWidget);
        expect(find.text('Priority'), findsOneWidget);
        expect(find.text('High'), findsOneWidget);
        expect(find.text('agent-7 · implementer'), findsOneWidget);
        expect(find.text('s-7'), findsOneWidget);
        expect(find.text('alpha'), findsOneWidget);
        expect(find.text('complete · 2 records'), findsOneWidget);
        expect(find.text('#412 open'), findsOneWidget);
      },
    );

    testWidgets('a failed remote assignment retries by its own id', (
      tester,
    ) async {
      final retried = <String>[];
      final work = workOf(
        owned: [
          assignmentOf(
            id: 'as-9',
            projectId: 'p-b',
            projectName: 'Beta',
            host: 'beta',
            state: MarshalAssignmentState.failed,
            failure: 'the worker stopped',
            reason: 'The worker stopped without a result',
          ),
        ],
      );

      await pumpKit(
        tester,
        WorkPanel(
          work: work,
          host: 'alpha',
          now: now,
          onRetryAssignment: retried.add,
        ),
        height: 1600,
      );
      await tester.pump();

      expect(
        find.textContaining('failed · owned by this conversation · on beta'),
        findsOneWidget,
      );
      await tester.tap(find.text('Retry Beta'));
      await tester.pump();
      // The retry names the assignment the daemon minted, never the project.
      expect(retried, ['as-9']);
    });

    testWidgets('needs and unlocks navigate and a missing member is named', (
      tester,
    ) async {
      final work = workOf(
        items: [
          itemOf(id: '03', title: 'Prerequisite plan', neededBy: ['05']),
          itemOf(
            id: '05',
            title: 'Plan 05',
            stage: Stage.checks,
            readiness: MarshalReadiness.queued,
            needs: ['03'],
            unresolvedNeeds: ['99'],
          ),
        ],
        // 77 is named by a need and is in no item of this projection.
        needs: [edgeOf('03', '05'), edgeOf('77', '05')],
      );

      await pumpKit(
        tester,
        WorkPanel(work: work, host: 'alpha', now: now),
        height: 2400,
      );
      await tester.pump();

      await tester.tap(find.text('Plan 05'));
      await tester.pump();

      expect(labelText('Needs'), findsOneWidget);
      expect(labelText('Unlocks'), findsOneWidget);
      // 03 is read as its own item, and 77 is named as a missing graph
      // member rather than a row that goes anywhere.
      expect(find.text('Prerequisite plan'), findsOneWidget);
      expect(find.text('77'), findsOneWidget);
      expect(
        find.text('Not in this scope’s work (missing graph member)'),
        findsOneWidget,
      );
      expect(find.text('Missing graph members: 99'), findsOneWidget);

      // Following the need opens 03, and its unlocks name 05 back.
      await tester.tap(find.text('Prerequisite plan'));
      await tester.pump();
      expect(labelText('Unlocks'), findsOneWidget);
      expect(find.text('Plan 05'), findsOneWidget);

      await tester.tap(find.text('Plan 05'));
      await tester.pump();
      expect(labelText('Needs'), findsOneWidget);
      expect(find.text('Prerequisite plan'), findsOneWidget);

      // Back returns to the list the detail was opened from.
      await tester.tap(find.text('Back'));
      await tester.pump();
      expect(find.text('Prerequisite plan'), findsOneWidget);
      expect(find.text('Plan 05'), findsOneWidget);
    });

    testWidgets('twenty rows of one submission render with its header', (
      tester,
    ) async {
      final members = [
        for (var i = 1; i <= 20; i++)
          itemOf(
            id: i.toString().padLeft(2, '0'),
            title: 'Plan ${i.toString().padLeft(2, '0')}',
            ownership: MarshalWorkOwnership.submission,
            submissionId: 'sub-1',
            submissionTitle: 'Twenty plans',
            position: i,
            size: 20,
            readiness: MarshalReadiness.runnable,
          ),
      ];
      final work = workOf(
        submissions: [
          submissionOf(
            title: 'Twenty plans',
            members: members,
            declaredSize: 20,
            countedSize: 20,
          ),
        ],
      );

      await pumpKit(
        tester,
        WorkPanel(work: work, host: 'alpha', now: now),
        height: 6000,
      );
      await tester.pump();
      expect(find.text('20 of 20 items · verified'), findsOneWidget);

      await tester.tap(find.text('Show items'));
      await tester.pump();
      expect(find.text('Plan 01'), findsOneWidget);
      expect(find.text('Plan 10'), findsOneWidget);
      expect(find.text('Plan 20'), findsOneWidget);
    });

    testWidgets('the submission graph is readable wide and ordered narrow', (
      tester,
    ) async {
      final members = [
        itemOf(
          id: '03',
          title: 'Plan 03',
          ownership: MarshalWorkOwnership.submission,
          submissionId: 'sub-1',
          position: 1,
          size: 3,
          readiness: MarshalReadiness.approved,
          neededBy: ['05'],
        ),
        itemOf(
          id: '05',
          title: 'Plan 05',
          ownership: MarshalWorkOwnership.submission,
          submissionId: 'sub-1',
          position: 2,
          size: 3,
          readiness: MarshalReadiness.queued,
          needs: ['03'],
        ),
        itemOf(
          id: '01',
          title: 'Plan 01',
          ownership: MarshalWorkOwnership.submission,
          submissionId: 'sub-1',
          position: 3,
          size: 3,
          readiness: MarshalReadiness.approved,
        ),
      ];
      final work = workOf(
        submissions: [
          submissionOf(
            title: 'Three plans',
            members: members,
            declaredSize: 3,
            countedSize: 3,
          ),
        ],
        needs: [edgeOf('03', '05')],
      );

      Future<void> openGraph(double width) async {
        await pumpKit(
          tester,
          WorkPanel(key: ValueKey(width), work: work, host: 'alpha', now: now),
          width: width,
          height: 3000,
        );
        await tester.pump();
        await tester.tap(find.text('Show items'));
        await tester.pump();
        await tester.tap(find.text('Plan 05'));
        await tester.pump();
      }

      // A wide window: the members are columns of steps, with 03 before 05 and
      // 01 kept apart as having no edges.
      await openGraph(1200);
      expect(labelText('Submission graph'), findsOneWidget);
      expect(find.text('Step 1'), findsOneWidget);
      expect(find.text('Step 2'), findsOneWidget);
      expect(find.text('No edges'), findsOneWidget);
      expect(find.text('Plan 01'), findsOneWidget);
      // 03 is the prerequisite the graph and the needs row both name.
      expect(find.text('Plan 03'), findsWidgets);

      // A narrow window: the same steps in an ordered list, and a member of
      // that list opens its own detail.
      await openGraph(500);
      expect(find.text('Step 1'), findsOneWidget);
      expect(find.text('Step 2'), findsOneWidget);
      expect(find.text('No edges'), findsOneWidget);
      await tester.tap(find.text('Plan 01'));
      await tester.pump();
      expect(labelText('Needs'), findsOneWidget);
      expect(
        find.text('No prerequisite is named for this item.'),
        findsOneWidget,
      );
    });

    testWidgets('Discuss and the Floor link carry the item', (tester) async {
      final discussed = <String>[];
      final opened = <Place>[];
      final work = workOf(
        items: [
          itemOf(
            id: '05',
            title: 'Plan 05',
            readiness: MarshalReadiness.runnable,
          ),
        ],
      );

      await pumpKit(
        tester,
        WorkPanel(
          work: work,
          host: 'alpha',
          now: now,
          onDiscuss: (item) => discussed.add(item.id),
          onOpen: opened.add,
        ),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(find.text('Plan 05'));
      await tester.pump();

      await tester.tap(find.text('Discuss with Marshal'));
      await tester.pump();
      expect(discussed, ['05']);

      await tester.tap(find.text('Open on the Floor'));
      await tester.pump();
      expect(opened, [Place.floorWithItem('alpha', '05')]);
    });

    testWidgets(
      'the detail holds only itself and releases on Back and dispose',
      (tester) async {
        final factory = _TrackingFactory(
          HostRegistry(discovery: () async => const <HostSpec>[]),
        );
        addTearDown(factory.dispose);

        final work = workOf(
          items: [
            itemOf(id: '03', title: 'Plan 03', neededBy: ['05']),
            itemOf(id: '05', title: 'Plan 05', needs: ['03']),
          ],
          needs: [edgeOf('03', '05')],
        );

        await pumpKit(
          tester,
          WorkPanel(work: work, host: 'alpha', now: now, factory: factory),
          height: 2400,
        );
        await tester.pump();

        await tester.tap(find.text('Plan 05'));
        await tester.pump();
        expect(factory.held, {('alpha', '05')});
        expect(factory.opens, [('alpha', '05')]);

        // Following the need opens the other item: the first is released before
        // the second is held, so one detail at most is ever held.
        await tester.tap(find.text('Plan 03'));
        await tester.pump();
        expect(factory.held, {('alpha', '03')});
        expect(factory.opens, [('alpha', '05'), ('alpha', '03')]);
        expect(factory.closes, [('alpha', '05')]);

        // Back releases the hold it took.
        await tester.tap(find.text('Back'));
        await tester.pump();
        expect(factory.held, isEmpty);
        expect(factory.closes, [('alpha', '05'), ('alpha', '03')]);

        // A panel that goes away releases what it still held.
        await tester.tap(find.text('Plan 05'));
        await tester.pump();
        expect(factory.held, {('alpha', '05')});
        await tester.pumpWidget(const SizedBox());
        expect(factory.held, isEmpty);
      },
    );

    testWidgets(
      'a selected detail follows its fresh record and keeps a gone one',
      (tester) async {
        await pumpKit(
          tester,
          WorkPanel(
            work: workOf(
              items: [itemOf(id: '05', title: 'Plan 05')],
              cachedOnly: true,
            ),
            host: 'alpha',
            now: now,
          ),
          height: 1600,
        );
        await tester.pump();
        await tester.tap(find.text('Plan 05'));
        await tester.pump();
        expect(
          find.textContaining('This detail may be out of date'),
          findsOneWidget,
        );

        // The work was read again with the item's fresh record: the detail
        // follows it rather than showing what it had.
        await pumpKit(
          tester,
          WorkPanel(
            work: workOf(
              items: [itemOf(id: '05', title: 'Plan 05 revised')],
            ),
            host: 'alpha',
            now: now,
          ),
          height: 1600,
        );
        await tester.pump();
        expect(find.text('Plan 05 revised'), findsOneWidget);

        // The item is gone from the projection: the detail keeps what it showed
        // and says it may be out of date, even on a fresh read.
        await pumpKit(
          tester,
          WorkPanel(
            work: workOf(
              items: [itemOf(id: '06', title: 'Plan 06')],
            ),
            host: 'alpha',
            now: now,
          ),
          height: 1600,
        );
        await tester.pump();
        expect(find.text('Plan 05 revised'), findsOneWidget);
        expect(
          find.text(
            'This detail may be out of date: the item is no longer in the '
            'work that was read.',
          ),
          findsOneWidget,
        );
      },
    );

    testWidgets('the source limits and the recovery control are drawn', (
      tester,
    ) async {
      var retried = 0;
      final work = workOf(
        limited: true,
        cachedOnly: true,
        assignmentsFailure: 'The host on beta did not answer',
        unresolvedNeeds: const [
          MarshalWorkUnresolvedNeed(
            itemId: '05',
            needId: '99',
            instance: 'd-a',
            projectId: 'p-a',
          ),
        ],
        cycles: const [
          MarshalWorkCycle(
            items: ['03', '05'],
            instance: 'd-a',
            projectId: 'p-a',
          ),
        ],
      );

      await pumpKit(
        tester,
        WorkPanel(
          work: work,
          host: 'alpha',
          now: now,
          onRetry: () => retried++,
        ),
        height: 2000,
      );
      await tester.pump();

      expect(
        find.text(
          'This work was last read and could not be refreshed, so it may be '
          'out of date.',
        ),
        findsOneWidget,
      );
      expect(
        find.text('This work covers less than the scope.'),
        findsOneWidget,
      );
      expect(
        find.text(
          'The handoff could not be read: The host on beta did not answer',
        ),
        findsOneWidget,
      );
      expect(
        find.text('05 needs 99, which is not in this scope'),
        findsOneWidget,
      );
      expect(find.text('A cycle: 03 → 05'), findsOneWidget);

      await tester.tap(find.text('Read again'));
      await tester.pump();
      expect(retried, 1);
    });
  });

  group('the Activity view', () {
    testWidgets('the origin filter narrows the event list alone', (
      tester,
    ) async {
      final history = historyOf([
        activityOf(
          id: 'a-1',
          origin: MarshalActivityOrigin.audit,
          kind: 'approve',
          text: 'approved the plan',
          who: 'alice',
          host: 'alpha',
        ),
        activityOf(
          id: 'i-1',
          origin: MarshalActivityOrigin.item,
          kind: 'create',
          text: 'draft created',
          who: 'implementer',
        ),
        activityOf(id: 's-1', text: 'Assignment to Alpha is running'),
        activityOf(
          id: 'p-1',
          origin: MarshalActivityOrigin.pull,
          kind: 'pull',
          text: 'Pull request #412 opened',
          host: 'alpha',
        ),
      ]);

      await pumpKit(
        tester,
        ActivityPanel(history: history, host: 'alpha', now: now),
        height: 2000,
      );
      await tester.pump();

      expect(find.text('approved the plan'), findsOneWidget);
      expect(find.text('draft created'), findsOneWidget);
      expect(find.text('Assignment to Alpha is running'), findsOneWidget);
      expect(find.text('Pull request #412 opened'), findsOneWidget);
      final count = tester
          .widgetList<Label>(find.byType(Label))
          .singleWhere((label) => label.text == 'Recent activity');
      expect(count.count, 4);

      await tester.tap(find.text('Factory'));
      await tester.pump();
      expect(find.text('draft created'), findsOneWidget);
      expect(find.text('approved the plan'), findsNothing);
      expect(find.text('Assignment to Alpha is running'), findsNothing);
      expect(find.text('Pull request #412 opened'), findsNothing);

      await tester.tap(find.text('Assignments'));
      await tester.pump();
      expect(find.text('Assignment to Alpha is running'), findsOneWidget);
      expect(find.text('draft created'), findsNothing);

      await tester.tap(find.text('Pull requests'));
      await tester.pump();
      expect(find.text('Pull request #412 opened'), findsOneWidget);
      expect(find.text('Assignment to Alpha is running'), findsNothing);

      await tester.tap(find.text('Audit'));
      await tester.pump();
      expect(find.text('approved the plan'), findsOneWidget);
      expect(find.text('Pull request #412 opened'), findsNothing);

      await tester.tap(find.text('All'));
      await tester.pump();
      expect(find.text('approved the plan'), findsOneWidget);
      expect(find.text('Pull request #412 opened'), findsOneWidget);
      // The history the filter narrows is never narrowed itself.
      expect(history.rows, hasLength(4));
    });

    testWidgets('a row shows its source age and a missing one says so', (
      tester,
    ) async {
      final history = historyOf([
        activityOf(
          id: 's-1',
          text: 'Assignment to Alpha is running',
          ageWords: '3m',
        ),
        activityOf(
          id: 's-2',
          text: 'Assignment to Beta is queued',
          ageWords: null,
        ),
      ]);

      await pumpKit(
        tester,
        ActivityPanel(history: history, host: 'alpha', now: now),
        height: 1600,
      );
      await tester.pump();

      expect(find.text('3m'), findsOneWidget);
      expect(find.text('No source time'), findsOneWidget);
    });

    testWidgets(
      'a partial history, an unavailable source and a revoked host are named',
      (tester) async {
        var retried = 0;
        final history = historyOf(
          [activityOf(id: 's-1')],
          partial: true,
          limited: true,
          cachedOnly: true,
          missingAges: true,
          failure: 'The host on beta did not answer',
          unavailable: const [
            'The host on beta did not answer',
            'The host on gamma was revoked',
          ],
        );

        await pumpKit(
          tester,
          ActivityPanel(
            history: history,
            host: 'alpha',
            now: now,
            onRetry: () => retried++,
          ),
          height: 2000,
        );
        await tester.pump();

        expect(
          find.text(
            'This history may be incomplete: The host on beta did not answer',
          ),
          findsOneWidget,
        );
        expect(
          find.text('This history covers less than the scope.'),
          findsOneWidget,
        );
        expect(
          find.text(
            'This history was last read and could not be refreshed, so it may be '
            'out of date.',
          ),
          findsOneWidget,
        );
        expect(find.text('Some events carry no source time.'), findsOneWidget);
        expect(
          find.text('Unavailable: The host on gamma was revoked'),
          findsOneWidget,
        );

        await tester.tap(find.text('Read again'));
        await tester.pump();
        expect(retried, 1);
      },
    );

    testWidgets(
      'a row opens its source and returns focus; one without a destination names why',
      (tester) async {
        final opened = <Place>[];
        final linked = activityOf(
          id: 's-1',
          text: 'Assignment to Alpha is running',
          place: const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
        );
        final unlinked = activityOf(
          id: 'a-1',
          origin: MarshalActivityOrigin.audit,
          kind: 'approve',
          text: 'approved the plan',
          linkReason: 'Its item is not in accessible scope',
        );
        final history = historyOf([linked, unlinked]);

        await pumpKit(
          tester,
          ActivityPanel(
            history: history,
            host: 'alpha',
            now: now,
            onOpen: opened.add,
          ),
          height: 1600,
        );
        await tester.pump();

        // A row with no destination is noninteractive and says why: a tap opens
        // nothing.
        expect(
          find.textContaining('Its item is not in accessible scope'),
          findsOneWidget,
        );
        await tester.tap(find.text('approved the plan'));
        await tester.pump();
        expect(opened, isEmpty);

        await tester.tap(find.text('Assignment to Alpha is running'));
        await tester.pump();
        expect(opened, [
          const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
        ]);
        // Opening a place schedules a frame in the app; the panel returns focus
        // to the row it opened from once that frame has been drawn.
        tester.binding.scheduleFrame();
        await tester.pump();
        await tester.pump();
        expect(FocusManager.instance.primaryFocus?.debugLabel, 'activity s-1');
      },
    );

    testWidgets('a row focus outlives the panel a place change disposes', (
      tester,
    ) async {
      final focus = ActivityFocus();
      addTearDown(focus.dispose);
      final opened = <Place>[];
      final history = historyOf([
        activityOf(
          id: 's-1',
          text: 'Assignment to Alpha is running',
          place: const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
        ),
      ]);
      var showing = true;
      late StateSetter setHost;
      await pumpKit(
        tester,
        StatefulBuilder(
          builder: (context, setState) {
            setHost = setState;
            if (!showing) return const SizedBox();
            return ActivityPanel(
              history: history,
              host: 'alpha',
              now: now,
              focus: focus,
              onOpen: (place) {
                opened.add(place);
                setState(() => showing = false);
              },
            );
          },
        ),
        height: 1600,
      );
      await tester.pump();

      await tester.tap(find.text('Assignment to Alpha is running'));
      await tester.pump();
      expect(opened, [
        const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
      ]);
      // The place change disposed the panel while the row was still pending.
      expect(focus.pending, 's-1');

      // Returning to the list with the same focus returns focus to the row.
      setHost(() => showing = true);
      await tester.pump();
      await tester.pump();
      expect(FocusManager.instance.primaryFocus?.debugLabel, 'activity s-1');
    });

    testWidgets(
      'the panel reopens on the Activity tab this conversation kept',
      (tester) async {
        final memory = SupervisorPanelMemory();
        addTearDown(memory.dispose);
        final model = MarshalModel.seeded(host: 'alpha', now: () => now);
        addTearDown(model.dispose);
        final history = historyOf([
          activityOf(id: 's-1', text: 'Assignment to Alpha is running'),
        ]);
        Widget screen() => SupervisorPanel(
          model: model,
          host: 'alpha',
          now: now,
          memory: memory,
          activity: ActivityPanel(
            history: history,
            host: 'alpha',
            now: now,
            focus: memory.activity,
          ),
        );
        await pumpKit(tester, screen(), height: 1600);
        await tester.pump();
        await tester.tap(find.text('Activity'));
        await tester.pump();
        expect(find.text('Assignment to Alpha is running'), findsOneWidget);

        // A place change disposes the panel; returning reopens the tab.
        await tester.pumpWidget(const SizedBox());
        await pumpKit(tester, screen(), height: 1600);
        await tester.pump();
        expect(find.text('Assignment to Alpha is running'), findsOneWidget);
      },
    );

    testWidgets('reopening the view adds no duplicate row', (tester) async {
      final work = workOf(
        items: [itemOf(id: '05', title: 'Plan 05')],
      );
      final sources = [
        MarshalAuditSource(
          host: 'alpha',
          instance: 'd-a',
          records: [
            recordOf(ts: '2026-11-17T11:55:00Z', summary: 'approved the plan'),
            recordOf(
              ts: '2026-11-17T11:50:00Z',
              kind: 'retry',
              summary: 'retried the assignment',
            ),
          ],
        ),
      ];
      final first = buildMarshalActivity(
        work: work,
        audit: sources,
        now: () => now,
      );
      final second = buildMarshalActivity(
        work: work,
        audit: sources,
        now: () => now,
      );
      expect(first.rows.map((row) => row.id).toList(), [
        for (final row in first.rows) row.id,
      ]);
      expect(
        second.rows.map((row) => row.id).toList(),
        first.rows.map((row) => row.id).toList(),
      );

      await pumpKit(
        tester,
        ActivityPanel(history: first, host: 'alpha', now: now),
        height: 1600,
      );
      await tester.pump();
      expect(find.text('approved the plan'), findsOneWidget);
      expect(find.text('retried the assignment'), findsOneWidget);

      // The view is closed and opened again over the same sources: every row
      // still appears once.
      await tester.pumpWidget(const SizedBox());
      await pumpKit(
        tester,
        ActivityPanel(history: second, host: 'alpha', now: now),
        height: 1600,
      );
      await tester.pump();
      expect(find.text('approved the plan'), findsOneWidget);
      expect(find.text('retried the assignment'), findsOneWidget);
    });

    testWidgets('a revoked host marks the history incomplete', (tester) async {
      final work = workOf(
        items: [itemOf(id: '05', title: 'Plan 05')],
      );
      final history = buildMarshalActivity(
        work: work,
        audit: const [
          MarshalAuditSource(
            host: 'beta',
            instance: 'd-b',
            unavailable: 'The host on beta was revoked',
          ),
        ],
        now: () => now,
      );
      expect(history.partial, isTrue);
      expect(history.unavailable, ['The host on beta was revoked']);

      await pumpKit(
        tester,
        ActivityPanel(history: history, host: 'alpha', now: now),
        height: 1600,
      );
      await tester.pump();
      expect(
        find.text(
          'This history may be incomplete: The host on beta was revoked',
        ),
        findsOneWidget,
      );
      expect(
        find.text('Unavailable: The host on beta was revoked'),
        findsOneWidget,
      );
    });
  });

  group('the panel’s tabs', () {
    testWidgets('each tab’s view is kept while another tab is shown', (
      tester,
    ) async {
      _Kept.inits.clear();
      final model = MarshalModel.seeded(host: 'local', now: () => now);
      addTearDown(model.dispose);

      await pumpKit(
        tester,
        SupervisorPanel(
          model: model,
          host: 'local',
          now: now,
          work: const _Kept('Work view'),
          activity: const _Kept('Activity view'),
        ),
        height: 1600,
      );
      await tester.pump();
      expect(_Kept.inits['Work view'], 1);
      expect(_Kept.inits['Activity view'], 1);

      // Changing tabs shows each view without building it again.
      await tester.tap(find.text('Work'));
      await tester.pump();
      await tester.tap(find.text('Activity'));
      await tester.pump();
      await tester.tap(find.text('Overview'));
      await tester.pump();
      await tester.tap(find.text('Work'));
      await tester.pump();
      expect(_Kept.inits['Work view'], 1);
      expect(_Kept.inits['Activity view'], 1);
    });

    testWidgets('a drill keeps its history through another tab', (
      tester,
    ) async {
      final model = MarshalModel.seeded(
        host: 'local',
        assignments: [
          MarshalAssignment(
            id: 'as-1',
            projectId: 'p-alpha',
            projectName: 'Alpha',
            state: MarshalAssignmentState.running,
            updatedAt: now.subtract(const Duration(minutes: 2)),
            observedAt: now,
          ),
        ],
        now: () => now,
      );
      addTearDown(model.dispose);

      await pumpKit(
        tester,
        SupervisorPanel(
          model: model,
          host: 'local',
          now: now,
          initialView: SupervisorView.activity,
        ),
        height: 1600,
      );
      await tester.pump();

      // One assignment change is a row, and opening it pushes its detail on
      // the Activity tab's own stack.
      await tester.tap(find.text('Alpha'));
      await tester.pump();
      expect(find.text('Back'), findsOneWidget);

      // Another tab and back keeps the drill where it was.
      await tester.tap(find.text('Overview'));
      await tester.pump();
      expect(find.text('Back'), findsNothing);
      await tester.tap(find.text('Activity'));
      await tester.pump();
      expect(find.text('Back'), findsOneWidget);

      // Back pops the drill and shows the list again.
      await tester.tap(find.text('Back'));
      await tester.pump();
      expect(find.text('Back'), findsNothing);
      expect(find.text('Alpha'), findsOneWidget);
    });
  });
}

/// A tab's own view: it counts how often it was built, so a test sees that
/// the panel's tabs never rebuild the view another tab replaced.
class _Kept extends StatefulWidget {
  const _Kept(this.label);

  final String label;

  static final inits = <String, int>{};

  @override
  State<_Kept> createState() => _KeptState();
}

class _KeptState extends State<_Kept> {
  @override
  void initState() {
    super.initState();
    _Kept.inits[widget.label] = (_Kept.inits[widget.label] ?? 0) + 1;
  }

  @override
  Widget build(BuildContext context) => Center(child: Text(widget.label));
}

/// A factory store that answers its own whole records and counts the detail
/// holds the panel takes and releases.
class _TrackingFactory extends FactoryStore {
  _TrackingFactory(super.hosts, {this.details = const {}});

  /// The whole records the store answers by host and item id.
  final Map<(String, String), FactoryItem> details;

  /// Every detail the panel held open, in order.
  final opens = <(String, String)>[];

  /// Every detail the panel released, in order.
  final closes = <(String, String)>[];

  /// What the panel is holding now.
  final held = <(String, String)>{};

  @override
  FactoryItem? byId(String host, String id) =>
      details[(host, id)] ?? super.byId(host, id);

  @override
  bool isFull(String host, String id) =>
      details.containsKey((host, id)) || super.isFull(host, id);

  @override
  void open(String host, String id) {
    opens.add((host, id));
    held.add((host, id));
  }

  @override
  void close(String host, String id) {
    closes.add((host, id));
    held.remove((host, id));
  }
}
