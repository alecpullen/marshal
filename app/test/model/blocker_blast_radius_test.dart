import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

/// The blocker blast radius and soft-start override (blast radius design D1-D3):
/// the blocked-queued count the bridge serves, the label a blocker card and its
/// Floor row show, the Waiting on you ordering, and the served soft start.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItemStatus statusOf(
    String id, {
    int blockedQueuedCount = 0,
    List<String> actions = const [],
    String? waitingOn = 'person',
    Duration ago = const Duration(hours: 1),
  }) => FactoryItemStatus(
    itemID: id,
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
    waitingOn: waitingOn,
    waitingSince: now.subtract(ago).toIso8601String(),
    actions: actions,
    blockedQueuedCount: blockedQueuedCount,
  );

  test('the blocking label is singular, plural and empty at zero', () {
    expect(blockingQueuedWords(0), isEmpty);
    expect(blockingQueuedWords(-1), isEmpty);
    expect(blockingQueuedWords(1), 'Blocking 1 queued item');
    expect(blockingQueuedWords(4), 'Blocking 4 queued items');
  });

  test('a stopped item carries its blast radius and only in a stop', () {
    for (final state in const ['needs_input', 'recovering']) {
      final view = WorkItemView.of(
        'local',
        factoryItem(id: 'blocker', state: state),
        status: statusOf('blocker', blockedQueuedCount: 3),
      );
      expect(view.blockedQueuedCount, 3);
      expect(view.blocksQueued, isTrue, reason: state);
      expect(view.blockingQueuedLabel, 'Blocking 3 queued items');
    }
    final running = WorkItemView.of(
      'local',
      factoryItem(id: 'working', state: 'implementing'),
      status: statusOf('working', blockedQueuedCount: 3),
    );
    expect(running.blocksQueued, isFalse);
    expect(running.blockingQueuedLabel, isEmpty);
    final quiet = WorkItemView.of(
      'local',
      factoryItem(id: 'quiet', state: 'needs_input'),
      status: statusOf('quiet'),
    );
    expect(quiet.blocksQueued, isFalse);
    expect(quiet.blockingQueuedLabel, isEmpty);
  });

  test(
    'a queued item carries the soft start only when the bridge offers it',
    () {
      final offered = WorkItemView.of(
        'local',
        factoryItem(id: 'child', state: 'queued'),
        status: statusOf('child', actions: const ['soft_start', 'stop']),
      );
      expect(offered.canSoftStart, isTrue);
      expect(offered.blockingQueuedLabel, isEmpty);
      final refused = WorkItemView.of(
        'local',
        factoryItem(id: 'child', state: 'queued'),
        status: statusOf('child', actions: const ['stop']),
      );
      expect(refused.canSoftStart, isFalse);
    },
  );

  test('Waiting on you orders by blast radius before the oldest wait', () {
    final orders = buildFloorModel(
      items: [
        (host: 'strix', item: factoryItem(id: 'low', state: 'needs_input')),
        (host: 'strix', item: factoryItem(id: 'high', state: 'needs_input')),
        (host: 'strix', item: factoryItem(id: 'none', state: 'needs_input')),
      ],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
    ).allOrders;
    final statuses = {
      for (final order in orders)
        (order.host, order.item.id): statusOf(
          order.item.id,
          blockedQueuedCount: switch (order.item.id) {
            'high' => 5,
            'low' => 1,
            _ => 0,
          },
          ago: switch (order.item.id) {
            'none' => const Duration(hours: 8),
            'low' => const Duration(hours: 4),
            _ => const Duration(hours: 1),
          },
        ),
    };
    final groups = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    );
    final you = groups.firstWhere((group) => group.key == floorYouGroupKey);
    expect(you.rows.map((row) => row.order.item.id), ['high', 'low', 'none']);
    expect(you.rows.first.blockedQueuedCount, 5);
    expect(you.rows.first.blockingQueuedLabel, 'Blocking 5 queued items');
    expect(you.rows[1].blockingQueuedLabel, 'Blocking 1 queued item');
    expect(you.rows.last.blockingQueuedLabel, isEmpty);
  });
}
