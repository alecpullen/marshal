import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/work_plan.dart';

WireTask _task(
  String content,
  String status, {
  String? id,
  String? ref,
  int? startedAt,
  int? completedAt,
  int? workMs,
}) => WireTask(
  id: id,
  content: content,
  status: status,
  ref: ref,
  startedAt: startedAt,
  completedAt: completedAt,
  workMs: workMs,
);

List<WireTask> _steps(List<String> statuses) => [
  for (var i = 0; i < statuses.length; i++)
    _task('Step ${i + 1}', statuses[i], id: 't$i'),
];

WireBand _band(
  List<WireTask> tasks, {
  int? done,
  int? total,
  bool? todos,
  bool? stale,
  int? staleAgeMs,
  int? staleSince,
}) => WireBand(
  todos: todos,
  done: done ?? 0,
  total: total ?? tasks.length,
  tasks: tasks,
  stale: stale,
  staleAgeMs: staleAgeMs,
  staleSince: staleSince,
);

model.ThreadRef _thread() => model.ThreadRef(
  host: 'local',
  id: 's-1',
  project: '/w/alpha',
  title: 'Session',
  kind: model.ThreadKind.agent,
  status: model.ThreadStatus.running,
  headline: '',
  lastActive: DateTime.utc(2026, 11, 17, 4),
);

SessionOverview _overview(
  WireBand band, {
  model.ThreadRef? thread,
  bool historical = false,
  List<String> beats = const [],
}) {
  final store = StackStore.seeded(
    StackSnapshot(
      sessionID: 's-1',
      rev: 1,
      roots: const ['turn:1'],
      nodes: [
        WireNode(id: 'turn:1', kind: 'turn', children: ['band', ...beats]),
        WireNode(id: 'band', kind: 'band', band: band),
        for (final beat in beats) WireNode(id: beat, kind: 'step'),
      ],
    ),
  );
  addTearDown(store.dispose);
  return SessionOverview.fromStack(
    store,
    thread: thread ?? _thread(),
    historical: historical,
  );
}

/// The top-level agent's summary-only plan: no band, so the thread's counts
/// and current label are the plan, with no rows to index.
SessionOverview _summary({
  required int done,
  required int total,
  String? current,
}) {
  final store = StackStore.seeded(
    StackSnapshot(
      sessionID: 's-1',
      rev: 1,
      roots: const ['turn:1'],
      nodes: const [
        WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
        WireNode(
          id: 'msg:1',
          kind: 'message',
          parent: 'turn:1',
          message: WireMessage(role: 'user', content: 'Go.'),
        ),
      ],
    ),
  );
  addTearDown(store.dispose);
  return SessionOverview.fromStack(
    store,
    thread: model.ThreadRef(
      host: 'local',
      id: 's-1',
      project: '/w/alpha',
      title: 'Session',
      kind: model.ThreadKind.agent,
      status: model.ThreadStatus.running,
      headline: '',
      lastActive: DateTime.utc(2026, 11, 17, 4),
      todosDone: done,
      todosTotal: total,
      todoCurrent: current,
    ),
  );
}

/// Pumps the plan at [width] by 900, above the conversation as the strip is
/// drawn. Pumping again with the same session updates the widget in place.
Future<void> pumpPlan(
  WidgetTester tester,
  SessionOverview overview, {
  Object? session = 's-1',
  void Function(String ref)? onOpenTask,
  bool expanded = false,
  double width = 390,
  int? runningCount,
  VoidCallback? onShowSubagents,
}) async {
  tester.view.physicalSize = Size(width, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Align(
        alignment: Alignment.topLeft,
        child: SizedBox(
          width: width,
          child: WorkPlan(
            overview: overview,
            session: session,
            onOpenTask: onOpenTask,
            expanded: expanded,
            runningCount: runningCount,
            onShowSubagents: onShowSubagents,
          ),
        ),
      ),
    ),
  );
  await tester.pump();
}

