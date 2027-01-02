import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/agents_tab.dart';
import 'package:marshal_app/src/ui/factory/overview_sections.dart';
import 'package:marshal_app/src/ui/factory/plan_change_card.dart';
import 'package:marshal_app/src/ui/factory/work_item_header.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/floor/parked_transcript_body.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';
import '../../support/overview_fixtures.dart';
import '../../support/pulls.dart';

/// The work item page (D11–D13): the priority row, the tabs, the Overview
/// and its Why region, the plan checklist and the Agents table.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItem item({
    String state = 'implementing',
    String? priority,
    DateTime? updatedAt,
    String? plan,
    List<FactoryWorker> workers = const [],
    List<FactoryRound> rounds = const [],
    List<FactoryPR> prs = const [],
    List<FactoryEffect> effects = const [],
    FactoryDecision? decision,
  }) => factoryItem(
    id: 'wo-item',
    title: 'Restack the capture branch',
    state: state,
    project: '/home/u/marshal',
    priority: priority,
    updatedAt: updatedAt,
    plan: plan ?? '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
    workers: workers,
    rounds: rounds,
    prs: prs,
    effects: effects,
    decision: decision,
  );

  FactoryCI ci({int checks = 1}) => FactoryCI.fromJson({
    'headSha': 'head-1',
    'checks': [
      for (var i = 0; i < checks; i++)
        {
          'key': {'kind': 'check_run', 'name': 'check $i', 'appId': 7},
          'id': 'check-$i',
          'sha': 'head-1',
          'status': 'completed',
          'conclusion': 'success',
          'url': '',
          'logTail': '',
          'observedAt': '2026-12-12T11:00:00Z',
        },
    ],
    'complete': true,
    'observedAt': '2026-12-12T11:00:00Z',
  });

  FactoryDecision stop(String kind, String reason) => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': kind,
    'question': '',
    'reason': reason,
    'effectId': 'effect-1',
    'createdAt': '2026-12-12T11:00:00Z',
  });

  FactoryRevisionProposal proposal() => FactoryRevisionProposal.fromJson({
    'id': 'rev-plan-change',
    'version': 3,
    'baseRevision': 1,
    'baseHash': 'hash-1',
    'plan': '## Task 1\nRead the item.\n## Task 2\nShip it later.\n',
    'spec': 'Ship the work item thread.',
    'candidateHash': 'candidate-rev-plan-change',
    'createdBy': 'studio',
    'autoAssess': true,
    'status': 'awaiting_authorization',
    'assessmentState': 'unavailable',
    'createdAt': '2026-12-12T10:10:00Z',
    'updatedAt': '2026-12-12T10:10:00Z',
  });

  Widget screen(
    FactoryItem item, {
    FactoryItemStatus? status,
    List<FactoryItem> items = const [],
    ValueChanged<FactoryPriority>? onSetPriority,
    void Function(String itemID)? onOpenItem,
    void Function(WorkItemWorker worker)? onOpenWorker,
    List<PullView> pulls = const [],
    List<WorkerAskView> workerAsks = const [],
    Widget? changes,
    StateKind? state,
    ParkedTranscriptStore Function(String host, String agentId)?
    parkedTranscriptFor,
    String? Function(String threadID)? planChangeThreadTitle,
    void Function(String threadID)? onOpenPlanChangeThread,
    String? insideThreadID,
    StackMergeModel Function(String itemID)? stackMergeFor,
  }) => WorkItemScreen(
    item: WorkItemView.of(
      'strix',
      item,
      items: items,
      status: status,
      now: now,
    ),
    state: state,
    stackMergeFor: stackMergeFor,
    now: now,
    changes: changes,
    pulls: pulls,
    workerAsks: workerAsks,
    planChangeThreadTitle: planChangeThreadTitle,
    onOpenPlanChangeThread: onOpenPlanChangeThread,
    insideThreadID: insideThreadID,
    onSetPriority: onSetPriority,
    onOpenItem: onOpenItem,
    onOpenWorker: onOpenWorker,
    parkedTranscriptFor: parkedTranscriptFor,
  );

  Future<void> openTab(WidgetTester tester, String label) async {
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text(label)),
    );
    await tester.pump();
  }

  testWidgets('an active item offers the priority picker', (tester) async {
    final picked = <FactoryPriority>[];
    await pumpKit(
      tester,
      screen(item(), onSetPriority: picked.add),
      width: 1000,
      height: 2400,
    );

    // The priority row labels itself and the anchor shows the tier in force.
    expect(find.text('Priority'), findsOneWidget);
    expect(find.text('Normal'), findsOneWidget);

    await tester.tap(find.text('Normal'));
    await tester.pump();
    await tester.tap(find.text('High'));
    await tester.pump();

    expect(picked, [FactoryPriority.high]);
  });

  testWidgets('a closed or discarded item shows its priority read-only', (
    tester,
  ) async {
    for (final state in ['closed', 'stopped', 'discarded']) {
      await pumpKit(
        tester,
        screen(
          item(state: state, priority: 'urgent'),
          status: factoryStatusOf(
            'wo-item',
            priority: 'urgent',
            effectivePriority: 'urgent',
          ),
          onSetPriority: (_) {},
        ),
        width: 1000,
        height: 2400,
      );

      expect(find.byType(Menu), findsOneWidget, reason: state);
      expect(
        find.widgetWithText(Btn, 'Urgent'),
        findsNothing,
        reason: 'the priority is a read-only fact in state $state',
      );
      expect(
        find.text('Urgent'),
        findsOneWidget,
        reason: 'the read-only fact in state $state',
      );
    }
  });

  testWidgets('an inherited tier links to the donor that raised it', (
    tester,
  ) async {
    final donor = factoryItem(
      id: 'wo-donor',
      title: 'Urgent fix',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final opened = <String>[];
    final target = item();
    await pumpKit(
      tester,
      screen(
        target,
        items: [target, donor],
        status: factoryStatusOf(
          'wo-item',
          priority: 'normal',
          effectivePriority: 'urgent',
          inheritedFrom: 'wo-donor',
        ),
        onSetPriority: (_) {},
        onOpenItem: opened.add,
      ),
      width: 1000,
      height: 2400,
    );

    expect(find.text('Urgent'), findsOneWidget);
    expect(find.text('Inherited from'), findsOneWidget);

    await tester.tap(find.text('Urgent fix'));
    await tester.pump();
    expect(opened, ['wo-donor']);
  });

  testWidgets('changes tab without a changes widget says it is not read', (
    tester,
  ) async {
    await pumpKit(tester, screen(item()), width: 1000, height: 2400);

    await tester.tap(find.text('Changes'));
    await tester.pumpAndSettle();

    // A host that passes no changes widget says the change is not being read:
    // never that the host is down, and never an age of "now".
    expect(
      find.text('This Studio does not read a work item’s branch yet.'),
      findsOneWidget,
    );
    expect(find.textContaining('unreachable'), findsNothing);
    expect(find.textContaining('Last seen now ago'), findsNothing);
  });

  testWidgets('states show a real age and the host', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(updatedAt: now.subtract(const Duration(minutes: 4))),
        state: StateKind.unavailable,
      ),
      width: 1000,
      height: 2400,
    );

    // The unavailable state names the host and its real last-seen age.
    expect(find.text('strix is unreachable'), findsOneWidget);
    expect(find.text('Last seen 4m ago'), findsOneWidget);
    expect(find.text('Last seen now ago'), findsNothing);

    // The unauthorized state names the host rather than a bare "This Studio".
    await pumpKit(
      tester,
      screen(
        item(updatedAt: now.subtract(const Duration(minutes: 4))),
        state: StateKind.unauthorized,
      ),
      width: 1000,
      height: 2400,
    );
    expect(find.text('strix is signed out'), findsOneWidget);
    expect(find.text('This Studio is signed out'), findsNothing);
  });

  testWidgets('Overview is the first tab', (tester) async {
    await pumpKit(
      tester,
      screen(item(), onSetPriority: (_) {}),
      width: 1000,
      height: 2400,
    );

    final tabs = tester.widget<Tabs>(find.byType(Tabs));
    expect(tabs.tabs.first.label, 'Overview');
    expect(tabs.index, 0);
    // The Overview is what the item opens at: the Plan checklist is drawn
    // without opening a tab (D11).
    expect(find.byType(PlanChecklist), findsOneWidget);
  });

  testWidgets('changes and checks show counts', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(rounds: [factoryRound(ci: ci(checks: 2))]),
        pulls: [
          pullView(number: 412, factoryItem: 'wo-item'),
          pullView(number: 413, factoryItem: 'wo-item'),
        ],
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    final tabs = tester.widget<Tabs>(find.byType(Tabs));
    final byLabel = {for (final tab in tabs.tabs) tab.label: tab.count};
    // The Changes count is changed files, which this page was not given: the
    // two pull requests are not a count of them.
    expect(byLabel['Changes'], isNull);
    expect(byLabel['Checks'], 2);
  });

  testWidgets('pull requests show under changes', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(),
        pulls: [pullView(number: 412, factoryItem: 'wo-item')],
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    await openTab(tester, 'Changes');
    expect(find.text('Pull requests'), findsOneWidget);
    expect(find.text('#412'), findsOneWidget);
  });

  testWidgets('transcript shows a state message without a worker', (
    tester,
  ) async {
    await pumpKit(
      tester,
      screen(item(), onSetPriority: (_) {}),
      width: 1000,
      height: 2400,
    );

    await openTab(tester, 'Transcript');
    expect(find.text('No transcript yet'), findsOneWidget);
    expect(
      tester.widget<StateMessage>(find.byType(StateMessage)).kind,
      StateKind.empty,
    );
  });

  testWidgets('transcript draws the newest worker\u2019s stored transcript', (
    tester,
  ) async {
    final built = <(String, String)>[];
    await pumpKit(
      tester,
      screen(
        item(
          workers: [
            factoryWorker(agentId: 'agent-imp', sessionId: 'sess-imp'),
            factoryWorker(
              agentId: 'agent-rev',
              sessionId: 'sess-rev',
              role: 'reviewer',
            ),
          ],
        ),
        parkedTranscriptFor: (host, agentId) {
          built.add((host, agentId));
          return ParkedTranscriptStore.preset(
            status: ParkedTranscriptStatus.empty,
          );
        },
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    await openTab(tester, 'Transcript');
    expect(find.byType(ParkedTranscriptBody), findsOneWidget);
    expect(built, [('strix', 'agent-rev')]);
  });

  testWidgets('a stopped item leads with why', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(
          state: 'needs_input',
          decision: stop('worker_failed', 'the worker stopped'),
        ),
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    final why = find.byType(WhyBlock);
    expect(why, findsOneWidget);
    expect(find.text('Why it stopped'), findsOneWidget);
    expect(
      tester.getTopLeft(why).dy,
      lessThan(tester.getTopLeft(find.byType(PlanChecklist)).dy),
      reason: 'the Why region leads the Overview',
    );
  });

  testWidgets('a running item leads with the plan', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(workers: [factoryWorker(agentId: 'agent-imp')]),
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    expect(find.byType(WhyBlock), findsNothing);
    final plan = find.byType(PlanChecklist);
    expect(plan, findsOneWidget);
    expect(
      tester.getTopLeft(plan).dy,
      lessThan(tester.getTopLeft(find.byType(AgentsTab)).dy),
      reason: 'the Plan leads the Agents table',
    );
  });

  testWidgets('every worker ask is still shown', (tester) async {
    final ask = model.Ask(
      host: 'local',
      id: 'tc-9',
      sessionId: 'sess-rev',
      kind: model.AskKind.approval,
      thread: null,
      title: 'Subagent will use glm-5.3-flash. Approve?',
      body: '',
      actions: const [
        model.AskAction('Approve once', primary: true),
        model.AskAction('Deny'),
      ],
      since: now.subtract(const Duration(minutes: 20)),
      source: AskSource.fleet,
      scope: AskScope.everyone,
    );
    await pumpKit(
      tester,
      screen(
        item(),
        workerAsks: [(role: 'reviewer', ask: ask)],
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    expect(find.byType(WorkerAskCard), findsOneWidget);
    expect(
      find.text('Subagent will use glm-5.3-flash. Approve?'),
      findsOneWidget,
    );
  });

  testWidgets('a plan change waiting is shown before the plan', (tester) async {
    final subject = FactoryItem.fromJson({
      ...item().toJson(),
      'proposals': [proposal().toJson()],
    });
    await pumpKit(
      tester,
      screen(subject, onSetPriority: (_) {}),
      width: 1000,
      height: 2400,
    );

    final card = find.byType(PlanChangeCard);
    expect(card, findsOneWidget);
    expect(
      tester.getTopLeft(card).dy,
      lessThan(tester.getTopLeft(find.byType(PlanChecklist)).dy),
      reason: 'the plan change is decided before the plan is read',
    );
  });

  testWidgets('a plan change from a thread names and opens the thread', (
    tester,
  ) async {
    final subject = FactoryItem.fromJson({
      ...item().toJson(),
      'proposals': [
        {
          ...proposal().toJson(),
          'createdBy': 'thread:t-1',
          'reason': 'The first plan missed the cache.',
        },
      ],
    });
    String? opened;
    await pumpKit(
      tester,
      screen(
        subject,
        onSetPriority: (_) {},
        planChangeThreadTitle: (_) => 'Switching accounts',
        onOpenPlanChangeThread: (id) => opened = id,
      ),
      width: 1000,
      height: 2400,
    );

    expect(find.text('Proposed by Switching accounts'), findsOneWidget);
    await tester.tap(find.text('Proposed by Switching accounts'));
    await tester.pump();
    expect(opened, 't-1');
  });

  testWidgets('a stopped item keeps Why it stopped beside a waiting change', (
    tester,
  ) async {
    final subject = FactoryItem.fromJson({
      ...item(state: 'stopped').toJson(),
      'proposals': [proposal().toJson()],
    });
    final status = FactoryItemStatus(
      itemID: 'wo-item',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '',
      waitingSince: '2026-12-12T12:00:00Z',
      pendingRevision: FactoryPendingPlanChange.fromJson({
        'id': 'rev-plan-change',
        'version': 3,
        'baseRevision': 1,
        'baseHash': 'hash-1',
        'candidateHash': 'candidate-rev-plan-change',
        'createdBy': 'studio',
        'createdAt': '2026-12-12T10:10:00Z',
        'status': 'proposed',
        'assessmentState': 'unavailable',
      }),
    );
    await pumpKit(
      tester,
      screen(subject, status: status, onSetPriority: (_) {}),
      width: 1000,
      height: 2400,
    );

    expect(find.byType(PlanChangeCard), findsOneWidget);
    expect(find.text('Why it stopped'), findsOneWidget);
  });

  testWidgets('the plan checklist marks the stopped step', (tester) async {
    await pumpKit(
      tester,
      screen(
        item(
          state: 'stopped',
          decision: stop('worker_failed', 'the worker stopped'),
        ),
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    final checklist = tester.widget<PlanChecklist>(find.byType(PlanChecklist));
    expect(
      [for (final step in checklist.steps) step.state],
      [PlanStepState.stopped, PlanStepState.pending],
    );
  });

  testWidgets('an agent row opens its transcript', (tester) async {
    WorkItemWorker? opened;
    await pumpKit(
      tester,
      screen(
        item(workers: [factoryWorker(agentId: 'agent-imp')]),
        onOpenWorker: (worker) => opened = worker,
        onSetPriority: (_) {},
      ),
      width: 1000,
      height: 2400,
    );

    await tester.tap(find.text('The implementer'));
    await tester.pump();
    expect(opened?.agentID, 'agent-imp');
  });

  testWidgets('no one-fact cards remain', (tester) async {
    final subject = item(
      effects: [factoryEffect('implement')],
      prs: [factoryPR()],
    );
    final view = WorkItemView.of('strix', subject, now: now);
    final labels = [for (final row in view.now) row.name];
    expect(labels, isNotEmpty, reason: 'the fixture has Now facts');

    await pumpKit(
      tester,
      screen(subject, onSetPriority: (_) {}),
      width: 1000,
      height: 2400,
    );
    for (final label in labels) {
      expect(
        find.text(label),
        findsNothing,
        reason: 'the Now fact "$label" is not a card on the page',
      );
    }
  });

  testWidgets('the switch is off by default', (tester) async {
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.building,
        review: overviewReviewFixture(canChange: true),
        onSetReview: (_) async {},
      ),
      width: 1000,
      height: 2400,
    );
    expect(find.text('Skip the review if everything passes'), findsOneWidget);
    expect(tester.widget<Toggle>(find.byType(Toggle)).value, isFalse);
  });

  testWidgets('the switch sends the choice', (tester) async {
    bool? sent;
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.building,
        review: overviewReviewFixture(canChange: true),
        onSetReview: (value) async => sent = value,
      ),
      width: 1000,
      height: 2400,
    );
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.pump();
    expect(sent, isTrue);
  });

  testWidgets('a ready item cannot change it', (tester) async {
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.ready,
        review: overviewReviewFixture(skipIfClean: true, canChange: false),
        onSetReview: (_) async {},
      ),
      width: 1000,
      height: 2400,
    );
    expect(
      find.text('This cannot change once the item is ready.'),
      findsOneWidget,
    );
    expect(tester.widget<Toggle>(find.byType(Toggle)).onChanged, isNull);
  });

  testWidgets('a skipped round says it was not reviewed', (tester) async {
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.review,
        review: overviewReviewFixture(
          skipIfClean: true,
          canChange: true,
          line: 'Not reviewed, by your choice.',
        ),
        onSetReview: (_) async {},
      ),
      width: 1000,
      height: 2400,
    );
    expect(find.text('Not reviewed, by your choice.'), findsOneWidget);
  });

  testWidgets('an older daemon shows no Review part', (tester) async {
    await pumpKit(
      tester,
      overviewScreen(OverviewStage.building),
      width: 1000,
      height: 2400,
    );
    expect(find.text('Skip the review if everything passes'), findsNothing);
  });

  testWidgets('the two switches of a draft send one change at a time', (
    tester,
  ) async {
    final gate = Completer<void>();
    var reviewed = 0;
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.review,
        item: factoryItem(
          id: 'wo-overview',
          title: 'A draft',
          state: 'draft',
          plan: '## Task 1: one\nDo it.\n',
        ),
        review: overviewReviewFixture(canChange: true),
        onSetReview: (_) => gate.future,
        onReview: () => reviewed++,
      ),
      width: 1000,
      height: 2400,
    );
    // The switch is drawn in the draft's card and in the page's Review part.
    expect(find.byType(OverviewReview), findsNWidgets(2));
    final pageToggle = find.descendant(
      of: find.byType(OverviewReview).last,
      matching: find.byType(Toggle),
    );
    await tester.tap(pageToggle);
    await tester.pump();
    final cardToggle = find.descendant(
      of: find.byType(AskCard),
      matching: find.byType(Toggle),
    );
    expect(tester.widget<Toggle>(cardToggle).onChanged, isNull);
    // Opening the review is not an approval, so it does not wait.
    await tester.tap(find.widgetWithText(Btn, 'Review').first);
    await tester.pump();
    expect(reviewed, 1);
    gate.complete();
    await tester.pump();
  });

  testWidgets('a refused switch goes back and says why', (tester) async {
    await pumpKit(
      tester,
      overviewScreen(
        OverviewStage.building,
        review: overviewReviewFixture(canChange: true),
        onSetReview: (_) async => throw Exception('The daemon refused it.'),
      ),
      width: 1000,
      height: 2400,
    );
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    await tester.pump();
    expect(tester.widget<Toggle>(find.byType(Toggle)).value, isFalse);
    expect(find.textContaining('The daemon refused it.'), findsOneWidget);
  });

  testWidgets('the switch keeps its choice until the daemon answers', (
    tester,
  ) async {
    final gate = Completer<void>();
    var review = overviewReviewFixture(canChange: true);
    late StateSetter rebuild;
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          rebuild = setState;
          return OverviewReview(review: review, onChanged: (_) => gate.future);
        },
      ),
      width: 1000,
      height: 2400,
    );
    await tester.tap(find.byType(Toggle));
    await tester.pump();
    expect(tester.widget<Toggle>(find.byType(Toggle)).value, isTrue);
    gate.complete();
    await tester.pump();
    // The send answered, but the overview has not carried the new choice yet:
    // the switch keeps showing what the person chose.
    expect(tester.widget<Toggle>(find.byType(Toggle)).value, isTrue);
    rebuild(() => review = overviewReviewFixture(skipIfClean: true));
    await tester.pump();
    expect(tester.widget<Toggle>(find.byType(Toggle)).value, isTrue);
  });

  Future<void> openMenu(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions'));
    await tester.pumpAndSettle();
  }

  testWidgets('the page does not show the item\u2019s ID or branch', (
    tester,
  ) async {
    for (final width in [1440.0, 390.0]) {
      await pumpKit(tester, screen(item()), width: width, height: 2400);
      expect(find.text('wo-item'), findsNothing, reason: '$width');
      expect(find.text('factory/wo-item'), findsNothing, reason: '$width');
      expect(find.text('Branch'), findsNothing, reason: '$width');
    }
  });

  testWidgets('the menu copies the ID', (tester) async {
    await pumpKit(tester, screen(item()), width: 1440, height: 2400);
    String? captured;
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') {
        captured = (call.arguments as Map)['text'] as String?;
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
    );

    await openMenu(tester);
    expect(find.text("The item's full ID"), findsOneWidget);
    await tester.tap(find.text('Copy ID'));
    await tester.pumpAndSettle();
    expect(captured, 'wo-item');
  });

  testWidgets('the menu copies the branch name', (tester) async {
    await pumpKit(tester, screen(item()), width: 1440, height: 2400);
    String? captured;
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') {
        captured = (call.arguments as Map)['text'] as String?;
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
    );

    await openMenu(tester);
    expect(find.text('factory/wo-item'), findsOneWidget);
    await tester.tap(find.text('Copy branch name'));
    await tester.pumpAndSettle();
    expect(captured, 'factory/wo-item');
  });

  testWidgets('a discarded item still offers Copy ID', (tester) async {
    await pumpKit(
      tester,
      screen(item(state: 'discarded')),
      width: 1440,
      height: 2400,
    );
    String? captured;
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') {
        captured = (call.arguments as Map)['text'] as String?;
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
    );

    await openMenu(tester);
    expect(find.text('Copy ID'), findsOneWidget);
    expect(find.text('Copy branch name'), findsOneWidget);
    expect(find.text('Activity'), findsNothing);
    expect(find.text('Stop the work'), findsNothing);
    await tester.tap(find.text('Copy ID'));
    await tester.pumpAndSettle();
    expect(captured, 'wo-item');
  });

  testWidgets('the header has no button while the stack card has them', (
    tester,
  ) async {
    const baseID = 'bbbbbbbb0b1c2d3e4f5061728394a5b';
    final base = factoryItem(
      id: baseID,
      title: 'The base',
      state: 'ready',
      project: '/home/u/marshal',
      prs: [factoryPR(number: 16)],
    );
    final top = factoryItem(
      id: 'aaaaaaaa0b1c2d3e4f5061728394a5b',
      title: 'The top',
      state: 'ready',
      project: '/home/u/marshal',
      needs: [baseID],
      stack: FactoryStack.fromJson({
        'baseBranch': 'marshal/factory/bbbbbbbb',
        'kind': 'need',
        'state': 'stacked',
        'needs': [
          {'itemId': baseID, 'headSha': 'head-$baseID', 'merged': false},
        ],
      }),
      prs: [factoryPR(number: 17, baseRef: 'marshal/factory/bbbbbbbb')],
    );
    await pumpKit(
      tester,
      screen(
        top,
        items: [base, top],
        onOpenItem: (_) {},
        stackMergeFor: (id) => StackMergeModel(
          itemID: id,
          initialPreview: const FactoryStackPreview(rows: []),
          preview: (_) async => const FactoryStackPreview(rows: []),
          merge: (_) async =>
              const FactoryStackMergeAnswer(id: 'stack-1', items: []),
        ),
      ),
      width: 1440,
      height: 2400,
    );

    expect(
      find.descendant(
        of: find.byType(WorkItemHeader),
        matching: find.byType(Btn),
      ),
      findsNothing,
    );
    expect(find.widgetWithText(Btn, 'Merge stack (2)'), findsOneWidget);
  });
}
