import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_reference.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/conversation_card.dart';
import 'package:marshal_app/src/ui/marshal/reference_picker.dart';
import 'package:marshal_app/src/ui/shell/shell.dart' show Studio;

import '../../model/support.dart'
    show FixtureHost, ModelFixture, agent, factoryItem, project;

import '../../support/fake_services.dart';

/// Task 5 of the agent-first Studio plan: Marshal's destination.
///
/// The cases are the ones the plan names — two tasks with independent drafts
/// and their own answer, an ask that links to its own project's thread across
/// two projects, and a host that cannot be reached — plus the claim the read
/// has to keep: an answer this build could not refresh is never an all-clear.
void main() {
  final now = DateTime.utc(2026, 11, 21, 12);

  CoordinatorTask task(String id) => CoordinatorTask(
    id: id,
    sessionID: 'coord-$id',
    title: 'Task $id',
    status: CoordinatorTaskStatus.coordinatorTaskOpen,
    revision: 1,
    projects: const [],
    createdAt: now.toIso8601String(),
    updatedAt: now.toIso8601String(),
  );

  CoordinatorAttentionEntry entry({
    required String text,
    required String project,
    required String id,
    String? destination,
    String kind = 'ask',
    String sourceKind = 'agent',
    int ageSeconds = 120,
  }) => CoordinatorAttentionEntry(
    source: CoordinatorThreadRef(projectID: project, kind: sourceKind, id: id),
    kind: switch (kind) {
      'review' => CoordinatorAttentionKind.coordinatorAttentionReview,
      'decision' => CoordinatorAttentionKind.coordinatorAttentionDecision,
      _ => CoordinatorAttentionKind.coordinatorAttentionAsk,
    },
    text: text,
    ageSeconds: ageSeconds,
    destination: destination,
  );

  CoordinatorSource fresh(String project) => CoordinatorSource(
    projectID: project,
    state: CoordinatorSourceState.coordinatorSourceFresh,
  );

  CoordinatorAttention attention({
    required String taskID,
    List<CoordinatorAttentionEntry> entries = const [],
    List<CoordinatorSource> sources = const [],
    bool allClear = false,
    bool partial = false,
  }) => CoordinatorAttention(
    taskID: taskID,
    host: 'local',
    entries: entries,
    sources: sources,
    allClear: allClear,
    partial: partial,
    observedAt: now.toIso8601String(),
  );

  /// A model over two tasks, each with its own attention result, driven by the
  /// routes a host would answer with.
  MarshalModel modelFor({
    required Map<String, CoordinatorAttention> answers,
    Future<CoordinatorAttention> Function(String taskId)? attentionRoute,
    Future<CoordinatorAssignmentList> Function(String taskId)? assignments,
    Future<CoordinatorAssignmentList> Function(
      String taskId,
      String assignmentId,
    )?
    retryAssignment,
    Future<CoordinatorStopResult> Function(String taskId)? stopTask,
    String? remembered,
    void Function(String key, String value)? save,
    DateTime Function()? clock,
  }) => MarshalModel(
    host: 'local',
    tasks: () async =>
        CoordinatorTaskList(tasks: [task('a'), task('b')], host: 'local'),
    attention:
        attentionRoute ?? (id) async => answers[id] ?? attention(taskID: id),
    create: (request) async => throw StateError('this test creates nothing'),
    assignments: assignments,
    retryAssignment: retryAssignment,
    stopTask: stopTask,
    read: remembered == null ? null : (key) => remembered,
    save: save,
    now: clock ?? () => now,
  );

  test('two tasks keep their own draft and their own answer', () async {
    final model = modelFor(
      answers: {
        'a': attention(
          taskID: 'a',
          entries: [
            entry(text: 'Recover the session', project: 'p-a', id: 'a-1'),
          ],
          sources: [fresh('p-a')],
        ),
        'b': attention(
          taskID: 'b',
          entries: [
            entry(
              text: 'Review the CLI',
              project: 'p-b',
              id: 'pr-2',
              kind: 'review',
              sourceKind: 'review',
              destination: '/pulls',
            ),
          ],
          sources: [fresh('p-b')],
        ),
      },
    );

    await model.load();
    await model.selectTask('a');
    expect(model.read!.entries.single.text, 'Recover the session');

    // Each view's draft is its own: switching tasks is not a way to lose what
    // was typed in the one a person left.
    model.viewFor(MarshalModel.viewKeyForTask('a')).draft = 'What needs me?';
    await model.selectTask('b');
    expect(model.viewFor(MarshalModel.viewKeyForTask('b')).draft, isEmpty);
    model.viewFor(MarshalModel.viewKeyForTask('b')).draft =
        'Anything to review?';
    expect(
      model.viewFor(MarshalModel.viewKeyForTask('a')).draft,
      'What needs me?',
    );

    // History is the answer's, too: task B's read is not task A's.
    expect(model.read!.entries.single.text, 'Review the CLI');
    await model.selectTask('a');
    expect(model.read!.entries.single.text, 'Recover the session');

    // New opens a distinct draft every time: a reused id would replay the task
    // it first created.
    final first = model.newDraft();
    final second = model.newDraft();
    expect(first, isNot(second));
    expect(
      MarshalModel.viewKeyForDraft(first),
      isNot(MarshalModel.viewKeyForDraft(second)),
    );
    model.dispose();
  });

  test('an ask links to the host and thread it came from', () async {
    final model = modelFor(
      answers: {
        'a': attention(
          taskID: 'a',
          entries: [
            // Two projects, two shapes of link: a fleet thread and a ready
            // review. The thread is host-qualified because a task is
            // host-local: the same id elsewhere is a different thread.
            entry(
              text: 'Recover the session',
              project: 'p-a',
              id: 'a-1',
              destination: '/thread/a-1',
            ),
            entry(
              text: 'Review the CLI',
              project: 'p-b',
              id: 'pr-2',
              kind: 'review',
              sourceKind: 'review',
              destination: '/pulls',
            ),
            // A submission opens Needs you in Now, and an entry the daemon
            // gave no destination is a fact without a link — never a link to
            // the retired Overview (Studio redesign D4).
            entry(
              text: 'Confirm the fix',
              project: 'p-a',
              id: 's-1',
              destination: '/inbox',
            ),
            entry(
              text: 'An entry with no destination',
              project: 'p-b',
              id: 'x-1',
            ),
          ],
          sources: [fresh('p-a'), fresh('p-b')],
        ),
      },
    );

    await model.load();
    await model.selectTask('a');
    final places = [for (final each in model.read!.entries) each.place];
    expect(places[0], const Place(PlaceKind.thread, host: 'local', id: 'a-1'));
    expect(places[1], const Place(PlaceKind.pulls));
    expect(places[2], Place.now(show: 'needs'));
    expect(places[3], isNull);
    model.dispose();
  });

  test('a read that cannot be refreshed is limited, never an all-clear', () async {
    var reads = 0;
    final model = modelFor(
      answers: const {},
      attentionRoute: (id) async {
        reads++;
        if (reads > 1) {
          throw BridgeFailure(503, '{"error":"unavailable"}');
        }
        return attention(taskID: id, sources: [fresh('p-a')], allClear: true);
      },
    );

    await model.load();
    await model.selectTask('a');
    expect(model.read, isNotNull);
    expect(
      model.cleared,
      isTrue,
      reason: 'a whole, fresh, empty read is clear',
    );

    // The host goes away between two queries: what was read is kept, and it is
    // never presented as today's all-clear.
    await model.refresh();
    expect(model.failure, isNotNull);
    expect(model.limited, isTrue);
    expect(model.cachedOnly, isTrue);
    expect(model.cleared, isFalse);
    expect(model.cachedAge, isNotNull);
    expect(model.status, MarshalStatus.ready, reason: 'the last answer stands');
    model.dispose();
  });

  // ── The handoff (task 7) ───────────────────────────────────────────────
  //
  // One task's assignments and the result it reported back, as the destination
  // draws them: each project with its state and thread link, a scoped retry for
  // the one that failed, the original ask for one blocked on a person, and the
  // age of a read this build could not refresh.

  CoordinatorAssignment assignment({
    required String id,
    required String project,
    String projectName = '',
    CoordinatorAssignmentState state =
        CoordinatorAssignmentState.coordinatorAssignmentRunning,
    String instruction = '',
    String? workerID,
    String? threadID,
    String? reason,
    int resultRevision = 1,
  }) => CoordinatorAssignment(
    id: id,
    taskID: 'a',
    projectID: project,
    projectName: projectName,
    instruction: instruction,
    relationship: threadID == null
        ? CoordinatorAssignmentRelationship.coordinatorAssignmentWorker
        : CoordinatorAssignmentRelationship.coordinatorAssignmentThread,
    state: state,
    worker: workerID == null
        ? null
        : CoordinatorWorkerRef(agentID: workerID, sessionID: 's-$workerID'),
    thread: threadID == null
        ? null
        : CoordinatorThreadRef(projectID: project, kind: 'agent', id: threadID),
    resultRevision: resultRevision,
    reason: reason,
    createdAt: now.toIso8601String(),
    updatedAt: now.subtract(const Duration(minutes: 2)).toIso8601String(),
  );

  CoordinatorAssignmentList assignmentList(
    List<CoordinatorAssignment> rows, {
    String? result,
  }) => CoordinatorAssignmentList(
    taskID: 'a',
    host: 'local',
    assignments: rows,
    delivery: result == null
        ? null
        : CoordinatorDelivery(
            taskID: 'a',
            eventID: 'coord-delivery-1',
            text: result,
            at: now.subtract(const Duration(minutes: 3)).toIso8601String(),
          ),
  );

  test('the task draws each assignment, its thread and the result', () async {
    final model = modelFor(
      answers: {
        'a': attention(taskID: 'a', sources: [fresh('p-a')]),
      },
      assignments: (id) async => assignmentList([
        assignment(
          id: 'asg-cli',
          project: 'p-cli',
          projectName: 'cli-frontend',
          instruction: 'Accept the new parser flags',
          workerID: 'a-cli',
        ),
        assignment(
          id: 'asg-api',
          project: 'p-api',
          projectName: 'api',
          state: CoordinatorAssignmentState.coordinatorAssignmentFailed,
          reason: 'the task’s access to the project was revoked',
        ),
      ], result: 'Marshal: 2 assignments. cli-frontend: running; api: failed.'),
    );
    await model.load();
    await model.selectTask('a');

    expect(model.assignments.length, 2);
    final handoff = model.handoff!;
    expect(handoff.taskId, 'a');
    expect(handoff.task, const Place.marshal(host: 'local', id: 'a'));
    expect(handoff.rows[0].project, 'cli-frontend');
    expect(handoff.rows[0].state, HandoffAssignmentState.running);
    expect(handoff.rows[0].instruction, 'Accept the new parser flags');
    // The worker's agent id is what a thread link names, and the host is this
    // destination's own: a task is host-local.
    expect(
      handoff.rows[0].thread,
      const Place(PlaceKind.thread, host: 'local', id: 'a-cli'),
    );
    expect(handoff.rows[1].state, HandoffAssignmentState.failed);
    expect(handoff.rows[1].retryable, isTrue);
    expect(handoff.rows[1].stateWords, contains('revoked'));
    expect(handoff.result, contains('cli-frontend: running'));
    expect(handoff.resultAt, isNotNull);
    expect(handoff.stale, isFalse);
    model.dispose();
  });

  test('a failed assignment retries only itself', () async {
    final calls = <String>[];
    final model = modelFor(
      answers: {
        'a': attention(taskID: 'a', sources: [fresh('p-a')]),
      },
      assignments: (id) async => assignmentList([
        assignment(
          id: 'asg-api',
          project: 'p-api',
          projectName: 'api',
          state: CoordinatorAssignmentState.coordinatorAssignmentFailed,
          reason: 'the host could not start the worker',
        ),
      ]),
      retryAssignment: (taskID, assignmentID) async {
        calls.add('$taskID/$assignmentID');
        return assignmentList([
          assignment(
            id: 'asg-api',
            project: 'p-api',
            projectName: 'api',
            workerID: 'a-api',
          ),
        ], result: 'Marshal: 1 assignment. api: running.');
      },
    );
    await model.load();
    await model.selectTask('a');
    await model.retryAssignment('asg-api');

    // Exactly one assignment was retried, by its own identity, on this task.
    expect(calls.single, 'a/asg-api');
    expect(model.assignments.single.state, MarshalAssignmentState.running);
    expect(
      model.handoff!.rows.single.thread,
      const Place(PlaceKind.thread, host: 'local', id: 'a-api'),
    );
    expect(model.handoff!.result, contains('api: running'));
    model.dispose();
  });

  test(
    'a handoff read that failed keeps what it showed and says its age',
    () async {
      var reads = 0;
      final model = modelFor(
        answers: {
          'a': attention(taskID: 'a', sources: [fresh('p-a')]),
        },
        assignments: (id) async {
          reads++;
          if (reads > 1) throw BridgeFailure(503, '{"error":"unavailable"}');
          return assignmentList([
            assignment(
              id: 'asg-cli',
              project: 'p-cli',
              projectName: 'cli-frontend',
              workerID: 'a-cli',
            ),
          ]);
        },
      );
      await model.load();
      await model.selectTask('a');
      final first = model.handoff!;
      expect(first.stale, isFalse);

      // The host goes away between two reads: what was read stands, marked as
      // possibly behind rather than presented as current.
      await model.refreshAssignments();
      expect(model.assignmentsFailure, isNotNull);
      final stale = model.handoff!;
      expect(stale.stale, isTrue);
      expect(stale.rows.length, first.rows.length);
      expect(stale.observedAt, isNotNull);
      model.dispose();
    },
  );

  test('each composer keeps its draft across a handoff read', () async {
    final model = modelFor(
      answers: {
        'a': attention(taskID: 'a', sources: [fresh('p-a')]),
      },
      assignments: (id) async => assignmentList([
        assignment(
          id: 'asg-cli',
          project: 'p-cli',
          projectName: 'cli-frontend',
          workerID: 'a-cli',
        ),
      ]),
    );
    await model.load();
    await model.selectTask('a');
    model.viewFor(MarshalModel.viewKeyForTask('a')).draft = 'What needs me?';
    final draft = model.newDraft();
    model.viewFor(MarshalModel.viewKeyForDraft(draft)).draft = 'Start a task';

    await model.refreshAssignments();

    // Reading the handoff is not a way to lose what either composer holds.
    expect(
      model.viewFor(MarshalModel.viewKeyForTask('a')).draft,
      'What needs me?',
    );
    expect(
      model.viewFor(MarshalModel.viewKeyForDraft(draft)).draft,
      'Start a task',
    );
    model.dispose();
  });

  // ── The scoped stop (task 8) ───────────────────────────────────────────
  //
  // A coordinated task's Stop is not the conversation's turn Stop: it stops
  // further dispatch, withdraws the task's waiting submissions and cancels the
  // workers it created, and it reads as pending until the daemon confirms it. A
  // linked thread keeps its own Stop, and the summary names each outcome as the
  // one it is.

  CoordinatorTask settledTask(
    String id, {
    CoordinatorTaskStatus status = CoordinatorTaskStatus.coordinatorTaskStopped,
  }) => CoordinatorTask(
    id: id,
    sessionID: 'coord-$id',
    title: 'Task $id',
    status: status,
    revision: 2,
    projects: const [],
    createdAt: now.toIso8601String(),
    updatedAt: now.toIso8601String(),
  );

  CoordinatorAssignment stoppedWorker(String id, String project, String name) =>
      assignment(
        id: id,
        project: project,
        projectName: name,
        state: CoordinatorAssignmentState.coordinatorAssignmentStopped,
        workerID: 'a-$name',
        reason: 'its worker was cancelled when the task stopped',
      );

  const stopSummary =
      'Marshal: this task stopped, with 3 assignments. cli: stopped: its worker '
      'was cancelled when the task stopped; api: linked and observed; web: '
      'failed: the task’s access was revoked.';

  test('a stop is pending until the daemon confirms it, then names each '
      'outcome', () async {
    final confirm = Completer<CoordinatorStopResult>();
    final model = modelFor(
      answers: {
        'a': attention(taskID: 'a', sources: [fresh('p-cli')]),
      },
      assignments: (id) async => assignmentList([
        assignment(
          id: 'asg-cli',
          project: 'p-cli',
          projectName: 'cli',
          workerID: 'a-cli',
        ),
        assignment(
          id: 'asg-api',
          project: 'p-api',
          projectName: 'api',
          threadID: 'a-api',
          state: CoordinatorAssignmentState.coordinatorAssignmentLinked,
        ),
        assignment(
          id: 'asg-web',
          project: 'p-web',
          projectName: 'web',
          state: CoordinatorAssignmentState.coordinatorAssignmentFailed,
          reason: 'the task’s access was revoked',
        ),
      ]),
      stopTask: (id) => confirm.future,
    );
    await model.load();
    await model.selectTask('a');

    final stop = model.stopTask();
    await Future<void>.delayed(Duration.zero);
    // Pending until the daemon answers: the task has not stopped, the control
    // cannot be pressed again, and nothing claims work was cancelled.
    expect(model.stopping, isTrue);
    expect(model.task!.state, MarshalTaskState.open);
    expect(model.canStop, isFalse);
    expect(
      model.handoff!.rows.every(
        (row) => row.state != HandoffAssignmentState.stopped,
      ),
      isTrue,
    );

    confirm.complete(
      CoordinatorStopResult(
        task: settledTask('a'),
        assignments: [
          stoppedWorker('asg-cli', 'p-cli', 'cli'),
          assignment(
            id: 'asg-api',
            project: 'p-api',
            projectName: 'api',
            threadID: 'a-api',
            state: CoordinatorAssignmentState.coordinatorAssignmentLinked,
          ),
          assignment(
            id: 'asg-web',
            project: 'p-web',
            projectName: 'web',
            state: CoordinatorAssignmentState.coordinatorAssignmentFailed,
            reason: 'the task’s access was revoked',
          ),
        ],
        delivery: CoordinatorDelivery(
          taskID: 'a',
          eventID: 'coord-delivery-1',
          text: stopSummary,
          at: now.toIso8601String(),
        ),
      ),
    );
    await stop;

    expect(model.stopping, isFalse);
    expect(model.task!.state, MarshalTaskState.stopped);
    expect(model.canStop, isFalse, reason: 'a stopped task dispatches nothing');
    final rows = model.handoff!.rows;
    // The worker the task created is named as cancelled.
    expect(rows[0].state, HandoffAssignmentState.stopped);
    expect(rows[0].stateWords, contains('cancelled'));
    // The linked thread keeps its link, and with it its own Stop.
    expect(rows[1].state, HandoffAssignmentState.linked);
    expect(
      rows[1].thread,
      const Place(PlaceKind.thread, host: 'local', id: 'a-api'),
    );
    // A failure is not rewritten by the stop: it is still named as the failure
    // it was.
    expect(rows[2].state, HandoffAssignmentState.failed);
    expect(rows[2].stateWords, contains('revoked'));
    expect(model.resultText, stopSummary);
    model.dispose();
  });

  test(
    'a repeated stop after a reconnect does nothing a second time',
    () async {
      var calls = 0;
      final model = modelFor(
        answers: {
          'a': attention(taskID: 'a', sources: [fresh('p-cli')]),
        },
        assignments: (id) async => assignmentList([
          assignment(
            id: 'asg-cli',
            project: 'p-cli',
            projectName: 'cli',
            workerID: 'a-cli',
          ),
        ]),
        stopTask: (id) async {
          calls++;
          return CoordinatorStopResult(
            task: settledTask(id),
            assignments: [stoppedWorker('asg-cli', 'p-cli', 'cli')],
          );
        },
      );
      await model.load();
      await model.selectTask('a');
      await model.stopTask();
      expect(calls, 1);
      expect(model.task!.state, MarshalTaskState.stopped);

      // A stopped task is spent: a second press, or a resumed screen's retry,
      // sends nothing and cancels nothing again.
      await model.stopTask();
      expect(calls, 1);
      expect(model.task!.state, MarshalTaskState.stopped);
      model.dispose();
    },
  );

  test('a stop the daemon refused is its words, not a stopped task', () async {
    final model = modelFor(
      answers: {
        'a': attention(taskID: 'a', sources: [fresh('p-cli')]),
      },
      assignments: (id) async => assignmentList([
        assignment(
          id: 'asg-cli',
          project: 'p-cli',
          projectName: 'cli',
          workerID: 'a-cli',
        ),
      ]),
      stopTask: (id) async => throw BridgeFailure(409, '{"error":"conflict"}'),
    );
    await model.load();
    await model.selectTask('a');
    await model.stopTask();

    expect(model.stopFailure, isNotNull);
    expect(model.task!.state, MarshalTaskState.open, reason: 'nothing stopped');
    expect(model.canStop, isTrue, reason: 'the action stays available');
    model.dispose();
  });

  // ── The joined journey (task 8) ────────────────────────────────────────
  //
  // The project → Marshal → worker → source journey as the screens read it: the
  // source thread's band, the destination's assignments and the result reported
  // back, and the same stop reached from either surface.

  test('the source thread reads the handoff it handed work to', () async {
    final source = SourceHandoffModel(
      host: 'local',
      projectId: 'p-api',
      threadId: 'a-api',
      read: (projectId, threadId) async {
        expect((projectId, threadId), ('p-api', 'a-api'));
        return CoordinatorSourceView(
          host: 'local',
          task: task('a'),
          assignments: [
            assignment(
              id: 'asg-cli',
              project: 'p-cli',
              projectName: 'cli',
              workerID: 'a-cli',
            ),
          ],
          delivery: CoordinatorDelivery(
            taskID: 'a',
            eventID: 'coord-delivery-1',
            text:
                'Marshal: 1 assignment. cli: running — on '
                'fix/compat-negotiation.',
            at: now.toIso8601String(),
          ),
        );
      },
      now: () => now,
    );
    addTearDown(source.dispose);
    await source.start();

    final handoff = source.handoff!;
    expect(handoff.taskId, 'a');
    expect(handoff.task, const Place.marshal(host: 'local', id: 'a'));
    expect(handoff.rows.single.project, 'cli');
    expect(handoff.rows.single.state, HandoffAssignmentState.running);
    // The worker's thread opens on this host: a task is host-local.
    expect(
      handoff.rows.single.thread,
      const Place(PlaceKind.thread, host: 'local', id: 'a-cli'),
    );
    expect(handoff.result, contains('fix/compat-negotiation'));
    expect(handoff.stale, isFalse);
  });

  test('a thread nothing was handed off from draws no handoff', () async {
    final source = SourceHandoffModel(
      host: 'local',
      projectId: 'p-api',
      threadId: 'a-api',
      read: (projectId, threadId) async =>
          const CoordinatorSourceView(assignments: []),
      now: () => now,
    );
    addTearDown(source.dispose);
    await source.start();
    expect(source.handoff, isNull, reason: 'an empty view is not a handoff');
  });

  test('a handoff read that failed says the band may be behind', () async {
    var reads = 0;
    final source = SourceHandoffModel(
      host: 'local',
      projectId: 'p-api',
      threadId: 'a-api',
      read: (projectId, threadId) async {
        reads++;
        if (reads > 1) throw BridgeFailure(503, '{"error":"unavailable"}');
        return CoordinatorSourceView(
          host: 'local',
          task: task('a'),
          assignments: [
            assignment(
              id: 'asg-cli',
              project: 'p-cli',
              projectName: 'cli',
              workerID: 'a-cli',
            ),
          ],
        );
      },
      now: () => now,
    );
    addTearDown(source.dispose);
    await source.start();
    expect(source.handoff, isNotNull);
    await source.refresh();
    // What was read stands, marked as possibly behind rather than vanishing.
    expect(source.failure, isNotNull);
    expect(source.handoff, isNotNull);
    expect(source.handoff!.stale, isTrue);
  });

  // ── The entry, history and scope (task 1) ───────────────────────────────
  //
  // An empty destination asks what to work on, keeps the person's scope and
  // shows the host's recent conversations with a briefing, a proposal and a
  // blocker. Choosing any of them prefills editable text and dispatches
  // nothing; changing a recorded scope opens a new draft explicitly.

  // ── The operational panel (task 2) ──────────────────────────────────────
  //
  // The overview, work and activity are one scrollable panel beside the
  // conversation at 1280×800, and one dismissible sheet at 390 px.

  // ── References (supervisor design D3) ─────────────────────────────────

  testWidgets('the reference slot shows removable chips and the block once', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1280, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final model = MarshalModel(
      host: 'local',
      tasks: () async => const CoordinatorTaskList(tasks: []),
      attention: (id) async => attention(taskID: id),
      create: (_) async => throw StateError('this test creates nothing'),
      now: () => now,
    );
    addTearDown(model.dispose);
    await model.open(draft: 'd-1');
    model.prefillComposer(text: 'Coordinate the flange fix', draft: 'd-1');
    final reference = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: 'local',
      projectId: 'p-alpha',
      resourceId: 'wo-1',
      name: 'Restack the capture branch',
    );
    expect(model.attachReference(reference), isTrue);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ListenableBuilder(
          listenable: model,
          builder: (_, _) => MarshalReferenceBar(model: model),
        ),
      ),
    );
    await tester.pump();

    // The chip is visible, the block is previewed exactly once and the
    // unsent text stays in the field.
    expect(find.text(reference.label), findsOneWidget);
    final words = [
      for (final text in tester.widgetList<Text>(find.byType(Text)))
        text.data ?? '',
    ].join('\n');
    expect('id=wo-1'.allMatches(words).length, 1, reason: words);
    expect(words, contains('host=local'));
    expect(
      model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
      'Coordinate the flange fix',
    );

    // The chip carries the control that removes it, and the draft is intact.
    await tester.tap(find.byTooltip('Remove ${reference.label}'));
    await tester.pump();
    expect(model.references, isEmpty);
    expect(find.text(reference.label), findsNothing);
    expect(
      model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
      'Coordinate the flange fix',
    );
  });

  testWidgets(
    'the picker searches authorized targets, and Cancel and Back leave the draft',
    (tester) async {
      tester.view.physicalSize = const Size(1280, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final model = MarshalModel(
        host: 'local',
        tasks: () async => const CoordinatorTaskList(tasks: []),
        attention: (id) async => attention(taskID: id),
        create: (_) async => throw StateError('this test creates nothing'),
        targets: () async => const [
          MarshalTarget(host: '', projectId: 'p-alpha', projectName: 'alpha'),
          MarshalTarget(host: 'box', projectId: 'p-beta', projectName: 'beta'),
        ],
        now: () => now,
      );
      addTearDown(model.dispose);
      await model.open(draft: 'd-1');
      model.prefillComposer(text: 'Unsent words', draft: 'd-1');
      await model.readTargets();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: ListenableBuilder(
            listenable: model,
            builder: (_, _) => MarshalReferenceBar(model: model),
          ),
        ),
      );
      await tester.pump();

      // The host-local scope offers only this host's project: the remote
      // target is not offered at all.
      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      expect(find.text('alpha'), findsOneWidget);
      expect(find.text('beta'), findsNothing);

      // Cancel closes the picker and leaves the draft exactly as it was.
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(model.references, isEmpty);
      expect(
        model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
        'Unsent words',
      );

      // Back closes it too, with nothing attached.
      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(model.references, isEmpty);
      expect(
        model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
        'Unsent words',
      );

      // Once the remote project is in scope, the remote target is offered
      // and attaching it sends nothing.
      model.toggleTarget(model.availableTargets.last);
      await tester.pump();
      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      expect(find.text('beta'), findsOneWidget);
      await tester.tap(find.text('beta'));
      await tester.pumpAndSettle();
      expect(model.references.single.host, 'box');
      expect(model.references.single.projectId, 'p-beta');
      expect(model.referencePreview, contains('host=box'));
      expect(model.referencePreview, contains('id=p-beta'));
      expect('id=p-beta'.allMatches(model.referencePreview).length, 1);
      expect(
        model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
        'Unsent words',
      );
    },
  );

  testWidgets(
    'the picker offers the serving host and the task\'s worker links',
    (tester) async {
      tester.view.physicalSize = const Size(1280, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final model = MarshalModel.seeded(
        host: 'local',
        draft: 'd-1',
        assignments: const [
          MarshalAssignment(
            id: 'asg-1',
            projectId: 'p-beta',
            projectName: 'beta',
            state: MarshalAssignmentState.running,
            threadId: 'a-worker',
          ),
        ],
        now: () => now,
      );
      addTearDown(model.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: ListenableBuilder(
            listenable: model,
            builder: (_, _) => MarshalReferenceBar(model: model),
          ),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('Attach a reference'));
      await tester.pumpAndSettle();
      final picker = find.byType(ReferencePicker);
      expect(
        find.descendant(of: picker, matching: find.text('local')),
        findsOneWidget,
        reason: 'the serving host is offered',
      );
      expect(
        find.descendant(of: picker, matching: find.text('a-worker')),
        findsOneWidget,
        reason: 'the worker/session link is offered',
      );

      await tester.tap(
        find.descendant(of: picker, matching: find.text('a-worker')),
      );
      await tester.pumpAndSettle();
      expect(model.references.single.kind, MarshalReferenceKind.workerSession);
      expect(model.references.single.host, 'local');
      expect(model.references.single.projectId, 'p-beta');
      expect(model.references.single.resourceId, 'a-worker');
      expect(model.referencePreview, contains('id=a-worker'));
    },
  );

  // ── The panel keeps the conversation (supervisor D1) ────────────────────
  //
  // The transcript, the composer and the thread's view state stay mounted
  // independently of the panel's toggle, tabs and sheet: what a person typed,
  // and where they read, is never lost while the panel moves around them.

  // ── The conversation cards in the shell region (plan 08 task 2) ──────────

  /// One daemon as `/api/daemon` answers it: the identity the shell proves
  /// before it validates a card against the fresh store.
  Map<String, dynamic> daemonInfo(String identity) => DaemonInfo(
    version: 'dev',
    profile: '',
    pid: 42,
    startedAt: 0,
    socket: '',
    instanceID: identity,
    projects: const [],
    pinned: const [],
    children: const [],
    hosts: const [],
  ).toJson();

  /// A `factory_submit_plans` answer as `factoryToolSubmitResult` in
  /// web/bridge/mcp_factory_tools.go writes it.
  Map<String, dynamic> submitResultJson({
    String projectId = 'p-a',
    String submissionId = 'sub-1',
    String itemId = 'wo-1',
    int version = 1,
    String state = 'draft',
  }) => <String, dynamic>{
    'projectId': projectId,
    'submissionId': submissionId,
    'plans': [
      <String, dynamic>{
        'key': '01',
        'itemId': itemId,
        'version': version,
        'state': state,
        'planBytes': 120,
        'planSha256': 'aa',
        'specBytes': 80,
        'specSha256': 'bb',
      },
    ],
  };

  testWidgets(
    'the shell resolves a validated submit card in the transcript and '
    'Discuss attaches its reference',
    (tester) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      final fixture = (await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [
              project('/home/u/alpha', mcpProjectID: 'p-a', repoID: 'repo-1'),
            ],
            agents: [agent(id: 'a-1', project: '/home/u/alpha')],
            factoryItems: [
              factoryItem(
                id: 'wo-1',
                title: 'Work item',
                project: '/home/u/alpha',
                version: 1,
                state: 'approved',
                submission: const FactorySubmissionRef(
                  id: 'sub-1',
                  title: 'Submission sub-1',
                  position: 1,
                  size: 1,
                ),
              ),
            ],
          ),
        ], now: now),
      ))!;
      fixture.serve('local', '/api/daemon', daemonInfo('d-1'));
      await tester.runAsync(() => fixture.refresh());

      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await tester.runAsync(() => factory.refresh('local'));

      final pullsStore = PullsStore(fixture.registry, fixture.store);
      addTearDown(pullsStore.dispose);
      final pulls = PullsModel(pullsStore, client: fixture.clientFor);
      addTearDown(pulls.dispose);

      final inbox = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(inbox.dispose);

      final store = StackStore.seeded(
        StackSnapshot(
          sessionID: 's-a',
          rev: 1,
          roots: const ['turn:1'],
          nodes: [
            const WireNode(id: 'turn:1', kind: 'turn', children: ['tool:1']),
            WireNode(
              id: 'tool:1',
              kind: 'tool',
              parent: 'turn:1',
              tool: WireTool(
                name: 'factory_submit_plans',
                display: 'Submit plans',
                calls: [
                  WireCall(
                    callID: 'call-1',
                    output: jsonEncode(submitResultJson()),
                    at: now.millisecondsSinceEpoch,
                  ),
                ],
              ),
            ),
          ],
        ),
      );

      // The host's one conversation, as its home names it.
      final model = MarshalModel(
        host: 'local',
        tasks: () async => const CoordinatorTaskList(tasks: []),
        attention: (_) async => throw StateError('not read here'),
        create: (_) async => throw StateError('creates nothing'),
        watchRoutes: MarshalWatchRoutes(
          home: () async => MarshalHome(
            task: CoordinatorTask(
              id: 'a',
              sessionID: 's-a',
              title: 'Marshal',
              status: CoordinatorTaskStatus.coordinatorTaskOpen,
              revision: 1,
              projects: const [],
              createdAt: now.toIso8601String(),
              updatedAt: now.toIso8601String(),
            ),
            agent: CoordinatorAgentState.coordinatorAgentRunning,
          ),
          watch: () async => throw BridgeFailure(501, 'not yet'),
          answer: (_, _) async {},
          setPaused: (_) async {},
          drop: (_) async {},
        ),
        now: () => now,
      );

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Studio(
            services: fakeServices(
              store: fixture.store,
              inbox: inbox,
              pulls: pulls,
              factory: factory,
              threadStore: (_) => store,
              marshalFor: (_) => model,
            ),
            initialPlace: const Place.marshal(host: 'local'),
          ),
        ),
      );

      // The supervisor's snapshot, the fresh factory read and the card
      // resolution each answer asynchronously.
      for (var i = 0; i < 8; i++) {
        await tester.pump();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 30)),
        );
      }
      await tester.pump();

      // The submit card is drawn above its own transcript row.
      expect(find.byType(ConversationCard), findsOneWidget);
      expect(find.text('Submission sub-1'), findsOneWidget);

      // Discuss attaches the card's validated identity as a removable
      // reference to the coordinator's draft and sends nothing.
      final submitCard = find.ancestor(
        of: find.text('Submission sub-1'),
        matching: find.byType(ConversationCard),
      );
      await tester.tap(
        find.descendant(of: submitCard, matching: find.text('Discuss')),
      );
      await tester.pump();

      final reference = model.references.single;
      expect(reference.kind, MarshalReferenceKind.submission);
      expect(reference.host, 'local');
      expect(reference.projectId, 'p-a');
      expect(reference.resourceId, 'sub-1');
    },
  );
}
