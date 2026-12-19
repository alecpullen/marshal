import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_reference.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

/// One coordinated task, as each fixture names it.
CoordinatorTask task(String id, {String status = 'open', String title = ''}) =>
    CoordinatorTask(
      id: id,
      sessionID: 's-$id',
      title: title.isEmpty ? null : title,
      status: CoordinatorTaskStatus.fromWire(status),
      revision: 1,
      projects: const [],
      createdAt: '2026-11-21T10:00:00Z',
      updatedAt: '2026-11-21T10:00:00Z',
    );

/// One attention read, with one entry whose text names where it came from, so
/// a test can say whose answer is on screen.
CoordinatorAttention attention(String taskId, String from) =>
    CoordinatorAttention(
      taskID: taskId,
      entries: [
        CoordinatorAttentionEntry(
          source: const CoordinatorThreadRef(
            projectID: '/home/u/alpha',
            kind: 'agent',
            id: 'a-1',
          ),
          kind: CoordinatorAttentionKind.coordinatorAttentionAsk,
          text: 'answer from $from',
          ageSeconds: 5,
          destination: '/thread/a-1',
        ),
      ],
      sources: const [],
      allClear: false,
      partial: false,
      observedAt: '2026-11-21T10:00:00Z',
    );

/// One assignment in a handoff read, with the state a test names by wire.
CoordinatorAssignment assignment(String id, {String state = 'running'}) =>
    CoordinatorAssignment(
      id: id,
      taskID: 'a',
      projectID: '/home/u/alpha',
      projectName: 'alpha',
      relationship: CoordinatorAssignmentRelationship.fromWire('worker'),
      state: CoordinatorAssignmentState.fromWire(state),
      resultRevision: 0,
      createdAt: '2026-11-21T10:00:00Z',
      updatedAt: '2026-11-21T10:00:00Z',
    );

/// One handoff read: the assignments it carries, and an optional delivery.
CoordinatorAssignmentList handoff(
  List<CoordinatorAssignment> assignments, {
  String taskId = 'a',
  CoordinatorDelivery? delivery,
}) => CoordinatorAssignmentList(
  taskID: taskId,
  assignments: assignments,
  delivery: delivery,
);

CoordinatorDelivery delivery(String text) => CoordinatorDelivery(
  taskID: 'a',
  eventID: 'e-1',
  text: text,
  at: '2026-11-21T10:00:00Z',
);

/// Routes that record what they were asked and stay silent until a test
/// answers them, so a test controls which answer lands when — the shape of a
/// busy host, where answers come home after the person has moved on.
class _Routes {
  final attentionCalls = <String>[];
  final attentionJobs = <Completer<CoordinatorAttention>>[];
  final assignmentCalls = <String>[];
  final assignmentJobs = <Completer<CoordinatorAssignmentList>>[];
  final creates = <CoordinatorCreateRequest>[];
  final createJobs = <Completer<CoordinatorCreateResult>>[];
  final retryCalls = <List<String>>[];
  final retryJobs = <Completer<CoordinatorAssignmentList>>[];
  final stopCalls = <String>[];
  final stopJobs = <Completer<CoordinatorStopResult>>[];
  final saved = <String, String?>{};

  MarshalModel model({
    List<CoordinatorTask> tasks = const [],
    bool assignments = false,
    bool retry = false,
    bool stop = false,
    List<MarshalTarget>? targets,
  }) => MarshalModel(
    host: 'local',
    targets: targets == null ? null : () async => targets,
    tasks: () async => CoordinatorTaskList(tasks: tasks),
    attention: (taskId) {
      attentionCalls.add(taskId);
      final job = Completer<CoordinatorAttention>();
      attentionJobs.add(job);
      return job.future;
    },
    create: (request) {
      creates.add(request);
      final job = Completer<CoordinatorCreateResult>();
      createJobs.add(job);
      return job.future;
    },
    assignments: assignments || retry
        ? (taskId) {
            assignmentCalls.add(taskId);
            final job = Completer<CoordinatorAssignmentList>();
            assignmentJobs.add(job);
            return job.future;
          }
        : null,
    retryAssignment: retry
        ? (taskId, assignmentId) {
            retryCalls.add([taskId, assignmentId]);
            final job = Completer<CoordinatorAssignmentList>();
            retryJobs.add(job);
            return job.future;
          }
        : null,
    stopTask: stop
        ? (taskId) {
            stopCalls.add(taskId);
            final job = Completer<CoordinatorStopResult>();
            stopJobs.add(job);
            return job.future;
          }
        : null,
    read: (key) => saved[key],
    save: (key, value) => saved[key] = value,
    now: () => DateTime(2026, 11, 21, 10),
  );
}

