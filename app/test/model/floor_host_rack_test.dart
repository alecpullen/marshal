import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import 'support.dart';

HostCapacity _host(String name) => HostCapacity(
  host: name,
  reach: HostReach.live,
  lastContact: DateTime.utc(2026, 12, 20, 10),
  threads: 1,
  needsYou: 0,
);

/// One item placed on [host], as the home journalled its placement.
FactoryItem _placed(String id, String host) => FactoryItem.fromJson({
  ...factoryItem(id: id, title: 'Order $id').toJson(),
  'placement': {
    'instanceId': 'inst-$host',
    'name': host,
    'at': '2026-12-20T09:00:00Z',
  },
});

QueueRow _row(FactoryItem item, {bool lane = false, String? waiting}) =>
    QueueRow(
      entry: FactoryQueueEntry.fromJson({
        'itemId': item.id,
        'rank': 'a1',
        'lane': lane,
        'waiting': waiting,
      }),
      item: item,
      on: const [],
    );

FactoryHostCapacity _capacity(String host, {int freeSlots = 2}) =>
    FactoryHostCapacity.fromJson({
      'host': host,
      'instanceId': 'inst-$host',
      'slotLimit': 4,
      'freeSlots': freeSlots,
      'freeDisk': 12 * 1024 * 1024 * 1024,
      'diskKnown': true,
      'memoryAvailable': 8 * 1024 * 1024 * 1024,
      'observedAt': '2026-12-20T10:00:00Z',
    });

