import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_usage_model.dart';
import 'package:marshal_app/src/model/item_overview_store.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/overview_sections.dart';
import 'package:marshal_app/src/ui/factory/work_item_properties.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';
import '../../support/overview_fixtures.dart';

/// The item page with the daemon's overview (work-item-overview O1–O12).
void main() {
  Future<void> show(
    WidgetTester tester,
    Widget screen, {
    double width = 1440,
  }) => pumpKit(tester, screen, width: width, height: 2400);

  double top(WidgetTester tester, Finder finder) =>
      tester.getTopLeft(finder.first).dy;

  testWidgets('what changed draws code as code', (tester) async {
    await pumpKit(
      tester,
      const OverviewChanged(
        FactoryOverviewChanged(text: 'Ran `go vet` and it passed.', round: 2),
      ),
    );
    expect(find.textContaining('go vet', findRichText: true), findsOneWidget);
    expect(find.textContaining('`', findRichText: true), findsNothing);
  });

  testWidgets('a step left for a person shows no backticks', (tester) async {
    await show(
      tester,
      overviewScreen(
        OverviewStage.review,
        item: factoryItem(
          id: 'wo-overview',
          title: 'A thread follows its work items',
          state: 'reviewing',
          stage: 'review',
          leftForPerson: const ['Run `go vet` yourself'],
        ),
      ),
    );
    expect(find.text('Run go vet yourself'), findsOneWidget);
    expect(find.textContaining('`', findRichText: true), findsNothing);
  });

  testWidgets('the goal, the Now box, the plan, rounds and workers stand in '
      'that order', (tester) async {
    await show(tester, overviewScreen(OverviewStage.review));
    final order = [
      find.byType(OverviewGoal),
      find.byType(NowBox),
      find.byType(OverviewChanged),
      find.byType(OverviewPlan),
      find.byType(OverviewRounds),
      find.byType(OverviewWorkers),
    ].map((finder) => top(tester, finder)).toList();
    expect(order, [...order]..sort());
  });

  testWidgets('the ask card stands where the Now box would', (tester) async {
    await show(tester, overviewScreen(OverviewStage.waiting));
    expect(find.byType(NowBox), findsNothing);
    expect(find.text('Which branch should this target?'), findsWidgets);
  });

  testWidgets('a ready item says so in the Now box, not on a second card', (
    tester,
  ) async {
    await show(tester, overviewScreen(OverviewStage.ready));
    expect(find.text('Ready for you'), findsOneWidget);
    expect(find.text('waiting 3m'), findsOneWidget);
    expect(find.byType(AskCard), findsNothing);
  });

  testWidgets('a finished plan folds to one line and opens again', (
    tester,
  ) async {
    await show(tester, overviewScreen(OverviewStage.review));
    expect(find.text('All 4 steps are done'), findsNothing);
    expect(find.text('All 4 steps done'), findsOneWidget);
    expect(find.text('Waking the thread'), findsNothing);
    await tester.tap(find.text('All 4 steps done'));
    await tester.pump();
    expect(find.text('Waking the thread'), findsOneWidget);
  });

  testWidgets('a round says its phases in words and the person\u2019s wait '
      'apart', (tester) async {
    await show(tester, overviewScreen(OverviewStage.review));
    expect(
      find.text('Build 53m \u00B7 Checks under 1m \u00B7 Review 7m'),
      findsOneWidget,
    );
    expect(find.text('Waiting on a person 15m'), findsOneWidget);
    expect(find.text('23m so far'), findsOneWidget);
    expect(
      top(tester, find.text('Round 2')),
      lessThan(top(tester, find.text('Round 1'))),
    );
  });

  testWidgets('a worker\u2019s line opens that worker', (tester) async {
    final opened = <WorkItemWorker>[];
    await show(
      tester,
      overviewScreen(OverviewStage.review, onOpenWorker: opened.add),
    );
    await tester.tap(find.text('Reviewer, round 1'));
    expect(opened.single.agentID, 'agent-2');
  });

  testWidgets('the phone draws the properties last', (tester) async {
    await show(tester, overviewScreen(OverviewStage.review), width: 390);
    expect(
      top(tester, find.text('Pull request')),
      greaterThan(top(tester, find.byType(OverviewWorkers))),
    );
  });

  testWidgets('the wide page draws them at the side', (tester) async {
    await show(tester, overviewScreen(OverviewStage.review));
    expect(
      tester.getTopLeft(find.byType(WorkItemProperties)).dx,
      greaterThan(tester.getTopRight(find.byType(OverviewRounds)).dx - 1),
    );
  });

  testWidgets('activity is in the menu, not on the page', (tester) async {
    await show(tester, overviewScreen(OverviewStage.review));
    expect(find.text('All activity'), findsNothing);
    await tester.tap(find.byTooltip('More actions'));
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Activity'), findsOneWidget);
  });

  testWidgets('a daemon without the route draws the record\u2019s page', (
    tester,
  ) async {
    await show(
      tester,
      overviewScreen(
        OverviewStage.review,
        overview: const ItemOverviewView(
          status: ItemOverviewStatus.unsupported,
        ),
      ),
    );
    expect(find.byType(OverviewGoal), findsNothing);
    expect(find.byType(PlanChecklist), findsOneWidget);
  });

  testWidgets('a failed first read keeps the record\u2019s plan and offers to '
      'try again', (tester) async {
    await show(
      tester,
      overviewScreen(
        OverviewStage.review,
        overview: overviewView(
          OverviewStage.review,
          status: ItemOverviewStatus.error,
        ),
      ),
    );
    expect(find.text('Try again'), findsOneWidget);
    expect(find.byType(PlanChecklist), findsOneWidget);
  });

  testWidgets('cost and time stand behind the Spend row, at full width', (
    tester,
  ) async {
    await show(
      tester,
      overviewScreen(
        OverviewStage.review,
        usage: const FactoryUsageView(
          kind: FactoryUsageKind.ready,
          totalDescription: '12 turns',
          totalValue: r'$0.42 · 31m',
        ),
      ),
    );
    expect(find.text('Cost and time'), findsNothing);
    await tester.tap(find.text(r'$0.42 · 31m'));
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    final section = find.text('Cost and time');
    expect(section, findsOneWidget);
    expect(
      tester.getSize(find.byType(Sheet)).width,
      greaterThan(Layout.propertyColumn),
    );
  });
}