void main() {
  test('a late attention answer never lands under another task', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a'), task('b')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    expect(routes.attentionCalls, ['a']);
    final switching = model.selectTask('b');
    expect(routes.attentionCalls, ['a', 'b']);
    routes.attentionJobs[1].complete(attention('b', 'b'));
    await switching;
    expect(model.task!.id, 'b');
    expect(model.read!.entries.single.text, 'answer from b');
    // Task a's read was still in flight; its answer came home late, after the
    // person had already moved to b.
    routes.attentionJobs[0].complete(attention('a', 'a'));
    await pumpEventQueue();
    expect(model.read!.entries.single.text, 'answer from b');
    expect(model.reading, isFalse);
    await opening;
  });

  test('a late handoff answer never lands under another task', () async {
    final routes = _Routes();
    final model = routes.model(
      tasks: [task('a'), task('b')],
      assignments: true,
    );
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].complete(attention('a', 'a'));
    await pumpEventQueue();
    expect(routes.assignmentCalls, ['a']);
    final switching = model.selectTask('b');
    routes.attentionJobs[1].complete(attention('b', 'b'));
    await pumpEventQueue();
    expect(routes.assignmentCalls, ['a', 'b']);
    routes.assignmentJobs[1].complete(handoff([assignment('b-1')]));
    await switching;
    expect(model.assignments.single.id, 'b-1');
    // Task a's handoff read was still in flight; it answers too late.
    routes.assignmentJobs[0].complete(handoff([assignment('a-1')]));
    await pumpEventQueue();
    expect(model.assignments.single.id, 'b-1');
    expect(model.readingAssignments, isFalse);
    await opening;
  });

  test('a scoped retry answers over a read still in flight', () async {
    final routes = _Routes();
    final model = routes.model(
      tasks: [task('a')],
      assignments: true,
      retry: true,
    );
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].complete(attention('a', 'a'));
    await pumpEventQueue();
    routes.assignmentJobs[0].complete(
      handoff([assignment('x', state: 'failed')]),
    );
    await opening;
    expect(model.assignments.single.state, MarshalAssignmentState.failed);
    // A re-read starts; before it answers, the failed row is retried.
    final reread = model.refreshAssignments();
    expect(routes.assignmentCalls.length, 2);
    final retried = model.retryAssignment('x');
    expect(routes.retryCalls.single, ['a', 'x']);
    routes.retryJobs.single.complete(
      handoff([assignment('x', state: 'running')]),
    );
    await retried;
    expect(model.assignments.single.state, MarshalAssignmentState.running);
    expect(model.retrying, isNull);
    // The read asked before the retry finally answers, too late: what the
    // retry settled is what stays on screen.
    routes.assignmentJobs[1].complete(
      handoff([assignment('x', state: 'failed')]),
    );
    await pumpEventQueue();
    expect(model.assignments.single.state, MarshalAssignmentState.running);
    await reread;
    expect(model.readingAssignments, isFalse);
  });

  test(
    'a stop settles the handoff, and a stale read cannot overwrite it',
    () async {
      final routes = _Routes();
      final model = routes.model(
        tasks: [task('a')],
        assignments: true,
        stop: true,
      );
      final opening = model.open(taskId: 'a');
      await pumpEventQueue();
      routes.attentionJobs[0].complete(attention('a', 'a'));
      await pumpEventQueue();
      routes.assignmentJobs[0].complete(
        handoff([assignment('x', state: 'running')]),
      );
      await opening;
      final reread = model.refreshAssignments();
      final stopping = model.stopTask();
      expect(routes.stopCalls.single, 'a');
      routes.stopJobs.single.complete(
        CoordinatorStopResult(
          task: task('a', status: 'stopped'),
          assignments: [assignment('x', state: 'stopped')],
          delivery: delivery('delivered the result'),
        ),
      );
      await stopping;
      expect(model.task!.state, MarshalTaskState.stopped);
      expect(model.stopFailure, isNull);
      expect(model.assignments.single.state, MarshalAssignmentState.stopped);
      expect(model.resultText, 'delivered the result');
      // The read asked before the stop finally answers, too late.
      routes.assignmentJobs[1].complete(
        handoff([assignment('x', state: 'running')]),
      );
      await pumpEventQueue();
      expect(model.assignments.single.state, MarshalAssignmentState.stopped);
      expect(model.task!.state, MarshalTaskState.stopped);
      await reread;
      expect(model.readingAssignments, isFalse);
    },
  );

  test('a failed read is behind, not on, a draft', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].completeError(BridgeFailure(503, 'down'));
    await opening;
    expect(model.status, MarshalStatus.unavailable);
    expect(model.task!.id, 'a');
    // The draft is a fresh destination: the failed read belongs to the task
    // that was left, and the composer must be reachable here rather than the
    // page being replaced by the old task's failure.
    await model.open(draft: 'd-1');
    expect(model.draftId, 'd-1');
    expect(model.task, isNull);
    expect(model.status, MarshalStatus.ready);
    expect(model.failure, isNull);
    expect(model.read, isNull);
  });

  test(
    'an attention answer still in flight cannot land after a draft opened',
    () async {
      final routes = _Routes();
      final model = routes.model(tasks: [task('a')]);
      final opening = model.open(taskId: 'a');
      await pumpEventQueue();
      await model.open(draft: 'd-1');
      routes.attentionJobs[0].complete(attention('a', 'a'));
      await pumpEventQueue();
      expect(model.read, isNull);
      expect(model.limited, isFalse);
      await opening;
    },
  );

  test('the read that failed for one task does not frame the next', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a'), task('b')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].completeError(BridgeFailure(503, 'down'));
    await opening;
    expect(model.status, MarshalStatus.unavailable);
    final switching = model.selectTask('b');
    // While b's read is in flight, a's failure is not b's page.
    expect(model.task!.id, 'b');
    expect(model.failure, isNull);
    expect(model.status, MarshalStatus.ready);
    routes.attentionJobs[1].complete(attention('b', 'b'));
    await switching;
    expect(model.read!.entries.single.text, 'answer from b');
    expect(model.status, MarshalStatus.ready);
    await opening;
  });

  test('the first send creates once and opens the task it made', () async {
    final routes = _Routes();
    final model = routes.model();
    final first = model.start('d-1', 'Design the flange');
    expect(routes.creates.single.requestID, 'd-1');
    expect(routes.creates.single.title, 'Design the flange');
    // A second press while the first send is in flight asks for nothing.
    expect(await model.start('d-1', 'Design the flange'), isNull);
    expect(routes.creates, hasLength(1));
    routes.createJobs.single.complete(
      CoordinatorCreateResult(
        task: task('t-1', title: 'Design the flange'),
        created: true,
      ),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    final made = await first;
    expect(made!.id, 't-1');
    expect(model.task!.id, 't-1');
    expect(model.draftId, isNull);
    expect(model.tasks.single.id, 't-1');
    expect(model.starting, isFalse);
    expect(routes.saved['marshal.task.local'], 't-1');
  });

  test('a replayed create still opens the one task it made', () async {
    final routes = _Routes();
    final model = routes.model();
    final first = model.start('d-1', 'Design the flange');
    routes.createJobs.single.complete(
      CoordinatorCreateResult(task: task('t-1'), created: false),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    expect((await first)!.id, 't-1');
    expect(model.task!.id, 't-1');
    expect(routes.creates, hasLength(1));
  });

  test('a failed create keeps the draft and the request id it sent', () async {
    final routes = _Routes();
    final model = routes.model();
    await model.open(draft: 'd-1');
    final first = model.start('d-1', 'Design the flange');
    routes.createJobs[0].completeError(BridgeFailure(500, 'boom'));
    expect(await first, isNull);
    expect(model.draftId, 'd-1');
    expect(model.failure, 'boom');
    expect(model.task, isNull);
    expect(model.starting, isFalse);
    // The retry of the same draft sends the id the first send carried, so the
    // bridge resolves the original request instead of minting a second task.
    final again = model.start('d-1', 'Design the flange');
    expect(routes.creates[1].requestID, 'd-1');
    routes.createJobs[1].complete(
      CoordinatorCreateResult(task: task('t-1'), created: false),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    expect((await again)!.id, 't-1');
    expect(model.draftId, isNull);
  });

  test('a first send that outlives its destination starts nothing', () async {
    final routes = _Routes();
    final model = routes.model();
    final first = model.start('d-1', 'Design the flange');
    model.dispose();
    routes.createJobs.single.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    expect(await first, isNull);
    // A model that is gone reads nothing: no attention read is fired for a
    // screen that will never draw it.
    expect(routes.attentionCalls, isEmpty);
  });

  test('a refused token is unauthorized, not an error to retry', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].completeError(BridgeFailure(401, 'no'));
    await opening;
    expect(model.status, MarshalStatus.unauthorized);
    expect(model.cachedOnly, isFalse);
  });

  test('a plain refusal is an error, with the bridge\'s words', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs[0].completeError(BridgeFailure(404, 'gone'));
    await opening;
    expect(model.status, MarshalStatus.error);
    expect(model.failure, 'gone');
  });

  test('a scoped retry keeps the task the source view read', () async {
    final viewJob = Completer<CoordinatorSourceView>();
    final retryJob = Completer<CoordinatorAssignmentList>();
    final model = SourceHandoffModel(
      host: 'local',
      projectId: '/home/u/alpha',
      threadId: 'a-1',
      read: (projectId, threadId) => viewJob.future,
      retry: (taskId, assignmentId) => retryJob.future,
      now: () => DateTime(2026, 11, 21, 10),
    );
    final starting = model.start();
    viewJob.complete(
      CoordinatorSourceView(
        task: task('t-1', title: 'Design the flange'),
        assignments: [assignment('x', state: 'failed')],
      ),
    );
    await starting;
    expect(model.failure, isNull);
    expect(model.handoff!.taskTitle, 'Design the flange');
    expect(model.handoff!.rows.single.state, HandoffAssignmentState.failed);
    final retried = model.retryAssignment('x');
    retryJob.complete(
      handoff([assignment('x', state: 'running')], taskId: 't-1'),
    );
    await retried;
    // The retry never moves the task, so the band keeps the name the source
    // view read rather than falling back to a task the retry answer invented.
    expect(model.handoff!.taskId, 't-1');
    expect(model.handoff!.taskTitle, 'Design the flange');
    expect(model.handoff!.rows.single.state, HandoffAssignmentState.running);
    model.dispose();
  });

  test('a refresh asked before a retry cannot bury the retry', () async {
    final viewJobs = <Completer<CoordinatorSourceView>>[];
    final retryJob = Completer<CoordinatorAssignmentList>();
    final model = SourceHandoffModel(
      host: 'local',
      projectId: '/home/u/alpha',
      threadId: 'a-1',
      read: (projectId, threadId) {
        final job = Completer<CoordinatorSourceView>();
        viewJobs.add(job);
        return job.future;
      },
      retry: (taskId, assignmentId) => retryJob.future,
      now: () => DateTime(2026, 11, 21, 10),
    );
    final starting = model.start();
    viewJobs[0].complete(
      CoordinatorSourceView(
        task: task('t-1', title: 'Design the flange'),
        assignments: [assignment('x', state: 'failed')],
      ),
    );
    await starting;
    // A reconnect refreshes; before it answers, the failed row is retried.
    final resumed = model.refresh();
    final retried = model.retryAssignment('x');
    retryJob.complete(
      handoff([assignment('x', state: 'running')], taskId: 't-1'),
    );
    await retried;
    expect(model.handoff!.rows.single.state, HandoffAssignmentState.running);
    // The refresh asked before the retry finally answers, too late.
    viewJobs[1].complete(
      CoordinatorSourceView(
        task: task('t-1', title: 'Design the flange'),
        assignments: [assignment('x', state: 'failed')],
      ),
    );
    await pumpEventQueue();
    expect(model.handoff!.rows.single.state, HandoffAssignmentState.running);
    expect(model.failure, isNull);
    await resumed;
    model.dispose();
  });

  test(
    'the scope a person picks is the scope the first send carries',
    () async {
      final routes = _Routes();
      final model = routes.model(
        targets: [
          const MarshalTarget(
            host: 'box',
            projectId: 'p-box',
            projectName: 'alpha',
          ),
          const MarshalTarget(
            host: '',
            projectId: 'p-local',
            projectName: 'beta',
          ),
        ],
      );
      await model.open(draft: 'd-1');
      await model.readTargets();
      expect(model.offersTargets, isTrue);
      expect(model.availableTargets, hasLength(2));
      expect(model.targetsFailure, isNull);
      // Nothing is chosen until a person chooses it.
      expect(model.chosenTargets, isEmpty);
      expect(model.scopeSpansHosts, isFalse);

      model.toggleTarget(model.availableTargets[0]);
      model.toggleTarget(model.availableTargets[1]);
      expect(model.chosenTargets, hasLength(2));
      expect(model.scopeSpansHosts, isTrue);

      final first = model.start('d-1', 'Coordinate the flange fix');
      final request = routes.creates.single;
      expect(request.scope, hasLength(2));
      expect(request.scope!.first.host, 'box');
      expect(request.scope!.first.projectID, 'p-box');
      // A project on the serving daemon names no host: empty is that daemon.
      expect(request.scope!.last.host, isNull);
      expect(request.scope!.last.projectID, 'p-local');
      routes.createJobs.single.complete(
        CoordinatorCreateResult(task: task('t-1'), created: true),
      );
      await pumpEventQueue();
      routes.attentionJobs.single.complete(attention('t-1', 't-1'));
      await first;
      expect(model.task!.id, 't-1');
      // The task carries the picked scope now: the next draft starts
      // host-local rather than inheriting a decision the task holds.
      expect(model.chosenTargets, isEmpty);
    },
  );

  test('New keeps the entry’s pick and drops a draft’s', () async {
    final routes = _Routes();
    final model = routes.model(
      targets: const [
        MarshalTarget(host: 'box', projectId: 'p-beta', projectName: 'beta'),
      ],
    );
    await model.readTargets();
    // The entry is the draft New opens: the pick made there is the scope
    // the new draft's first send carries.
    model.toggleTarget(model.availableTargets.single);
    final fromEntry = model.newDraft();
    expect(model.chosenTargets.single.projectId, 'p-beta');
    expect(
      MarshalModel.viewKeyForDraft(fromEntry),
      isNot(MarshalModel.viewKeyForDraft('')),
    );

    // A draft's pick was not sent: leaving it for a new conversation drops
    // the scope that belonged to it, so the next draft starts host-local.
    await model.open(draft: fromEntry);
    expect(model.chosenTargets, hasLength(1));
    final fromDraft = model.newDraft();
    expect(fromDraft, isNot(fromEntry));
    expect(model.chosenTargets, isEmpty);
    expect(model.scopeSpansHosts, isFalse);
    expect(routes.creates, isEmpty, reason: 'minting dispatches nothing');
    model.dispose();
  });

  test('a failed first send keeps the picked scope to retry with', () async {
    final routes = _Routes();
    final model = routes.model(
      targets: const [
        MarshalTarget(host: 'box', projectId: 'p-beta', projectName: 'beta'),
      ],
    );
    await model.open(draft: 'd-1');
    await model.readTargets();
    model.toggleTarget(model.availableTargets.single);

    final failed = model.start('d-1', 'Coordinate the flange fix');
    routes.createJobs.single.completeError(StateError('offline'));
    await failed;
    expect(model.task, isNull);
    // The draft and its picked scope are still the person's: the retry under
    // the same request id carries the same scope.
    expect(model.chosenTargets.single.projectId, 'p-beta');

    final retry = model.start('d-1', 'Coordinate the flange fix');
    expect(routes.creates, hasLength(2));
    expect(routes.creates.last.requestID, 'd-1');
    expect(routes.creates.last.scope!.single.projectID, 'p-beta');
    routes.createJobs.last.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    await pumpEventQueue();
    routes.attentionJobs.last.complete(attention('t-1', 't-1'));
    await retry;
    expect(model.task!.id, 't-1');
    expect(model.chosenTargets, isEmpty);
    model.dispose();
  });

  test('a host-local first send carries no scope at all', () async {
    final routes = _Routes();
    final model = routes.model(targets: const []);
    await model.open(draft: 'd-1');
    final first = model.start('d-1', 'Just this host');
    expect(routes.creates.single.scope, isNull);
    routes.createJobs.single.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    await first;
  });

  test('a catalogue that cannot be read leaves the task host-local', () async {
    final model = MarshalModel(
      host: 'local',
      tasks: () async => const CoordinatorTaskList(tasks: []),
      attention: (taskId) async => attention(taskId, taskId),
      create: (request) async =>
          CoordinatorCreateResult(task: task('t-1'), created: true),
      targets: () async => throw BridgeFailure(503, 'down'),
      now: () => DateTime(2026, 11, 21, 10),
    );
    await model.open(draft: 'd-1');
    await model.readTargets();
    expect(model.availableTargets, isEmpty);
    expect(model.targetsFailure, 'down');
    await model.start('d-1', 'Still works');
    expect(model.task!.id, 't-1');
    model.dispose();
  });

  test('an assignment names its owner and how current its evidence is', () {
    final remote = MarshalModel.assignmentOf(
      CoordinatorAssignment(
        id: 'x',
        taskID: 'a',
        host: 'box',
        projectID: 'p-box',
        projectName: 'alpha',
        relationship: CoordinatorAssignmentRelationship.fromWire('worker'),
        state: CoordinatorAssignmentState.fromWire('running'),
        resultRevision: 0,
        createdAt: '2026-11-21T10:00:00Z',
        updatedAt: '2026-11-21T09:55:00Z',
      ),
    );
    expect(remote.host, 'box');
    expect(remote.remote, isTrue);
    // Nothing has been observed of this row, so what a screen shows is the last
    // evidence rather than a current verdict.
    expect(remote.recovery, MarshalRecovery.lastEvidence);
    expect(remote.recoveryWords, 'Last evidence only');

    final observed = MarshalModel.assignmentOf(
      CoordinatorAssignment(
        id: 'y',
        taskID: 'a',
        projectID: 'p-local',
        relationship: CoordinatorAssignmentRelationship.fromWire('worker'),
        state: CoordinatorAssignmentState.fromWire('running'),
        resultRevision: 3,
        createdAt: '2026-11-21T10:00:00Z',
        updatedAt: '2026-11-21T10:00:00Z',
      ),
    );
    expect(observed.host, '');
    expect(observed.remote, isFalse);
    expect(observed.recovery, MarshalRecovery.current);
    expect(observed.recoveryWords, isNull);
  });

  test('a decision entry served with a Floor link opens the Floor', () async {
    // The link the bridge writes is the one the shared fixture pins
    // (web/bridge/testdata/floor_links.json). The projection must open the
    // Floor's item rather than drop the link: a decision is answered on the
    // Floor, so an ask with nothing to tap cannot be answered at all
    // (factory-manager D1/D10).
    final doc = jsonDecode(
      File('../web/bridge/testdata/floor_links.json').readAsStringSync(),
    ) as Map<String, dynamic>;
    final local = (doc['links'] as List<dynamic>)
        .cast<Map<String, dynamic>>()
        .firstWhere((entry) => (entry['host'] as String).isEmpty);
    final link = local['link'] as String;
    final id = local['id'] as String;

    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs.single.complete(
      CoordinatorAttention(
        taskID: 'a',
        entries: [
          CoordinatorAttentionEntry(
            source: CoordinatorThreadRef(
              projectID: '/home/u/alpha',
              kind: 'item',
              id: id,
            ),
            kind: CoordinatorAttentionKind.coordinatorAttentionDecision,
            text: 'Work item thread stopped on a question',
            ageSeconds: 60,
            destination: link,
          ),
        ],
        sources: const [],
        allClear: false,
        partial: false,
        observedAt: '2026-11-21T10:00:00Z',
      ),
    );
    await opening;

    final entry = model.read!.entries.single;
    // It is an ask — the same card, the same link — named for the factory,
    // because it is answered on the Floor rather than in a thread (D1).
    expect(entry.kind, MarshalEntryKind.decision);
    expect(entry.kindLabel, factoryDecisionLabel);
    expect(entry.kindLabel, 'Factory decision');
    expect(entry.source.kind, 'item');
    expect(entry.source.id, id);
    final place = entry.place;
    expect(place, isNotNull, reason: 'the decision lost its link');
    expect(place!.kind, PlaceKind.floor);
    expect(place.floorItem?.id, id);
    expect(place.floorItem?.host, floorLocalHost);
  });

  test('decision entries keep the served order', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    // Oldest first, as the bridge serves them: the decision waited longest.
    routes.attentionJobs.single.complete(
      CoordinatorAttention(
        taskID: 'a',
        entries: [
          for (final (kind, text) in [
            (CoordinatorAttentionKind.coordinatorAttentionDecision, 'factory'),
            (CoordinatorAttentionKind.coordinatorAttentionAsk, 'agent'),
            (CoordinatorAttentionKind.coordinatorAttentionDecision, 'later'),
          ])
            CoordinatorAttentionEntry(
              source: const CoordinatorThreadRef(
                projectID: '/home/u/alpha',
                kind: 'item',
                id: 'item-8',
              ),
              kind: kind,
              text: text,
              ageSeconds: 60,
            ),
        ],
        sources: const [],
        allClear: false,
        partial: false,
        observedAt: '2026-11-21T10:00:00Z',
      ),
    );
    await opening;

    expect(
      [for (final entry in model.read!.entries) entry.text],
      ['factory', 'agent', 'later'],
    );
  });

  test('a remote target is a decision its owner keeps', () async {
    final routes = _Routes();
    final model = routes.model(tasks: [task('a')]);
    final opening = model.open(taskId: 'a');
    await pumpEventQueue();
    routes.attentionJobs.single.complete(
      CoordinatorAttention(
        taskID: 'a',
        entries: const [],
        sources: const [
          CoordinatorSource(
            projectID: 'p-box',
            host: 'box',
            state: CoordinatorSourceState.coordinatorSourceRemote,
            reason: 'decisions for this project stay on that host',
            observedAt: 1700000000000,
          ),
        ],
        allClear: false,
        partial: true,
        observedAt: '2026-11-21T10:00:00Z',
      ),
    );
    await opening;
    final source = model.read!.sources.single;
    expect(source.freshness, MarshalFreshness.remote);
    expect(source.host, 'box');
    expect(source.projectId, 'p-box');
    expect(source.fresh, isFalse);
    expect(source.words, 'Decisions stay on that host');
    // A remote source never reads as an all-clear.
    expect(model.cleared, isFalse);
    expect(model.read!.limits, hasLength(1));
  });

  test('a second device reopens the same task and the same result', () async {
    // The first device starts a task and reads what it dispatched.
    final routes = _Routes();
    final first = routes.model(tasks: [], assignments: true);
    await first.open(draft: 'd-1');
    final started = first.start('d-1', 'Coordinate the flange fix');
    routes.createJobs.single.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    await pumpEventQueue();
    routes.assignmentJobs.single.complete(_remoteHandoff());
    await started;
    expect(first.assignments.single.host, 'box');
    first.dispose();

    // The second device holds nothing locally: it opens the durable link and
    // reads the same task, rows and result from the host.
    final second = MarshalModel(
      host: 'local',
      tasks: () async => CoordinatorTaskList(
        tasks: [task('t-1', title: 'Coordinate the flange fix')],
      ),
      attention: (taskId) async => attention(taskId, taskId),
      create: (request) async =>
          CoordinatorCreateResult(task: task('t-1'), created: true),
      assignments: (taskId) async => _remoteHandoff(),
      now: () => DateTime(2026, 11, 21, 10),
    );
    await second.open(taskId: 't-1');
    expect(second.task!.id, 't-1');
    expect(second.assignments.single.id, 'x');
    expect(second.assignments.single.host, 'box');
    expect(second.resultText, 'Marshal: 1 assignment. alpha: running.');
    // The row the second device reads names the host that owns the work, which
    // is the same durable link the first device built.
    expect(second.assignments.single.remote, isTrue);
    second.dispose();
  });

  test('a missing remembered task is cleared, and the entry stands', () async {
    final saved = <String, String?>{'marshal.task.local': 'gone'};
    final model = MarshalModel(
      host: 'local',
      tasks: () async => CoordinatorTaskList(tasks: [task('a')]),
      attention: (taskId) async => attention(taskId, taskId),
      create: (request) async => throw StateError('this test creates nothing'),
      read: (key) => saved[key],
      save: (key, value) => saved[key] = value,
      now: () => DateTime(2026, 11, 21, 10),
    );
    await model.load();
    // Nothing is open for a task this host no longer holds, and the memory
    // names nothing rather than a link that could not open.
    expect(model.task, isNull);
    expect(model.draftId, isNull);
    expect(saved['marshal.task.local'], '');
    expect(model.status, MarshalStatus.ready);
    expect(model.tasks.single.id, 'a');
    model.dispose();
  });

  test(
    'two hosts remember their own task, and a direct route selects one',
    () async {
      final saved = <String, String?>{};
      MarshalModel hostModel(String host, List<CoordinatorTask> tasks) =>
          MarshalModel(
            host: host,
            tasks: () async => CoordinatorTaskList(tasks: tasks, host: host),
            attention: (taskId) async => attention(taskId, taskId),
            create: (request) async =>
                throw StateError('this test creates nothing'),
            read: (key) => saved[key],
            save: (key, value) => saved[key] = value,
            now: () => DateTime(2026, 11, 21, 10),
          );

      final local = hostModel('local', [task('a')]);
      await local.open(taskId: 'a');
      final box = hostModel('box', [task('b')]);
      await box.open(taskId: 'b');
      expect(saved['marshal.task.local'], 'a');
      expect(saved[MarshalModel.taskKey('box')], 'b');
      local.dispose();
      box.dispose();

      // Each host restores its own last task; the same id elsewhere is a
      // different task.
      final resumedLocal = hostModel('local', [task('a')]);
      await resumedLocal.load();
      expect(resumedLocal.task!.id, 'a');
      final resumedBox = hostModel('box', [task('b')]);
      await resumedBox.load();
      expect(resumedBox.task!.id, 'b');
      resumedLocal.dispose();
      resumedBox.dispose();

      // A history row resumes its own task through the same memory.
      final history = hostModel('local', [task('a'), task('b')]);
      await history.load();
      expect(history.task!.id, 'a');
      await history.selectTask('b');
      expect(history.task!.id, 'b');
      expect(saved['marshal.task.local'], 'b');
      history.dispose();

      // A direct task route selects what it names, even when another task is
      // remembered, and the history selection is remembered in turn.
      final direct = hostModel('local', [task('a'), task('b')]);
      await direct.open(taskId: 'a');
      expect(direct.task!.id, 'a');
      expect(saved['marshal.task.local'], 'a');
      direct.dispose();
    },
  );

  test(
    'picked targets stay by owner and project, and nothing dispatches',
    () async {
      final routes = _Routes();
      final model = routes.model(
        targets: const [
          MarshalTarget(host: 'box', projectId: 'p-1', projectName: 'same'),
          MarshalTarget(host: 'local', projectId: 'p-1', projectName: 'same'),
          MarshalTarget(host: 'box', projectId: 'p-2', projectName: 'other'),
        ],
      );
      await model.open(draft: 'd-1');
      await model.readTargets();
      expect(model.availableTargets, hasLength(3));

      // The same project id on two hosts is two targets, not one.
      model.toggleTarget(model.availableTargets[0]);
      model.toggleTarget(model.availableTargets[1]);
      expect(model.chosenTargets, hasLength(2));
      expect(
        model.chosenTargets.first.key,
        isNot(model.chosenTargets.last.key),
      );
      expect(model.scopeSpansHosts, isTrue);
      expect(routes.creates, isEmpty, reason: 'picking dispatches nothing');

      // Retaining a recorded scope keeps each owner and project once, and
      // changing scope dispatches nothing: it only prepares the next draft.
      model.retainTargets([
        model.availableTargets[0],
        model.availableTargets[0],
        model.availableTargets[2],
      ]);
      expect(model.chosenTargets, hasLength(2));
      expect(model.chosenTargets.map((t) => t.key).toSet(), {
        model.availableTargets[0].key,
        model.availableTargets[2].key,
      });
      expect(
        routes.creates,
        isEmpty,
        reason: 'changing scope dispatches nothing',
      );

      // A first send carries the retained targets by owner and project.
      final first = model.start('d-1', 'Coordinate the flange fix');
      expect(routes.creates.single.scope, hasLength(2));
      expect(routes.creates.single.scope!.first.host, 'box');
      expect(routes.creates.single.scope!.last.projectID, 'p-2');
      routes.createJobs.single.complete(
        CoordinatorCreateResult(task: task('t-1'), created: true),
      );
      await pumpEventQueue();
      routes.attentionJobs.single.complete(attention('t-1', 't-1'));
      await first;
      model.dispose();
    },
  );

  // ── References (supervisor design D3) ─────────────────────────────────
  //
  // The chips are typed references kept by serving host and draft or task:
  // attaching sends nothing, a failed first send keeps the draft and its
  // chips, the retry sends the identical block once, a removed chip is not
  // sent, a revoked target is dropped at send, two drafts keep their own
  // chips, and a receipt for an older draft clears only that draft's chips.

  test(
    'attaching keeps duplicate titles by identity and mutates no draft',
    () async {
      final routes = _Routes();
      final model = routes.model();
      await model.open(draft: 'd-1');
      model.prefillComposer(text: 'Coordinate the flange fix', draft: 'd-1');

      final first = MarshalReference(
        kind: MarshalReferenceKind.item,
        host: 'local',
        projectId: 'p-alpha',
        resourceId: 'wo-1',
        name: 'Restack the capture branch',
      );
      final second = MarshalReference(
        kind: MarshalReferenceKind.item,
        host: 'local',
        projectId: 'p-alpha',
        resourceId: 'wo-2',
        name: 'Restack the capture branch',
      );
      expect(model.attachReference(first), isTrue);
      expect(model.attachReference(second), isTrue);
      // The typed identity deduplicates: the same reference is one chip, and a
      // duplicate title with another id is a second one.
      expect(model.attachReference(first), isTrue);
      expect(model.references, hasLength(2));
      expect(
        model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
        'Coordinate the flange fix',
        reason: 'attaching never mutates the draft text',
      );
      expect(routes.creates, isEmpty, reason: 'attaching dispatches nothing');
      expect(model.referencePreview, contains('id=wo-1'));
      expect(model.referencePreview, contains('id=wo-2'));
      expect('id=wo-1'.allMatches(model.referencePreview).length, 1);
      model.dispose();
    },
  );

  test('a failed first send keeps the draft and its chips, and the retry is identical', () async {
    final routes = _Routes();
    final model = routes.model();
    await model.open(draft: 'd-1');
    final reference = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: 'local',
      projectId: 'p-alpha',
      resourceId: 'wo-1',
      name: 'Restack the capture branch',
    );
    expect(model.attachReference(reference), isTrue);
    final preview = model.referencePreview;

    final first = model.start('d-1', 'Coordinate the flange fix');
    final title = routes.creates.single.title!;
    expect(title, startsWith('Coordinate the flange fix'));
    expect(title, contains(preview));
    expect(title.length, lessThanOrEqualTo(MarshalModel.titleLimit));
    routes.createJobs.single.completeError(StateError('offline'));
    expect(await first, isNull);
    expect(model.draftId, 'd-1');
    expect(model.references, hasLength(1), reason: 'the chips stay to retry');

    // Editing the draft text does not lose the reference, and the retry
    // sends the identical block for the same reference.
    model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft =
        'Coordinate the flange fix now';
    final retry = model.start('d-1', 'Coordinate the flange fix');
    expect(routes.creates, hasLength(2));
    expect(routes.creates.last.requestID, 'd-1');
    expect(routes.creates.last.title, title);
    expect('id=wo-1'.allMatches(routes.creates.last.title!).length, 1);
    routes.createJobs.last.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    await retry;
    expect(model.task!.id, 't-1');
    // Acknowledged: the draft's chips are cleared only now.
    expect(model.references, isEmpty);
    model.dispose();
  });

  test('a removed chip and a revoked target are not sent', () async {
    final routes = _Routes();
    final model = routes.model(
      targets: const [
        MarshalTarget(host: 'box', projectId: 'p-beta', projectName: 'beta'),
      ],
    );
    await model.open(draft: 'd-1');
    await model.readTargets();
    final local = MarshalReference(
      kind: MarshalReferenceKind.host,
      host: 'local',
      resourceId: 'local',
    );
    final remote = MarshalReference(
      kind: MarshalReferenceKind.item,
      host: 'box',
      projectId: 'p-beta',
      resourceId: 'wo-9',
      name: 'Remote work',
    );
    // Host-local scope: the remote reference is refused and nothing mutates.
    expect(model.attachReference(remote), isFalse);
    expect(model.references, isEmpty);
    expect(model.attachReference(local), isTrue);

    // The person picks the remote project, so both are allowed now.
    model.toggleTarget(model.availableTargets.single);
    expect(model.attachReference(remote), isTrue);
    expect(model.references, hasLength(2));

    // Removing one chip leaves it out of the preview and the send.
    model.removeReference(remote);
    expect(model.references, hasLength(1));
    expect(model.referencePreview, isNot(contains('wo-9')));

    // Re-attach it, then revoke the target: the scope is checked again at
    // send and the revoked reference is not carried.
    expect(model.attachReference(remote), isTrue);
    model.toggleTarget(model.availableTargets.single);
    expect(model.chosenTargets, isEmpty);
    final first = model.start('d-1', 'Coordinate the flange fix');
    final title = routes.creates.single.title!;
    expect(title, contains('id=local'));
    expect(title, isNot(contains('wo-9')));
    expect('id=local'.allMatches(title).length, 1);
    routes.createJobs.single.complete(
      CoordinatorCreateResult(task: task('t-1'), created: true),
    );
    await pumpEventQueue();
    routes.attentionJobs.single.complete(attention('t-1', 't-1'));
    await first;
    model.dispose();
  });

  test(
    'two drafts keep their own chips, and a receipt clears only its own',
    () async {
      final routes = _Routes();
      final model = routes.model();
      final one = MarshalReference(
        kind: MarshalReferenceKind.item,
        host: 'local',
        projectId: 'p-alpha',
        resourceId: 'wo-1',
        name: 'First draft work',
      );
      final two = MarshalReference(
        kind: MarshalReferenceKind.item,
        host: 'local',
        projectId: 'p-alpha',
        resourceId: 'wo-2',
        name: 'Second draft work',
      );
      await model.open(draft: 'd-1');
      expect(model.attachReference(one), isTrue);
      await model.open(draft: 'd-2');
      expect(model.attachReference(two), isTrue);
      expect(model.references.single.resourceId, 'wo-2');
      expect(
        model
            .referencesFor(MarshalModel.viewKeyForDraft('d-1'))
            .single
            .resourceId,
        'wo-1',
      );

      // The first draft is sent, and while its answer waits the person moves
      // to the second draft, whose text and chips are left intact.
      final sending = model.start('d-1', 'Coordinate the first fix');
      await model.open(draft: 'd-2');
      model.prefillComposer(text: 'Coordinate the second fix', draft: 'd-2');
      expect(routes.creates.single.title, contains('id=wo-1'));
      expect(routes.creates.single.title, isNot(contains('id=wo-2')));
      routes.createJobs.single.complete(
        CoordinatorCreateResult(task: task('t-1'), created: true),
      );
      await sending;
      expect(model.draftId, 'd-2', reason: 'the receipt is the older draft’s');
      expect(model.references.single.resourceId, 'wo-2');
      expect(
        model.referencesFor(MarshalModel.viewKeyForDraft('d-1')),
        isEmpty,
        reason: 'only the acknowledged draft’s chips were cleared',
      );
      expect(
        model.viewFor(MarshalModel.viewKeyForDraft('d-2')).draft,
        'Coordinate the second fix',
      );
      model.dispose();
    },
  );
}

/// One handoff read with a worker on another daemon, and the result the task
/// reported back into its source thread.
CoordinatorAssignmentList _remoteHandoff() => handoff(
  [
    CoordinatorAssignment(
      id: 'x',
      taskID: 't-1',
      host: 'box',
      projectID: 'p-box',
      projectName: 'alpha',
      relationship: CoordinatorAssignmentRelationship.fromWire('worker'),
      state: CoordinatorAssignmentState.fromWire('running'),
      resultRevision: 2,
      createdAt: '2026-11-21T10:00:00Z',
      updatedAt: '2026-11-21T10:00:00Z',
    ),
  ],
  taskId: 't-1',
  delivery: delivery('Marshal: 1 assignment. alpha: running.'),
);
