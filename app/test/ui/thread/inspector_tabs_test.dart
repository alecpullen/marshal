import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inspect_model.dart';
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inspector/inspect_tab.dart';
import 'package:marshal_app/src/ui/inspector/inspector.dart';
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import 'support.dart';

/// The band's tasks and children, on a snapshot whose transcript holds the
/// steps the tasks point at.
contract.StackSnapshot _planSnapshot({
  List<contract.WireTask>? tasks,
  List<contract.WireChildSummary>? children,
  List<contract.WireBandEntity>? entities,
  int done = 0,
  int total = 0,
}) => contract.StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const contract.WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'step:2'],
    ),
    const contract.WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: contract.WireMessage(
        role: 'user',
        content: 'Inspect this turn.',
      ),
    ),
    const contract.WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: contract.WireStep(headline: 'First step headline'),
    ),
    const contract.WireNode(
      id: 'step:2',
      kind: 'step',
      parent: 'turn:1',
      step: contract.WireStep(headline: 'Second step headline'),
    ),
    if (tasks != null || children != null || entities != null)
      contract.WireNode(
        id: 'band',
        kind: 'band',
        band: contract.WireBand(
          done: done,
          total: total,
          tasks: tasks,
          children: children,
          entities: entities,
        ),
      ),
  ],
);

