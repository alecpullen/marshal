import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/row_signals.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 21, 12);

  const slow = FactorySignalInfo(
    kind: 'slow_turn',
    text: 'reviewer turn running 21m (usual 9m)',
    role: 'reviewer',
    elapsedMinutes: 21,
    usualMinutes: 9,
  );
  const repeat = FactorySignalInfo(
    kind: 'finding_repeat',
    text: '"Missing test" raised in 3 reviews',
    warn: true,
    reviews: 3,
  );
  const lastRound = FactorySignalInfo(
    kind: 'round_budget',
    text: '1 repair round left',
  );

  Future<void> pumpRows(
    WidgetTester tester,
    List<FactorySignalInfo> signals, {
    String state = 'implementing',
  }) async {
    final item = factoryItem(
      id: 'wo-signal',
      title: 'Signals on the row',
      state: state,
      project: '/home/u/marshal',
    );
    final model = buildFloorModel(
      items: [(host: 'strix', item: item)],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'strix',
      itemSignals: {('strix', 'wo-signal'): signals},
      now: now,
    );
    await pumpKit(
      tester,
      FloorList(
        groups: floorListGroups(
          model.allOrders,
          const {},
          FloorGrouping.waitingOn,
          now,
        ),
        grouping: FloorGrouping.waitingOn,
        folded: const {},
        onOpen: (_) {},
        onAct: (_) {},
        onGrouping: (_) {},
        onToggleGroup: (_) {},
      ),
      width: 900,
    );
  }

  Finder said(String words) => find.textContaining(words, findRichText: true);

  testWidgets('a row says one warning in its sentence, and no pill', (
    tester,
  ) async {
    await pumpRows(tester, const [slow, repeat, lastRound]);
    // The most serious first: the repeated finding is the only warn.
    expect(said('same finding in 3 reviews'), findsOneWidget);
    expect(said('usually 9m'), findsNothing);
    expect(said('last repair round'), findsNothing);
    expect(find.byType(Pill), findsNothing);
  });

  testWidgets('among equals a long turn comes before the last round', (
    tester,
  ) async {
    await pumpRows(tester, const [lastRound, slow]);
    expect(said('Reviewing for 21m, usually 9m'), findsOneWidget);
    expect(said('last repair round'), findsNothing);
  });

  testWidgets('the last repair round is said on its own', (tester) async {
    await pumpRows(tester, const [lastRound]);
    expect(said('last repair round'), findsOneWidget);
  });

  testWidgets('a daemon with no facts has its sentence said', (tester) async {
    await pumpRows(tester, const [
      FactorySignalInfo(
        kind: 'slow_turn',
        text: 'reviewer turn running 21m (usual 9m)',
      ),
    ]);
    expect(said('· reviewer turn running 21m (usual 9m)'), findsOneWidget);
  });

  testWidgets('a row that needs a person says no warning', (tester) async {
    await pumpRows(tester, const [repeat], state: 'needs_input');
    expect(said('same finding'), findsNothing);
  });

  testWidgets('the status line says a wait in full', (tester) async {
    const health = FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 1,
      lanes: 3,
      lostRecent: Duration.zero,
      waits: ['Checks resume at 02:51'],
    );
    await pumpKit(
      tester,
      const SizedBox(width: 304, child: FloorHealthBar(health: health)),
      width: 400,
    );
    expect(find.text('Checks resume at 02:51'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
