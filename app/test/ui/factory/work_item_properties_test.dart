import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/work_item_properties.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// The work-item page's property column (D11, D13): the properties, the
/// dependencies and the latest activity, 250 wide beside the main column.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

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
        'observedAt': '2026-12-12T11:00:00Z',
      },
    ],
    'complete': true,
    'observedAt': '2026-12-12T11:00:00Z',
  });

  FactoryItem item({
    String state = 'implementing',
    List<FactoryRound> rounds = const [],
    FactoryItemStatus? status,
  }) => factoryItem(
    id: 'wo-item',
    title: 'Restack the capture branch',
    state: state,
    project: '/home/u/marshal',
    rounds: rounds.isEmpty ? [factoryRound(ci: ci())] : rounds,
  );

  Widget screen(
    FactoryItem item, {
    List<FactoryItem> items = const [],
    FactoryItemStatus? status,
    ValueChanged<FactoryPriority>? onSetPriority,
    void Function(String itemID)? onOpenItem,
    int? pulls,
  }) => WorkItemScreen(
    item: WorkItemView.of('strix', item, items: items, status: status),
    now: now,
    onSetPriority: onSetPriority,
    onOpenItem: onOpenItem,
  );

  Finder inProperties(String text) => find.descendant(
    of: find.byType(WorkItemProperties),
    matching: find.text(text),
  );

  testWidgets('every warning is said whole, wide and on a phone', (
    tester,
  ) async {
    const warnings = [
      'reviewer turn running 21m (usual 9m)',
      '"Missing test" raised in 3 reviews',
      'last repair round',
    ];
    for (final width in [1440.0, 390.0]) {
      await pumpKit(
        tester,
        WorkItemScreen(
          item: WorkItemView.of('strix', item()),
          now: now,
          warnings: warnings,
        ),
        width: width,
        height: 2400,
      );
      expect(find.text('Warnings'), findsOneWidget, reason: '$width');
      for (final warning in warnings) {
        expect(find.text(warning), findsOneWidget, reason: '$width');
      }
    }
  });

  testWidgets('properties list priority, rounds, branch, checks and started', (
    tester,
  ) async {
    await pumpKit(
      tester,
      screen(item(), onSetPriority: (_) {}),
      width: 1440,
      height: 2400,
    );

    for (final label in ['Priority', 'Rounds', 'Branch', 'Checks', 'Started']) {
      expect(
        inProperties(label),
        findsOneWidget,
        reason: '$label in the property column',
      );
    }
    expect(inProperties('factory/wo-item'), findsOneWidget);
    expect(inProperties('1 of 3 used'), findsOneWidget);
    expect(inProperties('1 of 1 passed'), findsOneWidget);
  });

  testWidgets('inherited priority links its source', (tester) async {
    final donor = factoryItem(
      id: 'wo-donor',
      title: 'Urgent fix',
      state: 'queued',
      project: '/home/u/marshal',
    );
    final target = item();
    final opened = <String>[];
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
      width: 1440,
      height: 2400,
    );

    // The picker draws the effective tier's word and the line beneath names
    // the donor, so the 250-wide column never clips mid-word.
    expect(inProperties('Urgent'), findsOneWidget);
    expect(inProperties('Inherited from'), findsOneWidget);
    await tester.tap(find.text('Urgent fix'));
    await tester.pump();
    expect(opened, ['wo-donor']);
  });

  testWidgets('empty dependency lists are left out', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 250,
        child: WorkItemProperties(
          properties: [Property('Rounds', '1 of 3 used')],
          activity: [
            ActivityEntry(who: 'You', text: 'the draft was created', at: null),
          ],
        ),
      ),
      width: 400,
      height: 1200,
    );

    expect(find.text('Needed by'), findsNothing);
    expect(find.text('Needs'), findsNothing);
  });

  testWidgets('five activity lines at most', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 250,
        child: WorkItemProperties(
          properties: const [Property('Rounds', '1 of 3 used')],
          now: now,
          activity: [
            for (var i = 1; i <= 8; i++)
              ActivityEntry(
                who: 'You',
                text: 'entry $i',
                at: DateTime.utc(2026, 12, 12, 11, i),
              ),
          ],
        ),
      ),
      width: 400,
      height: 1400,
    );

    expect(find.text('entry 1'), findsOneWidget);
    expect(find.text('entry 5'), findsOneWidget);
    expect(find.text('entry 6'), findsNothing);
    expect(find.text('entry 8'), findsNothing);
  });

  testWidgets('below narrow the column follows the main one', (tester) async {
    await pumpKit(
      tester,
      screen(item(), onSetPriority: (_) {}),
      width: 1440,
      height: 2400,
    );
    final wideProperties = tester.getTopLeft(find.byType(WorkItemProperties));
    final wideMain = tester.getTopLeft(find.byType(PlanChecklist));
    expect(
      wideProperties.dx,
      greaterThan(wideMain.dx),
      reason: 'at or above narrow the column sits to the right',
    );

    await pumpKit(
      tester,
      screen(item(), onSetPriority: (_) {}),
      width: 780,
      height: 2400,
    );
    final narrowProperties = tester.getTopLeft(find.byType(WorkItemProperties));
    final narrowMain = tester.getTopLeft(find.byType(PlanChecklist));
    expect(
      narrowProperties.dy,
      greaterThan(narrowMain.dy),
      reason: 'below narrow the column follows the main one',
    );
  });
}
