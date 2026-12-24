import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// The item sheet a phone opens from a row follows the floor: it reads its
/// order by id from the model the screen holds now, so what happens to the
/// order after the person opened it shows in the sheet they are looking at.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryItem ready({int version = 1, FactoryCompletion? completion}) =>
      factoryItem(
        id: 'wo-ship',
        title: 'Ship worker rack slots',
        state: completion?.status == 'complete' ? 'closed' : 'ready',
        version: version,
        completion: completion,
      );

  FactoryItem recovering() => factoryItem(
    id: 'wo-ship',
    title: 'Ship worker rack slots',
    state: 'needs_input',
    version: 2,
    decision: FactoryDecision.fromJson({
      'id': 'dec-1',
      'kind': 'recovery',
      'question': '',
      'reason': 'factory effect outcome uncertain: publish',
      'effectId': 'publish-2',
      'createdAt': '2026-11-17T11:30:00Z',
    }),
  );

  FloorModel floorOf(FactoryItem item) => buildFloorModel(
    items: [(host: 'strix', item: item)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
  );

  /// Pumps a floor whose model the test replaces, at the phone's width.
  Future<ValueNotifier<FloorModel>> pumpFloor(
    WidgetTester tester,
    FloorModel first, {
    FloorItemWidgetBuilder? itemBuilder,
  }) async {
    final model = ValueNotifier(first);
    addTearDown(model.dispose);
    await pumpKit(
      tester,
      ValueListenableBuilder<FloorModel>(
        valueListenable: model,
        builder: (context, floor, _) => FloorScreen(
          model: floor,
          now: now,
          groups: floorGroupsOf(floor, now),
          // Queued folds by default (D10); these tests open a queued item.
          foldOverrides: const {'queued': false, 'merged': false},
          onSelectOrder: (_, _) {},
          onAttachTui: (_) {},
          itemBuilder: itemBuilder ?? floorItemBuilder(now: now),
        ),
      ),
      width: 390,
      height: 844,
    );
    return model;
  }

  Future<void> openSheet(WidgetTester tester) async {
    final row = find.text('Ship worker rack slots').first;
    await tester.scrollUntilVisible(row, 200);
    await tester.tap(row);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.byType(Sheet), findsOneWidget);
  }

  /// The floor changed: the screen rebuilds, and the sheet follows on the
  /// frame after.
  Future<void> change(
    WidgetTester tester,
    ValueNotifier<FloorModel> model,
    FloorModel next,
  ) async {
    model.value = next;
    await tester.pump();
    await tester.pump();
  }

  testWidgets('the sheet says an order that closed has left the floor', (
    tester,
  ) async {
    final model = await pumpFloor(tester, floorOf(ready()));
    await openSheet(tester);
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('The work is ready to finish'),
      ),
      findsOneWidget,
    );

    // The person finished the work and the item closed.
    await change(
      tester,
      model,
      floorOf(
        ready(completion: FactoryCompletion.fromJson({'status': 'complete'})),
      ),
    );

    expect(find.text('The work is ready to finish'), findsNothing);
    expect(find.text('Merge and complete'), findsNothing);
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.textContaining('is complete and closed'),
      ),
      findsOneWidget,
    );

    // The sheet stays until the person closes it, and the button closes it.
    await tester.tap(find.widgetWithText(Btn, 'Close'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('the sheet says an order that stopped is no longer running', (
    tester,
  ) async {
    final model = await pumpFloor(tester, floorOf(ready()));
    await openSheet(tester);

    await change(
      tester,
      model,
      floorOf(
        factoryItem(
          id: 'wo-ship',
          title: 'Ship worker rack slots',
          state: 'stopped',
          version: 2,
        ),
      ),
    );

    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.textContaining('stopped and left the floor'),
      ),
      findsOneWidget,
    );
  });

  testWidgets("the sheet shows the order's new ask when the ask changes", (
    tester,
  ) async {
    final model = await pumpFloor(tester, floorOf(ready()));
    await openSheet(tester);
    expect(find.text('The work is ready to finish'), findsOneWidget);

    await change(tester, model, floorOf(recovering()));

    expect(find.text('The work is ready to finish'), findsNothing);
    // The old words named no cause; the card now says what happened
    // (factory-legibility D3).
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text(recoveryAskTitle),
      ),
      findsNothing,
    );
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text(stopCopyOf('recovery', '').title),
      ),
      findsOneWidget,
    );
  });

  testWidgets('an ask pressed in the sheet is pending, then answered or '
      'refused as on the item page', (tester) async {
    final finish = Completer<void>();
    var conflict = '';
    final model = await pumpFloor(
      tester,
      floorOf(ready()),
      itemBuilder:
          (
            order, {
            required status,
            required pinned,
            required twoColumns,
            required scrollToAsk,
            required showTitle,
            required onOpenItem,
            onTogglePin,
            onClose,
            planChangeThreadTitle,
            onOpenPlanChangeThread,
            insideThreadID,
          }) => FloorItemView(
            order: order,
            status: status,
            now: now,
            pinned: pinned,
            twoColumns: twoColumns,
            scrollToAsk: scrollToAsk,
            showTitle: showTitle,
            planChangeThreadTitle: planChangeThreadTitle,
            onOpenPlanChangeThread: onOpenPlanChangeThread,
            insideThreadID: insideThreadID,
            itemView: WorkItemView.of(order.host, order.item),
            conflict: conflict.isEmpty ? null : conflict,
            onComplete: () => finish.future,
          ),
    );
    await openSheet(tester);

    // The list's own Ready to merge row carries a button of the same name, so
    // the ask pressed is the sheet's.
    final complete = find.descendant(
      of: find.byType(Sheet),
      matching: find.widgetWithText(Btn, 'Complete'),
    );
    await tester.tap(complete);
    await tester.pump();
    expect(find.text('Sending…'), findsOneWidget);

    // The bridge refuses and says why: the new version answers the press, and
    // the refusal is in the sheet, with the action available again.
    conflict = 'the item changed under you';
    await change(tester, model, floorOf(ready(version: 2)));

    expect(find.text('Sending…'), findsNothing);
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('the item changed under you'),
      ),
      findsOneWidget,
    );
    expect(complete, findsOneWidget);
    finish.complete();
    await tester.pump();
  });
}
