import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';
import '../../model/support.dart' show factoryItem;

/// Work's list column beside the open item (studio-work-layout W1-W5).
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  final model = buildFloorModel(
    items: [
      for (var i = 0; i < 40; i++)
        (
          host: 'strix',
          item: factoryItem(
            id: 'wo-$i',
            title: 'Item number $i',
            state: 'implementing',
            project: '/home/u/marshal',
          ),
        ),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  );

  Widget work({String? selected, required ValueChanged<String> onSelect}) =>
      FloorScreen(
        model: model,
        now: now,
        groups: floorListGroups(
          model.allOrders,
          const {},
          FloorGrouping.waitingOn,
          now,
        ),
        linkedItem: selected == null ? null : (host: 'strix', id: selected),
        itemPageFor: (host, id) => Text('page of $id'),
        onSelectOrder: (_, id) => onSelect(id),
        onGrouping: (_) {},
        onAttachTui: (_) {},
      );

  testWidgets('with nothing chosen the first item is drawn, unselected by any '
      'press', (tester) async {
    final selected = <String>[];
    await pumpKit(
      tester,
      work(onSelect: selected.add),
      width: 1440,
      height: 600,
    );
    expect(find.textContaining('page of wo-'), findsOneWidget);
    expect(selected, isEmpty);
  });

  testWidgets('opening five items leaves the list where it was scrolled', (
    tester,
  ) async {
    var selected = 'wo-0';
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) => work(
          selected: selected,
          onSelect: (id) => setState(() => selected = id),
        ),
      ),
      width: 1440,
      height: 600,
    );
    final list = find.ancestor(
      of: find.byType(WorkRow).first,
      matching: find.byType(Scrollable),
    );
    await tester.drag(list.first, const Offset(0, -500));
    await tester.pump(const Duration(seconds: 1));
    double offset() =>
        tester.state<ScrollableState>(list.first).position.pixels;
    final read = offset();
    expect(read, greaterThan(0));

    // Five rows wholly in view, pressed one after another.
    final box = tester.getRect(list.first);
    final shown = [
      for (final element in find.byType(WorkRow).evaluate())
        if (element.widget case final WorkRow row)
          if (box.contains(
                tester.getTopLeft(find.byWidget(row)) + const Offset(1, 1),
              ) &&
              box.contains(
                tester.getBottomLeft(find.byWidget(row)) - const Offset(-1, 1),
              ))
            row.title,
    ];
    expect(shown.length, greaterThanOrEqualTo(5));
    for (final title in shown.take(5)) {
      await tester.tap(find.widgetWithText(WorkRow, title));
      await tester.pump(const Duration(seconds: 1));
      expect(offset(), read, reason: title);
    }
  });
}
