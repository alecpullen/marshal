import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/ui/factory/work_item_header.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show WorkItemView, adoptHeadLabel, retryLabel;
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';
import '../../support/screens.dart'
    show resumedWorkerItem, reviewingBesideChecksItem;

/// A work item's thread (F6 decisions 4–6): its strip, its activity, and its
/// five tabs, each read without a bridge.
Future<void> openActivity(WidgetTester tester) async {
  await tester.tap(find.byTooltip('More actions'));
  await tester.pumpAndSettle();
  await tester.tap(find.text('Activity'));
  await tester.pumpAndSettle();
}

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryCI ci() => FactoryCI.fromJson({
    'headSha': 'head-1',
    'checks': [
      {
        'key': {'kind': 'check_run', 'name': 'test', 'appId': 7},
        'id': 'check-test',
        'sha': 'head-1',
        'status': 'completed',
        'conclusion': 'success',
        'url': '',
        'logTail': '',
        'observedAt': '2026-11-17T11:00:00Z',
      },
      {
        'key': {'kind': 'check_run', 'name': 'build', 'appId': 7},
        'id': 'check-build',
        'sha': 'head-1',
        'status': 'completed',
        'conclusion': 'failure',
        'url': '',
        'logTail': '',
        'observedAt': '2026-11-17T11:00:00Z',
      },
    ],
    'complete': true,
    'observedAt': '2026-11-17T11:00:00Z',
  });

  FactoryReport review() => FactoryReport.fromJson({
    'operationId': 'effect-reviewer',
    'outcome': 'findings',
    'summary': 'One finding.',
    'question': '',
    'reason': '',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'inputsAccessible': true,
    'findings': [
      {
        'severity': 'minor',
        'path': 'app/lib/src/ui/factory/work_item_screen.dart',
        'line': 42,
        'title': 'Name the stage in words as well as the strip',
      },
    ],
  });

  FactoryRound round() => FactoryRound.fromJson({
    'number': 1,
    'approvalRevision': 1,
    'implementEffectId': 'effect-implementer',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'treeSha': 'tree-1',
    'ci': ci().toJson(),
    'implementation': null,
    'review': review().toJson(),
    'startedAt': '2026-11-17T11:00:00Z',
    'finishedAt': '2026-11-17T11:30:00Z',
  });

  FactoryEffect effect() => FactoryEffect.fromJson({
    'outcome': null,
    'id': 'effect-implementer',
    'kind': 'implement',
    'status': 'done',
    'workerRole': 'implementer',
    'round': 1,
    'approvalRevision': 1,
    'worker': null,
    'expectedHead': 'head-1',
    'expectedBase': 'base-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  FactoryDecision decision() => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': 'question',
    'question': 'Which inspection does the inspector show?',
    'reason': 'the plan names both',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  FactoryItem item({
    String state = 'reviewing',
    String stage = '',
    List<FactoryRound> rounds = const [],
    int version = 1,
    FactoryDecision? pending,
    List<FactoryPR> prs = const [],
  }) => factoryItem(
    state: state,
    stage: stage,
    rounds: rounds,
    version: version,
    decision: pending,
    prs: prs,
    workers: [factoryWorker(agentId: 'agent-imp', role: 'implementer')],
    effects: [effect()],
    history: [
      factoryEvent(1, 'created', 'the draft was created'),
      factoryEvent(
        2,
        'implement_started',
        'the implementer started',
        effectId: 'effect-implementer',
      ),
      factoryEvent(3, 'review_completed', 'the reviewer answered'),
    ],
  );

  Future<void> pump(WidgetTester tester, FactoryItem subject) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', subject),
      now: now,
      pulls: const [],
    ),
    width: 1000,
    height: 2000,
  );

  Future<void> openTab(WidgetTester tester, String label) async {
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text(label)),
    );
    await tester.pump();
  }

  /// One pump of the screen, with the whole tree the same every time so the
  /// State survives a re-pump: [subject] and [center] vary, nothing else.
  Future<void> show(
    WidgetTester tester,
    FactoryItem subject, {
    Widget? center,
    Future<void> Function(String answer)? onAnswer,
    VoidCallback? onProposeChange,
    double width = 1000,
    double height = 2000,
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', subject),
      now: now,
      pulls: const [],
      center: center,
      onBack: () {},
      onAnswer: onAnswer,
      onProposeChange: onProposeChange,
    ),
    width: width,
    height: height,
  );

  /// The words in the answer field.
  String answerText(WidgetTester tester) =>
      tester.widget<EditableText>(find.byType(EditableText)).controller.text;

  testWidgets('the meta line shows the stage', (tester) async {
    await pump(tester, item(state: 'reviewing'));
    final marker = tester.widget<StageMarker>(find.byType(StageMarker));
    expect(marker.stages, 5);
    expect(marker.current, 3);
    expect(marker.status, Status.running);
    expect(marker.tooltip, 'Reviewing');
    // No stage labels: the meta line words the stage (D6, D11).
    expect(find.text('Reviewing'), findsOneWidget);
  });

  testWidgets('an item waiting on CI is at the Checks step, not Review', (
    tester,
  ) async {
    await pump(tester, item(state: 'checking'));
    final marker = tester.widget<StageMarker>(find.byType(StageMarker));
    expect(marker.current, 2);
    expect(marker.tooltip, 'Waiting for checks');
    expect(marker.status, Status.running);
    expect(find.text('Waiting for checks'), findsOneWidget);
  });

  testWidgets('end state is a word, not a stage', (tester) async {
    await pump(tester, item(state: 'stopped', stage: 'ready'));
    final marker = tester.widget<StageMarker>(find.byType(StageMarker));
    // The stage the item reached is still the one it is drawn at.
    expect(marker.current, 4);
    // Stopping, stopped and closed are words in the title row's chip.
    expect(
      tester.widget<WorkItemHeader>(find.byType(WorkItemHeader)).chip,
      'Paused',
    );
    expect(find.text('Paused'), findsOneWidget);
  });

  testWidgets("an item's header says what its group says", (tester) async {
    await pump(tester, item(state: 'ready'));
    expect(
      tester.widget<WorkItemHeader>(find.byType(WorkItemHeader)).chip,
      'Ready to merge',
    );

    await pump(tester, item(state: 'needs_input', pending: decision()));
    expect(
      tester.widget<WorkItemHeader>(find.byType(WorkItemHeader)).chip,
      'Needs you',
    );
  });

  testWidgets('the full history names who acted', (tester) async {
    await pump(tester, item());
    // The property column's activity says what happened; who acted is one tap
    // away, in the full history (D13).
    await openActivity(tester);
    expect(find.text('You'), findsWidgets);
    expect(find.text('The implementer'), findsWidgets);
    expect(find.text('the implementer started'), findsWidgets);
    expect(find.text('the reviewer answered'), findsWidgets);
  });

  testWidgets('the Plan tab reads the approved plan and its settings', (
    tester,
  ) async {
    await pump(tester, item());
    await openTab(tester, 'Plan');
    expect(find.textContaining('Task 1'), findsWidgets);
    expect(find.text('Target branch'), findsOneWidget);
    expect(find.text('main'), findsOneWidget);
  });

  testWidgets('the plan is drawn as Markdown', (tester) async {
    await pump(tester, item());
    await openTab(tester, 'Plan');

    // A plan is prose its reader scans by its headings, so it is drawn with
    // the kit's Markdown rather than as the bytes it was approved as.
    expect(
      find.text('Task 1'),
      findsOneWidget,
      reason: 'the heading is read as a heading, not as its markup',
    );
    expect(
      find.textContaining('##'),
      findsNothing,
      reason: 'no line of the plan shows its Markdown syntax',
    );
  });

  testWidgets('the Agents table lists each worker by role', (tester) async {
    await pump(tester, item());
    // The table is in the Overview, not a tab of its own (D11).
    expect(find.text('The implementer'), findsOneWidget);
    expect(
      find.text('agent-imp'),
      findsNothing,
      reason: 'the Model column shows a model, never an agent id',
    );
    // The word is the one the item's own effect supports, not "Working" by
    // default.
    expect(find.text('Finished'), findsOneWidget);
    expect(find.text('Working'), findsNothing);
  });

  testWidgets('the Agents table calls a resumed worker Working', (
    tester,
  ) async {
    await pump(tester, resumedWorkerItem());
    // The state is the newest effect of the worker's role, not the spawn that
    // completed long ago (resumed-worker-transcript).
    expect(find.text('Working'), findsOneWidget);
    expect(find.text('Finished'), findsNothing);
  });

  testWidgets('the Checks tab shows the observed checks and the review', (
    tester,
  ) async {
    await pump(tester, item(rounds: [round()]));
    await openTab(tester, 'Checks');
    expect(find.text('test'), findsOneWidget);
    expect(find.text('build'), findsOneWidget);
    // A finished failure is the kit's failed state, never a pending mark.
    final strip = tester.widget<CheckStrip>(find.byType(CheckStrip));
    expect(strip.checks.map((check) => check.state), [
      CheckState.passed,
      CheckState.failed,
    ]);
    expect(
      find.text('Name the stage in words as well as the strip'),
      findsOneWidget,
    );
  });

  testWidgets('the Changes tab says the change is not being read', (
    tester,
  ) async {
    await pump(tester, item());
    await openTab(tester, 'Changes');
    // The host passed no changes widget, so the tab says the branch is not
    // read rather than claiming the host is down (§7): it is planned, never
    // drawn as working and offering no control.
    expect(
      find.text('This Studio does not read a work item’s branch yet.'),
      findsOneWidget,
    );
    expect(find.textContaining('unreachable'), findsNothing);
    expect(find.textContaining('Last seen'), findsNothing);
    expect(
      tester
          .widget<StateMessage>(
            find.byWidgetPredicate(
              (widget) =>
                  widget is StateMessage && widget.kind == StateKind.planned,
            ),
          )
          .kind,
      StateKind.planned,
    );
  });

  testWidgets('the Changes tab offers no retry its host gave it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item()),
        now: now,
        pulls: const [],
        onRetry: () {},
      ),
      width: 1000,
      height: 2000,
    );
    await openTab(tester, 'Changes');
    // Re-reading the item cannot fill the slot the host left empty, so a host
    // that wired a retry still gets the planned row and no button (§7).
    expect(find.text('Read the item again'), findsNothing);
    expect(
      find.text('This Studio does not read a work item’s branch yet.'),
      findsOneWidget,
    );
  });

  testWidgets('pull requests show under changes', (tester) async {
    await pump(tester, item());
    // Pull requests are under the Changes tab (D11).
    await openTab(tester, 'Changes');
    expect(
      find.text(
        'No pull request yet: one appears once the work reaches a push.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('the inspector offers a work item its five tabs', (tester) async {
    await pump(tester, item());
    final tabs = tester.widget<Tabs>(find.byType(Tabs));
    expect(tabs.tabs.map((tab) => tab.label), [
      'Overview',
      'Transcript',
      'Changes',
      'Checks',
      'Plan',
    ]);
    // The tab set is the work item's, not the agent's (F6 decision 6).
    expect(
      tabs.tabs.any((tab) => tab.label == 'Files'),
      isFalse,
      reason: 'a work item has no file browser: its change is the Changes tab',
    );
  });

  testWidgets('the tabs sit under the header, and the plan is one tap away', (
    tester,
  ) async {
    await show(tester, item(), onProposeChange: () {}, height: 2400);

    final tabs = find.byType(Tabs);
    expect(tabs, findsOneWidget);
    expect(
      tester.getTopLeft(find.byType(WorkItemHeader)).dy,
      lessThan(tester.getTopLeft(tabs).dy),
      reason: 'the header leads the tabs',
    );
    // The tabs are seen without scrolling (D11).
    expect(
      tester.getTopLeft(tabs).dy,
      lessThan(600),
      reason: 'the tabs sit right under the header',
    );

    // The reference is still one tap away, and revising the plan is still
    // reachable.
    await openTab(tester, 'Plan');
    expect(find.text('Propose a change'), findsOneWidget);
  });

  testWidgets('the menu\u2019s Activity opens every entry, newest '
      'first', (tester) async {
    // Eight events, so the page has more than it shows.
    await show(
      tester,
      factoryItem(
        history: [
          for (var i = 1; i <= 8; i++)
            factoryEvent(i, 'noted', 'entry $i', at: '2026-11-17T09:0$i:00Z'),
        ],
      ),
      height: 2400,
    );

    // None of it is on the page; the menu opens it.
    expect(find.text('entry 8'), findsNothing);
    await openActivity(tester);
    // The sheet is the only place every entry is drawn, in full.
    final inSheet = find.descendant(
      of: find.byType(Sheet),
      matching: find.byType(ActivityRow),
    );
    expect(tester.widgetList<ActivityRow>(inSheet).length, 8);
    expect(tester.widget<ActivityRow>(inSheet.first).text, 'entry 8');
  });

  testWidgets('the page draws no history block of its own', (tester) async {
    await show(tester, item(), height: 2400);
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Label && widget.text == 'Activity',
      ),
      findsNothing,
    );
    expect(find.text('the implementer started'), findsNothing);
  });

  testWidgets('a typed answer survives polling and a worker drill-in', (
    tester,
  ) async {
    var answers = 0;
    await show(
      tester,
      item(pending: decision()),
      onAnswer: (_) async => answers++,
    );
    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    expect(answerText(tester), 'the rounds');

    // The store polls: the item moves to a new version and the body rebuilds
    // under the field. The ask card stays mounted here, so this half alone
    // would also pass with a card-owned controller; the drill-in below is the
    // proof that the draft outlives the card.
    await show(
      tester,
      item(version: 2, pending: decision()),
      onAnswer: (_) async => answers++,
    );
    await tester.pump();
    expect(answerText(tester), 'the rounds', reason: 'a poll keeps the draft');

    // A worker's own conversation replaces the body, then goes back.
    await show(
      tester,
      item(version: 2, pending: decision()),
      center: const Text('worker'),
      onAnswer: (_) async => answers++,
    );
    await tester.pump();
    expect(find.text('worker'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);

    await show(
      tester,
      item(version: 2, pending: decision()),
      onAnswer: (_) async => answers++,
    );
    await tester.pump();
    expect(answerText(tester), 'the rounds', reason: 'the drill-in keeps it');

    expect(answers, 0, reason: 'nothing was decided for the person');
  });

  testWidgets('a decision still posts the person\u2019s exact words', (
    tester,
  ) async {
    final posted = <String>[];
    await show(
      tester,
      item(pending: decision()),
      onAnswer: (answer) async => posted.add(answer),
    );
    expect(posted, isEmpty, reason: 'nothing is answered for the person');

    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    expect(posted, isEmpty, reason: 'typing is not taking the action');

    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(posted, ['the rounds'], reason: 'the words are sent as written');
  });

  testWidgets('going on without the checks sends its label', (tester) async {
    final posted = <String>[];
    final pending = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'checks_cannot_report',
      'question': '',
      'reason':
          'This plan requires checks that this project\u2019s Git host cannot '
          'report: check_run build. They can never arrive.',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T11:00:00Z',
      'personOnly': true,
      'choices': [
        {
          'label': 'Go on without these checks',
          'detail': 'Every other check still has to pass',
          'recommended': true,
        },
        {'label': 'Stop'},
      ],
    });
    await show(
      tester,
      item(state: 'checking', pending: pending),
      onAnswer: (answer) async => posted.add(answer),
    );
    expect(find.text('These checks can never arrive'), findsOneWidget);
    expect(find.text('Go on without these checks'), findsOneWidget);
    expect(find.text('Stop'), findsOneWidget);
    expect(
      find.byType(EditableText),
      findsNothing,
      reason: 'the two choices are the card\u2019s actions, not a typed reply',
    );

    await tester.tap(find.text('Go on without these checks'));
    await tester.pump();
    expect(posted, ['Go on without these checks']);
  });

  testWidgets('leaving the item while an answer sends does not use a disposed '
      'draft', (tester) async {
    final gate = Completer<void>();
    await show(tester, item(pending: decision()), onAnswer: (_) => gate.future);
    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(find.text('Sending…'), findsOneWidget);

    // The person leaves the item: its screen and draft are disposed while the
    // command is still in flight.
    await pumpKit(tester, const SizedBox.shrink());
    gate.complete();
    await tester.pump();

    expect(
      tester.takeException(),
      isNull,
      reason: 'the finished command must not notify a disposed draft',
    );
  });

  testWidgets('a phone sees the tabs without scrolling', (tester) async {
    await show(
      tester,
      item(),
      onProposeChange: () {},
      width: 390,
      height: 2600,
    );
    final tabs = find.byType(Tabs);
    expect(tabs, findsOneWidget);
    expect(
      tester.getTopLeft(tabs).dy,
      lessThan(390),
      reason: 'the tabs sit right under the header on a narrow window too',
    );
    // The Plan tab still holds the revision entry.
    await openTab(tester, 'Plan');
    expect(find.text('Propose a change'), findsOneWidget);
  });

  testWidgets('an item a daemon update holds is waiting, not running', (
    tester,
  ) async {
    final held = item(state: 'implementing');
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', held, held: true),
        now: now,
        pulls: const [],
      ),
      width: 1000,
      height: 2000,
    );
    final marker = tester.widget<StageMarker>(find.byType(StageMarker));
    expect(marker.current, 1);
    expect(marker.status, Status.idle);
    expect(
      tester.widget<WorkItemHeader>(find.byType(WorkItemHeader)).chip,
      'Waiting for the daemon update',
    );
    expect(find.text('Waiting for the daemon update'), findsOneWidget);

    // The same item with nothing holding it is running, so the difference is
    // the hold and not the state.
    await pump(tester, held);
    expect(
      tester.widget<StageMarker>(find.byType(StageMarker)).status,
      Status.running,
    );
  });

  /// A decision of [kind], as the bridge records it.
  FactoryDecision decisionOf(String kind) => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': kind,
    'question': '',
    'reason': 'the head is not the one the journal recorded',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  testWidgets(
    'an ownership conflict offers adopting the head beside retrying',
    (tester) async {
      final conflicted = item(
        state: 'needs_input',
        pending: decisionOf('conflict'),
        prs: [factoryPR()],
      );
      await pumpKit(
        tester,
        WorkItemScreen(
          item: WorkItemView.of('local', conflicted),
          now: now,
          pulls: const [],
          // A host that cannot adopt draws no adoption, so this one can.
          onAdoptHead: (_) async {},
        ),
        width: 1000,
        height: 2000,
      );

      // The card answers the conflict: the retry keeps the primary, and the
      // adoption is the second, plainer answer (web/bridge/factory_adopt_head.go).
      expect(find.text(retryLabel), findsOneWidget);
      expect(find.text(adoptHeadLabel), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, adoptHeadLabel)).primary,
        isFalse,
        reason: 'the card has one primary action, and it is the retry',
      );
    },
  );

  testWidgets('a conflict with no pull request is offered no adoption', (
    tester,
  ) async {
    // The bridge refuses an adoption for an item with no pull request whose
    // head it could adopt, so the card does not offer one (§7).
    await pump(
      tester,
      item(state: 'needs_input', pending: decisionOf('conflict')),
    );

    expect(find.text(adoptHeadLabel), findsNothing);
    expect(find.text(retryLabel), findsOneWidget);
  });

  testWidgets('a failure is offered no adoption', (tester) async {
    await pump(
      tester,
      item(
        state: 'needs_input',
        pending: decisionOf('worker_failed'),
        prs: [factoryPR()],
      ),
    );

    expect(
      find.text(adoptHeadLabel),
      findsNothing,
      reason: 'an adoption answers an ownership conflict, not a failure',
    );
  });

  // The reviewer starts when the factory pushes, so the checks of the head it
  // reads can still be running: the item says both (design C3, decision 5).
  testWidgets('a reviewing item says its checks are running too', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', reviewingBesideChecksItem()),
        now: now,
        pulls: const [],
      ),
      width: 1000,
      height: 2000,
    );

    expect(find.textContaining('Reviewing · checks running'), findsOneWidget);
    expect(find.text('Reviewing'), findsNothing);
  });
}
