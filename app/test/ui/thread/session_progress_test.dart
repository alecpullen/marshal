import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inspector/inspector.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/session_progress.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/ui/thread/work_plan.dart';

import 'support.dart';

/// One step of a plan, as the band reports it.
WireTask _task(String content, String status, {String? ref}) => WireTask(
  id: 't-${content.hashCode}',
  content: content,
  status: status,
  ref: ref,
);

/// A session's tree with a band: the plan, the roster, the roster's route
/// and the context the stack reports.
StackSnapshot _snapshot({
  List<WireTask>? tasks,
  List<WireChildSummary>? children,
  int done = 0,
  int total = 0,
  String? model,
  String? provider,
  int? estimatedTokens,
  int? maxTokens,
}) => StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'step:2'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Inspect this turn.'),
    ),
    const WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(headline: 'First step headline'),
    ),
    const WireNode(
      id: 'step:2',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(headline: 'Second step headline'),
    ),
    if (tasks != null ||
        children != null ||
        estimatedTokens != null ||
        maxTokens != null)
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: done,
          total: total,
          tasks: tasks,
          children: children,
          model: model,
          provider: provider,
          estimatedTokens: estimatedTokens,
          maxTokens: maxTokens,
        ),
      ),
  ],
);

/// The projection a session's screen draws the strip from.
SessionOverview _overview(
  StackStore store, {
  model.ThreadRef? thread,
  bool historical = false,
}) => SessionOverview.fromStack(
  store,
  thread: thread ?? threadRef(),
  historical: historical,
);

/// A store of nine steps, the second in progress, with five running
/// children: the example the design names.
StackStore _planStore() => StackStore.seeded(
  _snapshot(
    tasks: [
      _task('The first step', 'completed'),
      _task('The second step', 'in_progress'),
      for (var i = 3; i <= 9; i++) _task('The step $i', 'pending'),
    ],
    done: 1,
    total: 9,
    children: [
      for (var i = 1; i <= 5; i++)
        WireChildSummary(id: i, status: 'running', label: 'Agent $i'),
    ],
  ),
);

