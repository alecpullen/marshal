import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/tokens.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The list's head at Work: the grouping as tabs (studio-work-rows, "The list
/// around the rows").
void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  FloorModel floor(int count) => buildFloorModel(
    items: [
      for (var i = 0; i < count; i++)
        (
          host: 'local',
          item: factoryItem(
            id: 'wo-$i',
            title: 'Item number $i',
            state: 'implementing',
          ),
        ),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  );

  /// Work with a caller that keeps the grouping, as the shell does.
  Widget work(FloorModel model, {List<FloorGrouping>? chosen, String? open}) {
    var grouping = FloorGrouping.waitingOn;
    return StatefulBuilder(
      builder: (context, setState) => FloorScreen(
        model: model,
        now: now,
        groups: floorListGroups(model.allOrders, const {}, grouping, now),
        grouping: grouping,
        onGrouping: (value) {
          chosen?.add(value);
          setState(() => grouping = value);
        },
        linkedItem: open == null ? null : (host: 'local', id: open),
        itemPageFor: (host, id) => Text('page of $id'),
        onAttachTui: (_) {},
      ),
    );
  }

  Finder tab(String label) => find.descendant(
    of: find.byType(FloorGroupingTabs),
    matching: find.text(label),
  );

  const labels = ['Waiting on', 'Programme', 'Stage'];

  for (final width in [1440.0, 800.0]) {
    for (final scale in [1.0, 1.3]) {
      testWidgets('the tabs keep one line in the column at $width, '
          '${(scale * 100).round()}%', (tester) async {
        tester.platformDispatcher.textScaleFactorTestValue = scale;
        addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
        await pumpKit(tester, work(floor(3)), width: width, height: 900);
        final first = tester.getRect(tab(labels.first));
        for (final label in labels) {
          final rect = tester.getRect(tab(label));
          expect(rect.center.dy, closeTo(first.center.dy, 0.5), reason: label);
          // The harness insets the screen by 16.
          expect(
            rect.right,
            lessThanOrEqualTo(Space.s16 + Layout.workList),
            reason: label,
          );
        }
        expect(tester.takeException(), isNull);
      });
    }
  }

  testWidgets('each tab says what it groups by', (tester) async {
    await pumpKit(tester, work(floor(1)), width: 1440, height: 900);
    for (final tip in const [
      'Who has the next move',
      'The submission it belongs to',
      'Where it is on the line',
    ]) {
      expect(find.byTooltip(tip), findsOneWidget);
    }
  });

  testWidgets('another tab puts the list at its top and keeps the item open', (
    tester,
  ) async {
    final chosen = <FloorGrouping>[];
    await pumpKit(
      tester,
      work(floor(40), chosen: chosen, open: 'wo-3'),
      width: 1440,
      height: 600,
    );
    final list = find
        .ancestor(of: find.byType(FloorList), matching: find.byType(Scrollable))
        .first;
    final position = tester.state<ScrollableState>(list).position;
    position.jumpTo(300);
    await tester.pump();

    await tester.tap(tab('Stage'));
    await tester.pump();
    await tester.pump();

    expect(chosen, [FloorGrouping.stage]);
    expect(position.pixels, 0);
    expect(find.text('page of wo-3'), findsOneWidget);
    expect(tester.widget<FloorList>(find.byType(FloorList)).selected, (
      host: 'local',
      id: 'wo-3',
    ));
  });

  testWidgets('the arrows go from tab to tab', (tester) async {
    final chosen = <FloorGrouping>[];
    await pumpKit(
      tester,
      work(floor(2), chosen: chosen),
      width: 1440,
      height: 900,
    );
    Focus.of(tester.element(tab('Waiting on'))).requestFocus();
    await tester.pump();

    for (final key in [
      LogicalKeyboardKey.arrowRight,
      LogicalKeyboardKey.arrowRight,
      LogicalKeyboardKey.arrowRight,
      LogicalKeyboardKey.arrowLeft,
    ]) {
      await tester.sendKeyEvent(key);
      await tester.pump();
      await tester.pump();
    }

    expect(chosen, [
      FloorGrouping.programme,
      FloorGrouping.stage,
      FloorGrouping.programme,
    ]);
    // The focus went with the choice, so Enter is on the current tab.
    expect(Focus.of(tester.element(tab('Programme'))).hasFocus, isTrue);
  });
}
