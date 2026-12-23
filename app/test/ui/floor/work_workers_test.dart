import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// Work's Workers section: at the foot of the list column whatever the list
/// holds (studio-work-rows, "The list around the rows").
void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);
  const height = 700.0;
  // The harness insets the screen by 16.
  const foot = height - 16.0;

  FloorModel floor(int count, {int lanes = 2}) => buildFloorModel(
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
    lanes: lanes,
    queueHost: 'local',
    now: now,
  );

  Widget work(
    FloorModel model, {
    FloorGrouping grouping = FloorGrouping.waitingOn,
    StateKind? state,
    List<Map<String, bool>>? folds,
    String? open,
  }) => FloorScreen(
    model: model,
    now: now,
    state: state,
    groups: floorListGroups(model.allOrders, const {}, grouping, now),
    grouping: grouping,
    linkedItem: open == null ? null : (host: 'local', id: open),
    itemPageFor: (host, id) => Text('page of $id'),
    onFolded: folds?.add,
    onAttachTui: (_) {},
  );

  final rack = find.byType(WorkerRack);
  Finder heading() => find.descendant(of: rack, matching: find.text('Workers'));

  Future<void> pump(WidgetTester tester, Widget child) =>
      pumpKit(tester, child, width: 1440, height: height);

  for (final grouping in FloorGrouping.values) {
    testWidgets('it ends at the column\'s foot, ${grouping.name}', (
      tester,
    ) async {
      final at = <Rect>[];
      for (final count in [0, 1, 40]) {
        await pump(tester, work(floor(count), grouping: grouping));
        expect(rack, findsOneWidget, reason: '$count');
        expect(tester.getRect(rack).bottom, foot, reason: '$count');
        expect(tester.getRect(rack).width, Layout.workList, reason: '$count');
        at.add(tester.getRect(rack));
      }
      expect(at.toSet(), hasLength(1));
    });
  }

  for (final state in [StateKind.loading, StateKind.error]) {
    testWidgets('it is there while the list is ${state.name}', (tester) async {
      await pump(tester, work(floor(0, lanes: 0), state: state));
      expect(tester.getRect(rack).bottom, foot);
      // Nothing was read, so nothing is counted.
      expect(find.textContaining('running'), findsNothing);
      await tester.tap(heading());
      await tester.pump();
      expect(find.text('No active workers'), findsNothing);
    });
  }

  testWidgets('it does not move when the list scrolls', (tester) async {
    await pump(tester, work(floor(40)));
    final before = tester.getRect(rack);
    final list = find
        .ancestor(of: find.byType(FloorList), matching: find.byType(Scrollable))
        .first;
    await tester.drag(list, const Offset(0, -400));
    await tester.pump();
    expect(tester.state<ScrollableState>(list).position.pixels, isPositive);
    expect(tester.getRect(rack), before);
  });

  testWidgets('opened, it takes half the column at most and keeps its '
      'heading', (tester) async {
    final folds = <Map<String, bool>>[];
    await pump(tester, work(floor(40, lanes: 30), folds: folds, open: 'wo-2'));
    final list = find
        .ancestor(of: find.byType(FloorList), matching: find.byType(Scrollable))
        .first;
    final position = tester.state<ScrollableState>(list).position;
    position.jumpTo(200);
    await tester.pump();

    await tester.tap(heading());
    await tester.pump();

    final open = tester.getRect(rack);
    expect(open.bottom, foot);
    expect(open.height, lessThanOrEqualTo((height - 32) / 2));
    expect(position.pixels, 200);
    expect(find.text('page of wo-2'), findsOneWidget);
    expect(folds.last['workers'], isFalse);

    final at = tester.getRect(heading());
    await tester.drag(
      find.descendant(of: rack, matching: find.byType(Scrollable)),
      const Offset(0, -300),
    );
    await tester.pump();
    expect(tester.getRect(heading()), at);

    await tester.tap(heading());
    await tester.pump();
    expect(position.pixels, 200);
    expect(folds.last['workers'], isTrue);
  });

  testWidgets('the last row scrolls clear of it', (tester) async {
    await pump(tester, work(floor(40, lanes: 30)));
    await tester.tap(heading());
    await tester.pump();
    await tester.ensureVisible(find.byType(WorkRow).last);
    await tester.pump();
    expect(
      tester.getRect(find.byType(WorkRow).last).bottom,
      lessThanOrEqualTo(tester.getRect(rack).top),
    );
  });
}