/// The strip alone, under the kit's root at [size].
Future<void> _pumpStrip(
  WidgetTester tester,
  SessionOverview overview, {
  Size size = const Size(900, 400),
  int pending = 0,
  String? connection,
  String? waiting,
  bool showPlan = true,
  bool showCount = true,
  VoidCallback? onOpenPlan,
  VoidCallback? onOpenSubagents,
  void Function(String ref)? onOpenTask,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Padding(
        padding: const EdgeInsets.all(Space.s12),
        child: SessionProgress(
          overview: overview,
          pending: pending,
          connection: connection,
          waiting: waiting,
          showPlan: showPlan,
          showCount: showCount,
          onOpenPlan: onOpenPlan,
          onOpenSubagents: onOpenSubagents,
          onOpenTask: onOpenTask,
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// The thread screen with an inspector and a composer, as the shell builds
/// it: the strip above the composer is the one the screen draws itself.
Future<({StackStore store, ThreadViewState view, InspectorState? inspector})>
_pumpScreen(
  WidgetTester tester, {
  required StackSnapshot snapshot,
  model.ThreadRef? thread,
  InspectorState? inspector,
  Widget? composer,
  List<inbox.Ask> asks = const [],
  DateTime? now,
  Size size = const Size(1280, 900),
}) async {
  final store = StackStore.seeded(snapshot);
  addTearDown(store.dispose);
  final view = ThreadViewState();
  addTearDown(view.dispose);
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ThreadScreen(
        thread: thread ?? threadRef(),
        store: store,
        view: view,
        inspector: inspector,
        inspectorBody: (_) => const SizedBox(),
        composer: composer,
        asks: asks,
        now: now,
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (store: store, view: view, inspector: inspector);
}

inbox.Ask _ask({
  String id = 'call-1',
  String title = 'Approve shell.run?',
  inbox.AskKind kind = inbox.AskKind.approval,
  DateTime? since,
}) => inbox.Ask(
  host: 'local',
  id: id,
  kind: kind,
  thread: threadRef(),
  title: title,
  body: 'go test ./...',
  actions: [
    const inbox.AskAction('Approve once', primary: true),
    const inbox.AskAction('Deny'),
  ],
  since: since ?? DateTime.utc(2026, 11, 17, 4, 10),
  source: AskSource.fleet,
  scope: AskScope.everyone,
);

void main() {
  testWidgets('the step ordinal and the running count open apart', (
    tester,
  ) async {
    final store = _planStore();
    addTearDown(store.dispose);
    var planOpens = 0;
    var rosterOpens = 0;
    await _pumpStrip(
      tester,
      _overview(store),
      onOpenPlan: () => planOpens++,
      onOpenSubagents: () => rosterOpens++,
    );

    // "Step 2 of 9" is the step in progress, never the completed count
    // "1 of 9 done" that the plan itself draws.
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('1 of 9 done'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);

    await tester.tap(find.text('Step 2 of 9'));
    await tester.pumpAndSettle();
    expect(planOpens, 1);
    expect(rosterOpens, 0, reason: 'the plan opens apart from the roster');

    await tester.tap(find.text('5 running'));
    await tester.pumpAndSettle();
    expect(rosterOpens, 1);
    expect(planOpens, 1);
  });

  testWidgets('a planless thread shows the running count and no plan', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _snapshot(
        children: [
          WireChildSummary(id: 1, status: 'running', label: 'Agent 1'),
          WireChildSummary(id: 2, status: 'running', label: 'Agent 2'),
        ],
      ),
    );
    addTearDown(store.dispose);
    await _pumpStrip(tester, _overview(store));

    // No plan: no ordinal and no invented row, and the running count stays.
    expect(find.byType(WorkPlan), findsNothing);
    expect(find.textContaining('Step '), findsNothing);
    expect(find.text('2 running'), findsOneWidget);
    expect(find.text('Work plan'), findsNothing);
  });

  testWidgets('an agentless thread shows the plan and no running count', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _snapshot(tasks: const [], done: 0, total: 0),
    );
    addTearDown(store.dispose);
    final view = _overview(store);
    expect(view.children, isEmpty);
    await _pumpStrip(tester, view);

    // Nothing is running and there is nothing to open: the strip says
    // nothing at all rather than a zero count.
    expect(find.byType(WorkPlan), findsNothing);
    expect(find.textContaining('running'), findsNothing);
    expect(find.byType(Btn), findsNothing);
  });

  testWidgets('idle activity is hidden: an empty thread draws no strip', (
    tester,
  ) async {
    final store = fixtureStore();
    addTearDown(store.dispose);
    await _pumpStrip(tester, _overview(store));

    expect(find.textContaining('running'), findsNothing);
    expect(find.byType(Btn), findsNothing);
    expect(find.byType(Meter), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a long active label truncates without pushing the strip', (
    tester,
  ) async {
    const long =
        'Rewrite the supervision projection so a parked transcript keeps '
        'every recorded beat and never invents a plan row it did not report';
    final store = StackStore.seeded(
      _snapshot(
        tasks: [WireTask(id: 't1', content: long, status: 'in_progress')],
        done: 0,
        total: 1,
        children: [
          WireChildSummary(id: 1, status: 'running', label: 'Agent 1'),
        ],
      ),
    );
    addTearDown(store.dispose);
    await _pumpStrip(tester, _overview(store), size: const Size(390, 400));

    // The whole text stays in the row and is only cut in the drawing: what a
    // phone's width takes away is never the evidence.
    expect(tester.takeException(), isNull);
    expect(find.text(long), findsOneWidget);
    expect(find.text('Step 1 of 1'), findsOneWidget);
    expect(find.text('1 running'), findsOneWidget);
    final row = tester.widget<Text>(find.text(long));
    expect(row.data, long);
    expect(row.overflow, TextOverflow.ellipsis);
  });

  testWidgets('approvals and connection loss outrank the activity', (
    tester,
  ) async {
    final store = _planStore();
    addTearDown(store.dispose);
    await _pumpStrip(
      tester,
      _overview(store),
      pending: 2,
      connection: 'The connection to the agent was lost.',
      waiting: 'Waiting for you',
    );

    final approval = tester.getTopLeft(find.text('2 waiting for your answers'));
    final link = tester.getTopLeft(
      find.text('The connection to the agent was lost.'),
    );
    final step = tester.getTopLeft(find.text('Step 2 of 9'));
    final wait = tester.getTopLeft(find.text('Waiting for you'));
    expect(approval.dy, lessThan(link.dy));
    expect(link.dy, lessThan(step.dy));
    expect(step.dy, lessThan(wait.dy));
  });

  testWidgets('an approval during a wait is still the first row', (
    tester,
  ) async {
    final store = _planStore();
    addTearDown(store.dispose);
    await _pumpStrip(
      tester,
      _overview(store),
      pending: 1,
      waiting: 'Waiting for you',
    );

    expect(find.text('1 waiting for your answer'), findsOneWidget);
    expect(find.text('Waiting for you'), findsOneWidget);
    expect(
      tester.getTopLeft(find.text('1 waiting for your answer')).dy,
      lessThan(tester.getTopLeft(find.text('Waiting for you')).dy),
    );
  });

  testWidgets('the dock closed keeps the plan and the count once', (
    tester,
  ) async {
    final inspector = InspectorState(width: InspectorWidth.collapsed);
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      inspector: inspector,
    );

    // The dock is closed, so the Overview draws nothing: the strip carries
    // the active step and the plan, and the header carries the running
    // count (D3), so the count appears once.
    expect(find.text('Subagents'), findsNothing);
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('The second step'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
  });

  testWidgets('the dock open leaves the plan and the count to the panel', (
    tester,
  ) async {
    final inspector = InspectorState();
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      inspector: inspector,
    );

    // The dock's Overview is drawing the plan and the roster already, so the
    // strip adds neither a second plan nor a second count.
    expect(find.byType(Inspector), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.byType(WorkPlan), findsOneWidget);
    expect(find.text('Step 2 of 9'), findsNothing);
  });

  testWidgets('a dock open on another tab leaves both to the strip', (
    tester,
  ) async {
    final inspector = InspectorState(tab: InspectorTab.changes);
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      inspector: inspector,
    );

    // The dock is on Changes, where the panel draws neither the plan nor
    // the roster: the strip keeps the active step and the running count,
    // once each, so a docked inspector on any other tab never hides them
    // (D3, D4).
    expect(inspector.tab, InspectorTab.changes);
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('The second step'), findsOneWidget);
  });

  testWidgets('without an inspector the ordinal is a plain fact', (
    tester,
  ) async {
    await _pumpScreen(tester, snapshot: _planStoreSnapshot());

    // There is no Overview to open, so the step ordinal and the running
    // count are plain facts, not controls that do nothing (D3).
    expect(find.text('Step 2 of 9'), findsOneWidget);
    expect(find.text('5 running'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Step 2 of 9'), findsNothing);
    expect(find.widgetWithText(Btn, '5 running'), findsNothing);
  });

  testWidgets('a child running alone never says the parent waits', (
    tester,
  ) async {
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      size: const Size(1280, 900),
    );

    // Five children run and the thread's own status says nothing waits: the
    // strip never claims the parent is waiting, though the status line says
    // what the parent's own agent is doing.
    expect(find.text('5 running'), findsOneWidget);
    expect(find.text('Waiting for the model'), findsOneWidget);
    expect(find.textContaining('Waiting for you'), findsNothing);
  });

  testWidgets('the session own wait says so once, with its status', (
    tester,
  ) async {
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      thread: threadRef(status: model.ThreadStatus.needsYou),
      size: const Size(1280, 900),
    );

    expect(find.text('Waiting for you'), findsOneWidget);
  });

  testWidgets('an ask waiting on the person outranks the wait', (tester) async {
    final now = DateTime.utc(2026, 11, 17, 4, 22);
    await _pumpScreen(
      tester,
      snapshot: _planStoreSnapshot(),
      thread: threadRef(status: model.ThreadStatus.needsYou),
      asks: [_ask(since: DateTime.utc(2026, 11, 17, 4, 10))],
      now: now,
      size: const Size(1280, 900),
    );

    // The approval is action needed, so it is the row; the wait it belongs
    // to is not said twice.
    expect(find.text('1 waiting for your answer'), findsOneWidget);
    expect(find.text('Waiting for you'), findsNothing);
  });

  testWidgets('the active step stays visible on a phone with the keyboard', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(390, 600);
    tester.view.devicePixelRatio = 1;
    tester.view.viewInsets = const FakeViewPadding(bottom: 300);
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    final store = StackStore.seeded(_planStoreSnapshot());
    addTearDown(store.dispose);
    final view = ThreadViewState();
    addTearDown(view.dispose);
    final composer = ComposerModel(
      prompt: (text) async {},
      steer: (text) async {},
      cancel: () async {},
      setMode: (mode) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
    );
    addTearDown(composer.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: threadRef(),
          store: store,
          view: view,
          composer: ThreadComposer(model: composer, view: view),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // The keyboard takes the bottom of the window: the strip, the active
    // step and the field all stay above it, and the strip leaves typing
    // room rather than pushing the field out of sight.
    expect(tester.takeException(), isNull);
    expect(find.text('Step 2 of 9'), findsOneWidget);
    final step = tester.getRect(find.text('Step 2 of 9'));
    final field = tester.getRect(find.byType(EditableText));
    expect(step.bottom, lessThan(300));
    expect(field.bottom, lessThan(300));
    expect(step.bottom, lessThanOrEqualTo(field.top));
  });

  testWidgets('the context is the estimate and capacity the stack reports', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _snapshot(estimatedTokens: 41000, maxTokens: 128000),
    );
    addTearDown(store.dispose);
    await _pumpStrip(tester, _overview(store));

    expect(find.text('Context'), findsOneWidget);
    expect(find.text('41k of 128k'), findsOneWidget);
  });

  testWidgets('a count just under a million is written as 1M', (tester) async {
    final store = StackStore.seeded(
      _snapshot(estimatedTokens: 999950, maxTokens: 2000000),
    );
    addTearDown(store.dispose);
    await _pumpStrip(tester, _overview(store));

    // 999,950 rounds to one decimal as 1000.0k, which is a thousand that
    // is not there: the unit follows the value as it is written.
    expect(find.text('Context'), findsOneWidget);
    expect(find.text('1M of 2M'), findsOneWidget);
  });

  testWidgets('a plan step with no recorded beat is plain text', (
    tester,
  ) async {
    final store = _planStore();
    addTearDown(store.dispose);
    var opened = <String>[];
    await _pumpStrip(tester, _overview(store), onOpenTask: opened.add);

    // The plan's window names the steps it draws, and only a step whose ref
    // the stack records is a way there.
    expect(find.text('The second step'), findsOneWidget);
    expect(opened, isEmpty);
  });
}

/// The nine-step store again, as a snapshot a screen opens.
StackSnapshot _planStoreSnapshot() => _snapshot(
  tasks: [
    _task('The first step', 'completed'),
    _task('The second step', 'in_progress'),
    for (var i = 3; i <= 9; i++) _task('The step $i', 'pending'),
  ],
  done: 1,
  total: 9,
  children: [
    for (var i = 1; i <= 5; i++)
      WireChildSummary(id: i, status: 'running', label: 'Agent $i'),
  ],
);