void main() {
  final now = DateTime.utc(2026, 12, 20, 12);

  test('a single host factory has no host groups', () {
    final item = _placed('wo-1', 'local');
    final model = buildFloorModel(
      items: [(host: 'home', item: item)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [_row(item, lane: true)],
      lanes: 2,
      held: 1,
      queueHost: 'home',
      hostLanes: const {'local': 2},
      now: now,
    );

    // One host is today's rack: no group heading is drawn for it.
    expect(model.hostRacks, isEmpty);
    expect(model.lanes, hasLength(2));
  });

  test('the rack groups the lanes by host, in the home order', () {
    final strix = _placed('wo-1', 'strix');
    final mac = _placed('wo-2', 'mac');
    final model = buildFloorModel(
      items: [(host: 'home', item: strix), (host: 'home', item: mac)],
      independentAgents: const [],
      hosts: [_host('home'), _host('strix'), _host('mac')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [
        _row(strix, lane: true),
        _row(mac, waiting: 'lane'),
      ],
      lanes: 4,
      held: 1,
      queueHost: 'home',
      hostLanes: const {'mac': 3, 'strix': 1},
      hostCapacities: [
        _capacity('strix', freeSlots: 2),
        _capacity('mac', freeSlots: 1),
      ],
      now: now,
    );

    // The home reports strix's capacity before mac's, and that is the order.
    expect(model.hostRacks.map((rack) => rack.host), ['strix', 'mac']);

    final strixRack = model.hostRacks.first;
    expect(strixRack.lanes.map((lane) => lane.number), [1]);
    expect(strixRack.held, 1);
    expect(strixRack.free, 0);
    expect(strixRack.lanes.single.itemID, 'wo-1');
    expect(strixRack.unreachable, isFalse);
    expect(
      strixRack.capacityWords,
      '2 free slots · 12.0 GiB above its disk floor · 8.0 GiB memory',
    );

    // Each host counts its own lanes from 1 (multi-host factory design H6).
    final macRack = model.hostRacks.last;
    expect(macRack.lanes.map((lane) => lane.number), [1, 2, 3]);
    expect(macRack.held, 0);
    expect(macRack.free, 3);
    expect(macRack.capacityWords, startsWith('1 free slot · '));
  });

  test('an unreachable host says since when and its items wait', () {
    final strix = _placed('wo-1', 'strix');
    final mac = _placed('wo-2', 'mac');
    final model = buildFloorModel(
      items: [(host: 'home', item: strix), (host: 'home', item: mac)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [_row(strix, waiting: 'unreachable')],
      lanes: 2,
      held: 0,
      queueHost: 'home',
      hostLanes: const {'strix': 1, 'mac': 1},
      statuses: {
        ('home', 'wo-1'): FactoryItemStatus.fromJson({
          'itemId': 'wo-1',
          'retryNeedsRounds': false,
          'unpushed': 0,
          'unpushedKnown': false,
          'observedAt': '',
          'waitingSince': '',
          'hostReach': {'host': 'strix', 'since': '2026-12-20T11:00:00Z'},
        }),
      },
      now: now,
    );

    final strixRack = model.hostRacks.firstWhere(
      (rack) => rack.host == 'strix',
    );
    expect(strixRack.unreachable, isTrue);
    expect(strixRack.unreachableSince, DateTime.utc(2026, 12, 20, 11));
    // It answered no capacity report, so the group says so rather than
    // showing it as a host with no room.
    expect(strixRack.capacityWords, 'no capacity reported');

    final macRack = model.hostRacks.firstWhere((rack) => rack.host == 'mac');
    expect(macRack.unreachable, isFalse);
  });

  test('a host below its disk floor says so, and the unknown is left out', () {
    expect(
      hostCapacityWords(
        FactoryHostCapacity.fromJson({
          'slotLimit': 4,
          'freeSlots': 0,
          'freeDisk': -1,
          'diskKnown': true,
          'observedAt': '2026-12-20T10:00:00Z',
        }),
      ),
      '0 free slots · below its disk floor',
    );
    // A host that cannot measure its room does not read the missing number as
    // zero, and memory its platform cannot say is left out.
    expect(
      hostCapacityWords(
        FactoryHostCapacity.fromJson({
          'slotLimit': 4,
          'freeSlots': 3,
          'diskKnown': false,
          'observedAt': '2026-12-20T10:00:00Z',
        }),
      ),
      '3 free slots',
    );
    // The wire omits both keys together on a host that cannot measure its
    // room: neither absence is read as zero bytes above the floor.
    expect(
      hostCapacityWords(
        FactoryHostCapacity.fromJson({
          'slotLimit': 4,
          'freeSlots': 3,
          'observedAt': '2026-12-20T10:00:00Z',
        }),
      ),
      '3 free slots',
    );
  });

  test('an item names the host its work runs on', () {
    final strix = _placed('wo-1', 'strix');
    final unplaced = factoryItem(id: 'wo-2');
    final model = buildFloorModel(
      items: [(host: 'home', item: strix), (host: 'home', item: unplaced)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'home',
      now: now,
    );

    final placed = model.allOrders.firstWhere((o) => o.item.id == 'wo-1');
    expect(placed.placedHost, 'strix');
    expect(placed.workHost, 'strix');
    // An item placed on no host yet is named by the daemon this Studio read
    // it from, as the Floor always named it.
    final none = model.allOrders.firstWhere((o) => o.item.id == 'wo-2');
    expect(none.placedHost, isEmpty);
    expect(none.workHost, 'home');
  });

  test('a waiting item says which host it waits for, or why none is eligible', () {
    final waiting = factoryItem(id: 'wo-1', title: 'Unplaced order');
    final model = buildFloorModel(
      items: [(host: 'home', item: waiting)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [
        QueueRow(
          entry: FactoryQueueEntry.fromJson({
            'itemId': 'wo-1',
            'rank': 'a1',
            'lane': false,
            'waiting': 'host',
            'lacks': {
              'strix': ['grant', 'project'],
              'mac': ['capacity'],
            },
          }),
          item: waiting,
          on: const [],
        ),
      ],
      queueHost: 'home',
      now: now,
    );

    expect(
      model.queue.single.reason,
      'No eligible host: strix lacks a grant, the project; mac lacks capacity',
    );

    final placed = _placed('wo-2', 'strix');
    final unreachable = buildFloorModel(
      items: [(host: 'home', item: placed)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [
        QueueRow(
          entry: FactoryQueueEntry.fromJson({
            'itemId': 'wo-2',
            'rank': 'a1',
            'lane': false,
            'waiting': 'unreachable',
            'hostReach': {'host': 'strix', 'since': '2026-12-20T11:00:00Z'},
          }),
          item: placed,
          on: const [],
        ),
      ],
      queueHost: 'home',
      now: now,
    );

    expect(
      unreachable.queue.single.reason,
      'Waiting for strix, which is unreachable',
    );
  });

  test('a lost host item says what was lost and what stayed unpublished', () {
    final item = FactoryItem.fromJson({
      ...factoryItem(id: 'wo-1', title: 'Lost order').toJson(),
      'history': [
        {
          'sequence': 1,
          'at': '2026-12-20T11:00:00Z',
          'kind': 'host_lost',
          'message': 'host strix is lost: answer timeout',
          'effectId': 'loss-key',
          'hostLoss': {
            'host': 'strix',
            'instanceId': 'inst-strix',
            'key': 'loss-key',
            'reason': 'answer timeout',
            'workers': [
              {
                'agentId': 'a-1',
                'sessionId': 's-1',
                'role': 'implementer',
                'spawnEffectId': 'spawn-1',
                'parked': false,
                'host': 'strix',
              },
            ],
            'unpublished': {
              'headSha': 'abcdef1234567890',
              'treeSha': '1111111111111111',
              'published': '9876543210abcdef',
            },
          },
        },
      ],
    });
    final model = buildFloorModel(
      items: [(host: 'home', item: item)],
      independentAgents: const [],
      hosts: [_host('home')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'home',
      now: now,
    );

    final summary = model.allOrders.single;
    expect(summary.hostLoss, isNotNull);
    expect(
      hostLossWords(summary.hostLoss!),
      'Lost strix: answer timeout · 1 worker lost · '
      'unpublished abcdef1 (published 9876543)',
    );
  });
}
