import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 21, 12);

  testWidgets('floor row shows signal chips', (tester) async {
    final item = factoryItem(
      id: 'wo-signal',
      title: 'Signals on the row',
      state: 'implementing',
      project: '/home/u/marshal',
    );
    final model = buildFloorModel(
      items: [(host: 'strix', item: item)],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'strix',
      itemSignals: {
        ('strix', 'wo-signal'): const [
          (kind: 'slow_turn', text: 'slow turn', warn: false),
          (kind: 'finding_repeat', text: 'repeated finding', warn: true),
          (kind: 'round_budget', text: 'one round left', warn: false),
        ],
      },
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
    );
    // Warnings first: the repeated finding is shown, and the rest folds into
    // "+2" whose tooltip names them.
    expect(find.text('repeated finding'), findsOneWidget);
    expect(find.text('+2'), findsOneWidget);
    expect(
      tester
          .widget<Pill>(
            find.byWidgetPredicate((w) => w is Pill && w.label == '+2'),
          )
          .tooltip,
      contains('slow turn'),
    );
  });

  testWidgets('header shows host signal', (tester) async {
    const health = FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 1,
      lanes: 3,
      lostRecent: Duration.zero,
      signals: [
        (kind: 'tmp_space', text: 'temp filesystem 91% used', warn: true),
      ],
    );
    await pumpKit(tester, const FloorHealthBar(health: health));
    expect(find.text('temp filesystem 91% used'), findsOneWidget);
  });
}
