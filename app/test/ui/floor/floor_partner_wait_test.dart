import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'rack_fixture.dart';

/// The strix incident of 13 December, on screen: an order whose review had
/// finished waited for the lane its not-alongside partner held, and the Floor
/// drew its idle reviewer as running, the reviewer's last tool as what it was
/// doing, and gave no reason for the wait.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> pumpFloor(WidgetTester tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(1440, 2400);
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: FloorScreen(
          model: partnerWaitFloor(now: now),
          now: now,
          // Every group open: the waiting order is queued, and Queued folds by
          // default (D10).
          foldOverrides: const {
            'queued': false,
            'merged': false,
            'rack': false,
            'rack:parked': false,
          },
          onNewWorkOrder: () {},
          onSelectOrder: (_, _) {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
          onOpenTranscript: (_, _) {},
        ),
      ),
    );
  }

  testWidgets('the idle reviewer is not running and shows its last tool', (
    tester,
  ) async {
    await pumpFloor(tester);

    expect(
      find.text('Last: file.read go.mod', findRichText: true),
      findsWidgets,
    );
    // Only the partner's lane runs; the waiting order's reviewer is idle.
    final slots = tester
        .widget<WorkerRack>(find.byType(WorkerRack))
        .groups
        .expand((g) => g.slots)
        .toList();
    expect({
      for (final s in slots) s.role: s.status,
    }, containsPair('Journal size 3: compaction', Status.running));
    expect({
      for (final s in slots) s.role: s.status,
    }, containsPair('Reviewer', Status.idle));
  });

  testWidgets('the waiting order says what it waits for in words', (
    tester,
  ) async {
    await pumpFloor(tester);

    // The row's Now line names what it waits on, in words (D3): the order is
    // waiting on its partner, not sitting in Review.
    expect(find.textContaining('Waits for'), findsWidgets);
    expect(find.text('Reviewing'), findsNothing);
  });
}
