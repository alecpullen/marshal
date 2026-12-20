import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/provider_words.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' show ThreadStatus;

import '../support/fake_bridge.dart';
import 'support.dart';

/// The Floor's queue page sections (factory queue page D2): lanes, the bridge's
/// claim order as Up next, and the blocked items worded as what unblocks them.
void main() {
  final now = DateTime.utc(2026, 12, 15, 12);

  HostCapacity host(String name) => HostCapacity(
    host: name,
    reach: HostReach.live,
    lastContact: now,
    threads: 2,
    needsYou: 0,
  );

  FactoryItem queued(
    String id, {
    String title = '',
    String state = 'queued',
    int version = 1,
  }) => factoryItem(
    id: id,
    title: title.isEmpty ? 'The work of $id' : title,
    state: state,
    version: version,
  );

  QueueRow row(
    FactoryItem item, {
    String? rank,
    bool lane = false,
    String? waiting,
    List<String> on = const [],
    String? priority,
    String? effectivePriority,
    Map<String, Object?> extra = const {},
  }) {
    final entry = <String, Object?>{
      'itemId': item.id,
      'rank': rank,
      'lane': lane,
      'waiting': waiting,
      'on': on,
      'priority': ?priority,
      'effectivePriority': ?effectivePriority,
      ...extra,
    };
    return QueueRow(
      entry: FactoryQueueEntry.fromJson(entry),
      item: item,
      on: on,
    );
  }

  FactoryItemStatus statusOf(
    String id, {
    String? waitingOn,
    DateTime? since,
    String? priority,
    String? effectivePriority,
    String? inheritedFrom,
  }) => FactoryItemStatus.fromJson({
    'itemId': id,
    'waitingOn': ?waitingOn,
    'waitingSince': since?.toIso8601String() ?? '',
    'retryNeedsRounds': false,
    'unpushed': 0,
    'unpushedKnown': false,
    'observedAt': now.toIso8601String(),
    'priority': ?priority,
    'effectivePriority': ?effectivePriority,
    'inheritedFrom': ?inheritedFrom,
  });

  Map<String, Object?> nextEntry(
    String id, {
    String step = 'spawn_implementer',
    bool started = false,
    String effectivePriority = 'normal',
  }) => {
    'itemId': id,
    'step': step,
    'started': started,
    'effectivePriority': effectivePriority,
  };

  FloorModel floor(
    List<QueueRow> rows, {
    int lanes = 2,
    int held = 0,
    List<FactoryQueueNext>? next,
    int? free,
    Map<(String, String), FactoryItemStatus> statuses = const {},
  }) => buildFloorModel(
    items: [
      for (final entry in rows)
        if (entry.item != null) (host: 'studio-box', item: entry.item!),
    ],
    independentAgents: const [],
    hosts: [host('studio-box')],
    needsYouCount: 0,
    readyPullCount: 0,
    queueRows: rows,
    lanes: lanes,
    held: held,
    queueHost: 'studio-box',
    queueNext: next,
    queueFree: free,
    statuses: statuses,
    now: now,
  );

  test('lanes name the holder, its step in words and the time held', () {
    final held = queued('item-1', title: 'Held order', state: 'implementing');
    final review = queued('item-2', title: 'Review order', state: 'reviewing');
    final model = floor(
      [row(held, rank: 'a0', lane: true), row(review, rank: 'a1', lane: true)],
      lanes: 3,
      held: 2,
      statuses: {
        ('studio-box', 'item-1'): statusOf(
          'item-1',
          waitingOn: 'worker',
          since: now.subtract(const Duration(minutes: 20)),
        ),
        ('studio-box', 'item-2'): statusOf(
          'item-2',
          waitingOn: 'worker',
          since: now.subtract(const Duration(hours: 1, minutes: 5)),
        ),
      },
    );

    expect(model.lanes, hasLength(3));
    expect(model.lanes[0].filled, isTrue);
    expect(model.lanes[0].title, 'Held order');
    expect(model.lanes[0].step, 'implementing');
    expect(model.lanes[0].heldFor, '20m');
    expect(model.lanes[0].status, ThreadStatus.running);

    expect(model.lanes[1].title, 'Review order');
    expect(model.lanes[1].step, 'reviewing');
    expect(model.lanes[1].heldFor, '1h 5m');

    // A lane nothing holds is still a row, and says it is free.
    expect(model.lanes[2].filled, isFalse);
    expect(model.lanes[2].step, isEmpty);
    expect(model.lanes[2].heldFor, isEmpty);
  });

  test('Up next is the bridge Next in its order, first Free on next pass', () {
    final a = queued('item-a', title: 'Fix the sign-in redirect');
    final b = queued('item-b', title: 'Telemetry chips');
    final c = queued('item-c', title: 'Reap inherited children');
    final model = floor(
      [row(a, rank: 'a0'), row(b, rank: 'a1'), row(c, rank: 'a2')],
      lanes: 3,
      held: 1,
      free: 2,
      next: [
        FactoryQueueNext.fromJson(
          nextEntry('item-b', step: 'resume_reviewer', started: true),
        ),
        FactoryQueueNext.fromJson(
          nextEntry('item-a', step: 'spawn_implementer'),
        ),
        FactoryQueueNext.fromJson(
          nextEntry(
            'item-c',
            step: 'resume_implementer',
            started: true,
            effectivePriority: 'high',
          ),
        ),
      ],
      statuses: {('studio-box', 'item-c'): statusOf('item-c')},
    );

    final next = model.queueNext!;
    expect(next.map((each) => each.itemID), ['item-b', 'item-a', 'item-c']);
    expect(next.map((each) => each.rank), [1, 2, 3]);
    expect(next.map((each) => each.title), [
      'Telemetry chips',
      'Fix the sign-in redirect',
      'Reap inherited children',
    ]);
    expect(next.map((each) => each.step), [
      'resumes for review',
      'starts fresh',
      'resumes the implementation',
    ]);
    // The first free lanes rows start on the next pass; the rest wait for a
    // lane to free.
    expect(next.map((each) => each.nextPass), [true, true, false]);
    expect(next.last.priority.effective, FactoryPriority.high);
  });

  test('a restart repair names its step as repairing after checks', () {
    final item = queued('item-1', title: 'Reclaim checkouts');
    final model = floor(
      [row(item, rank: 'a0', lane: false, waiting: 'lane')],
      lanes: 1,
      next: [
        FactoryQueueNext.fromJson(
          nextEntry('item-1', step: 'resume_implementer', started: true),
        ),
      ],
      statuses: {
        ('studio-box', 'item-1'): statusOf(
          'item-1',
          waitingOn: 'lane',
          priority: 'normal',
          effectivePriority: 'normal',
        ),
      },
    );
    // The item's own state, when repairing, refines the resume step.
    final repairing = buildFloorModel(
      items: [
        (
          host: 'studio-box',
          item: queued(
            'item-1',
            title: 'Reclaim checkouts',
            state: 'repairing',
          ),
        ),
      ],
      independentAgents: const [],
      hosts: [host('studio-box')],
      needsYouCount: 0,
      readyPullCount: 0,
      queueRows: [
        row(
          queued('item-1', title: 'Reclaim checkouts', state: 'repairing'),
          rank: 'a0',
          waiting: 'lane',
        ),
      ],
      lanes: 1,
      held: 1,
      queueHost: 'studio-box',
      queueNext: [
        FactoryQueueNext.fromJson(
          nextEntry('item-1', step: 'resume_implementer', started: true),
        ),
      ],
      queueFree: 0,
      now: now,
    );

    expect(model.queueNext!.single.step, 'resumes the implementation');
    expect(repairing.queueNext!.single.step, 'repairs after checks');
  });

  test('Blocked holds every wait other than a lane or a person', () {
    final needed = queued('item-need', title: 'Native apps 1', state: 'ready');
    final partner = queued(
      'item-partner',
      title: 'Journal size 3',
      state: 'implementing',
    );
    final blockedNeed = queued('item-2', title: 'Starts on a need');
    final blockedAlone = queued('item-3', title: 'Runs not alongside');
    final blockedDisk = queued('item-4', title: 'Waits for disk');
    final blockedSlot = queued('item-5', title: 'Waits for a slot');
    final blockedCi = queued('item-6', title: 'Waits for checks');
    final blockedProvider = queued('item-7', title: 'Waits for provider');
    final waitingLane = queued('item-8', title: 'Waits for a lane');
    final waitingPerson = queued('item-9', title: 'Waits for you');
    final until = DateTime.utc(2026, 12, 15, 14, 5);
    final model = floor(
      [
        row(needed, rank: 'a0'),
        row(partner, rank: 'a1', lane: true),
        row(blockedNeed, rank: 'a2', waiting: 'need', on: [needed.id]),
        row(
          blockedAlone,
          rank: 'a3',
          waiting: 'not_alongside',
          on: [partner.id],
        ),
        row(blockedDisk, rank: 'a4', waiting: 'disk'),
        row(blockedSlot, rank: 'a5', waiting: 'slot'),
        row(blockedCi, rank: 'a6', waiting: 'ci'),
        row(
          blockedProvider,
          rank: 'a7',
          waiting: 'provider',
          extra: {'provider': 'ollama-cloud', 'until': until.toIso8601String()},
        ),
        row(waitingLane, rank: 'a8', waiting: 'lane'),
        row(waitingPerson, rank: 'a9', waiting: 'person'),
      ],
      lanes: 2,
      held: 1,
    );

    expect(model.queueBlocked.map((each) => each.itemID), [
      'item-2',
      'item-3',
      'item-4',
      'item-5',
      'item-6',
      'item-7',
    ]);
    expect(model.queueBlocked.map((each) => each.reason), [
      'Starts when Native apps 1 is ready',
      'Not alongside Journal size 3, which holds a lane',
      'Waits for disk',
      'Waits for an agent slot',
      'Waits for CI',
      'Ollama Cloud paused until ${localClockLabel(until, now)}',
    ]);
    // A blocked row names the items it waits on, for its links.
    expect(model.queueBlocked.first.waitsOn.map((each) => each.itemID), [
      'item-need',
    ]);
    expect(model.queueBlocked.first.waitsOn.single.title, 'Native apps 1');
    expect(model.queueBlocked[1].waitsOn.single.itemID, partner.id);
    expect(model.queueBlocked[2].waitsOn, isEmpty);
  });

  test('an old daemon without Next leaves Up next out', () {
    final model = floor(
      [row(queued('item-1'), rank: 'a0', waiting: 'lane')],
      lanes: 2,
      next: null,
    );
    expect(model.queueNext, isNull);
  });

  test('QueueModel knows whether the bridge served Next', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [queued('item-1', title: 'Held order')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    // An older bridge: the queue route answers lanes, held and items only.
    fixture.serve('local', '/api/factory/queue', {
      'lanes': 2,
      'held': 0,
      'free': 2,
      'items': [
        {'itemId': 'item-1', 'rank': 'a0', 'lane': false, 'waiting': 'lane'},
      ],
    });
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);

    await queue.refresh();

    expect(queue.loaded, isTrue);
    expect(queue.nextKnown, isFalse);
    expect(queue.next, isEmpty);
    expect(queue.free, 2);

    // A newer bridge that serves the claim order says so, empty or not.
    fixture.serve('local', '/api/factory/queue', {
      'lanes': 2,
      'held': 0,
      'free': 2,
      'paused': false,
      'next': [
        {
          'itemId': 'item-1',
          'step': 'spawn_implementer',
          'started': false,
          'effectivePriority': 'normal',
        },
      ],
      'items': [
        {'itemId': 'item-1', 'rank': 'a0', 'lane': false, 'waiting': 'lane'},
      ],
    });
    await queue.refresh();

    expect(queue.nextKnown, isTrue);
    expect(queue.next.single.itemID, 'item-1');
  });

  test(
    'move to top and bottom name the first or last item of the tier',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            queued('urgent-1'),
            queued('urgent-2'),
            queued('normal-1'),
            queued('normal-2'),
            queued('normal-3'),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.serve('local', '/api/factory/queue', {
        'lanes': 2,
        'held': 0,
        'free': 2,
        'paused': false,
        'next': <Object?>[],
        'items': [
          {
            'itemId': 'urgent-1',
            'rank': 'a0',
            'lane': false,
            'waiting': 'lane',
            'priority': 'urgent',
            'effectivePriority': 'urgent',
          },
          {
            'itemId': 'urgent-2',
            'rank': 'a1',
            'lane': false,
            'waiting': 'lane',
            'priority': 'urgent',
            'effectivePriority': 'urgent',
          },
          {
            'itemId': 'normal-1',
            'rank': 'a2',
            'lane': false,
            'waiting': 'lane',
            'priority': 'normal',
            'effectivePriority': 'normal',
          },
          {
            'itemId': 'normal-2',
            'rank': 'a3',
            'lane': false,
            'waiting': 'lane',
            'priority': 'normal',
            'effectivePriority': 'normal',
          },
          {
            'itemId': 'normal-3',
            'rank': 'a4',
            'lane': false,
            'waiting': 'lane',
            'priority': 'normal',
            'effectivePriority': 'normal',
          },
        ],
      });
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/normal-2/commands',
        FakeReply(
          200,
          body: jsonEncode({'item': queued('normal-2', version: 2).toJson()}),
        ),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: 'local',
        now: fixture.clock.now,
      );
      addTearDown(queue.dispose);
      await queue.refresh();

      await queue.moveToTop('normal-2');
      await queue.moveToBottom('normal-2');

      final bodies = [
        for (final request in fixture.requests('local'))
          if (request.method == 'POST')
            jsonDecode(request.body) as Map<String, dynamic>,
      ];
      expect(bodies, hasLength(2));
      expect(bodies.first['kind'], 'rank');
      expect(bodies.first['queue'], {'before': 'normal-1'});
      expect(bodies.last['kind'], 'rank');
      expect(bodies.last['queue'], {'after': 'normal-3'});
    },
  );
}
