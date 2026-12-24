// A merge never moves a row by itself (design-system.md §9). The replay below
// is a real one: authorised, dispatched a minute later, merged, then closed,
// with the item and its status arriving in either order.

import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/merge_phase.dart';
import 'package:marshal_app/src/model/now_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

final _now = DateTime.utc(2026, 11, 17, 12);
const _mergedAt = '2026-11-17T11:30:54Z';

/// A ready item that became ready at [readyAt] ("09:00").
FactoryItem _ready(
  String id, {
  required String readyAt,
  String state = 'ready',
  int version = 1,
  String? batch,
  String step = 'unattempted',
  bool landed = false,
  int number = 1,
  String head = 'head',
}) => factoryItem(
  id: id,
  title: 'Item $id',
  state: state,
  version: version,
  prs: [
    factoryPR(number: number, headSHA: head, state: landed ? 'merged' : 'open'),
  ],
  history: [
    factoryEvent(
      1,
      'effect_completed',
      'set_ready',
      at: '2026-11-17T$readyAt:00Z',
    ),
  ],
  completion: batch == null
      ? null
      : FactoryCompletion.fromJson({
          'status': landed ? 'complete' : 'open',
          'records': [
            if (landed)
              {
                'id': 'completion-1',
                'at': _mergedAt,
                'actor': 'you',
                'goal': '',
                'criteria': '',
                'links': <Object>[],
              },
          ],
          'batch': {
            'id': 'batch-1',
            'requestId': 'req-merge',
            'state': batch,
            'completeAfter': true,
            'runChoice': '',
            'steps': [
              {
                'repoId': 'repo-1',
                'number': number,
                'nodeId': 'node-$number',
                'headSha': 'head',
                'baseRef': 'main',
                'strategy': 'squash',
                'state': step,
                if (step == 'failed') 'result': 'checks are failing',
              },
            ],
          },
        }),
);

FactoryItemStatus _status(String id, String waitingOn, String since) =>
    FactoryItemStatus(
      itemID: id,
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '2026-11-17T11:00:00Z',
      waitingOn: waitingOn,
      waitingSince: '2026-11-17T$since:00Z',
    );

FakeReply _json(Object body) => FakeReply(200, body: jsonEncode(body));

/// A timer the test fires: the store's settling steps wait on it.
class _Timers {
  final _pending = <_Timer>[];

  Timer call(Duration duration, void Function() fire) {
    final timer = _Timer(fire);
    _pending.add(timer);
    return timer;
  }

  /// Fires the steps armed so far.
  void fire() {
    final due = List.of(_pending);
    _pending.clear();
    for (final timer in due) {
      if (timer.isActive) timer.fire();
    }
  }
}

class _Timer implements Timer {
  _Timer(this._fire);

  final void Function() _fire;

  @override
  bool isActive = true;

  void fire() {
    isActive = false;
    _fire();
  }

  @override
  void cancel() => isActive = false;

  @override
  int get tick => 0;
}

/// A host whose answers the test changes between reads, with the store, the
/// inbox and the announcements over it.
class _World {
  _World._(this.fixture, this.store, this.inbox, this.timers);

  final ModelFixture fixture;
  final FactoryStore store;
  final InboxModel inbox;
  final _Timers timers;
  final said = <String>[];

  /// The two ready items around the one being merged.
  static final _before = _ready('before', readyAt: '08:00', number: 7);
  static final _after = _ready('after', readyAt: '10:00', number: 9);
  static final _neighbours = {
    'before': _status('before', 'person', '08:00'),
    'after': _status('after', 'person', '10:00'),
  };

  static Future<_World> start() async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ], now: _now);
    final timers = _Timers();
    final store = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
      settleTimer: timers.call,
    );
    addTearDown(store.dispose);
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: store,
    );
    addTearDown(inbox.dispose);
    final world = _World._(fixture, store, inbox, timers);
    final subscription = store.mergeAnnouncements.listen(world.said.add);
    addTearDown(subscription.cancel);
    return world;
  }

  /// Answers [item] and [status] from now on, and reads them.
  Future<void> read(FactoryItem item, FactoryItemStatus status) async {
    final items = [_before, item, _after];
    final statuses = {..._neighbours, item.id: status};
    final bridge = fixture.bridges['local']!;
    bridge
      ..reply(
        'GET',
        '/api/factory/items',
        _json({
          'items': [
            for (final each in factorySummaryItems(items))
              factorySummaryJson(each),
          ],
        }),
      )
      ..reply(
        'GET',
        '/api/factory/items/${item.id}',
        _json({'item': item.toJson()}),
      )
      ..reply(
        'GET',
        '/api/factory/items/${item.id}/status',
        _json(status.toJson()),
      )
      ..reply(
        'GET',
        '/api/factory/statuses',
        _json(FactoryStatuses(statuses: statuses).toJson()),
      );
    await store.refresh('local');
    // A row the list stopped naming is then read on its own.
    for (var i = 0; i < 20; i++) {
      await Future<void>.delayed(const Duration(milliseconds: 5));
    }
  }

  FloorModel get floor => buildFloorModel(
    items: [
      for (final item in store.items(host: 'local'))
        (host: 'local', item: item),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: inbox.asks.length,
    readyPullCount: 0,
    statuses: {
      for (final item in store.items(host: 'local'))
        ('local', item.id): ?store.statusOf('local', item.id),
    },
    merges: store.mergePhases,
    now: _now,
  );

  Map<(String, String), FactoryItemStatus> get statuses => {
    for (final item in store.items(host: 'local'))
      ('local', item.id): ?store.statusOf('local', item.id),
  };

  List<FloorListGroup> get groups =>
      floorListGroups(floor.allOrders, statuses, FloorGrouping.waitingOn, _now);

  /// Where `mid` is listed: its group and its place there.
  String get place {
    for (final group in groups) {
      final at = group.rows.indexWhere((row) => row.order.item.id == 'mid');
      if (at >= 0) return '${group.key} $at';
    }
    return 'gone';
  }

  FloorListRow get row => groups
      .expand((group) => group.rows)
      .firstWhere((row) => row.order.item.id == 'mid');

  /// Every count of what needs the person.
  int get needsYou {
    final now = nowGroups(
      asks: inbox.asks,
      orders: floor.allOrders,
      statuses: statuses,
      now: _now,
    );
    return inbox.asks.length +
        now
            .where((group) => group.kind == NowGroupKind.needsYou)
            .fold<int>(0, (n, group) => n + group.entries.length) +
        groups
            .where((group) => group.key == floorYouGroupKey)
            .fold<int>(0, (n, group) => n + group.count);
  }
}

