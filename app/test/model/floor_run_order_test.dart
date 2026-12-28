import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import 'support.dart';

/// The queued rows in the list carry their place in the queue, and sets filter
/// the list (work-one-list N3, N4).
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItemStatus statusOf(String id, {String waitingOn = 'lane'}) =>
      FactoryItemStatus.fromJson({
        'itemId': id,
        'waitingOn': waitingOn,
        'waitingSince': now
            .subtract(const Duration(hours: 1))
            .toIso8601String(),
        'retryNeedsRounds': false,
        'unpushed': 0,
        'unpushedKnown': false,
        'observedAt': now.toIso8601String(),
      });

  QueueRow queueRow(
    String id, {
    String? rank,
    String waiting = 'lane',
    String? effectivePriority,
    List<String> on = const [],
  }) => QueueRow(
    entry: FactoryQueueEntry.fromJson({
      'itemId': id,
      'rank': rank,
      'lane': false,
      'waiting': waiting,
      'on': on,
      'effectivePriority': ?effectivePriority,
    }),
    item: null,
    on: on,
  );

  FloorModel modelOf({
    required List<({String host, FactoryItem item})> items,
    required Map<(String, String), FactoryItemStatus> statuses,
    List<QueueRow> queueRows = const [],
    List<FactoryQueueNext>? queueNext,
    int lanes = 2,
    int? free,
    String? queueHost = 'strix',
  }) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    queueRows: queueRows,
    lanes: lanes,
    queueHost: queueHost,
    queueNext: queueNext,
    queueFree: free,
    statuses: statuses,
    now: now,
  );

  FactoryQueueNext nextOf(String id, {bool started = false}) =>
      FactoryQueueNext(
        itemID: id,
        step: 'spawn_implementer',
        started: started,
        effectivePriority: 'normal',
      );

  List<FloorListGroup> runOrder(FloorModel model) {
    final groups = floorListGroups(
      [...model.allOrders, ...model.pausedOrders],
      const {},
      FloorGrouping.waitingOn,
      now,
      unreadable: model.unreadable,
    );
    return floorGroupsInRunOrder(groups, model);
  }

  FloorListGroup queuedOf(List<FloorListGroup> groups) =>
      groups.firstWhere((group) => group.key == floorQueuedGroupKey);

  test('a set that fills a group leaves out its unreadable items', () {
    final item = factoryItem(
      id: 'in-set',
      state: 'implementing',
      submission: FactorySubmissionRef.fromJson({
        'id': 'sub-1',
        'title': 'Intake labels',
        'position': 1,
        'size': 2,
      }),
    );
    final statuses = {
      ('strix', item.id): statusOf(item.id, waitingOn: 'person'),
    };
    final model = modelOf(
      items: [(host: 'strix', item: item)],
      statuses: statuses,
    );
    final groups = floorListGroups(
      [...model.allOrders, ...model.pausedOrders],
      statuses,
      FloorGrouping.waitingOn,
      now,
      unreadable: const [
        FloorUnreadableRow(
          host: 'strix',
          id: 'bad',
          title: 'Legacy approval',
          error: 'type error',
        ),
      ],
    );
    final you = groups.firstWhere((group) => group.key == floorYouGroupKey);
    expect(you.rows.single.order.item.id, 'in-set');
    expect(you.unreadable, isNotEmpty);
    const set = FloorSet(
      host: 'strix',
      id: 'sub-1',
      title: 'Intake labels',
      size: 2,
      open: 1,
    );
    final filtered = floorGroupsOfSet(groups, set).single;
    expect(filtered.key, floorYouGroupKey);
    expect(filtered.rows, hasLength(1));
    expect(filtered.unreadable, isEmpty);
  });

  test('the queued rows follow the claim order and are numbered from one', () {
    final items = [
      (host: 'strix', item: factoryItem(id: 'a', rank: 'a1', state: 'queued')),
      (host: 'strix', item: factoryItem(id: 'b', rank: 'a2', state: 'queued')),
    ];
    final model = modelOf(
      items: items,
      statuses: {('strix', 'a'): statusOf('a'), ('strix', 'b'): statusOf('b')},
      queueRows: [
        queueRow('a', rank: 'a1'),
        queueRow('b', rank: 'a2'),
      ],
      queueNext: [nextOf('b'), nextOf('a')],
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.map((row) => row.order.item.id), ['b', 'a']);
    expect(rows.map((row) => row.queue?.number), [1, 2]);
    expect(rows.first.nowLine, 'Starts next');
  });

  test('a claimed item that is running leaves no gap in the numbers', () {
    final items = [
      (
        host: 'strix',
        item: factoryItem(id: 'run', rank: 'a0', state: 'implementing'),
      ),
      (host: 'strix', item: factoryItem(id: 'a', rank: 'a1', state: 'queued')),
      (host: 'strix', item: factoryItem(id: 'b', rank: 'a2', state: 'queued')),
    ];
    final model = modelOf(
      items: items,
      statuses: {
        ('strix', 'run'): statusOf('run', waitingOn: 'worker'),
        ('strix', 'a'): statusOf('a'),
        ('strix', 'b'): statusOf('b'),
      },
      queueRows: [
        queueRow('a', rank: 'a1'),
        queueRow('b', rank: 'a2'),
      ],
      queueNext: [nextOf('run', started: true), nextOf('a'), nextOf('b')],
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.map((row) => row.order.item.id), ['a', 'b']);
    expect(rows.map((row) => row.queue?.number), [1, 2]);
  });

  test('a queued stack keeps its box on the rebuilt rows', () {
    const mergeItems = [
      FactoryStackMergeItem(itemID: 'base', title: 'The base', number: 16),
      FactoryStackMergeItem(itemID: 'top', title: 'The top', number: 17),
    ];
    FactoryCompletion stackOn() => FactoryCompletion.fromJson({
      'status': 'open',
      'stack': {
        'id': 'stack-1',
        'by': 'alice',
        'at': '2026-12-12T10:00:00Z',
        'strategy': 'squash',
        'items': [for (final each in mergeItems) each.toJson()],
        'revision': 1,
        'state': 'merging',
      },
    });
    final base = factoryItem(
      id: 'base',
      title: 'The base',
      state: 'queued',
      completion: stackOn(),
      prs: [factoryPR(number: 16)],
    );
    final top = factoryItem(
      id: 'top',
      title: 'The top',
      state: 'queued',
      needs: ['base'],
      completion: stackOn(),
      prs: [factoryPR(number: 17)],
    );
    final items = [(host: 'strix', item: base), (host: 'strix', item: top)];
    final model = modelOf(
      items: items,
      statuses: {
        ('strix', 'base'): statusOf('base', waitingOn: 'lane'),
        ('strix', 'top'): statusOf('top', waitingOn: 'lane'),
      },
      queueRows: [
        queueRow('base', rank: 'a1'),
        queueRow('top', rank: 'a2'),
      ],
      queueNext: [nextOf('base'), nextOf('top')],
    );

    final queued = queuedOf(runOrder(model));
    final stack = queued.stacks.single;
    expect(stack.map((row) => row.order.item.id), ['base', 'top']);
    // The stack points at the rebuilt rows the group actually lists.
    expect(identical(stack[0], queued.rows[0]), isTrue);
    expect(identical(stack[1], queued.rows[1]), isTrue);
  });

  test(
    'rows that wait for something else follow, unnumbered, in rank order',
    () {
      final items = [
        (
          host: 'strix',
          item: factoryItem(id: 'a', rank: 'a1', state: 'queued'),
        ),
        (
          host: 'strix',
          item: factoryItem(id: 'w2', rank: 'a3', state: 'queued'),
        ),
        (
          host: 'strix',
          item: factoryItem(id: 'w1', rank: 'a2', state: 'queued'),
        ),
      ];
      final model = modelOf(
        items: items,
        statuses: {
          ('strix', 'a'): statusOf('a', waitingOn: 'lane'),
          ('strix', 'w2'): statusOf('w2', waitingOn: 'need'),
          ('strix', 'w1'): statusOf('w1', waitingOn: 'need'),
        },
        queueRows: [
          queueRow('a', rank: 'a1'),
          queueRow('w1', rank: 'a2', waiting: 'need', on: ['x']),
          queueRow('w2', rank: 'a3', waiting: 'need', on: ['y']),
        ],
        queueNext: [nextOf('a')],
      );

      final rows = queuedOf(runOrder(model)).rows;

      expect(rows.map((row) => row.order.item.id), ['a', 'w1', 'w2']);
      expect(rows.map((row) => row.queue?.number), [1, null, null]);
      expect(rows[1].queue?.waitsOn.map((on) => on.itemID), ['x']);
    },
  );

  test('another host\'s queued row is last and has no place', () {
    final items = [
      (host: 'strix', item: factoryItem(id: 'a', rank: 'a1', state: 'queued')),
      (
        host: 'box',
        item: factoryItem(id: 'other', rank: 'a0', state: 'queued'),
      ),
    ];
    final model = modelOf(
      items: items,
      statuses: {
        ('strix', 'a'): statusOf('a'),
        ('box', 'other'): statusOf('other'),
      },
      queueRows: [queueRow('a', rank: 'a1')],
      queueNext: [nextOf('a')],
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.map((row) => row.order.item.id), ['a', 'other']);
    expect(rows.last.queue, isNull);
  });

  test('a daemon with no claim order numbers nothing', () {
    final items = [
      (host: 'strix', item: factoryItem(id: 'a', rank: 'a1', state: 'queued')),
      (host: 'strix', item: factoryItem(id: 'b', rank: 'a2', state: 'queued')),
    ];
    final model = modelOf(
      items: items,
      statuses: {('strix', 'a'): statusOf('a'), ('strix', 'b'): statusOf('b')},
      queueRows: [
        queueRow('a', rank: 'a1'),
        queueRow('b', rank: 'a2'),
      ],
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.every((row) => row.queue?.number == null), isTrue);
  });

  test('the first row says when a lane must free', () {
    final items = [
      (host: 'strix', item: factoryItem(id: 'a', rank: 'a1', state: 'queued')),
      (host: 'strix', item: factoryItem(id: 'b', rank: 'a2', state: 'queued')),
    ];
    final model = modelOf(
      items: items,
      statuses: {('strix', 'a'): statusOf('a'), ('strix', 'b'): statusOf('b')},
      queueRows: [
        queueRow('a', rank: 'a1'),
        queueRow('b', rank: 'a2'),
      ],
      queueNext: [nextOf('a'), nextOf('b')],
      free: 0,
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.first.nowLine, 'Starts next, when a lane frees');
    expect(rows.last.nowLine, 'Waits for a free lane');
  });

  test('an item submitted alone is in no set', () {
    final model = modelOf(
      items: [
        (
          host: 'strix',
          item: factoryItem(
            id: 'solo',
            submission: const FactorySubmissionRef(
              id: 'sub-1',
              title: 'A set',
              position: 1,
              size: 1,
            ),
          ),
        ),
      ],
      statuses: {('strix', 'solo'): statusOf('solo', waitingOn: 'person')},
    );

    expect(floorSetsOf(model.allOrders), isEmpty);
  });

  test('a set counts what is still open', () {
    final model = modelOf(
      items: [
        (
          host: 'strix',
          item: factoryItem(
            id: 'a',
            state: 'queued',
            submission: const FactorySubmissionRef(
              id: 'sub-1',
              title: 'The queue spec',
              position: 1,
              size: 2,
            ),
          ),
        ),
        (
          host: 'strix',
          item: factoryItem(
            id: 'b',
            state: 'queued',
            prs: [factoryPR(number: 7, state: 'merged')],
            submission: const FactorySubmissionRef(
              id: 'sub-1',
              title: 'The queue spec',
              position: 2,
              size: 2,
            ),
          ),
        ),
      ],
      statuses: {('strix', 'a'): statusOf('a'), ('strix', 'b'): statusOf('b')},
    );

    final sets = floorSetsOf(model.allOrders);

    expect(sets, hasLength(1));
    expect(sets.single.title, 'The queue spec');
    expect(sets.single.size, 2);
    expect(sets.single.open, 1);
    expect(sets.single.words, '1 of 2 still open');
  });

  test('filtering to a set drops the groups it empties', () {
    const submission = FactorySubmissionRef(
      id: 'sub-1',
      title: 'The queue spec',
      position: 1,
      size: 2,
    );
    final model = modelOf(
      items: [
        (
          host: 'strix',
          item: factoryItem(id: 'a', state: 'queued', submission: submission),
        ),
        (host: 'strix', item: factoryItem(id: 'b', state: 'implementing')),
      ],
      statuses: {
        ('strix', 'a'): statusOf('a'),
        ('strix', 'b'): statusOf('b', waitingOn: 'worker'),
      },
    );
    final groups = floorListGroups(
      model.allOrders,
      const {},
      FloorGrouping.waitingOn,
      now,
    );
    final set = floorSetsOf(model.allOrders).single;

    final filtered = floorGroupsOfSet(groups, set);

    expect(filtered.map((group) => group.key), [floorQueuedGroupKey]);
    expect(filtered.single.rows.single.order.item.id, 'a');
  });

  test('a set\'s tier comes from the queue row', () {
    final model = modelOf(
      items: [
        (
          host: 'strix',
          item: factoryItem(id: 'a', rank: 'a1', state: 'queued'),
        ),
      ],
      statuses: {('strix', 'a'): statusOf('a')},
      queueRows: [queueRow('a', rank: 'a1', effectivePriority: 'high')],
      queueNext: [nextOf('a')],
    );

    final rows = queuedOf(runOrder(model)).rows;

    expect(rows.single.queue?.tier, FactoryPriority.high);
  });
}