/// A session thread, so the session's tab set and its attached terminal
/// state can be read.
model.ThreadRef _sessionThread({String headline = ''}) => model.ThreadRef(
  host: 'local',
  id: 's-1',
  project: '/home/u/marshal',
  title: 'Fix the login bug',
  kind: model.ThreadKind.session,
  status: model.ThreadStatus.running,
  headline: headline,
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

/// A parked transcript: the session's thread, closed with no runtime.
model.ThreadRef _closedThread() => model.ThreadRef(
  host: 'local',
  id: 's-1',
  project: '/home/u/marshal',
  title: 'Fix the login bug',
  kind: model.ThreadKind.session,
  status: model.ThreadStatus.idle,
  headline: '',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  closed: true,
);

/// A work item thread: its own five tabs, with no Overview among them.
model.ThreadRef _workItemThread() => model.ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Clean up the fixtures',
  kind: model.ThreadKind.workItem,
  status: model.ThreadStatus.running,
  headline: 'Removing the fixtures nobody reads',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

/// A transport answering the routes a test canned, so a widget test reaches
/// the model's failure and recovery without a socket.
class _Scripted implements Transport {
  _Scripted(this.answers);

  final Map<String, Response> answers;

  @override
  Future<Response> send(Request request) async {
    final response = answers['${request.method} ${request.path}'];
    if (response == null) {
      return const Response(status: 404, body: '{"error":"no canned route"}');
    }
    return response;
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

void main() {
  // The screen with an inspector beside its transcript. The inspector is a
  // column only at or above the medium breakpoint, so the window is wide
  // enough for one; below it the panel is a sheet the header opens.
  Future<void> pumpInspector(
    WidgetTester tester,
    model.ThreadRef thread, {
    StackStore? store,
    ThreadViewState? view,
    InspectorState? inspector,
    Widget Function(InspectorTab tab)? inspectorBody,
    void Function(int subagentId)? onOpenSubagent,
    Size size = const Size(1280, 800),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // A live step's dot pulses forever, which pumpAndSettle never settles.
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    final heldStore = store ?? StackStore.seeded(transcriptFixture());
    if (store == null) addTearDown(heldStore.dispose);
    final heldView = view ?? ThreadViewState();
    if (view == null) addTearDown(heldView.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: thread,
          store: heldStore,
          view: heldView,
          inspector: inspector ?? InspectorState(),
          inspectorBody: inspectorBody ?? (_) => const SizedBox(),
          onOpenSubagent: onOpenSubagent,
        ),
      ),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('an agent thread shows Overview and its five tabs', (
    tester,
  ) async {
    await pumpInspector(tester, threadRef());

    for (final label in const [
      'Overview',
      'Changes',
      'Files',
      'Terminal',
      'Preview',
      'Inspect',
    ]) {
      expect(find.text(label), findsOneWidget, reason: '$label is a tab');
    }
  });

  testWidgets('a session thread shows Overview and Inspect', (tester) async {
    await pumpInspector(tester, _sessionThread());

    for (final label in const ['Overview', 'Inspect']) {
      expect(find.text(label), findsOneWidget, reason: '$label is a tab');
    }
    expect(find.text('Changes'), findsNothing);
    expect(find.text('Files'), findsNothing);
    expect(find.text('Subagents'), findsOneWidget);
  });

  testWidgets('a new agent conversation opens on Overview', (tester) async {
    final state = InspectorState();
    await pumpInspector(tester, threadRef(), inspector: state);

    expect(state.tab, InspectorTab.overview);
    // The Overview is projected from the stack and thread, not from the
    // host's Inspect body.
    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('Details'), findsOneWidget);
    expect(find.text('0 running'), findsOneWidget);
  });

  testWidgets('a work item thread keeps its own five tabs', (tester) async {
    await pumpInspector(
      tester,
      model.ThreadRef(
        host: 'local',
        id: 'a-1',
        project: '/home/u/marshal',
        title: 'Clean up the fixtures',
        kind: model.ThreadKind.workItem,
        status: model.ThreadStatus.running,
        headline: 'Removing the fixtures nobody reads',
        lastActive: DateTime.utc(2026, 11, 17, 4, 10),
      ),
    );

    for (final label in const [
      'Plan',
      'Workers',
      'Checks',
      'Changes',
      'Pull requests',
    ]) {
      expect(find.text(label), findsOneWidget, reason: '$label is a tab');
    }
    expect(find.text('Files'), findsNothing);
    expect(find.text('Overview'), findsNothing);
  });

  testWidgets('five agents plus a job: the job is never a child', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: [
          for (var i = 1; i <= 5; i++)
            contract.WireChildSummary(
              id: i,
              status: i <= 2 ? 'running' : 'done',
              label: 'Agent $i',
              headline: 'Working on part $i',
              model: 'deepseek-v4.1-flash',
              provider: 'ollama-cloud',
              drillable: true,
            ),
        ],
        entities: const [
          contract.WireBandEntity(ref: 'job-9', label: 'Build', detail: 'make'),
        ],
      ),
    );
    addTearDown(store.dispose);

    await pumpInspector(
      tester,
      threadRef(status: model.ThreadStatus.idle),
      store: store,
    );

    for (var i = 1; i <= 5; i++) {
      expect(find.text('Agent $i'), findsOneWidget);
      expect(find.text('#$i'), findsOneWidget);
    }
    expect(find.text('Build'), findsNothing);
    expect(find.text('#9'), findsNothing);
    expect(find.text('2 running'), findsOneWidget);
    expect(find.text('Running'), findsNWidgets(2));
    expect(find.text('Done'), findsNWidgets(3));
    expect(find.text('Idle'), findsOneWidget);
    expect(find.text('deepseek-v4.1-flash · ollama-cloud'), findsNWidgets(5));
  });

  testWidgets('a twenty-row list scrolls without overflowing', (tester) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: [
          for (var i = 1; i <= 20; i++)
            contract.WireChildSummary(
              id: i,
              status: i <= 3 ? 'running' : 'done',
              label: 'Worker $i',
              headline: 'Working on part $i',
            ),
        ],
      ),
    );
    addTearDown(store.dispose);

    await pumpInspector(tester, threadRef(), store: store);

    expect(tester.takeException(), isNull);
    expect(find.text('20 running'), findsNothing);
    expect(find.text('3 running'), findsOneWidget);
    final panelScroll = find.descendant(
      of: find.byType(SessionOverviewPanel),
      matching: find.byType(Scrollable),
    );
    expect(panelScroll, findsOneWidget);
    await tester.scrollUntilVisible(
      find.text('Worker 20'),
      200,
      scrollable: panelScroll,
    );
    expect(find.text('Worker 20'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('missing information is left out, never invented', (
    tester,
  ) async {
    final store = StackStore.seeded(
      contract.StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          contract.WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          contract.WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: contract.WireMessage(role: 'user', content: 'Go.'),
          ),
        ],
      ),
    );
    addTearDown(store.dispose);
    final overview = SessionOverview.fromStack(
      store,
      thread: model.ThreadRef(
        host: '',
        id: 's-1',
        project: '/home/u/marshal',
        title: 'Session',
        kind: model.ThreadKind.session,
        status: model.ThreadStatus.idle,
        headline: '',
        lastActive: DateTime.utc(2026, 11, 17, 4, 10),
      ),
    );

    tester.view.physicalSize = const Size(1280, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SizedBox(
          width: 400,
          height: 700,
          child: SessionOverviewPanel(overview: overview),
        ),
      ),
    );
    await tester.pumpAndSettle();

    // An empty host, no route, no context and no attached terminal are
    // left out rather than drawn as unknown.
    expect(find.text('Host'), findsNothing);
    expect(find.text('Route'), findsNothing);
    expect(find.text('Context'), findsNothing);
    expect(find.text('Attached'), findsNothing);
    expect(find.textContaining('null'), findsNothing);
    expect(find.textContaining('unknown'), findsNothing);
    expect(find.text('Details'), findsOneWidget);
  });

  testWidgets('retry failure stays inside Inspect across tab switches', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/sessions/s-1/nodes/n1': const Response(
        status: 502,
        body: '{"error":"the bridge faulted"}',
      ),
    });
    final inspect = InspectModel(BridgeClient(transport), sessionId: 's-1');
    addTearDown(inspect.dispose);
    await inspect.select('n1');

    await pumpInspector(
      tester,
      threadRef(),
      inspector: InspectorState(tab: InspectorTab.inspect),
      inspectorBody: (tab) => tab == InspectorTab.inspect
          ? InspectTab(model: inspect)
          : Text('body ${tab.name}'),
    );

    expect(find.text('the bridge faulted'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.textContaining('HTTP 502'), findsNothing);

    await tester.tap(find.text('Overview'));
    await tester.pumpAndSettle();
    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('the bridge faulted'), findsNothing);

    await tester.tap(find.text('Inspect'));
    await tester.pumpAndSettle();
    expect(find.text('the bridge faulted'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);

    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('the bridge faulted'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);

    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(find.textContaining('HTTP 502'), findsOneWidget);
  });

  testWidgets('tab switches between Overview and Changes', (tester) async {
    final state = InspectorState();
    await pumpInspector(
      tester,
      threadRef(),
      inspector: state,
      inspectorBody: (tab) => Text('body ${tab.name}'),
    );

    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('body changes'), findsNothing);

    await tester.tap(find.text('Changes'));
    await tester.pumpAndSettle();
    expect(state.tab, InspectorTab.changes);
    expect(find.text('body changes'), findsOneWidget);
    expect(find.text('Subagents'), findsNothing);

    await tester.tap(find.text('Overview'));
    await tester.pumpAndSettle();
    expect(state.tab, InspectorTab.overview);
    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('body changes'), findsNothing);
  });

  testWidgets('a narrow sheet keeps the compact plan in the parent page', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        tasks: const [
          contract.WireTask(
            id: 't1',
            content: 'First step',
            status: 'completed',
            ref: 'step:1',
          ),
          contract.WireTask(
            id: 't2',
            content: 'Second step',
            status: 'in_progress',
            ref: 'step:2',
          ),
        ],
        done: 1,
        total: 2,
      ),
    );
    addTearDown(store.dispose);
    await pumpInspector(
      tester,
      threadRef(),
      store: store,
      inspector: InspectorState(),
      size: const Size(900, 900),
    );

    // No docked column; the compact plan stays in the parent page while the
    // sheet is closed.
    expect(find.byType(Inspector), findsNothing);
    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('1 of 2 done'), findsOneWidget);

    await tester.tap(
      find.byWidgetPredicate((w) => w is IconBtn && w.tooltip == 'Inspector'),
    );
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.byType(Inspector), findsOneWidget);
    expect(find.text('Work plan'), findsNWidgets(2));
    expect(find.text('First step'), findsNWidgets(2));
    expect(tester.takeException(), isNull);

    await tester.tap(
      find.byWidgetPredicate((w) => w is IconBtn && w.tooltip == 'Close'),
    );
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsNothing);
    expect(find.text('Work plan'), findsOneWidget);
  });

  testWidgets('keyboard return jumps to the selected task and unfolds it', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        tasks: const [
          contract.WireTask(
            id: 't1',
            content: 'First step',
            status: 'completed',
            ref: 'step:1',
          ),
          contract.WireTask(
            id: 't2',
            content: 'Second step',
            status: 'in_progress',
            ref: 'step:2',
          ),
        ],
        done: 1,
        total: 2,
      ),
    );
    addTearDown(store.dispose);
    final view = ThreadViewState()..toggleFold('turn:1');
    addTearDown(view.dispose);
    expect(view.folded('turn:1'), isTrue);

    await pumpInspector(
      tester,
      threadRef(),
      store: store,
      view: view,
      inspector: InspectorState(),
    );

    final row = find.ancestor(
      of: find.text('Second step'),
      matching: find.byType(Surface),
    );
    expect(row, findsOneWidget);
    final focus = Focus.of(
      tester.element(
        find.descendant(of: row, matching: find.byType(Row)).first,
      ),
    );
    focus.requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    expect(view.cursor, 'step:2');
    expect(view.folded('turn:1'), isFalse);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a work item thread opens on its Changes', (tester) async {
    final state = InspectorState();
    await pumpInspector(
      tester,
      _workItemThread(),
      inspector: state,
      inspectorBody: (tab) => Text('body ${tab.name}'),
    );

    // A work item's set has no Overview, so it opens on Changes as it did
    // before Overview arrived (D1).
    expect(state.tab, InspectorTab.changes);
    expect(find.text('body changes'), findsOneWidget);
    expect(find.text('body plan'), findsNothing);
    expect(find.text('Overview'), findsNothing);
  });

  testWidgets('a collapsed dock still exposes the running count', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: const [
          contract.WireChildSummary(
            id: 1,
            status: 'running',
            label: 'One',
            headline: 'Reading the layout',
          ),
          contract.WireChildSummary(id: 2, status: 'done', label: 'Two'),
        ],
      ),
    );
    addTearDown(store.dispose);
    final state = InspectorState(width: InspectorWidth.collapsed);
    await pumpInspector(tester, threadRef(), store: store, inspector: state);

    // The panel is not visible, so the count and the path to the list stay
    // in the header (D3).
    expect(find.text('1 running'), findsOneWidget);
    expect(find.widgetWithText(Tabs, 'Overview'), findsNothing);

    await tester.tap(find.text('1 running'));
    await tester.pumpAndSettle();
    expect(state.width, InspectorWidth.docked);
    expect(state.tab, InspectorTab.overview);
    expect(find.text('Subagents'), findsOneWidget);
    expect(find.text('One'), findsOneWidget);
    expect(find.text('1 running'), findsOneWidget);
  });

  testWidgets('a closed sheet keeps the count and active step in the strip', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        tasks: const [
          contract.WireTask(
            id: 't1',
            content: 'First step',
            status: 'completed',
            ref: 'step:1',
          ),
          contract.WireTask(
            id: 't2',
            content: 'Second step',
            status: 'in_progress',
            ref: 'step:2',
          ),
        ],
        done: 1,
        total: 2,
        children: const [
          contract.WireChildSummary(id: 1, status: 'running', label: 'One'),
          contract.WireChildSummary(id: 2, status: 'running', label: 'Two'),
        ],
      ),
    );
    addTearDown(store.dispose);
    final state = InspectorState();
    await pumpInspector(
      tester,
      threadRef(),
      store: store,
      inspector: state,
      size: const Size(390, 800),
    );

    // With the sheet closed, the compact strip shows the active step and the
    // running count, and no docked inspector column exists.
    expect(find.byType(Inspector), findsNothing);
    expect(find.text('Second step'), findsOneWidget);
    expect(find.text('2 running'), findsOneWidget);

    await tester.tap(find.text('2 running'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);
    expect(state.tab, InspectorTab.overview);
    expect(find.text('Subagents'), findsOneWidget);
    // The count is now in the panel, still once.
    expect(find.text('2 running'), findsOneWidget);
  });

  testWidgets('a sheet without a plan leaves no count in the parent page', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: const [
          contract.WireChildSummary(id: 1, status: 'running', label: 'One'),
        ],
      ),
    );
    addTearDown(store.dispose);
    final state = InspectorState();
    await pumpInspector(
      tester,
      threadRef(),
      store: store,
      inspector: state,
      size: const Size(390, 800),
    );

    // With the sheet closed, the strip carries the running count.
    expect(find.byType(Inspector), findsNothing);
    expect(find.text('1 running'), findsOneWidget);

    await tester.tap(find.text('1 running'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);
    expect(state.tab, InspectorTab.overview);
    expect(find.text('Subagents'), findsOneWidget);
    // The panel shows the count itself, so the parent page stays empty and
    // the count appears once only.
    expect(find.text('1 running'), findsOneWidget);

    await tester.tap(
      find.byWidgetPredicate((w) => w is IconBtn && w.tooltip == 'Close'),
    );
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsNothing);
    expect(find.text('1 running'), findsOneWidget);
  });

  testWidgets('a parked transcript leaves its children facts', (tester) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: const [
          contract.WireChildSummary(
            id: 1,
            status: 'done',
            label: 'Child',
            drillable: true,
          ),
        ],
      ),
    );
    addTearDown(store.dispose);
    final opened = <int>[];
    await pumpInspector(
      tester,
      _closedThread(),
      store: store,
      onOpenSubagent: opened.add,
    );

    expect(find.text('Child'), findsOneWidget);
    final surface = tester.widget<Surface>(
      find.ancestor(of: find.text('Child'), matching: find.byType(Surface)),
    );
    expect(surface.onTap, isNull);
    await tester.tap(find.text('Child'), warnIfMissed: false);
    expect(opened, isEmpty);
  });

  testWidgets('subagents keep attention, running and terminal sections', (
    tester,
  ) async {
    final store = StackStore.seeded(
      _planSnapshot(
        children: const [
          contract.WireChildSummary(id: 1, status: 'done', label: 'Done first'),
          contract.WireChildSummary(id: 2, status: 'failed', label: 'Broken'),
          contract.WireChildSummary(id: 3, status: 'running', label: 'Working'),
          contract.WireChildSummary(id: 4, status: 'done', label: 'Done later'),
        ],
      ),
    );
    addTearDown(store.dispose);
    await pumpInspector(tester, threadRef(), store: store);

    // Attention, then running, then terminal — stable order within each
    // (D3): the failed child never sits after finished children.
    final broken = tester.getTopLeft(find.text('Broken')).dy;
    final working = tester.getTopLeft(find.text('Working')).dy;
    final first = tester.getTopLeft(find.text('Done first')).dy;
    final later = tester.getTopLeft(find.text('Done later')).dy;
    expect(broken, lessThan(working));
    expect(working, lessThan(first));
    expect(first, lessThan(later));
  });
}
