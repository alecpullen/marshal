import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/marshal/worker_detail.dart';
import 'package:marshal_app/src/ui/thread/child_panel.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

/// Marshal's controls (supervisor design D1, D3-D4; plan 09 task 2): progress
/// and attention share one compact area above the composer, each stop reaches
/// only its own recipient, a released child keeps both drafts, and a worker
/// drill stays read-only. Every store here is seeded or injects its own routes:
/// no socket is opened and no daemon is contacted.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  model.ThreadRef threadRef() => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Coordinate the queue',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.running,
    headline: 'Checking the queue',
    lastActive: now,
  );

  /// The coordinator's own transcript: one message and the band with its plan
  /// and children.
  StackSnapshot coordinatorSnapshot({
    List<WireTask>? tasks,
    List<WireChildSummary>? children,
  }) => StackSnapshot(
    sessionID: 's-1',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
      const WireNode(
        id: 'msg:1',
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(role: 'user', content: 'Check the queue.'),
      ),
      if (tasks != null || children != null)
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(done: 0, total: 0, tasks: tasks, children: children),
        ),
    ],
  );

  /// The shared attention and capacity snapshot for the compact area.
  SupervisorSnapshot supervisorSnapshot({
    int attention = 1,
    int occupied = 5,
    int known = 8,
  }) => SupervisorSnapshot(
    scope: const MarshalScope(
      servingHost: 'local',
      servingInstance: 'd-1',
      kind: MarshalScopeKind.task,
      taskId: 'a',
      entries: [],
      unresolved: [],
    ),
    observedAt: now,
    readAt: now,
    age: Duration.zero,
    attention: [
      for (var i = 1; i <= attention; i++)
        SupervisorAttention(
          key: 'ask|d-1|ask-$i|ask',
          kind: MarshalEntryKind.ask,
          text: 'Approve the push $i',
          age: const Duration(minutes: 2),
          host: 'local',
          instance: 'd-1',
          projectId: 'p-a',
          projectRoot: '/home/u/a',
          sourceKind: 'ask',
          sourceId: 'ask-$i',
          place: const Place.inbox(),
        ),
    ],
    sources: const [],
    hosts: const [],
    assignments: const [],
    assignmentsAt: null,
    assignmentsFailure: null,
    totals: const SupervisorFactoryTotals(
      running: 4,
      queued: 0,
      waiting: 0,
      blocked: 0,
      inReview: 0,
    ),
    capacity: SupervisorCapacity(
      occupied: occupied,
      known: known,
      hostWide: false,
      owners: const [],
    ),
    allClear: false,
    partial: false,
    limited: false,
    cachedOnly: false,
    readFailure: null,
  );

  CoordinatorTask coordinatorTask(String id) => CoordinatorTask(
    id: id,
    sessionID: 's-1',
    title: 'Task $id',
    status: CoordinatorTaskStatus.coordinatorTaskOpen,
    revision: 1,
    projects: const [],
    createdAt: now.toIso8601String(),
    updatedAt: now.toIso8601String(),
  );

  CoordinatorTask settledCoordinatorTask(String id) => CoordinatorTask(
    id: id,
    sessionID: 's-1',
    title: 'Task $id',
    status: CoordinatorTaskStatus.coordinatorTaskStopped,
    revision: 2,
    projects: const [],
    createdAt: now.toIso8601String(),
    updatedAt: now.toIso8601String(),
  );

  MarshalTask openTask({String id = 'a'}) => MarshalTask(
    id: id,
    sessionId: 's-1',
    title: 'Task $id',
    state: MarshalTaskState.open,
    updatedAt: now,
  );

  /// A model with the coordinator stop route, loaded on task `a`.
  Future<MarshalModel> loadedModel({
    Future<CoordinatorStopResult> Function(String taskId)? stopTask,
    MarshalTask? task,
  }) async {
    final list = [coordinatorTask('a')];
    final model = MarshalModel(
      host: 'local',
      tasks: () async => CoordinatorTaskList(tasks: list),
      attention: (id) async => CoordinatorAttention(
        taskID: id,
        host: 'local',
        entries: const [],
        sources: const [],
        allClear: true,
        partial: false,
        observedAt: now.toIso8601String(),
      ),
      create: (_) async => throw StateError('creates nothing'),
      stopTask: stopTask,
      now: () => now,
    );
    addTearDown(model.dispose);
    await model.load();
    await model.selectTask('a');
    if (task != null) {
      return MarshalModel.seeded(
        host: 'local',
        task: task,
        read: MarshalRead(
          entries: const [],
          sources: const [],
          allClear: true,
          partial: false,
          observedAt: now,
        ),
        readAt: now,
      );
    }
    return model;
  }

  ComposerModel composerModel(
    ThreadViewState view, {
    required void Function() onPrompt,
    void Function()? onResponseCancel,
    void Function()? onSteer,
    bool running = false,
    Future<SendReply> Function(String text, String requestID)? recordSteer,
    Future<SendReply> Function(String text, String requestID)? recordPrompt,
  }) => ComposerModel(
    prompt: (text) async => onPrompt(),
    steer: (text) async => onSteer?.call(),
    cancel: () async => onResponseCancel?.call(),
    setMode: (mode) async {},
    access: () async =>
        const AccessState(mode: 'act', auto: false, system: false, revision: 1),
    view: view,
    running: running,
    host: 'local',
    recordSteer: recordSteer,
    recordPrompt: recordPrompt,
    recordsSends: recordSteer == null && recordPrompt == null
        ? null
        : () async => true,
  );

  StackSnapshot parentSnapshot({WireCompletion? done}) => StackSnapshot(
    sessionID: 's-1',
    rev: 4,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: ['tool:1', if (done != null) 'completion:1'],
      ),
      const WireNode(
        id: 'tool:1',
        kind: 'tool',
        parent: 'turn:1',
        tool: WireTool(
          name: 'agent.run',
          display: 'Subagent',
          verb: 'ran',
          subagentID: 7,
          calls: [
            WireCall(
              callID: 'c1',
              target: 'the callers scan',
              summaryLine: 'started as subagent 7',
            ),
          ],
        ),
      ),
      if (done == null)
        const WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(
            done: 0,
            total: 0,
            entities: [
              WireBandEntity(
                ref: 'sub:7',
                label: '#7 Subagent',
                detail: 'Reading the callers',
              ),
            ],
          ),
        ),
      if (done != null)
        WireNode(
          id: 'completion:1',
          kind: 'completion',
          parent: 'turn:1',
          completion: done,
        ),
    ],
  );

  StackSnapshot childSnapshot() => const StackSnapshot(
    sessionID: 's-1',
    subagentID: 7,
    rev: 1,
    roots: ['step:9'],
    nodes: [
      WireNode(
        id: 'step:9',
        kind: 'step',
        live: true,
        step: WireStep(headline: 'Reading the callers', startedAt: 1000),
      ),
    ],
  );

  ChildThreadModel childModelFor(WireCompletion done) {
    final parent = StackStore.seeded(parentSnapshot(done: done));
    addTearDown(parent.dispose);
    final store = StackStore.seeded(childSnapshot());
    addTearDown(store.dispose);
    return ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: store,
      steer: (message, requestId) async =>
          SubagentSteerResult(requestID: requestId, status: 'accepted'),
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
  }

  StackStore sharedStore({
    List<WireTask>? tasks,
    List<WireChildSummary>? children,
  }) {
    final store = StackStore.seeded(
      coordinatorSnapshot(tasks: tasks, children: children),
    );
    addTearDown(store.dispose);
    return store;
  }

  Future<void> pump(WidgetTester tester, Widget home, {Size? size}) async {
    tester.view.physicalSize = size ?? const Size(1280, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  // ── Progress, attention and capacity share one compact area ───────────────

  testWidgets('progress, attention and capacity sit in one compact area above '
      'the composer', (tester) async {
    final store = sharedStore(
      tasks: const [
        WireTask(content: 'Write the plan', status: 'completed'),
        WireTask(content: 'Wire the slot', status: 'in_progress'),
        WireTask(content: 'Test it', status: 'pending'),
      ],
      children: const [
        WireChildSummary(id: 4, status: 'running', label: 'Inspect'),
        WireChildSummary(id: 5, status: 'running', label: 'Check'),
      ],
    );
    final overview = SessionOverview.fromStack(store);
    final view = ThreadViewState();
    final composer = composerModel(view, onPrompt: () {});
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    final model = await loadedModel(task: openTask());
    addTearDown(model.dispose);

    Widget page({required int pending, required int attention}) => MarshalPlace(
      model: model,
      host: 'local',
      now: now,
      overview: overview,
      pending: pending,
      snapshot: supervisorSnapshot(attention: attention),
      composer: ThreadComposer(model: composer, view: view),
    );

    await pump(tester, page(pending: 1, attention: 1));

    // The wide window shows the panel and no compact area, so nothing is
    // drawn twice.
    expect(find.text('1 needs you'), findsNothing);
    expect(find.text('1 waiting for your answer'), findsNothing);

    await tester.tap(find.text('Panel'));
    await tester.pump();

    // One compact area above the composer carries progress, attention and
    // capacity: the plan step and its counts, the running children, the wait
    // for the person and the lanes held.
    expect(find.text('1 needs you'), findsOneWidget);
    expect(find.text('5 of 8 lanes held'), findsOneWidget);
    expect(find.text('1 waiting for your answer'), findsOneWidget);
    expect(find.text('Step 2 of 3'), findsOneWidget);
    expect(find.text('1 of 3 done'), findsOneWidget);
    expect(find.text('2 running'), findsOneWidget);
    expect(
      tester.getRect(find.text('1 needs you')).bottom,
      lessThanOrEqualTo(tester.getRect(find.byType(Composer)).top),
    );

    // A queue count that changed updates the one compact area.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: page(pending: 2, attention: 2),
      ),
    );
    await tester.pump();
    expect(find.text('1 waiting for your answer'), findsNothing);
    expect(find.text('2 waiting for your answers'), findsOneWidget);
    expect(find.text('2 need you'), findsOneWidget);
  });

  testWidgets('the compact area respects follow, density and find controls', (
    tester,
  ) async {
    final store = sharedStore(
      tasks: const [WireTask(content: 'Wire the slot', status: 'in_progress')],
    );
    final overview = SessionOverview.fromStack(store);
    final view = ThreadViewState();
    final composer = composerModel(view, onPrompt: () {});
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    final model = await loadedModel(task: openTask());
    addTearDown(model.dispose);

    Widget page(int pending) => MarshalPlace(
      model: model,
      host: 'local',
      now: now,
      overview: overview,
      pending: pending,
      snapshot: supervisorSnapshot(),
      transcript: Transcript(store: store, view: view, now: now),
      composer: ThreadComposer(model: composer, view: view),
    );

    await pump(tester, page(1));
    await tester.tap(find.text('Panel'));
    await tester.pump();

    final density = view.density;
    view
      ..following = false
      ..cycleDensity()
      ..openFind()
      ..findQuery = 'queue';
    await tester.pump();

    // The transcript's own controls stay live beside the compact area.
    expect(view.following, isFalse);
    expect(view.density, isNot(density));
    expect(view.findOpen, isTrue);
    expect(view.findQuery, 'queue');

    // A queue count change never resets the person's follow, density or find.
    final shown = view.density;
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: page(2)),
    );
    await tester.pump();
    expect(view.following, isFalse);
    expect(view.density, shown);
    expect(view.findOpen, isTrue);
    expect(view.findQuery, 'queue');
  });

  testWidgets('the compact area keeps Send above a phone keyboard', (
    tester,
  ) async {
    final store = sharedStore(
      tasks: const [
        WireTask(content: 'Wire the slot', status: 'in_progress'),
        WireTask(content: 'Test it', status: 'pending'),
      ],
      children: const [
        WireChildSummary(id: 4, status: 'running', label: 'Inspect'),
      ],
    );
    final overview = SessionOverview.fromStack(store);
    final view = ThreadViewState();
    final composer = composerModel(view, onPrompt: () {});
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    final model = await loadedModel(task: openTask());
    addTearDown(model.dispose);

    tester.view.physicalSize = const Size(390, 600);
    tester.view.devicePixelRatio = 1;
    tester.view.viewInsets = const FakeViewPadding(bottom: 300);
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: MarshalPlace(
          model: model,
          host: 'local',
          now: now,
          overview: overview,
          pending: 1,
          snapshot: supervisorSnapshot(),
          composer: ThreadComposer(model: composer, view: view),
        ),
      ),
    );
    await tester.pump();

    expect(tester.takeException(), isNull);
    // The keyboard keeps the field and Send reachable, and the compact area
    // keeps only one line of progress instead of a four-row plan window.
    expect(tester.getRect(find.text('Send')).bottom, lessThan(300));
    expect(find.text('Step 1 of 2'), findsOneWidget);
    expect(find.text('Work plan'), findsNothing);
    expect(find.text('1 waiting for your answer'), findsOneWidget);
    expect(find.text('1 needs you'), findsOneWidget);
  });

  // ── Each stop reaches only its own recipient ─────────────────────────────

  testWidgets('stop response, stop task and child stop reach distinct '
      'recipients', (tester) async {
    var responseCancels = 0;
    var taskStops = 0;
    var childCancels = 0;

    final view = ThreadViewState();
    final composer = composerModel(
      view,
      running: true,
      onPrompt: () {},
      onResponseCancel: () => responseCancels++,
    );
    addTearDown(composer.dispose);
    addTearDown(view.dispose);

    final model = await loadedModel(
      stopTask: (id) async {
        taskStops++;
        return CoordinatorStopResult(
          task: settledCoordinatorTask(id),
          assignments: const [],
        );
      },
    );
    await model.selectTask('a');

    final parent = StackStore.seeded(parentSnapshot());
    addTearDown(parent.dispose);
    final childStore = StackStore.seeded(childSnapshot());
    addTearDown(childStore.dispose);
    final childView = ThreadViewState();
    addTearDown(childView.dispose);
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: childStore,
      steer: (message, requestId) async =>
          SubagentSteerResult(requestID: requestId, status: 'accepted'),
      cancel: () async {
        childCancels++;
        return const SubagentCancelResult(cancelled: true);
      },
    );
    addTearDown(child.dispose);

    await pump(
      tester,
      AnimatedBuilder(
        animation: model,
        builder: (context, _) => MarshalPlace(
          model: model,
          host: 'local',
          now: now,
          composer: ThreadComposer(model: composer, view: view),
          onStop: model.canStop ? () => unawaited(model.stopTask()) : null,
          stopping: model.stopping,
          child: ChildPanel(
            child: child,
            thread: threadRef(),
            view: childView,
            now: now,
          ),
        ),
      ),
    );

    // The conversation's turn Stop cancels the response only.
    await tester.tap(find.text('Stop'));
    await tester.pump();
    expect(responseCancels, 1);
    expect(taskStops, 0);
    expect(childCancels, 0);

    // The coordinated task's Stop stops the task only.
    await tester.tap(find.text('Stop task'));
    await tester.pump();
    await tester.pump();
    expect(taskStops, 1);
    expect(responseCancels, 1);
    expect(childCancels, 0);

    // The child's Stop is its own confirmation and cancels the child only.
    await tester.tap(find.text('Stop #7 · the callers scan'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.widgetWithText(Btn, 'Stop subagent').last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(childCancels, 1);
    expect(responseCancels, 1);
    expect(taskStops, 1);
  });

  // ── Owned cancellation, observed links and pending state ─────────────────

  testWidgets('stop task explains owned cancellation and unaffected observed '
      'links, pending until acknowledged', (tester) async {
    var pressed = 0;
    final confirm = Completer<CoordinatorStopResult>();
    final model = await loadedModel(stopTask: (id) => confirm.future);
    await model.selectTask('a');

    await pump(
      tester,
      AnimatedBuilder(
        animation: model,
        builder: (context, _) => MarshalPlace(
          model: model,
          host: 'local',
          now: now,
          onStop: model.canStop
              ? () {
                  pressed++;
                  unawaited(model.stopTask());
                }
              : null,
          stopping: model.stopping,
        ),
      ),
    );

    final tip = tester.widget<Tip>(
      find.ancestor(of: find.text('Stop task'), matching: find.byType(Tip)),
    );
    expect(tip.message, contains('owned submissions withdrawn'));
    expect(tip.message, contains('workers it started cancelled'));
    expect(
      tip.message,
      contains('Linked conversations observed from here are unaffected'),
    );

    await tester.tap(find.text('Stop task'));
    await tester.pump();
    expect(pressed, 1);
    // Pending until the daemon acknowledges: the control says so and cannot
    // be pressed again.
    expect(find.text('Stopping…'), findsOneWidget);
    expect(find.text('Stop task'), findsNothing);
    await tester.tap(find.text('Stopping…'));
    await tester.pump();
    expect(pressed, 1);

    confirm.complete(
      CoordinatorStopResult(
        task: settledCoordinatorTask('a'),
        assignments: const [],
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Stopping…'), findsNothing);
    expect(find.text('Stop task'), findsNothing);
  });

  // ── Released child, retained drafts, blocked approval ────────────────────

  testWidgets('a released child mid-draft keeps both drafts and steers '
      'neither', (tester) async {
    final parent = StackStore.seeded(parentSnapshot());
    addTearDown(parent.dispose);
    final childStore = StackStore.seeded(childSnapshot());
    addTearDown(childStore.dispose);
    final childView = ThreadViewState();
    addTearDown(childView.dispose);
    final steered = <String>[];
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: childStore,
      steer: (message, requestId) async {
        steered.add(message);
        return SubagentSteerResult(requestID: requestId, status: 'accepted');
      },
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
    addTearDown(child.dispose);

    final view = ThreadViewState();
    final composer = composerModel(view, onPrompt: () {});
    addTearDown(composer.dispose);
    addTearDown(view.dispose);
    final model = MarshalModel.seeded(host: 'local', task: openTask());
    addTearDown(model.dispose);

    Widget page() => MarshalPlace(
      model: model,
      host: 'local',
      now: now,
      overview: SessionOverview.fromStack(parent),
      pending: 1,
      snapshot: supervisorSnapshot(),
      composer: ThreadComposer(model: composer, view: view),
      child: ChildPanel(
        child: child,
        thread: threadRef(),
        view: childView,
        now: now,
      ),
    );

    await pump(tester, page());
    await tester.tap(find.text('Panel'));
    await tester.pump();
    expect(find.text('1 waiting for your answer'), findsOneWidget);

    // The coordinator's field is the last one, below the child's panel.
    await tester.enterText(find.byType(EditableText).last, 'coordinator draft');
    await tester.enterText(
      find.byType(EditableText).first,
      'check the callers',
    );
    await tester.pump();
    expect(view.draft, 'coordinator draft');

    // The child completes while both drafts are still typed: its own draft is
    // kept readable and neither draft is sent anywhere.
    parent.onUpdate({
      'kind': 'stack_patch',
      'rev': 5,
      'baseRev': 4,
      'roots': ['turn:1'],
      'upsert': [
        const WireNode(
          id: 'turn:1',
          kind: 'turn',
          children: ['tool:1', 'completion:1'],
        ).toJson(),
        const WireNode(
          id: 'completion:1',
          kind: 'completion',
          parent: 'turn:1',
          completion: WireCompletion(
            source: 'subagent',
            id: 'sub-7',
            subagentID: 7,
            label: 'Subagent',
            outcome: 'completed',
            report: 'Renamed the callers.',
          ),
        ).toJson(),
      ],
    });
    await tester.pump();
    await tester.pump();

    expect(find.text('Finished'), findsOneWidget);
    expect(find.text('check the callers'), findsOneWidget);
    expect(find.text('coordinator draft'), findsOneWidget);
    expect(view.draft, 'coordinator draft');
    expect(steered, isEmpty);
    expect(find.text('Stop #7 · the callers scan'), findsNothing);
  });

  // ── Investigative child: own labelled controls only when permitted ───────

  testWidgets('selecting an investigative child shows its own labelled '
      'controls only when permitted', (tester) async {
    final parent = StackStore.seeded(parentSnapshot());
    addTearDown(parent.dispose);
    final childStore = StackStore.seeded(childSnapshot());
    addTearDown(childStore.dispose);
    final child = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: parent,
      store: childStore,
      steer: (message, requestId) async =>
          SubagentSteerResult(requestID: requestId, status: 'accepted'),
      cancel: () async => const SubagentCancelResult(cancelled: true),
    );
    addTearDown(child.dispose);
    final childView = ThreadViewState();
    addTearDown(childView.dispose);
    final model = MarshalModel.seeded(host: 'local', task: openTask());
    addTearDown(model.dispose);

    await pump(
      tester,
      MarshalPlace(
        model: model,
        host: 'local',
        now: now,
        child: ChildPanel(
          child: child,
          thread: threadRef(),
          view: childView,
          now: now,
        ),
      ),
    );

    // The live child's own labelled controls name it and its assignment.
    expect(find.text('Steer #7 · the callers scan…'), findsOneWidget);
    expect(find.text('Stop #7 · the callers scan'), findsOneWidget);

    // Once the child is no longer live it has no labelled controls: it is
    // read-only and says why.
    final finished = childModelFor(
      const WireCompletion(
        source: 'subagent',
        id: 'sub-7',
        subagentID: 7,
        label: 'Subagent',
        outcome: 'completed',
        report: 'Renamed the callers.',
      ),
    );
    addTearDown(finished.dispose);
    final finishedView = ThreadViewState();
    addTearDown(finishedView.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: MarshalPlace(
          model: model,
          host: 'local',
          now: now,
          child: ChildPanel(
            child: finished,
            thread: threadRef(),
            view: finishedView,
            now: now,
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('Steer #7 · the callers scan…'), findsNothing);
    expect(find.text('Stop #7 · the callers scan'), findsNothing);
    expect(find.text('Finished'), findsOneWidget);
  });

  testWidgets('a Factory worker drill remains read-only', (tester) async {
    final worker = const MarshalWorkerRef(
      host: 'local',
      agentId: 'worker-1',
      sessionId: 's-worker',
      role: 'implementer',
      itemId: 'item-1',
      itemTitle: 'Tidy the queue',
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'Renamed the callers to sources.',
    );
    await pump(
      tester,
      WorkerDetail(
        worker: worker,
        now: now,
        parkedStoreFor: (_) => ParkedTranscriptStore.preset(
          status: ParkedTranscriptStatus.ready,
          snapshot: childSnapshot(),
        ),
      ),
    );
    await tester.pump();

    // The worker's recorded evidence and stored transcript are readable, and
    // no input control is ever offered to it.
    expect(find.text('Renamed the callers to sources.'), findsOneWidget);
    expect(find.text('Implementer · Tidy the queue'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('Send'), findsNothing);
    expect(find.text('Steer'), findsNothing);
    expect(find.text('Stop'), findsNothing);
  });
}