final _readyItem = _ready('mid', readyAt: '09:00');
final _authorised = _ready(
  'mid',
  readyAt: '09:00',
  version: 2,
  batch: 'active',
);
final _dispatched = _ready(
  'mid',
  readyAt: '09:00',
  version: 3,
  batch: 'active',
  step: 'dispatched',
);
final _landed = _ready(
  'mid',
  readyAt: '09:00',
  version: 4,
  batch: 'complete',
  step: 'confirmed',
  landed: true,
);
final _closed = _ready(
  'mid',
  readyAt: '09:00',
  state: 'closed',
  version: 5,
  batch: 'complete',
  step: 'confirmed',
  landed: true,
);

final _person = _status('mid', 'person', '09:00');
final _worker = _status('mid', 'worker', '11:29');
final _none = _status('mid', 'none', '00:00');

void main() {
  /// The merge as it was read, one answer at a time.
  Future<void> replay(List<(FactoryItem, FactoryItemStatus)> reads) async {
    final world = await _World.start();
    await world.read(_readyItem, _person);
    expect(world.place, 'ready 1');
    expect(world.needsYou, 0);

    for (final (index, (item, status)) in reads.indexed) {
      await world.read(item, status);
      expect(world.place, 'ready 1', reason: 'read $index');
      expect(world.needsYou, 0, reason: 'read $index');
    }
    expect(world.row.nowLine, mergedWords);
    expect(world.row.merge, MergePhase.merged);

    world.timers.fire();
    expect(world.place, 'ready 1');
    expect(world.row.merge, MergePhase.leaving);

    world.timers.fire();
    expect(world.place, 'merged 0');
    expect(world.row.merge, MergePhase.arrived);
    expect(world.needsYou, 0);

    world.timers.fire();
    expect(world.place, 'merged 0');
    expect(world.row.merge, isNull);
    expect(world.said, ['Merging Item mid', 'Merged Item mid']);
  }

  test('a merge keeps its row when each item arrives before its status', () {
    return replay([
      (_authorised, _person),
      (_authorised, _worker),
      (_dispatched, _worker),
      (_landed, _worker),
      (_landed, _none),
      (_closed, _none),
    ]);
  });

  test('a merge keeps its row when each status arrives before its item', () {
    return replay([
      (_readyItem, _worker),
      (_authorised, _worker),
      (_dispatched, _worker),
      (_dispatched, _none),
      (_landed, _none),
      (_closed, _none),
    ]);
  });

  test(
    'a merge that lands and closes between two reads still settles',
    () async {
      final world = await _World.start();
      await world.read(_readyItem, _person);

      await world.read(_closed, _none);

      expect(world.place, 'ready 1');
      expect(world.row.nowLine, mergedWords);
    },
  );

  test('a press is said at once and lasts until the bridge answers', () async {
    final world = await _World.start();
    await world.read(_readyItem, _person);
    world.fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/mid/commands',
      _json({'item': _authorised.toJson()}),
    );

    final answer = world.store.mergeAndComplete('local', 'mid');

    expect(world.row.nowLine, mergingWords);
    expect(world.row.action, isNull);
    expect(world.place, 'ready 1');
    await answer;
    expect(world.row.nowLine, mergingWords);
    // A list read that left before the press does not bring the button back.
    await world.read(_readyItem, _person);
    expect(world.row.nowLine, mergingWords);
    expect(world.said, ['Merging Item mid']);
  });

  test('a failed merge needs you, with its reason', () async {
    final world = await _World.start();
    await world.read(_readyItem, _person);
    await world.read(_dispatched, _worker);

    await world.read(
      _ready(
        'mid',
        readyAt: '09:00',
        version: 4,
        batch: 'stopped',
        step: 'failed',
      ),
      _worker,
    );

    expect(world.place, 'you 0');
    expect(world.row.nowLine, 'The merge of #1 failed: checks are failing');
    expect(world.inbox.asks.map((ask) => ask.id), ['mid:completion']);
  });

  test('a merge behind another says it waits its turn', () {
    final running = _ready(
      'first',
      readyAt: '08:00',
      batch: 'active',
      step: 'dispatched',
    );
    final queued = _ready('second', readyAt: '09:00', batch: 'active');

    expect(mergeWaitsTurn(queued, [running, queued]), isTrue);
    expect(mergeWaitsTurn(running, [running, queued]), isFalse);
  });

  test('a repaired conflict is ready to merge again', () {
    final repaired = _ready(
      'mid',
      readyAt: '09:00',
      batch: 'stopped',
      step: 'failed',
      head: 'head-repaired',
    );

    expect(mergeFailed(repaired), isFalse);
  });
}
