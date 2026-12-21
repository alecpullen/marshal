import 'dart:convert';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/kit.dart';

/// A drag in the Floor's queue the bridge refused: the rows stay where the
/// scheduler has them, so the screen says why nothing moved.
void main() {
  FactoryItem order(String id) {
    final json = factoryItem(
      id: id,
      title: 'Order $id',
      state: 'queued',
    ).toJson();
    return FactoryItem.fromJson(json);
  }

  Map<String, Object?> entry(String id, String rank) => {
    'itemId': id,
    'rank': rank,
    'lane': false,
    'waiting': 'lane',
    'on': <String>[],
  };

  testWidgets(
    'a refused move is said above the queue, and the next clears it',
    (tester) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final fixture = (await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/alpha')],
            factoryItems: [order('item-1'), order('item-2')],
          ),
        ]),
      ))!;
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await tester.runAsync(() => factory.refresh('local'));
      fixture.serve('local', '/api/factory/queue', {
        'lanes': 2,
        'held': 0,
        'free': 2,
        'next': [
          {
            'itemId': 'item-1',
            'step': 'spawn_implementer',
            'started': false,
            'effectivePriority': 'normal',
          },
          {
            'itemId': 'item-2',
            'step': 'spawn_implementer',
            'started': false,
            'effectivePriority': 'normal',
          },
        ],
        'items': [entry('item-1', 'a0'), entry('item-2', 'a1')],
        'paused': false,
      });
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-2/commands',
        const FakeReply(
          409,
          body: '{"error":"item-2 moved while you were deciding"}',
        ),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: 'local',
        now: fixture.clock.now,
      );
      addTearDown(queue.dispose);
      await tester.runAsync(queue.refresh);

      await pumpKit(
        tester,
        AnimatedBuilder(
          animation: queue,
          builder: (context, _) => SizedBox(
            width: 1400,
            height: 860,
            // The wiring the shell gives the floor.
            child: FloorScreen(
              model: buildFloorModel(
                items: [
                  for (final row in queue.rows)
                    if (row.item != null) (host: 'local', item: row.item!),
                ],
                independentAgents: const [],
                hosts: const [],
                needsYouCount: 0,
                readyPullCount: 0,
                queueRows: queue.rows,
                lanes: queue.lanes,
                held: queue.held,
                queueHost: 'local',
              ),
              now: DateTime.utc(2026, 11, 17, 12),
              showQueue: true,
              onSelectOrder: (_, _) {},
              onMoveQueueRow: (id, {before, after}) =>
                  queue.move(id, before: before, after: after),
              queueMoveFailure: queue.moveFailure,
            ),
          ),
        ),
        width: 1440,
        height: 900,
      );
      await tester.pump();
      expect(find.textContaining('The work item was not moved'), findsNothing);

      await tester.runAsync(() => queue.move('item-2', before: 'item-1'));
      await tester.pump();

      expect(
        find.text(
          'The work item was not moved: item-2 moved while you were deciding',
        ),
        findsOneWidget,
      );

      // The bridge takes the next one: the old refusal goes.
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-2/commands',
        FakeReply(200, body: jsonEncode({'item': order('item-2').toJson()})),
      );
      await tester.runAsync(() => queue.move('item-2', before: 'item-1'));
      await tester.pump();

      expect(find.textContaining('The work item was not moved'), findsNothing);
    },
  );
}