void main() {
  testWidgets('renders the plan, counts, window and view all steps', (
    tester,
  ) async {
    final tasks = [
      _task('Step 1', 'completed'),
      _task('Step 2', 'in_progress'),
      _task('Step 3', 'pending'),
      _task('Step 4', 'pending'),
      _task('Step 5', 'pending'),
      _task('Step 6', 'pending'),
      _task('Step 7', 'pending'),
      _task('Step 8', 'pending'),
      _task('Step 9', 'pending'),
    ];
    await pumpPlan(tester, _overview(_band(tasks, done: 1, total: 9)));

    // The words come first, then the completed count and the progress.
    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('1 of 9 done'), findsOneWidget);
    expect(find.byType(Segments), findsOneWidget);

    expect(
      tester.getTopLeft(find.text('1 of 9 done')).dy,
      lessThan(tester.getTopLeft(find.byType(Segments)).dy),
    );
    expect(
      tester.getTopLeft(find.text('Work plan')).dx,
      lessThan(tester.getTopLeft(find.text('1 of 9 done')).dx),
    );

    // Four rows around the active step, and the way to all nine.
    expect(find.text('Step 1'), findsOneWidget);
    expect(find.text('Step 2'), findsOneWidget);
    expect(find.text('Step 3'), findsOneWidget);
    expect(find.text('Step 4'), findsOneWidget);
    expect(find.text('Step 5'), findsNothing);
    expect(find.text('Step 9'), findsNothing);
    expect(find.text('In progress'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'View all 9 steps'), findsOneWidget);
  });

  testWidgets('the window follows the active step at 8', (tester) async {
    final tasks = _steps([
      'completed',
      'completed',
      'completed',
      'completed',
      'completed',
      'completed',
      'completed',
      'in_progress',
      'pending',
    ]);
    await pumpPlan(tester, _overview(_band(tasks, done: 7, total: 9)));

    expect(find.text('7 of 9 done'), findsOneWidget);
    expect(find.text('Step 5'), findsNothing);
    expect(find.text('Step 6'), findsOneWidget);
    expect(find.text('Step 7'), findsOneWidget);
    expect(find.text('Step 8'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);
    expect(find.text('In progress'), findsOneWidget);
  });

  testWidgets('a pending-only list says Next', (tester) async {
    final tasks = [
      _task('Step 1', 'completed'),
      _task('Step 2', 'completed'),
      _task('Step 3', 'pending'),
      _task('Step 4', 'pending'),
    ];
    await pumpPlan(tester, _overview(_band(tasks, done: 2, total: 4)));

    expect(find.text('Next'), findsOneWidget);
    expect(find.text('In progress'), findsNothing);
    expect(find.byType(Segments), findsOneWidget);
  });

  testWidgets('an absent or cleared plan draws nothing', (tester) async {
    await pumpPlan(tester, _overview(_band(const [], done: 0, total: 0)));

    expect(find.text('Work plan'), findsNothing);
    expect(find.byType(Segments), findsNothing);
    expect(find.byType(Meter), findsNothing);
    expect(find.textContaining('steps'), findsNothing);
  });

  testWidgets('a summary-only source shows counts and label, no rows', (
    tester,
  ) async {
    final summary = _summary(done: 2, total: 5);
    await pumpPlan(tester, summary);

    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('2 of 5 done'), findsOneWidget);
    expect(find.byType(Segments), findsOneWidget);
    // No rows are invented for a summary with no list, and no way to view
    // steps that do not exist.
    expect(find.textContaining('Step '), findsNothing);
    expect(find.widgetWithText(Btn, 'View all 5 steps'), findsNothing);
  });

  testWidgets('a summary-only current label is shown', (tester) async {
    final summary = _summary(done: 2, total: 5, current: 'Write the parser');
    expect(summary.total, 5);
    expect(summary.tasks, isEmpty);

    await pumpPlan(tester, summary);

    expect(find.text('2 of 5 done'), findsOneWidget);
    expect(find.text('Write the parser'), findsOneWidget);
    expect(find.textContaining('Step '), findsNothing);
  });

  testWidgets('a long plan draws one compact bar', (tester) async {
    final tasks = [
      for (var i = 0; i < 20; i++)
        _task('Step ${i + 1}', i == 0 ? 'completed' : 'pending'),
    ];
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 1, total: 20)),
      width: 390,
    );

    expect(find.byType(Meter), findsOneWidget);
    expect(find.byType(Segments), findsNothing);
    expect(find.text('1 of 20 done'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a long pending item truncates compact and wraps expanded', (
    tester,
  ) async {
    const long =
        'Rework the entire fixture cleanup so every historical transcript '
        'is read without touching its files and every reader opens quickly '
        'after a restart on a laptop with a small window';
    final tasks = [_task(long, 'pending')];
    final overview = _overview(_band(tasks, done: 0, total: 1));

    await pumpPlan(tester, overview, width: 390);
    final compact = tester.widget<Text>(find.text(long));
    expect(compact.maxLines, 1);
    expect(compact.overflow, TextOverflow.ellipsis);
    expect(tester.takeException(), isNull);

    await pumpPlan(tester, overview, width: 390, expanded: true);
    final expanded = tester.widget<Text>(find.text(long));
    expect(expanded.maxLines, isNull);
    expect(expanded.overflow, isNull);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a stale plan shows the reported state and age, never a stall', (
    tester,
  ) async {
    final tasks = _steps(['completed', 'pending']);
    final overview = _overview(
      _band(
        tasks,
        done: 1,
        total: 2,
        stale: true,
        staleSince: DateTime.utc(2026, 12, 18, 9, 30).millisecondsSinceEpoch,
        staleAgeMs: 5 * 60 * 1000,
      ),
    );

    await pumpPlan(tester, overview);
    expect(find.text('Stale plan · 5m'), findsOneWidget);
    expect(find.textContaining('stalled'), findsNothing);
    expect(find.textContaining('Stall'), findsNothing);
    expect(tester.takeException(), isNull);

    // The clock does not tick between renders: the same age is reported.
    await pumpPlan(tester, overview);
    expect(find.text('Stale plan · 5m'), findsOneWidget);

    // A stale report without an age says only that it is stale.
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 1, total: 2, stale: true)),
    );
    expect(find.text('Stale plan'), findsOneWidget);
  });

  testWidgets('idle incomplete work remains available', (tester) async {
    final tasks = [
      _task('Step 1', 'completed'),
      _task('Step 2', 'in_progress'),
      _task('Step 3', 'pending'),
      _task('Step 4', 'pending'),
      _task('Step 5', 'pending'),
    ];
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 1, total: 5, todos: false)),
    );

    expect(find.text('1 of 5 done'), findsOneWidget);
    expect(find.text('Step 2'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'View all 5 steps'), findsOneWidget);
  });

  testWidgets('a completed list folds automatically and opens manually', (
    tester,
  ) async {
    final tasks = _steps(['completed', 'completed', 'completed']);
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 3, total: 3)),
      expanded: true,
    );

    // Fully complete: folded to one summary even in the inspector.
    expect(find.text('3 of 3 done'), findsOneWidget);
    expect(find.text('Step 1'), findsNothing);
    expect(find.text('Step 3'), findsNothing);
    final all = find.widgetWithText(Btn, 'View all 3 steps');
    expect(all, findsOneWidget);

    await tester.tap(all);
    await tester.pump();
    expect(find.text('Step 1'), findsOneWidget);
    expect(find.text('Step 3'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
  });

  testWidgets('the running count shares the footer with Show fewer steps', (
    tester,
  ) async {
    final tasks = _steps([
      'completed',
      'in_progress',
      'pending',
      'pending',
      'pending',
      'pending',
    ]);
    var shown = 0;
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 1, total: 6)),
      runningCount: 2,
      onShowSubagents: () => shown++,
    );

    expect(find.widgetWithText(Btn, 'View all 6 steps'), findsOneWidget);
    expect(find.widgetWithText(Btn, '2 running'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, 'View all 6 steps'));
    await tester.pump();
    expect(find.text('Step 6'), findsOneWidget);
    // Expanding keeps the count and still offers the way back.
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
    expect(find.widgetWithText(Btn, '2 running'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, '2 running'));
    await tester.pump();
    expect(shown, 1);

    await tester.tap(find.widgetWithText(Btn, 'Show fewer steps'));
    await tester.pump();
    expect(find.text('Step 6'), findsNothing);
    expect(find.widgetWithText(Btn, 'View all 6 steps'), findsOneWidget);
  });

  testWidgets('a completed plan with a count expands to Show fewer steps', (
    tester,
  ) async {
    final tasks = _steps(['completed', 'completed']);
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 2, total: 2)),
      runningCount: 1,
      onShowSubagents: () {},
    );

    expect(find.widgetWithText(Btn, 'View all 2 steps'), findsOneWidget);
    expect(find.widgetWithText(Btn, '1 running'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, 'View all 2 steps'));
    await tester.pump();
    expect(find.text('Step 1'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
    expect(find.widgetWithText(Btn, '1 running'), findsOneWidget);
  });

  testWidgets('expansion survives updates and resets on another session', (
    tester,
  ) async {
    final tasks = _steps([
      'completed',
      'in_progress',
      'pending',
      'pending',
      'pending',
      'pending',
      'pending',
      'pending',
      'pending',
    ]);
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 1, total: 9)),
      session: 's-1',
    );
    await tester.tap(find.widgetWithText(Btn, 'View all 9 steps'));
    await tester.pump();
    expect(find.text('Step 9'), findsOneWidget);

    // An update of the same session keeps the person's expansion.
    final updated = _steps([
      'completed',
      'completed',
      'in_progress',
      'pending',
      'pending',
      'pending',
      'pending',
      'pending',
      'pending',
    ]);
    await pumpPlan(
      tester,
      _overview(_band(updated, done: 2, total: 9)),
      session: 's-1',
    );
    expect(find.text('2 of 9 done'), findsOneWidget);
    expect(find.text('Step 1'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);

    // A different session resets the expansion.
    await pumpPlan(
      tester,
      _overview(_band(updated, done: 2, total: 9)),
      session: 's-2',
    );
    expect(find.text('Step 1'), findsNothing);
    expect(find.text('Step 9'), findsNothing);
    expect(find.widgetWithText(Btn, 'View all 9 steps'), findsOneWidget);
  });

  testWidgets('a completed update folds automatically when never opened', (
    tester,
  ) async {
    await pumpPlan(
      tester,
      _overview(_band(_steps(['completed', 'in_progress']), done: 1, total: 2)),
      expanded: true,
    );
    expect(find.text('Step 1'), findsOneWidget);

    await pumpPlan(
      tester,
      _overview(_band(_steps(['completed', 'completed']), done: 2, total: 2)),
      expanded: true,
    );
    expect(find.text('Step 1'), findsNothing);
    expect(find.text('2 of 2 done'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'View all 2 steps'), findsOneWidget);
  });

  testWidgets('expanded rows wrap, show timing and open the recorded beat', (
    tester,
  ) async {
    final opened = <String>[];
    final tasks = [
      _task('Read the fixtures', 'completed', ref: 'step:1', workMs: 2500),
      _task('Write the new file', 'pending', ref: 'step:2', workMs: 40000),
      _task('No recorded beat', 'pending'),
    ];
    await pumpPlan(
      tester,
      _overview(
        _band(tasks, done: 1, total: 3),
        beats: const ['step:1', 'step:2'],
      ),
      expanded: true,
      onOpenTask: opened.add,
    );

    expect(find.text('2.5s'), findsOneWidget);
    expect(find.text('40s'), findsOneWidget);

    // A task with a ref opens its first recorded beat.
    await tester.tap(find.text('Read the fixtures'));
    await tester.pump();
    expect(opened, ['step:1']);

    // A task with no ref is plain text: a tap opens nothing.
    await tester.tap(find.text('No recorded beat'), warnIfMissed: false);
    await tester.pump();
    expect(opened, ['step:1']);

    // Keyboard return on the selected task opens it too.
    final row = find.ancestor(
      of: find.text('Write the new file'),
      matching: find.byType(Surface),
    );
    final focus = Focus.of(
      tester.element(
        find.descendant(of: row, matching: find.byType(Row)).first,
      ),
    );
    focus.requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(opened, ['step:1', 'step:2']);
  });

  testWidgets('a missing callback leaves every step plain text', (
    tester,
  ) async {
    final tasks = [_task('Read the fixtures', 'pending', ref: 'step:1')];
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 0, total: 1), beats: const ['step:1']),
      expanded: true,
    );

    expect(find.text('Read the fixtures'), findsOneWidget);
    expect(find.byType(Surface), findsNothing);
  });

  testWidgets('a ref naming no recorded beat is plain text', (tester) async {
    final opened = <String>[];
    final tasks = [
      _task('Read the fixtures', 'pending', ref: 'step:1'),
      _task('A beat nobody recorded', 'pending', ref: 'step:missing'),
    ];
    await pumpPlan(
      tester,
      _overview(_band(tasks, done: 0, total: 2), beats: const ['step:1']),
      expanded: true,
      onOpenTask: opened.add,
    );

    // The recorded beat is a link; the missing one is plain text, never a
    // tappable no-op.
    expect(find.text('A beat nobody recorded'), findsOneWidget);
    final missing = find.ancestor(
      of: find.text('A beat nobody recorded'),
      matching: find.byType(Surface),
    );
    expect(missing, findsNothing);

    await tester.tap(find.text('A beat nobody recorded'), warnIfMissed: false);
    await tester.pump();
    expect(opened, isEmpty);

    await tester.tap(find.text('Read the fixtures'));
    await tester.pump();
    expect(opened, ['step:1']);
  });
}
