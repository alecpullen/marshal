import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/plan_tab.dart';
import 'package:marshal_app/src/ui/factory/pulls_tab.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';
import '../../support/pulls.dart';

/// An item's needs and stack (factory queue plan 5, task 4): what it builds
/// on, what needs it, where its stack stands, and the two things a need that
/// cannot be met asks for.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  /// A work item that builds on two others, with a fixed base, and one item
  /// that needs it back.
  FactoryItem stacked() => FactoryItem.fromJson({
    ...factoryItem(
      id: 'item-1',
      title: 'The dependent',
      state: 'queued',
    ).toJson(),
    'needs': ['item-2', 'item-3'],
    'stack': {
      'baseBranch': 'factory/item-2',
      'kind': 'need',
      'state': 'stacked',
      'needs': [
        {'itemId': 'item-2', 'headSha': 'head-2'},
        {'itemId': 'item-3', 'headSha': 'head-3'},
      ],
    },
  });

  /// The repository the item is read against: one ready need, one that
  /// stopped, and an item that needs the dependent back.
  List<FactoryItem> repo() => [
    stacked(),
    factoryItem(id: 'item-2', title: 'The base', state: 'ready'),
    factoryItem(id: 'item-3', title: 'The other base', state: 'stopped'),
    FactoryItem.fromJson({
      ...factoryItem(id: 'item-4', title: 'The follower').toJson(),
      'needs': ['item-1'],
    }),
  ];

  Future<void> pump(
    WidgetTester tester,
    FactoryItem subject, {
    List<FactoryItem> items = const [],
    List<PullView> pulls = const [],
    void Function(String itemID)? onOpenItem,
    Future<void> Function(String needID)? onDropNeed,
    Future<void> Function()? onStop,
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', subject, items: items),
      now: now,
      pulls: pulls,
      onOpenItem: onOpenItem,
      onDropNeed: onDropNeed,
      onStop: onStop,
    ),
    width: 1000,
    height: 2200,
  );

  /// Opens the Plan tab, where today's plan view lives (D11): the item opens
  /// at Overview, so the plan's block is one tab away.
  Future<void> openPlan(WidgetTester tester) async {
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text('Plan')),
    );
    await tester.pump();
  }

  /// The rows the Plan tab's "Builds on" block draws: the first `Rows` under
  /// the tab, which is the needs — Settings is the second.
  List<RowItem> buildsOnRows(WidgetTester tester) => tester
      .widget<Rows>(
        find
            .descendant(of: find.byType(PlanTab), matching: find.byType(Rows))
            .first,
      )
      .rows;

  testWidgets('builds on shows each need', (tester) async {
    final opened = <String>[];
    await pump(tester, stacked(), items: repo(), onOpenItem: opened.add);
    await openPlan(tester);

    // The block is on the Plan tab, which the item opens at. `Label` is the
    // one uppercase text in the design system (§3).
    expect(find.text('Builds on'), findsOneWidget);
    final rows = buildsOnRows(tester);
    expect([for (final row in rows) row.name], ['The base', 'The other base']);
    // Each need's own state, read from the item it names.
    expect([for (final row in rows) row.value], ['Ready', 'Failed']);
    expect(find.text('Needed by The follower'), findsOneWidget);
    expect(find.text('Based on The base and The other base'), findsOneWidget);

    // A need is a link: its row opens that item.
    await tester.tap(find.text('The other base'));
    expect(opened, ['item-3']);
  });

  testWidgets('a need\'s row is inert when the screen cannot open items', (
    tester,
  ) async {
    await pump(tester, stacked(), items: repo());
    await openPlan(tester);
    expect(
      [for (final row in buildsOnRows(tester)) row.onTap],
      [null, null],
      reason:
          'no host to open an item with, so no control that would do '
          'nothing',
    );
  });

  testWidgets('merge waits for the need', (tester) async {
    final opened = <String>[];
    // The item's pull request is based on its need's branch, not the target,
    // so the need's merge comes first.
    await pump(
      tester,
      stacked(),
      items: repo(),
      pulls: [
        pullView(number: 412, factoryItem: 'item-1', base: 'factory/item-2'),
      ],
      onOpenItem: opened.add,
    );

    // Pull requests moved under the Changes tab (D11).
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text('Changes')),
    );
    await tester.pump();

    final card = tester.widget<PrCard>(
      find.descendant(of: find.byType(PullsTab), matching: find.byType(PrCard)),
    );
    expect(
      card.actions.merge,
      isNull,
      reason: 'merging into a need’s branch is not offered here',
    );
    expect(card.actions.mergeFirst?.label, 'Merge The base first');
    await tester.tap(find.text('Merge The base first'));
    expect(opened, ['item-2']);
  });

  testWidgets('a failed need offers drop or stop', (tester) async {
    final dropped = <String>[];
    var stopped = 0;
    final item = FactoryItem.fromJson({
      ...factoryItem(id: 'item-1', state: 'needs_input').toJson(),
      'needs': ['item-2'],
      'decision': {
        'id': 'decision-1',
        'kind': 'need_failed',
        'question': '',
        'reason':
            'need item-2 (The base) was stopped; drop the need or stop this '
            'item to go on',
        'effectId': '',
        'needId': 'item-2',
        'createdAt': '2026-11-17T09:30:00Z',
      },
    });
    await pump(
      tester,
      item,
      items: [
        item,
        factoryItem(id: 'item-2', title: 'The base'),
      ],
      onDropNeed: (need) async => dropped.add(need),
      onStop: () async => stopped++,
    );

    expect(find.text(needFailedAskTitle), findsOneWidget);
    expect(find.text(dropNeedLabel), findsOneWidget);
    expect(find.text(stopLabel), findsOneWidget);

    await tester.tap(find.text(dropNeedLabel));
    await tester.pump();
    // The decision's own field names the need: nothing is parsed from the
    // reason.
    expect(dropped, ['item-2']);
    expect(stopped, 0);
  });
}

/// The pulls a screen is pumped with: a `PullView` and nothing else, so the
/// list stays one type in the helper above.
class PullViewish {
  const PullViewish(this.view);

  final dynamic view;
}
