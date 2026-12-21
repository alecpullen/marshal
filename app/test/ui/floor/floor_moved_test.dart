import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';
import '../../support/seen.dart';

/// The Floor's "Moved" indicator (spec B.2): a pill on a row whose item
/// changed while the person was not looking, cleared when it is opened, and
/// never drawn for a change witnessed on screen.
void main() {
  final base = DateTime.utc(2026, 12, 12, 10);

  /// One item in its changed shape: checking, last changed three minutes
  /// before [base].
  FactoryItem changedItem() => factoryItem(
    id: 'wo-1',
    title: 'Restack the capture branch',
    state: 'checking',
    project: '/home/u/marshal',
    updatedAt: base.subtract(const Duration(minutes: 3)),
  );

  /// The same item before the change: implementing.
  FactoryItem oldItem() => factoryItem(
    id: 'wo-1',
    title: 'Restack the capture branch',
    state: 'implementing',
    project: '/home/u/marshal',
    updatedAt: base.subtract(const Duration(minutes: 10)),
  );

  FloorModel floorOf(FactoryItem item) => buildFloorModel(
    items: [(host: 'local', item: item)],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: base,
  );

  /// A seen model over [store] whose clock is pinned at [base].
  FloorSeenModel seenOver(Map<String, String> store) => FloorSeenModel(
    read: (key) => store[key],
    write: (key, value) => store[key] = value,
    now: () => base,
  );

  /// A store holding the old snapshot of the item, so the first look sees a
  /// change.
  Map<String, String> seededStore() {
    final old = floorOf(oldItem()).allOrders.first;
    return {
      floorSeenKey: jsonEncode({
        jsonEncode(['local', 'wo-1']): jsonEncode({
          's': snapshotOf(old),
          'at': base.subtract(const Duration(minutes: 10)).toIso8601String(),
        }),
      }),
    };
  }

  Widget screenOf(FloorModel model, FloorSeenModel? seen) => FloorScreen(
    model: model,
    now: base,
    seen: seen,
    groups: floorGroupsOf(model, base),
    onAttachTui: (_) {},
  );

  testWidgets('a changed row draws Moved and its tooltip', (tester) async {
    final store = seededStore();
    final seen = seenOver(store);
    await pumpKit(
      tester,
      screenOf(floorOf(changedItem()), seen),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.pump();

    final pill = find.descendant(
      of: find.byType(FloorList),
      matching: find.text('Moved · 3m ago'),
    );
    expect(pill, findsOneWidget);
    final tip = find.ancestor(of: pill, matching: find.byType(Tip));
    expect(
      tester.widget<Tip>(tip).message,
      contains('Stage: Implement → Checks'),
    );
  });

  testWidgets('an unseen item draws no Moved pill', (tester) async {
    final seen = seenOver({});
    await pumpKit(
      tester,
      screenOf(floorOf(changedItem()), seen),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.textContaining('Moved'),
      ),
      findsNothing,
    );
  });

  testWidgets('a change that arrives on screen draws no pill', (tester) async {
    final seen = seenOver({});
    await pumpKit(
      tester,
      screenOf(floorOf(oldItem()), seen),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.textContaining('Moved'),
      ),
      findsNothing,
    );

    // The same screen, now showing the changed item: the witness stamps it
    // without latching a mark.
    await tester.pumpWidget(
      EmberApp(
        home: Align(
          alignment: Alignment.topLeft,
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: screenOf(floorOf(changedItem()), seen),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(seen.movedFor('local', 'wo-1'), isNull);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.textContaining('Moved'),
      ),
      findsNothing,
    );
  });

  testWidgets('tapping the row clears the pill', (tester) async {
    final store = seededStore();
    final seen = seenOver(store);
    await pumpKit(
      tester,
      screenOf(floorOf(changedItem()), seen),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.pump();
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Moved · 3m ago'),
      ),
      findsOneWidget,
    );

    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Restack the capture branch'),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(seen.movedFor('local', 'wo-1'), isNull);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Moved · 3m ago'),
      ),
      findsNothing,
    );
  });

  testWidgets('a hidden document does not mark; returning marks it', (
    tester,
  ) async {
    final store = seededStore();
    final seen = seenOver(store);
    final oldModel = floorOf(oldItem());
    await pumpKit(tester, screenOf(oldModel, seen), width: 1440, height: 900);
    await tester.pump();
    await tester.pump();

    // Behind: a change now marks nothing.
    seen.setForeground(false);
    await tester.pump();
    await tester.pumpWidget(
      EmberApp(
        home: Align(
          alignment: Alignment.topLeft,
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: screenOf(floorOf(changedItem()), seen),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(seen.movedFor('local', 'wo-1'), isNull);

    // Back in front with a rebuild: the change marks.
    seen.setForeground(true);
    await tester.pumpWidget(
      EmberApp(
        home: Align(
          alignment: Alignment.topLeft,
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: FloorScreen(
              model: floorOf(changedItem()),
              now: base,
              seen: seen,
              groups: floorGroupsOf(floorOf(changedItem()), base),
              onAttachTui: (_) {},
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(seen.movedFor('local', 'wo-1'), isNotNull);
  });

  testWidgets('seen null draws no pill and does not throw', (tester) async {
    await pumpKit(
      tester,
      screenOf(floorOf(changedItem()), null),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.pump();
    expect(tester.takeException(), isNull);
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.textContaining('Moved'),
      ),
      findsNothing,
    );
  });
}
