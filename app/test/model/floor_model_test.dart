import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/age.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/provider_words.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' show ThreadStatus;
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

HostCapacity _host(String name) => HostCapacity(
  host: name,
  reach: HostReach.live,
  lastContact: DateTime.utc(2026, 11, 17, 10),
  threads: 1,
  needsYou: 0,
);

void main() {
  test('the timeline keeps an item merged before today, the list does not', () {
    final now = DateTime(2026, 12, 12, 13, 5);
    final model = buildFloorModel(
      items: [
        (host: 'local', item: factoryItem(id: 'open-1')),
        (
          host: 'local',
          item: factoryItem(
            id: 'merged-today',
            state: 'closed',
            prs: [factoryPR(number: 288, state: 'merged')],
            updatedAt: now.subtract(const Duration(hours: 1)),
          ),
        ),
        (
          host: 'local',
          item: factoryItem(
            id: 'merged-yesterday',
            state: 'closed',
            prs: [factoryPR(number: 289, state: 'merged')],
            updatedAt: now.subtract(const Duration(hours: 30)),
          ),
        ),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );

    // The attention list draws open work and today's merges only (D1) …
    expect(
      model.allOrders.map((order) => order.item.id),
      unorderedEquals(['open-1', 'merged-today']),
    );
    // … while the Timeline's axis reaches back three days (D8), so an item
    // merged yesterday afternoon still has a row — and a read.
    expect(
      model.timelineOrders.map((order) => order.item.id),
      unorderedEquals(['open-1', 'merged-today', 'merged-yesterday']),
    );
  });

  test('excludes historical items and always populates all 5 Stage keys', () {
    final model = buildFloorModel(
      items: [
        (host: 'local', item: factoryItem(id: 'closed-1', state: 'closed')),
        (host: 'local', item: factoryItem(id: 'stopped-1', state: 'stopped')),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    );

    expect(model.allOrders, isEmpty);
    expect(model.byStage.keys.toSet(), Stage.values.toSet());
    for (final stage in Stage.values) {
      expect(model.byStage[stage], isEmpty);
    }
    expect(model.selectedOrder, isNull);
    expect(model.selectedNode, isNull);
  });

  test('project filtering narrows byStage and allOrders while listing all projects', () {
    final alphaDraft = factoryItem(
      id: 'alpha-1',
      state: 'draft',
      project: '/home/u/alpha',
    );
    final betaImpl = factoryItem(
      id: 'beta-1',
      state: 'implementing',
      project: '/home/u/beta',
      prs: [factoryPR(number: 77)],
    );
    final betaRepair = factoryItem(
      id: 'beta-2',
      state: 'repairing',
      project: '/home/u/beta',
      rounds: [factoryRound(number: 1), factoryRound(number: 2)],
    );

    final model = buildFloorModel(
      items: [
        (host: 'local', item: betaImpl),
        (host: 'local', item: alphaDraft),
        (host: 'local', item: betaRepair),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      projectFilter: 'beta',
    );

    expect(model.projects, ['alpha', 'beta']);
    expect(model.projectFilter, 'beta');
    expect(model.allOrders.map((o) => o.item.id), ['beta-1', 'beta-2']);
    expect(model.byStage[Stage.plan], isEmpty);
    expect(model.byStage[Stage.implement]!.length, 2);

    final implOrder = model.allOrders.firstWhere((o) => o.item.id == 'beta-1');
    expect(implOrder.code, 'BETA-1');
    expect(implOrder.projectName, 'beta');
    expect(implOrder.doneSteps, 1);
    expect(implOrder.totalSteps, 5);
    expect(implOrder.progressLabel, '1 PR');
    expect(implOrder.summaryLabel, 'Implementing');

    final repairOrder = model.allOrders.firstWhere(
      (o) => o.item.id == 'beta-2',
    );
    expect(repairOrder.progressLabel, 'Round 2');
    expect(repairOrder.summaryLabel, 'Repair 2/3');
  });

  test('a queued order waits in the queue, not in the Plan station', () {
    final floor = buildFloorModel(
      items: [
        (host: 'local', item: factoryItem(id: 'item-draft', state: 'draft')),
        (host: 'local', item: factoryItem(id: 'item-queued', state: 'queued')),
        (
          host: 'local',
          item: factoryItem(id: 'item-impl', state: 'implementing'),
        ),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    );

    expect(floor.byStage[Stage.plan]!.map((o) => o.item.id), ['item-draft']);
    expect(
      floor.byStage.values.expand((orders) => orders).map((o) => o.item.id),
      isNot(contains('item-queued')),
    );
    expect(floor.lineCount, 2);
    // Still an active order: the header counts it and the queue lists it.
    expect(floor.allOrders.map((o) => o.item.id), contains('item-queued'));
  });

  test('currentStageNode picks the decision stage, then the last stage', () {
    final decision = FactoryDecision(
      id: 'dec-1',
      kind: 'question',
      question: 'Ship with warning?',
      reason: 'One optional check skipped',
      effectID: 'eff-1',
      createdAt: '2026-11-17T09:40:00Z',
    );
    final asking = buildFloorModel(
      items: [
        (
          host: 'local',
          item: factoryItem(
            id: 'item-ask',
            state: 'implementing',
            decision: decision,
          ),
        ),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
    );
    expect(currentStageNode(asking.allOrders.single)?.id, 'implement');

    final ready = buildFloorModel(
      items: [
        (host: 'local', item: factoryItem(id: 'item-ready', state: 'ready')),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    );
    expect(currentStageNode(ready.allOrders.single)?.id, 'ready');
  });

  test('selection keeps matching item/node and falls back gracefully when absent', () {
    final decision = FactoryDecision(
      id: 'dec-1',
      kind: 'question',
      question: 'Ship with warning?',
      reason: 'One optional check skipped',
      effectID: 'eff-1',
      createdAt: '2026-11-17T09:40:00Z',
    );
    final needsYouItem = factoryItem(
      id: 'item-ask',
      state: 'needs_input',
      stage: 'review',
      decision: decision,
      updatedAt: DateTime.utc(2026, 11, 17, 9),
    );
    final runningOlder = factoryItem(
      id: 'item-old',
      state: 'implementing',
      updatedAt: DateTime.utc(2026, 11, 17, 8),
    );
    final runningNewer = factoryItem(
      id: 'item-new',
      state: 'implementing',
      updatedAt: DateTime.utc(2026, 11, 17, 11),
    );

    // Explicit valid selection is preserved.
    final explicit = buildFloorModel(
      items: [
        (host: 'local', item: runningOlder),
        (host: 'local', item: needsYouItem),
        (host: 'local', item: runningNewer),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      selectedItemId: 'item-new',
      selectedNodeId: 'plan',
    );
    expect(explicit.selectedOrder?.item.id, 'item-new');
    expect(explicit.selectedNode?.id, 'plan');
    expect(explicit.byStage[Stage.implement]!.map((o) => o.item.id), [
      'item-new',
      'item-old',
    ]);

    // Disappeared item & node fall back to needsYou order and its default node.
    final fallback = buildFloorModel(
      items: [
        (host: 'local', item: runningOlder),
        (host: 'local', item: needsYouItem),
        (host: 'local', item: runningNewer),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      selectedItemId: 'deleted-item',
      selectedNodeId: 'deleted-node',
    );
    expect(fallback.selectedOrder?.item.id, 'item-ask');
    expect(fallback.selectedOrder?.summaryLabel, 'Ship with warning?');
    expect(fallback.selectedNode?.id, 'review');
  });

  test('a selection that names its host never docks another host\'s twin', () {
    // Two daemons hold an item with the same reading id: a link names one of
    // them, and the floor lists both.
    final local = factoryItem(
      id: 'wo-1',
      title: 'The local one',
      state: 'implementing',
    );
    final remote = factoryItem(
      id: 'wo-1',
      title: 'The remote one',
      state: 'implementing',
    );

    FloorModel floor({String? host, String? id = 'wo-1'}) => buildFloorModel(
      items: [(host: 'local', item: local), (host: 'strix', item: remote)],
      independentAgents: const [],
      hosts: [_host('local'), _host('strix')],
      needsYouCount: 0,
      readyPullCount: 0,
      selectedItemId: id,
      selectedItemHost: host,
    );

    // The pair decides, whichever host it names.
    expect(floor(host: 'strix').selectedOrder?.host, 'strix');
    expect(floor(host: 'local').selectedOrder?.host, 'local');

    // A host the floor is not showing selects nothing: the twin on another host
    // is not what the address named, so it is not docked in its place.
    expect(floor(host: 'gone').selectedOrder, isNull);

    // A selection with no host — what the Floor had before links carried one —
    // still matches by id.
    expect(floor(host: null).selectedOrder?.item.id, 'wo-1');
  });

  group('the queue', () {
    /// One item with the queue's edges on it: needs and not-alongside travel
    /// as the item carries them.
    FactoryItem queued(
      String id, {
      String title = '',
      String state = 'queued',
      List<String> needs = const [],
      List<String> notAlongside = const [],
    }) {
      final json = factoryItem(
        id: id,
        title: title.isEmpty ? 'The work of $id' : title,
        state: state,
      ).toJson();
      if (needs.isNotEmpty) json['needs'] = needs;
      if (notAlongside.isNotEmpty) json['notAlongside'] = notAlongside;
      return FactoryItem.fromJson(json);
    }

    QueueRow row(
      FactoryItem item, {
      String? rank,
      bool lane = false,
      String? waiting,
      List<String> on = const [],
      Map<String, Object?> extra = const {},
    }) {
      final entry = <String, Object?>{
        'itemId': item.id,
        'rank': rank,
        'lane': lane,
        'waiting': waiting,
        'on': on,
        ...extra,
      };
      return QueueRow(
        entry: FactoryQueueEntry.fromJson(entry),
        item: item,
        on: on,
      );
    }

    FloorModel project(
      List<QueueRow> rows, {
      int lanes = 2,
      int held = 0,
      DateTime? now,
    }) => buildFloorModel(
      items: [
        for (final entry in rows)
          if (entry.item != null) (host: 'local', item: entry.item!),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: rows,
      lanes: lanes,
      held: held,
      queueHost: 'local',
      now: now,
    );

    test(
      'a waiting row carries its priority, and any notable row groups it',
      () {
        final model = project([
          row(
            queued('item-1'),
            rank: 'a0',
            waiting: 'lane',
            extra: {'priority': 'urgent', 'effectivePriority': 'urgent'},
          ),
          row(queued('item-2'), rank: 'a1', waiting: 'lane'),
        ]);

        expect(model.queue, hasLength(2));
        final urgent = model.queue.first;
        expect(urgent.priority.own, FactoryPriority.urgent);
        expect(urgent.priority.effective, FactoryPriority.urgent);
        expect(urgent.priority.isNotable, isTrue);
        expect(urgent.showTierGroup, isTrue);

        final normal = model.queue.last;
        expect(normal.priority.effective, FactoryPriority.normal);
        expect(
          normal.showTierGroup,
          isTrue,
          reason: 'one non-normal row turns tier headers on for the whole list',
        );
      },
    );

    test('a queue of only normal rows draws no tier headers', () {
      final model = project([
        row(queued('item-1'), rank: 'a0', waiting: 'lane'),
      ]);

      expect(model.queue.single.showTierGroup, isFalse);
      expect(model.queue.single.priority.effective, FactoryPriority.normal);
    });

    test('an order reads the bridge\u2019s priority and names its donor', () {
      final donor = queued('item-1', title: 'Fix the sign-in redirect');
      final dependent = queued('item-2');
      final model = buildFloorModel(
        items: [(host: 'local', item: donor), (host: 'local', item: dependent)],
        independentAgents: const [],
        hosts: [_host('local')],
        needsYouCount: 0,
        readyPullCount: 0,
        statuses: {
          ('local', 'item-2'): FactoryItemStatus.fromJson({
            'itemId': 'item-2',
            'retryNeedsRounds': false,
            'unpushed': 0,
            'unpushedKnown': false,
            'observedAt': '2026-12-12T12:00:00Z',
            'waitingSince': '',
            'priority': 'normal',
            'effectivePriority': 'urgent',
            'inheritedFrom': 'item-1',
          }),
        },
      );

      final order = model.allOrders.firstWhere(
        (each) => each.item.id == 'item-2',
      );
      expect(order.priority.own, FactoryPriority.normal);
      expect(order.priority.effective, FactoryPriority.urgent);
      expect(order.priority.inherited, isTrue);
      expect(order.priority.inheritedFromTitle, 'Fix the sign-in redirect');
    });

    test('an item status shows a scheduler wait without a queue snapshot', () {
      final item = queued('item-1', state: 'reviewing');
      final model = buildFloorModel(
        items: [(host: 'local', item: item)],
        independentAgents: const [],
        hosts: [_host('local')],
        needsYouCount: 0,
        readyPullCount: 0,
        statuses: {
          ('local', item.id): FactoryItemStatus.fromJson({
            'itemId': item.id,
            'retryNeedsRounds': false,
            'unpushed': 0,
            'unpushedKnown': false,
            'observedAt': '2026-12-12T12:00:00Z',
            'waitingOn': 'provider',
            'waitingSince': '',
          }),
        },
      );

      expect(model.allOrders.single.status, ThreadStatus.idle);
      expect(attentionLine(model.allOrders), isNot(contains('running')));
    });

    test('lanes fill the rack, and the ones nothing holds are empty', () {
      final held = queued('item-1', title: 'Held order');
      final model = project(
        [
          row(held, rank: 'a0', lane: true),
          row(queued('item-2'), rank: 'a1', waiting: 'lane'),
        ],
        lanes: 3,
        held: 1,
      );

      expect(model.lanes, hasLength(3));
      expect(model.lanes.first.filled, isTrue);
      expect(model.lanes.first.title, 'Held order');
      expect(model.lanes.first.status, ThreadStatus.running);
      expect(
        [for (final lane in model.lanes.skip(1)) lane.filled],
        [false, false],
      );
      expect(model.held, 1);
      expect(model.queueHost, 'local');
    });

    test('each waiting order says why, in words', () {
      final needed = queued('item-1', title: 'Prioritize intake queue labels');
      final model = project([
        row(needed, rank: 'a0', lane: true),
        row(queued('item-2'), rank: 'a1', waiting: 'lane'),
        row(queued('item-3'), rank: 'a2', waiting: 'need', on: [needed.id]),
        row(
          queued('item-4'),
          rank: 'a3',
          waiting: 'not_alongside',
          on: [needed.id],
        ),
        row(queued('item-5'), rank: 'a4', waiting: 'ci'),
        row(queued('item-6'), rank: 'a5', waiting: 'person'),
      ]);

      expect([for (final order in model.queue) order.rank], [1, 2, 3, 4, 5]);
      expect(
        [for (final order in model.queue) order.reason],
        [
          'Waiting for a lane',
          'Waiting for Prioritize intake queue labels',
          'Waiting for Prioritize intake queue labels to finish (not run alongside)',
          'Waiting for CI',
          'Waiting for you',
        ],
      );
    });

    // The strix incident of 13 December: an order whose review had finished
    // waited for a not-alongside partner's lane, and its card read
    // "Reviewing" with a running dot.
    test('a started order waiting on a partner says so and is not running', () {
      final partner = queued(
        'item-1',
        title: 'Journal size 3',
        state: 'implementing',
      );
      final waiting = queued(
        'item-2',
        title: 'Fast restart 1',
        state: 'reviewing',
        notAlongside: ['item-1'],
      );
      final model = project([
        row(partner, rank: 'a0', lane: true),
        row(waiting, rank: 'a1', waiting: 'not_alongside', on: [partner.id]),
      ]);

      final order = model.allOrders.firstWhere((o) => o.item.id == 'item-2');
      expect(order.status, ThreadStatus.idle);
      expect(
        order.summaryLabel,
        'Waiting for Journal size 3 to finish (not run alongside)',
      );
      expect(
        order.dag.nodes.where((n) => n.status == ThreadStatus.running),
        isEmpty,
        reason: 'no step of an order the scheduler holds back is running',
      );
      // The order still sits at its stage, and the queue lists it with the
      // same words.
      expect(model.byStage[order.stage]!.map((o) => o.item.id), ['item-2']);
      expect(model.queue.single.reason, order.summaryLabel);

      // The partner holding the lane is running as before.
      final holder = model.allOrders.firstWhere((o) => o.item.id == 'item-1');
      expect(holder.status, ThreadStatus.running);
    });

    // The disk floor holds a spawn back the way the lane gate does, so an
    // order it stops is waiting, not running: no worker was started for it.
    test('an order the disk floor holds back is waiting and not running', () {
      final waiting = queued(
        'item-2',
        title: 'Reclaim checkouts',
        state: 'reviewing',
      );
      final model = project([
        row(queued('item-1', state: 'implementing'), rank: 'a0', lane: true),
        row(waiting, rank: 'a1', waiting: 'disk'),
      ]);

      final order = model.allOrders.firstWhere((o) => o.item.id == 'item-2');
      expect(order.status, ThreadStatus.idle);
      expect(order.summaryLabel, 'Waiting for disk');
      expect(
        order.dag.nodes.where((n) => n.status == ThreadStatus.running),
        isEmpty,
        reason: 'no step of an order the floor holds back is running',
      );
      expect(model.queue.single.reason, 'Waiting for disk');
    });

    // The strix incident of 14 December: the ollama-cloud plan hit its weekly
    // limit, the factory paused the provider, and the items it held back had no
    // reason in the queue, so they looked idle for no cause.
    test('an order held for a paused provider says which and until when', () {
      final now = DateTime(2026, 12, 14, 0, 5);
      final until = DateTime(2026, 12, 14, 1, 10);
      final waiting = queued(
        'item-2',
        title: 'Reclaim checkouts',
        state: 'reviewing',
      );
      final model = project([
        row(
          waiting,
          rank: 'a0',
          waiting: 'provider',
          extra: {'provider': 'ollama-cloud', 'until': until.toIso8601String()},
        ),
      ], now: now);

      final order = model.allOrders.single;
      // It lifts by itself and no worker runs for it: idle, not running and
      // not needing the person.
      expect(order.status, ThreadStatus.idle);
      final words =
          'Waiting for Ollama Cloud, paused until '
          '${localClockLabel(until, now)}';
      expect(order.summaryLabel, words);
      expect(model.queue.single.reason, words);
      expect(
        order.dag.nodes.where((n) => n.status == ThreadStatus.running),
        isEmpty,
      );
      expect(waitsOnScheduler('provider'), isTrue);
    });

    // An external agent's pause lasts until its account's limit resets, days
    // away. The Overview queue row must date it: a bare "01:01" read at 03:00
    // looks like a time already past.
    test('a multi-day agent pause shows the day it ends, not a bare clock', () {
      final now = DateTime(2026, 12, 14, 3, 0);
      final until = DateTime(2026, 12, 15, 1, 1);
      final waiting = queued(
        'item-2',
        title: 'Reclaim checkouts',
        state: 'reviewing',
      );
      final model = project([
        row(
          waiting,
          rank: 'a0',
          waiting: 'provider',
          extra: {'provider': 'agent:claude', 'until': until.toIso8601String()},
        ),
      ], now: now);

      final words =
          'Waiting for Claude agent, paused until '
          '${localClockLabel(until, now)}';
      expect(words, contains('2026-12-15 01:01'));
      expect(model.allOrders.single.summaryLabel, words);
      expect(model.queue.single.reason, words);
    });

    // The strix pass that took every agent slot: the item's lane was free and
    // its resume had nowhere to run, so it waited with nothing running for it.
    // "Waiting for a lane" would send a reader looking for the wrong thing.
    test('an order waiting for an agent slot says so and is idle', () {
      final waiting = queued('item-1', title: 'Reap inherited children');
      final model = project([
        row(waiting, rank: 'a0', lane: true, waiting: 'slot'),
      ]);

      final order = model.allOrders.single;
      expect(order.status, ThreadStatus.idle);
      expect(model.queue.single.reason, 'Waiting for an agent slot');
      expect(waitsOnScheduler('slot'), isTrue);
      expect(
        order.dag.nodes.where((n) => n.status == ThreadStatus.running),
        isEmpty,
      );
    });

    // The strix reviewers parked ten hours on the subagent model consent: the
    // item held its lane, its effect stayed dispatched, and nothing said a
    // person was needed.
    test('an order whose worker asks for a person needs you and says what', () {
      final reviewing = queued(
        'item-1',
        title: 'Journal size 3',
        state: 'reviewing',
      );
      final model = project([
        row(
          reviewing,
          rank: 'a0',
          lane: true,
          waiting: 'person',
          extra: {
            'ask': {
              'agentId': 'agent-reviewer',
              'role': 'reviewer',
              'kind': 'approval',
              'requestId': 'subagent-model-consent',
              'text': 'Subagent will use glm-5.3-flash. Approve?',
              'since': '2026-12-13T15:00:00Z',
            },
          },
        ),
      ]);

      final order = model.allOrders.single;
      expect(order.status, ThreadStatus.needsYou);
      expect(
        order.summaryLabel,
        'Waiting for you: Subagent will use glm-5.3-flash. Approve?',
      );
      expect(model.queue.single.reason, order.summaryLabel);
      expect(model.queue.single.status, ThreadStatus.needsYou);
      expect(attentionLine(model.allOrders), '1 need you');
      expect(
        order.dag.nodes.where((n) => n.status == ThreadStatus.running),
        isEmpty,
        reason: 'the reviewer is parked on the request, not reviewing',
      );
    });

    test('a person wait with no ask is still just "Waiting for you"', () {
      final model = project([
        row(
          queued('item-1', state: 'reviewing'),
          rank: 'a0',
          waiting: 'person',
        ),
      ]);
      expect(model.queue.single.reason, 'Waiting for you');
      // A decision paints needs-you through the item, not through the queue.
      expect(model.queue.single.status, ThreadStatus.idle);
    });

    test('the queue draws needs between orders, layered by what they need', () {
      final base = queued('item-1', title: 'Base order', state: 'ready');
      final stacked = queued('item-2', needs: ['item-1']);
      final apart = queued('item-3', notAlongside: ['item-1']);
      final model = project([
        row(base, rank: 'a0', lane: true),
        row(stacked, rank: 'a1', waiting: 'need', on: ['item-1']),
        row(apart, rank: 'a2', waiting: 'not_alongside', on: ['item-1']),
      ], held: 1);

      // Columns come first (factory queue page D3): the root and the order
      // that is not alongside it share the first column, the order that
      // needs it the next.
      expect(model.queueNodes.map((node) => node.itemID), [
        'item-1',
        'item-3',
        'item-2',
      ]);
      // What an order needs is drawn before it, so the conduit runs forward.
      final base1 = model.queueNodes.firstWhere((n) => n.itemID == 'item-1');
      final stack = model.queueNodes.firstWhere((n) => n.itemID == 'item-2');
      expect(stack.layer, base1.layer + 1);

      final need = model.queueEdges.singleWhere((e) => !e.notAlongside);
      expect((need.from, need.to), ('item-1', 'item-2'));
      final alongside = model.queueEdges.singleWhere((e) => e.notAlongside);
      expect({alongside.from, alongside.to}, {'item-1', 'item-3'});
    });

    test('a queue that was never read has no lanes and nothing waiting', () {
      final model = buildFloorModel(
        items: const [],
        independentAgents: const [],
        hosts: [_host('local')],
        needsYouCount: 0,
        readyPullCount: 0,
      );

      expect(model.lanes, isEmpty);
      expect(model.queue, isEmpty);
      expect(model.queueNodes, isEmpty);
      expect(model.queueEdges, isEmpty);
      expect(model.queueHost, isNull);
    });
  });

  group('an order waiting on checks', () {
    FloorOrderSummary orderOf(FactoryItem item) => buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    ).allOrders.single;

    FactoryItem checking(List<FactoryCheck>? checks) => factoryItem(
      id: 'wo-ci',
      state: 'checking',
      rounds: [
        factoryRound(
          number: 1,
          ci: checks == null ? null : factoryCI(checks: checks),
        ),
      ],
    );

    test('is in the Checks station, not Review', () {
      final model = buildFloorModel(
        items: [
          (host: 'local', item: checking(null)),
          (host: 'local', item: factoryItem(id: 'wo-rv', state: 'reviewing')),
        ],
        independentAgents: const [],
        hosts: [_host('local')],
        needsYouCount: 0,
        readyPullCount: 0,
      );

      expect(model.byStage[Stage.checks]!.map((o) => o.item.id), ['wo-ci']);
      expect(model.byStage[Stage.review]!.map((o) => o.item.id), ['wo-rv']);
    });

    test(
      'says how many checks passed, in the status colour while none failed',
      () {
        final order = orderOf(
          checking([
            factoryCheck(name: 'a'),
            factoryCheck(name: 'b', status: 'in_progress', conclusion: ''),
          ]),
        );

        expect(order.stage, Stage.checks);
        expect(order.summaryLabel, '1 of 2 checks passed');
        expect(order.summaryStatus, ThreadStatus.running);
      },
    );

    test('a failed check tints the summary as failed', () {
      final order = orderOf(
        checking([
          factoryCheck(name: 'a'),
          factoryCheck(name: 'b', conclusion: 'failure'),
        ]),
      );

      expect(order.summaryLabel, '1 of 2 checks passed \u00b7 1 failed');
      expect(order.summaryStatus, ThreadStatus.failed);
      // The order itself is not failed: the factory will repair it.
      expect(order.status, ThreadStatus.running);
    });

    test('with no evidence waits for the checks to start', () {
      expect(
        orderOf(checking(null)).summaryLabel,
        'Waiting for checks to start',
      );
      expect(
        orderOf(factoryItem(state: 'checking')).summaryLabel,
        'Waiting for checks to start',
      );
    });

    test('the line runs implement, checks, review, ready', () {
      final order = orderOf(checking(null));

      expect(order.dag.nodes.map((n) => n.id), [
        'plan',
        'implement',
        'checks',
        'review',
        'ready',
      ]);
      expect(order.dag.nodes.map((n) => n.status), [
        ThreadStatus.ready,
        ThreadStatus.ready,
        ThreadStatus.running,
        ThreadStatus.idle,
        ThreadStatus.idle,
      ]);
      expect(order.doneSteps, 2);
      expect(order.totalSteps, 5);
      expect(order.dag.defaultSelectedId, 'checks');
      expect(order.dag.nodes[2].detail, 'Waiting for checks to start');
    });

    test('goes back through Checks after a repair round', () {
      for (final (state, stage) in [
        ('reviewing', Stage.review),
        ('repairing', Stage.implement),
        ('checking', Stage.checks),
        ('reviewing', Stage.review),
      ]) {
        expect(stageOf(factoryItem(state: state)), stage, reason: state);
      }
    });
  });

  // Legibility spec D8: the Floor says when the factory itself is unwell, and
  // says nothing when it is not.
  group('factory health rows', () {
    final now = DateTime.utc(2026, 11, 17, 10);

    FactoryHealth health({
      String scheduler = 'running',
      int failures = 0,
      String lastError = '',
      String lastErrorAt = '2026-11-17T09:56:00Z',
      String? passStartedAt,
      String forgePausedTil = '',
      int failingItems = 0,
      String waitingFor = '',
      String refused = '',
      List<FactoryProviderPause>? providerPauses,
      List<FactoryProviderPoolStatus>? providerPools,
      List<FactoryTokenRefusal>? tokenRefusals,
      List<FactorySignal>? signals,
      DaemonRestart? restart,
    }) => FactoryHealth(
      providerPauses: providerPauses,
      providerPools: providerPools,
      tokenRefusals: tokenRefusals,
      signals: signals,
      scheduler: scheduler,
      lastPassAt: '2026-11-17T09:55:00Z',
      passStartedAt: passStartedAt,
      failures: failures,
      lastError: lastError,
      lastErrorAt: lastErrorAt,
      forgePausedTil: forgePausedTil,
      failingItems: failingItems,
      idleItems: 0,
      restart:
          restart ??
          (waitingFor.isEmpty && refused.isEmpty
              ? null
              : DaemonRestart(
                  reasons: const ['new build'],
                  waitingFor: waitingFor,
                  refused: refused,
                )),
    );

    test('a refused token gives one warning row naming the forge and repo', () {
      final rows = factoryHealthRows(
        'local',
        health(
          tokenRefusals: const [
            FactoryTokenRefusal(
              repoID: 'acme/marshal',
              forge: 'GitHub',
              since: '2026-11-17T09:40:00Z',
            ),
          ],
        ),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.tone, HealthTone.warning);
      expect(row.title, 'GitHub refuses the saved token');
      expect(
        row.detail,
        'Work on acme/marshal waits. Save a new token in '
        'Settings › Connections, and it goes on by itself.',
      );
    });

    test('two refused repositories give two rows', () {
      final rows = factoryHealthRows(
        'local',
        health(
          tokenRefusals: const [
            FactoryTokenRefusal(
              repoID: 'acme/marshal',
              forge: 'GitHub',
              since: '2026-11-17T09:40:00Z',
            ),
            FactoryTokenRefusal(
              repoID: 'acme/other',
              forge: 'GitHub',
              since: '2026-11-17T09:41:00Z',
            ),
          ],
        ),
        now,
      );
      expect(rows, hasLength(2));
      expect(rows.map((r) => r.title), [
        'GitHub refuses the saved token',
        'GitHub refuses the saved token',
      ]);
    });

    test('an absent tokenRefusals field gives no row', () {
      expect(factoryHealthRows('local', health(), now), isEmpty);
    });

    test('a healthy factory has no health rows', () {
      expect(factoryHealthRows('local', health(), now), isEmpty);
      // An older bridge that does not serve the route says nothing at all: that
      // is not a healthy factory, and it is not trouble either.
      expect(factoryHealthRows('local', null, now), isEmpty);
    });

    test('a stopped factory shows the restart command', () {
      final rows = factoryHealthRows(
        'studio',
        health(scheduler: 'stopped'),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'The factory has stopped');
      expect(
        row.detail,
        'Nothing moves until Marshal restarts. Run this on studio:',
      );
      expect(row.tone, HealthTone.stopped);
      expect(row.command, 'marshal daemon restart');
    });

    test('a stuck factory has one row, with its last error', () {
      final rows = factoryHealthRows(
        'studio',
        health(
          scheduler: 'stuck',
          lastError: 'the factory pass has been stuck for 15m0s; it restarted itself 2 times this hour, so a person must look: see /tmp/stuck.txt',
          passStartedAt: now
              .subtract(const Duration(minutes: 30))
              .toIso8601String(),
        ),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'The factory is stuck');
      expect(
        row.detail,
        'Nothing moves until Marshal restarts. The error: the factory pass '
        'has been stuck for 15m0s; it restarted itself 2 times this hour, so '
        'a person must look: see /tmp/stuck.txt. Run this on studio:',
      );
      expect(row.tone, HealthTone.stopped);
      expect(row.command, 'marshal daemon restart');
    });

    // A pass that never returns (reliability finding 2): the scheduler is
    // inside one pass, so nothing is being started. The Floor says so once the
    // pass is older than the bridge's own threshold, and not before.
    test('a pass that has run past the threshold is called stuck', () {
      final started = now.subtract(factoryPassStuckAfter);
      final rows = factoryHealthRows(
        'studio',
        health(passStartedAt: started.toIso8601String()),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'No new work is starting');
      expect(
        row.detail,
        'The factory has been on one step since ${exactTimeLabel(started)}.',
      );
      expect(row.tone, HealthTone.warning);
      expect(row.age, relativeAge(started, now));
    });

    test('a pass one second inside the threshold is not called stuck', () {
      final started = now.subtract(
        factoryPassStuckAfter - const Duration(seconds: 1),
      );
      expect(
        factoryHealthRows(
          'studio',
          health(passStartedAt: started.toIso8601String()),
          now,
        ),
        isEmpty,
      );
    });

    // A pass that finished is not in progress: the bridge omits the start, and
    // an old pass that did not return is the only thing the row is about.
    test('a finished pass has no start and no stuck row', () {
      expect(
        factoryHealthRows('studio', health(passStartedAt: null), now),
        isEmpty,
      );
      expect(
        factoryHealthRows('studio', health(passStartedAt: ''), now),
        isEmpty,
      );
    });

    String hhmm(DateTime at) {
      final local = at.toLocal();
      String two(int v) => v.toString().padLeft(2, '0');
      return '${two(local.hour)}:${two(local.minute)}';
    }

    test('a forge pause is a wait and not a row', () {
      final until = DateTime.utc(2026, 11, 17, 10, 15);
      expect(
        factoryHealthRows(
          'local',
          health(forgePausedTil: until.toIso8601String()),
          now,
        ),
        isEmpty,
      );
      expect(
        factoryWaits(health(forgePausedTil: until.toIso8601String()), now),
        ['Checks resume at ${hhmm(until)}'],
      );
    });

    test('a waiting provider is a wait, and a paused one is neither', () {
      final until = now.add(const Duration(minutes: 70));
      final retry = now.add(const Duration(minutes: 12));
      final both = health(
        providerPauses: [
          FactoryProviderPause(
            provider: 'acme',
            until: until.toIso8601String(),
            reason: 'HTTP 429: limit',
          ),
        ],
        providerPools: [
          FactoryProviderPoolStatus(
            provider: 'acme',
            turns: 8,
            reserved: 8,
            inFlight: 0,
            inFlightKnown: true,
            retryAt: retry.toIso8601String(),
          ),
          FactoryProviderPoolStatus(
            provider: 'openscale',
            turns: 8,
            reserved: 8,
            requests: 8,
            inFlight: 8,
            inFlightKnown: true,
            retryAt: retry.toIso8601String(),
          ),
          FactoryProviderPoolStatus(
            provider: 'ollama-cloud',
            turns: 4,
            reserved: 4,
            inFlight: 0,
            inFlightKnown: true,
            retryAt: now.subtract(const Duration(minutes: 1)).toIso8601String(),
          ),
        ],
      );
      expect(factoryHealthRows('local', both, now), isEmpty);
      expect(factoryWaits(both, now), [
        'Openscale takes more work at ${hhmm(retry)}',
      ]);
    });

    test('a wait whose time has passed is gone', () {
      expect(
        factoryWaits(
          health(
            forgePausedTil: now
                .subtract(const Duration(minutes: 1))
                .toIso8601String(),
            providerPools: [
              FactoryProviderPoolStatus(
                provider: 'openscale',
                turns: 8,
                reserved: 8,
                requests: 8,
                inFlight: 8,
                inFlightKnown: true,
                retryAt: now
                    .subtract(const Duration(minutes: 1))
                    .toIso8601String(),
              ),
            ],
          ),
          now,
        ),
        isEmpty,
      );
      expect(factoryWaits(null, now), isEmpty);
    });

    test('a host signal is a row with what it means', () {
      final rows = factoryHealthRows(
        'local',
        health(
          signals: const [
            FactorySignal(
              kind: 'tmp_space',
              text: 'Temporary storage is 91% full',
              severity: 'warn',
            ),
            FactorySignal(
              kind: 'model_failures',
              text: 'vendor/flaky failed 4 turns in the last hour',
              severity: 'warn',
            ),
            FactorySignal(
              kind: 'review_escape',
              text:
                  '40% of the work vendor/sloppy passed then failed its checks',
              severity: 'warn',
            ),
            FactorySignal(
              kind: 'round_budget',
              text: '1 repair round left',
              severity: 'info',
            ),
            FactorySignal(
              kind: 'a_newer_signal',
              text: 'Something new',
              severity: 'warn',
            ),
          ],
        ),
        now,
      );
      final byTitle = {for (final row in rows) row.title: row};
      expect(
        byTitle['Temporary storage is 91% full']!.detail,
        'Builds may start to fail.',
      );
      expect(
        byTitle['vendor/flaky failed 4 turns in the last hour']!.detail,
        'The factory tries them again, so work is slower.',
      );
      expect(
        byTitle['40% of the work vendor/sloppy passed then failed its checks']!
            .detail,
        'Its reviews may be missing problems.',
      );
      expect(byTitle['1 repair round left']!.detail, '');
      expect(byTitle['1 repair round left']!.tone, HealthTone.note);
      expect(byTitle['Something new']!.detail, '');
      expect(byTitle['Something new']!.tone, HealthTone.warning);
    });

    test('a review warning carries its items and their host', () {
      final rows = factoryHealthRows(
        'studio',
        health(
          signals: const [
            FactorySignal(
              kind: 'review_escape',
              text:
                  '4 of 12 reviews by vendor/model passed work that then '
                  'failed its checks',
              severity: 'warn',
              model: 'vendor/model',
              reviews: 12,
              escapes: 4,
              items: [
                FactorySignalItem(id: 'wo-1', title: 'First item'),
                FactorySignalItem(id: 'wo-2', title: 'Second item'),
              ],
            ),
          ],
        ),
        now,
      );
      final row = rows.single;
      expect(
        row.title,
        '4 of 12 reviews by vendor/model passed work that then failed its '
        'checks',
      );
      expect(
        row.detail,
        'Its reviews may be missing problems. The work it passed:',
      );
      expect(row.items, hasLength(2));
      expect(row.items.first, (
        host: 'studio',
        id: 'wo-1',
        title: 'First item',
      ));
      expect(row.items.last, (
        host: 'studio',
        id: 'wo-2',
        title: 'Second item',
      ));
      // A Floor showing several hosts keeps the items too.
      final renamed = row.onHost('studio');
      expect(renamed.items, row.items);
    });

    test('a review warning from an older daemon has no items', () {
      final rows = factoryHealthRows(
        'local',
        health(
          signals: const [
            FactorySignal(
              kind: 'review_escape',
              text:
                  '40% of the work vendor/sloppy passed then failed its checks',
              severity: 'warn',
            ),
          ],
        ),
        now,
      );
      final row = rows.single;
      expect(row.items, isEmpty);
      expect(row.detail, 'Its reviews may be missing problems.');
    });

    test('rows come worst first and keep their order among equals', () {
      final rows = factoryHealthRows(
        'local',
        health(
          scheduler: 'running',
          failures: 2,
          lastError: 'tick failed',
          failingItems: 2,
          restart: const DaemonRestart(
            reasons: ['new build'],
            waitingFor: 'a running turn',
          ),
          signals: const [
            FactorySignal(
              kind: 'tmp_space',
              text: 'Temporary storage is 91% full',
              severity: 'warn',
            ),
          ],
        ),
        now,
      );
      expect(rows.map((row) => row.tone).toList(), [
        HealthTone.warning,
        HealthTone.warning,
        HealthTone.warning,
        HealthTone.note,
      ]);
      expect(rows[0].title, 'The factory hit an error 2 times in a row');
      expect(rows[1].title, "Checks can't be read for 2 items");
      expect(rows[2].title, 'Temporary storage is 91% full');
      expect(rows[3].title, 'A new build is ready');

      final stopped = factoryHealthRows(
        'local',
        health(scheduler: 'stopped', failures: 1, failingItems: 1),
        now,
      );
      expect(stopped.first.tone, HealthTone.stopped);
      expect(stopped.first.title, 'The factory has stopped');
      expect(stopped.last.tone, HealthTone.warning);
    });

    test('a row on one of several hosts names it in the title', () {
      final row = factoryHealthRows(
        'studio',
        health(scheduler: 'stopped'),
        now,
      ).single.onHost('studio');
      expect(row.title, 'The factory has stopped on studio');
      expect(
        row.detail,
        'Nothing moves until Marshal restarts. Run this on studio:',
      );
      expect(row.command, 'marshal daemon restart');
    });

    // A provider configured as a web address is named without its ending, and
    // a name with a version in it keeps it (Q5).
    test('a web address loses its ending, and a version does not', () {
      expect(providerDisplayName('openscale.so'), 'Openscale');
      expect(providerDisplayName('ollama-cloud'), 'Ollama Cloud');
      expect(providerDisplayName('qwen3.5'), 'Qwen3.5');
    });

    test('a pending restart names the command and what it waits for', () {
      final rows = factoryHealthRows(
        'studio',
        health(waitingFor: 'a running turn'),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'A new build is ready');
      expect(
        row.detail,
        'It loads when nothing is running (waiting for: a running turn). '
        'To load it now, run this on studio:',
      );
      expect(row.tone, HealthTone.note);
      expect(row.command, 'marshal daemon restart');
    });

    test('a refused build says it failed', () {
      final rows = factoryHealthRows(
        'studio',
        health(refused: 'exit status 1'),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'The new build failed to start');
      expect(row.detail, 'exit status 1');
      expect(row.tone, HealthTone.warning);
    });

    test('a failing scheduler carries the age of its last error', () {
      final rows = factoryHealthRows(
        'local',
        health(failures: 3, lastError: 'tick: item item-1 failed'),
        now,
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'The factory hit an error 3 times in a row');
      expect(
        row.detail,
        'It keeps trying. The error: tick: item item-1 failed',
      );
      // 09:56 to 10:00 is four minutes.
      expect(row.age, '4m');

      final one = factoryHealthRows(
        'local',
        health(failures: 1, lastError: ''),
        now,
      ).single;
      expect(one.title, 'The factory hit an error');
      expect(one.detail, 'It keeps trying.');
    });
  });

  group('an item a daemon update holds', () {
    final item = factoryItem(
      id: 'wo-held',
      state: 'implementing',
      project: '/home/u/widgets',
    );

    FloorModel build({required bool held}) => buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
      heldItems: held ? {('local', 'wo-held')} : const {},
    );

    test('is waiting, not running', () {
      final running = build(held: false).allOrders.single;
      expect(running.status, ThreadStatus.running);
      expect(running.summaryLabel, 'Implementing');

      final order = build(held: true).allOrders.single;
      expect(order.held, isTrue);
      expect(order.status, ThreadStatus.idle);
      expect(order.summaryStatus, ThreadStatus.idle);
      expect(order.summaryLabel, heldForUpdateWords);
      // The stage it is at is still the implement stage, and no node of its
      // graph is running.
      expect(order.stage, Stage.implement);
      expect(
        order.dag.nodes.map((n) => n.status),
        isNot(contains(ThreadStatus.running)),
      );
    });

    test('says so as a thread and in the work item', () {
      final thread = threadOfItem('local', item, held: true);
      expect(thread.status, ThreadStatus.idle);
      expect(thread.headline, heldForUpdateWords);
      final view = WorkItemView.of('local', item, held: true);
      expect(view.status, ThreadStatus.idle);
      expect(view.endWord, heldForUpdateWords);
      // A person's question outranks the hold.
      expect(
        statusOfItem(
          factoryItem(
            state: 'implementing',
            decision: FactoryDecision(
              id: 'd1',
              kind: 'question',
              question: 'Which one?',
              reason: '',
              effectID: 'e1',
              createdAt: '2026-11-17T11:00:00Z',
            ),
          ),
          held: true,
        ),
        ThreadStatus.needsYou,
      );
      // Ended work keeps its own word.
      expect(endStateWord(factoryItem(state: 'stopped'), held: true), 'Paused');
    });

    test('keeps its lane and runs nothing in it', () {
      final model = buildFloorModel(
        items: [(host: 'local', item: item)],
        independentAgents: const [],
        hosts: [_host('local')],
        needsYouCount: 0,
        readyPullCount: 0,
        queueRows: [
          QueueRow(
            entry: FactoryQueueEntry.fromJson({
              'itemId': 'wo-held',
              'rank': 'a0',
              'lane': true,
              'waiting': null,
              'on': <String>[],
            }),
            item: item,
            on: const [],
          ),
        ],
        lanes: 1,
        held: 1,
        queueHost: 'local',
        heldItems: {('local', 'wo-held')},
      );
      expect(model.lanes.single.itemID, 'wo-held');
      expect(model.lanes.single.status, ThreadStatus.idle);
    });
  });

  group('the attention line', () {
    FloorModel floorOf(List<FactoryItem> items) => buildFloorModel(
      items: [for (final item in items) (host: 'local', item: item)],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    );

    test('leaves out zeros', () {
      final model = floorOf([
        factoryItem(id: 'ask-1', state: 'draft'),
        factoryItem(id: 'ask-2', state: 'needs_input'),
        factoryItem(id: 'run-1', state: 'implementing'),
      ]);

      expect(attentionLine(model.allOrders), '2 need you · 1 running');
    });

    test('counts a checking item once, as waiting on checks', () {
      final model = floorOf([factoryItem(id: 'ci-1', state: 'checking')]);

      // The item's own status is running: the wait is what the count is for.
      expect(model.allOrders.single.status, ThreadStatus.running);
      expect(attentionLine(model.allOrders), '1 waiting on checks');
    });

    test('an empty floor says so', () {
      expect(attentionLine(const []), 'Nothing on the floor');
    });
  });

  group('how an order left the floor', () {
    test('a discarded draft was thrown away, not closed', () {
      final item = factoryItem(id: 'item-8', state: 'discarded');

      // A discarded draft never ran and has no pull request, so "closed" would
      // name the wrong ending: it was discarded (factory-authoring 1 D1).
      expect(
        departureWords('item-8', item),
        'item-8 was discarded and left the floor',
      );
    });

    test('a stopped order says it stopped', () {
      final item = factoryItem(id: 'item-8', state: 'stopped');

      expect(
        departureWords('item-8', item),
        'item-8 stopped and left the floor',
      );
    });

    test('an order the model never saw is only said to be gone', () {
      // The floor filtered it out or the bridge stopped reporting it: there is
      // no ending to name, so the line claims only what is known.
      expect(
        departureWords('item-8', null),
        'item-8 is no longer on the floor',
      );
    });
  });

  // Fast restart R8: the Floor says a restart is under way, in the operator's
  // terms, and offers to pause the turns a full drain is waiting on.
  group('the Floor says a restart is going on', () {
    final now = DateTime.utc(2026, 12, 12, 10);

    FactoryHealth healthy() => FactoryHealth(
      scheduler: 'running',
      lastPassAt: '2026-12-12T09:55:00Z',
      failures: 0,
      lastErrorAt: '2026-12-12T09:56:00Z',
      forgePausedTil: '',
      failingItems: 0,
      idleItems: 0,
    );

    HostDrain drain({
      String kind = 'handover',
      DrainPhase phase = DrainPhase.drainPhaseDraining,
      String? fullReason,
      List<DrainBlocker> blockers = const [],
      String? operationID = 'op-1',
      String? targetVersion = '0.9.2',
      int? requestedAt,
      HostDrainControl control = HostDrainControl.permitted,
      bool yieldAsked = false,
      bool? yielded = false,
    }) => HostDrain(
      host: 'studio',
      instanceId: 'i-1',
      control: control,
      yieldAsked: yieldAsked,
      status: DrainStatus(
        instanceID: 'i-1',
        operationID: operationID,
        revision: 3,
        phase: phase,
        target: targetVersion == null
            ? null
            : DrainPair(id: 'pair-1', version: targetVersion),
        observedAt: now.millisecondsSinceEpoch,
        requestedAt: requestedAt,
        kind: kind,
        fullReason: fullReason,
        yield: yielded,
        blockers: blockers,
      ),
    );

    // A Factory worker's turn holds its agent's own owner, as the bridge names
    // it (fast restart, R5): the prefix the daemon's `drainOwnerAgentPrefix`
    // gives, so the row can tell a worker's turn from a fleet agent's.
    const workers = {'worker-a', 'worker-b'};
    DrainBlocker turn(String owner, {int running = 1}) =>
        DrainBlocker(owner: 'agent:$owner', name: owner, running: running);

    test('restart row names the build, kind and time waiting', () {
      final rows = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          requestedAt: now
              .subtract(const Duration(minutes: 4))
              .millisecondsSinceEpoch,
        ),
      );
      expect(rows, hasLength(1));
      final row = rows.single;
      expect(row.title, 'Restarting to 0.9.2');
      expect(row.detail, contains('Agents keep running'));
      expect(row.tone, HealthTone.note);
      expect(row.age, '4m');
      expect(row.host, 'studio');
    });

    test('a full drain row names its reason', () {
      final rows = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          fullReason: 'the staged pair names no daemon–agent control level',
          blockers: [turn('worker-a'), turn('worker-b')],
        ),
      );
      expect(rows, hasLength(1));
      expect(rows.single.detail, contains('Waiting for 2 running turns'));
      expect(
        rows.single.detail,
        contains('the staged pair names no daemon–agent control level'),
      );
    });

    test('an older daemon keeps today\'s daemon row', () {
      // A daemon older than the kind field reports no kind: today's row stands
      // and nothing is offered.
      final rows = factoryHealthRows(
        'studio',
        FactoryHealth(
          scheduler: 'running',
          lastPassAt: '2026-12-12T09:55:00Z',
          failures: 0,
          lastErrorAt: '2026-12-12T09:56:00Z',
          forgePausedTil: '',
          failingItems: 0,
          idleItems: 0,
          restart: const DaemonRestart(
            reasons: ['new build'],
            waitingFor: 'a running turn',
          ),
        ),
        now,
        drain: drain(kind: ''),
      );
      expect(rows, hasLength(1));
      expect(rows.single.title, 'A new build is ready');
      expect(rows.single.detail, contains('It loads when nothing is running'));
      expect(rows.single.pause, isNull);
      expect(rows.single.host, isNull);
    });

    test('pause appears only for a full drain with worker turns and the opt-in', () {
      // All of them hold: a full drain on a host that lets this Studio ask.
      final offered = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(kind: 'full', blockers: [turn('worker-a')]),
        workerAgents: workers,
      );
      expect(offered.single.pause, isNotNull);
      expect(offered.single.pause!.turns, 1);
      expect(offered.single.pause!.permitted, isTrue);

      // A drain held by a fleet agent, a project child or a bridge
      // reservation stops no worker turn: yielding stops nothing the sheet
      // promises, so nothing is offered and the row says what holds it.
      final fleet = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          blockers: [
            DrainBlocker(owner: 'agent:fleet-1', name: 'tidy-up', running: 2),
            DrainBlocker(owner: 'project:/src/app', name: 'app', running: 1),
            DrainBlocker(
              owner: 'res-1',
              name: 'admission reservation',
              running: 0,
            ),
          ],
        ),
        workerAgents: workers,
      );
      expect(fleet.single.pause, isNull);
      expect(fleet.single.detail, contains('Waiting for 3 running turns'));
      // A worker's turns beside another owner's are counted as the sheet names
      // them, and the row still says what the whole drain waits for.
      final mixed = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          blockers: [
            DrainBlocker(owner: 'agent:fleet-1', name: 'tidy-up', running: 1),
            turn('worker-a', running: 2),
          ],
        ),
        workerAgents: workers,
      );
      expect(mixed.single.pause, isNotNull);
      expect(mixed.single.pause!.turns, 2);
      expect(mixed.single.detail, contains('Waiting for 3 running turns'));

      // A hand-over keeps the agents running: there is nothing to pause.
      expect(
        factoryHealthRows(
          'studio',
          healthy(),
          now,
          drain: drain(kind: 'handover', blockers: [turn('worker-a')]),
          workerAgents: workers,
        ).single.pause,
        isNull,
      );
      // No running turns to pause.
      expect(
        factoryHealthRows(
          'studio',
          healthy(),
          now,
          drain: drain(kind: 'full'),
          workerAgents: workers,
        ).single.pause,
        isNull,
      );
      // It has already asked for a yield.
      expect(
        factoryHealthRows(
          'studio',
          healthy(),
          now,
          drain: drain(
            kind: 'full',
            blockers: [turn('worker-a')],
            yielded: true,
          ),
          workerAgents: workers,
        ).single.pause,
        isNull,
      );
      // A host that advertises nothing at all offers nothing.
      expect(
        factoryHealthRows(
          'studio',
          healthy(),
          now,
          drain: drain(
            kind: 'full',
            blockers: [turn('worker-a')],
            control: HostDrainControl.unavailable,
          ),
          workerAgents: workers,
        ).single.pause,
        isNull,
      );
      // A host that reports its update without letting Studio ask is shown
      // the command to run instead of an action.
      final readOnly = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          blockers: [turn('worker-a')],
          control: HostDrainControl.readOnly,
        ),
        workerAgents: workers,
      );
      expect(readOnly.single.pause, isNotNull);
      expect(readOnly.single.pause!.permitted, isFalse);
    });

    test('the row says it is pausing until the host reports the yield', () {
      final asked = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          blockers: [turn('worker-a'), turn('worker-b')],
          yieldAsked: true,
          yielded: false,
        ),
        workerAgents: workers,
      );
      expect(asked.single.detail, contains('Pausing 2 turns'));
      expect(asked.single.pause, isNull);

      final reported = factoryHealthRows(
        'studio',
        healthy(),
        now,
        drain: drain(
          kind: 'full',
          blockers: [turn('worker-a'), turn('worker-b')],
          yieldAsked: true,
          yielded: true,
        ),
        workerAgents: workers,
      );
      expect(reported.single.detail, contains('Waiting for 2 running turns'));
      expect(reported.single.pause, isNull);
    });
  });
}
