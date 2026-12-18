import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// The work item page's priority row (factory queue priority D8): its picker
/// on an active item, a read-only fact on a terminal one, and a link to the
/// donor that raised the effective tier.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItem item({
    String state = 'implementing',
    String? priority,
    DateTime? updatedAt,
  }) => factoryItem(
    id: 'wo-item',
    title: 'Restack the capture branch',
    state: state,
    project: '/home/u/marshal',
    priority: priority,
    updatedAt: updatedAt,
  );

  Widget screen(
    FactoryItem item, {
    FactoryItemStatus? status,
    List<FactoryItem> items = const [],
    ValueChanged<FactoryPriority>? onSetPriority,
    void Function(String itemID)? onOpenItem,
    Widget? changes,
    StateKind? state,
  }) => WorkItemScreen(
    item: WorkItemView.of(
      'strix',
      item,
      items: items,
      status: status,
      now: now,
    ),
    state: state,
    now: now,
    changes: changes,
    onSetPriority: onSetPriority,
    onOpenItem: onOpenItem,
  );

  testWidgets('an active item offers the priority picker', (tester) async {
    final picked = <FactoryPriority>[];
    await pumpKit(
      tester,
      screen(item(), onSetPriority: picked.add),
      width: 1000,
      height: 2400,
    );

    // The priority row labels itself and the anchor shows the tier in force.
    expect(find.text('PRIORITY'), findsOneWidget);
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

      expect(find.byType(Menu), findsNothing, reason: state);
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

    expect(find.text('Urgent · inherited'), findsOneWidget);
    expect(find.text('Inherited from'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, 'Urgent fix'));
    await tester.pump();
    expect(opened, ['wo-donor']);
  });

  testWidgets('changes tab without a changes widget says it is not read', (
    tester,
  ) async {
    await pumpKit(
      tester,
      screen(item()),
      width: 1000,
      height: 2400,
    );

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
}
