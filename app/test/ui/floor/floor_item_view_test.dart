import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/factory_summary.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/plan_change_card.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// The one item surface (floor-attention D5, D10): the ask first, the parts the
/// work item page draws, the latest activity, and the two columns of a wide
/// modal.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  /// A question the item waits on: the ask a person opens it for.
  FactoryDecision question() => FactoryDecision.fromJson({
    'id': 'dec-1',
    'kind': 'question',
    'question': 'Should the capture branch keep the old shim?',
    'reason': 'the plan names both',
    'effectId': 'effect-1',
    'createdAt': '2026-12-12T03:35:00Z',
  });

  /// A history the activity list can draw from, oldest first.
  List<FactoryEvent> history() => [
    factoryEvent(1, 'created', 'The work item was created'),
    factoryEvent(2, 'approved', 'The plan was approved'),
    factoryEvent(3, 'spawned', 'The implementer started'),
  ];

  /// One plan change waiting for the person, as the journal holds it: the
  /// proposal the Floor's item view draws its card for (studio polish 4, R18).
  FactoryRevisionProposal proposal() => FactoryRevisionProposal.fromJson({
    'id': 'rev-1',
    'version': 3,
    'baseRevision': 1,
    'baseHash': 'hash-1',
    'plan': '## Task 1\nRead the item.\n## Task 2\nShip it later.\n',
    'spec': 'Restack the capture branch.',
    'candidateHash': 'candidate-rev-1',
    'createdBy': 'studio',
    'autoAssess': true,
    'status': 'awaiting_authorization',
    'assessmentState': 'unavailable',
    'createdAt': '2026-12-12T09:00:00Z',
    'updatedAt': '2026-12-12T09:00:00Z',
  });

  FactoryItem item({
    String id = 'wo-answer',
    String title = 'Restack the capture branch',
    String state = '',
    String? priority,
    List<String> needs = const [],
    List<FactoryPR> prs = const [],
    FactoryDecision? decision,
    List<FactoryRevisionProposal> proposals = const [],
    DateTime? updatedAt,
  }) => factoryItem(
    id: id,
    title: title,
    state: state.isNotEmpty
        ? state
        : (decision == null ? 'implementing' : 'needs_input'),
    project: '/home/u/marshal',
    needs: needs,
    prs: prs,
    decision: decision,
    proposals: proposals,
    history: history(),
    priority: priority,
    updatedAt: updatedAt,
  );

  FactoryPR mergedPR() => FactoryPR.fromJson({
    'number': 301,
    'url': 'https://forge.test/acme/marshal/pull/301',
    'nodeId': 'node-301',
    'headRef': 'factory/wo-answer',
    'baseRef': 'main',
    'headSha': 'sha-301',
    'baseSha': 'base-1',
    'state': 'merged',
    'draft': false,
  });

  /// The order one item is drawn for, as the Floor's model builds it.
  FloorOrderSummary orderOf(List<FactoryItem> items, String id) {
    final model = buildFloorModel(
      items: [for (final each in items) (host: 'strix', item: each)],
      independentAgents: const [],
      hosts: [
        HostCapacity(
          host: 'strix',
          reach: HostReach.live,
          lastContact: now,
          threads: items.length,
          needsYou: 0,
        ),
      ],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );
    return model.allOrders.firstWhere((order) => order.item.id == id);
  }

  /// The item view for [items]'s [id], with whatever the test gives it.
  Widget view(
    List<FactoryItem> items, {
    String id = 'wo-answer',
    bool twoColumns = false,
    bool scrollToAsk = false,
    FloorItemTimeline? timeline,
    Future<void> Function(String answer)? onAnswer,
    void Function(String host, String id)? onOpenItem,
    ValueChanged<FactoryPriority>? onSetPriority,
    FactoryItemStatus? status,
    List<FactoryPR> prs = const [],
    bool whole = true,
    List<String> moveTargets = const [],
    Future<void> Function(String host)? onMove,
  }) {
    final all = items;
    final target = all.firstWhere((each) => each.id == id);
    return FloorItemView(
      order: orderOf(all, id),
      status: FloorWaitGroup.you,
      now: now,
      pinned: false,
      twoColumns: twoColumns,
      scrollToAsk: scrollToAsk,
      timeline: timeline,
      itemView: WorkItemView.of(
        'strix',
        target,
        items: all,
        status: status,
        now: now,
        whole: whole,
      ),
      onAnswer: onAnswer,
      onOpenItem: onOpenItem,
      onSetPriority: onSetPriority,
      onOpenFullPage: () {},
      moveTargets: moveTargets,
      onMove: onMove,
    );
  }

  testWidgets('an item that can move offers the hosts that admit it', (
    tester,
  ) async {
    final moved = <String>[];
    await pumpKit(
      tester,
      view(
        [item()],
        moveTargets: const ['mac', 'box'],
        onMove: (host) async => moved.add(host),
      ),
      width: 1000,
      height: 1600,
    );

    // The operator's move lists the hosts the home admits the item on, and
    // never the host it is placed on (multi-host factory design H9).
    expect(find.text('Move to…'), findsOneWidget);
    await tester.tap(find.text('Move to…'));
    await tester.pumpAndSettle();
    expect(find.text('mac'), findsOneWidget);
    expect(find.text('box'), findsOneWidget);
    await tester.tap(find.text('mac'));
    await tester.pumpAndSettle();
    expect(moved, ['mac']);
  });

  testWidgets('an item that cannot move offers no move', (tester) async {
    await pumpKit(tester, view([item()]), width: 1000, height: 1600);
    expect(find.text('Move to…'), findsNothing);
  });

  testWidgets('the ask comes first', (tester) async {
    await pumpKit(
      tester,
      view([item(decision: question())]),
      width: 1000,
      height: 2000,
    );

    // The reason the person opened the item is on the first screen (D10): the
    // ask sits above the stage strip, Now and the activity.
    expect(find.byType(AskCard), findsOneWidget);
    final askTop = tester.getTopLeft(find.byType(AskCard)).dy;
    expect(askTop, lessThan(tester.getTopLeft(find.byType(StageStrip)).dy));
    expect(
      askTop,
      lessThan(tester.getTopLeft(find.text(nowLabel.toUpperCase())).dy),
    );
    // One column puts the latest activity last (D10's item 7), not between the
    // header and the ask: every item with history would otherwise open on its
    // history rather than on the reason it was opened.
    final activity = find.text(latestActivityLabel.toUpperCase());
    expect(activity, findsOneWidget);
    expect(askTop, lessThan(tester.getTopLeft(activity).dy));
  });

  testWidgets(
    'the pending decision\u2019s question is asked once on the item',
    (tester) async {
      await pumpKit(
        tester,
        view([item(decision: question())]),
        width: 1000,
        height: 2000,
      );

      // The ask card above asks the pending decision's question, so the item's
      // own header names the wait rather than printing the question twice.
      expect(
        find.text('Should the capture branch keep the old shim?'),
        findsOneWidget,
      );
      expect(find.text('Waiting on you'), findsOneWidget);
    },
  );

  testWidgets('a pending decision whose ask card is not drawn keeps its '
      'question', (tester) async {
    // The host read no asks on the view: no ask card is drawn, so the item's
    // header keeps the decision's question rather than leaving it unsaid.
    await pumpKit(
      tester,
      FloorItemView(
        order: orderOf([item(decision: question())], 'wo-answer'),
        status: FloorWaitGroup.you,
        now: now,
        pinned: false,
      ),
      width: 1000,
      height: 2000,
    );

    expect(find.byType(AskCard), findsNothing);
    expect(
      find.text('Should the capture branch keep the old shim?'),
      findsOneWidget,
    );
  });

  testWidgets('scrollToAsk brings the ask into view', (tester) async {
    // A long body above the ask stands in for the sheet's scroll: the row's
    // action button opens the item at its ask, however far down it is.
    await pumpKit(
      tester,
      SizedBox(
        height: 400,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const SizedBox(height: 1200),
              view([item(decision: question())], scrollToAsk: true),
            ],
          ),
        ),
      ),
      width: 1000,
      height: 400,
    );

    await tester.pumpAndSettle();
    final askTop = tester.getTopLeft(find.byType(AskCard)).dy;
    expect(askTop, greaterThanOrEqualTo(0));
    expect(askTop, lessThan(400));
  });

  testWidgets('a wide modal puts the activity in a right-hand column', (
    tester,
  ) async {
    await pumpKit(
      tester,
      view([item()], twoColumns: true),
      width: 1400,
      height: 2000,
    );

    final activity = find.text(latestActivityLabel.toUpperCase());
    expect(activity, findsOneWidget);
    // The activity is a column of its own on wide layouts (D5): it starts to
    // the right of the item's own content.
    expect(
      tester.getTopLeft(activity).dx,
      greaterThan(tester.getTopLeft(find.byType(StageStrip)).dx),
    );
    // And in one column it is not: the same content, stacked.
    await pumpKit(tester, view([item()]), width: 1000, height: 2000);
    expect(
      tester.getTopLeft(find.text(latestActivityLabel.toUpperCase())).dx,
      closeTo(tester.getTopLeft(find.byType(StageStrip)).dx, 1),
    );
  });

  testWidgets('answering the ask from the view sends the answer', (
    tester,
  ) async {
    String? answered;
    await pumpKit(
      tester,
      view([
        item(decision: question()),
      ], onAnswer: (answer) async => answered = answer),
      width: 1000,
      height: 2000,
    );

    // The card is the only way an ask is answered, here as on the page (§D3).
    await tester.enterText(find.byType(EditableText), 'keep the old shim');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, 'keep the old shim');
  });

  testWidgets('the timeline section is absent until a timeline is read', (
    tester,
  ) async {
    await pumpKit(tester, view([item()]), width: 1000, height: 2000);
    // Nothing is drawn, not a placeholder: the read that fills it is plan 5's.
    expect(find.text('LAST 12 HOURS'), findsNothing);
    expect(find.byType(TimeTrack), findsNothing);

    await pumpKit(
      tester,
      view(
        [item()],
        timeline: FloorItemTimeline(
          since: now.subtract(const Duration(hours: 12)),
          until: now,
          spans: [
            TimeSpanData(
              kind: TimeSpanKind.working,
              start: now.subtract(const Duration(hours: 2, minutes: 10)),
              end: now,
              label: 'Working, 09:50 to now, 2h 10m',
            ),
          ],
          totals: const {TimeSpanKind.working: Duration(hours: 2, minutes: 10)},
        ),
      ),
      width: 1000,
      height: 2000,
    );
    expect(find.text('LAST 12 HOURS'), findsOneWidget);
    expect(find.byType(TimeTrack), findsOneWidget);
    expect(find.text('2h 10m working'), findsOneWidget);
  });

  testWidgets('a need opens that item', (tester) async {
    final need = item(id: 'wo-need', title: 'Seed the capture branch');
    final dependent = item(id: 'wo-dependent', needs: const ['wo-need']);
    final opened = <(String, String)>[];
    await pumpKit(
      tester,
      view(
        [need, dependent],
        id: 'wo-dependent',
        onOpenItem: (host, id) => opened.add((host, id)),
      ),
      width: 1000,
      height: 2000,
    );

    expect(find.text('NEEDS'), findsOneWidget);
    await tester.tap(find.text('Seed the capture branch'));
    await tester.pump();
    expect(opened, [('strix', 'wo-need')]);
  });

  testWidgets('a needed-by row opens that item too', (tester) async {
    // The other half of the same edge: the item this one holds back names the
    // dependent, and its row opens it (D5's "one row per edge").
    final need = item(id: 'wo-need', title: 'Seed the capture branch');
    final dependent = item(id: 'wo-dependent', needs: const ['wo-need']);
    final opened = <(String, String)>[];
    await pumpKit(
      tester,
      view(
        [need, dependent],
        id: 'wo-need',
        onOpenItem: (host, id) => opened.add((host, id)),
      ),
      width: 1000,
      height: 2000,
    );

    expect(find.text('NEEDED BY'), findsOneWidget);
    await tester.tap(find.text('Restack the capture branch'));
    await tester.pump();
    expect(opened, [('strix', 'wo-dependent')]);
  });

  testWidgets('an active item offers the priority picker', (tester) async {
    final picked = <FactoryPriority>[];
    await pumpKit(
      tester,
      view([item()], onSetPriority: picked.add),
      width: 1000,
      height: 2000,
    );

    expect(find.text('PRIORITY'), findsOneWidget);
    await tester.tap(find.text('Normal'));
    await tester.pump();
    await tester.tap(find.text('High'));
    await tester.pump();
    expect(picked, [FactoryPriority.high]);
  });

  testWidgets('a terminal item shows its priority read-only', (tester) async {
    for (final state in ['closed', 'stopped', 'discarded']) {
      await pumpKit(
        tester,
        view(
          [
            // The Floor's model keeps a historical item only when it merged
            // today; a merged PR and today's clock put the terminal item in
            // the orders so its view can be drawn.
            item(
              state: state,
              priority: 'urgent',
              prs: [mergedPR()],
              updatedAt: now,
            ),
          ],
          status: factoryStatusOf(
            'wo-answer',
            priority: 'urgent',
            effectivePriority: 'urgent',
          ),
          onSetPriority: (_) {},
        ),
        width: 1000,
        height: 2000,
      );
      expect(find.byType(Menu), findsNothing, reason: state);
      expect(find.text('Urgent'), findsOneWidget, reason: state);
    }
  });

  testWidgets('an inherited tier links to the donor that raised it', (
    tester,
  ) async {
    final donor = item(id: 'wo-donor', title: 'Urgent fix', state: 'queued');
    final target = item();
    final opened = <(String, String)>[];
    await pumpKit(
      tester,
      view(
        [donor, target],
        status: factoryStatusOf(
          'wo-answer',
          priority: 'normal',
          effectivePriority: 'urgent',
          inheritedFrom: 'wo-donor',
        ),
        onOpenItem: (host, id) => opened.add((host, id)),
      ),
      width: 1000,
      height: 2000,
    );

    expect(find.text('Urgent · inherited'), findsOneWidget);
    expect(find.text('Inherited from'), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, 'Urgent fix'));
    await tester.pump();
    expect(opened, [('strix', 'wo-donor')]);
  });

  testWidgets('a summary reads the round line, not placeholder rounds', (
    tester,
  ) async {
    final full = factoryItem(
      state: 'needs_input',
      rounds: [
        factoryRound(number: 1, causes: ['first']),
        factoryRound(number: 2, causes: ['ci']),
        factoryRound(number: 3, causes: ['question']),
      ],
    );
    final json = full.toJson();
    final latest = (json['rounds'] as List<dynamic>).last;
    final summary = FactoryItem.fromJson(
      hydrateFactorySummary({
        ...json,
        'roundCount': 3,
        'rounds': [latest],
        'roundCauses': {'repairs': 2, 'questions': 1},
      }),
    );
    await pumpKit(
      tester,
      view([summary], id: summary.id, whole: false),
      width: 1000,
      height: 2000,
    );

    expect(find.text('Repair 2 of 3 · 1 question'), findsOneWidget);
    expect(find.text(noRoundCauseWords), findsNothing);
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Label && widget.text == roundsLabel,
      ),
      findsOneWidget,
    );
  });

  testWidgets('FloorItemView draws the plan-change card', (tester) async {
    await pumpKit(
      tester,
      view([
        item(proposals: [proposal()]),
      ]),
      width: 1000,
      height: 2000,
    );

    // The Floor's item view (pinned panel, modal and phone sheet) draws the
    // plan change the work item page draws, with the same title and the same
    // commands (studio polish 4, R18).
    expect(find.byType(PlanChangeCard), findsOneWidget);
    expect(find.text(planChangeWaitingLabel), findsOneWidget);
    expect(find.text('Authorize'), findsOneWidget);
  });

  testWidgets('FloorItemView draws no plan-change card without a change', (
    tester,
  ) async {
    await pumpKit(tester, view([item()]), width: 1000, height: 2000);

    // Without a proposal the item draws no card at all: the early-out in
    // `_asks` is unchanged for every other ask.
    expect(find.byType(PlanChangeCard), findsNothing);
    expect(find.text(planChangeWaitingLabel), findsNothing);
  });
}
