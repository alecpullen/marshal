import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/factory_hold.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

final _now = DateTime.utc(2026, 11, 17, 12);

Map<String, Object?> _hold({
  String kind = 'person',
  String? name = 'sam',
  String? until,
}) => {
  'id': 'hold-1',
  'state': 'in_force',
  'owner': {'kind': kind, 'name': ?name},
  'reason': 'finishing by hand',
  'since': '2026-11-17T07:00:00Z',
  'until': ?until,
  'head': 'abc',
};

FactoryItem _held({Map<String, Object?>? hold, int version = 1}) =>
    FactoryItem.fromJson({
      ...factoryItem(state: 'needs_input', version: version).toJson(),
      'hold': hold ?? _hold(),
    });

FactoryItemStatus _status({
  String waitingOn = 'held',
  String? reason,
  List<String> actions = const ['take_over'],
}) => FactoryItemStatus(
  itemID: 'item-1',
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '2026-11-17T11:00:00Z',
  waitingSince: '2026-11-17T11:00:00Z',
  waitingOn: waitingOn,
  waitingReason: reason,
  actions: actions,
  ownerActions: const ['extend_hold', 'release_hold', 'take_over'],
);

FloorOrderSummary _order(FactoryItem item) => FloorOrderSummary(
  host: 'local',
  item: item,
  code: '',
  projectName: 'alpha',
  stage: Stage.implement,
  status: statusOfItem(item),
  doneSteps: 0,
  totalSteps: 0,
  progressLabel: '',
  summaryLabel: '',
  summaryStatus: statusOfItem(item),
  dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
);

HoldView _view(
  Map<String, Object?> hold, {
  Actor? caller,
  CallerState state = CallerState.known,
}) => HoldView.of(
  _held(hold: hold),
  _status(),
  caller: caller,
  callerState: state,
)!;

const _sam = Actor(kind: 'person', name: 'sam');
const _alex = Actor(kind: 'person', name: 'alex');

void main() {
  test('a held item is under Held and never counted as needing the person', () {
    final orders = [_order(_held())];
    final statuses = {('local', 'item-1'): _status()};

    final now = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: _now,
    );
    expect(now.map((g) => g.kind), [NowGroupKind.held]);
    expect(now.single.entries.single.since, DateTime.utc(2026, 11, 17, 7));

    final work = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      _now,
    );
    expect(work.map((g) => g.title), ['Held']);
    final row = work.single.rows.single;
    expect(row.group, FloorWaitGroup.held);
    expect(row.nowLine, 'Held by sam: finishing by hand');
  });

  test('a hold the factory owns names the factory', () {
    final item = _held(hold: _hold(kind: 'factory', name: null));
    expect(holderWords(item.hold!), 'the factory');

    final view = _view(
      _hold(kind: 'factory', name: null),
      caller: const Actor(kind: 'unidentified'),
    );
    expect(view.holder, 'the factory');
    expect(view.unnamed, isFalse);

    final work = floorListGroups(
      [_order(item)],
      {('local', 'item-1'): _status()},
      FloorGrouping.waitingOn,
      _now,
    );
    expect(
      work.single.rows.single.nowLine,
      'Held by the factory: finishing by hand',
    );
  });

  test('an item waiting on a held one says whom it waits for', () {
    expect(
      waitingOnHeldWords(
        _status(waitingOn: 'need', reason: 'Waiting for The base, held by sam'),
      ),
      'Waiting for The base, held by sam',
    );
    expect(
      waitingOnHeldWords(_status(waitingOn: 'need', reason: 'Waiting')),
      '',
    );
  });

  test('the holder acts, and anyone else is told to take it over', () {
    final mine = _view(_hold(), caller: _sam);
    expect(mine.mine, isTrue);
    expect(mine.heading, 'Held by you');
    expect(mine.refusal, isNull);
    expect(mine.holdNote('release_hold'), isNull);

    final theirs = _view(_hold(), caller: _alex);
    expect(theirs.mine, isFalse);
    expect(theirs.heading, 'Held by sam');
    expect(theirs.refusal, contains('Take it over'));
    expect(theirs.holdNote('release_hold'), isNotNull);
    expect(theirs.holdNote('take_over'), isNull);
  });

  test('with names off an unnamed caller may release or extend', () {
    final view = _view(
      _hold(kind: 'unidentified', name: null),
      caller: const Actor(kind: 'unidentified'),
    );
    expect(view.mine, isFalse);
    expect(view.unnamed, isTrue);
    expect(view.unnamedPair, isTrue);
    expect(view.admits('release_hold'), isTrue);
    expect(view.admits('extend_hold'), isTrue);
    expect(view.holdNote('release_hold'), isNull);
    expect(view.holdNote('extend_hold'), isNull);
    expect(view.admits('take_over'), isTrue);
    expect(view.admits('retry'), isFalse);
  });

  test('a nameless owner lets an unnamed caller release or extend', () {
    final view = _view(
      _hold(kind: 'person', name: null),
      caller: const Actor(kind: 'unidentified'),
    );
    expect(view.unnamed, isTrue);
    expect(view.unnamedPair, isTrue);
    expect(view.admits('release_hold'), isTrue);
    expect(view.admits('extend_hold'), isTrue);
  });

  test('with names off a named caller is refused release and extend', () {
    final view = _view(_hold(kind: 'unidentified', name: null), caller: _alex);
    expect(view.unnamed, isTrue);
    expect(view.unnamedPair, isFalse);
    expect(view.admits('release_hold'), isFalse);
    expect(view.admits('extend_hold'), isFalse);
    expect(view.holdNote('release_hold'), contains('only an unnamed caller'));
    expect(view.holdNote('take_over'), isNull);
  });

  test('a passed end time is said', () {
    final view = _view(_hold(until: '2026-11-17T10:00:00Z'), caller: _sam);
    expect(view.overdueWords(_now), isNotNull);
    expect(
      holdRowWords(view.hold, _now),
      'Held by sam, end time passed: finishing by hand',
    );
  });

  test('Hold is offered only where the status lists it', () {
    bool offered(List<String> actions) => WorkItemView.of(
      'local',
      factoryItem(state: 'implementing'),
      items: const [],
      held: false,
      status: _status(waitingOn: 'worker', actions: actions),
      now: _now,
    ).canHold;

    expect(offered(const ['hold', 'stop']), isTrue);
    expect(offered(const ['stop']), isFalse);
  });

  test('a held item\u2019s asks cannot be answered from anyone\u2019s row', () {
    final view = WorkItemView.of(
      'local',
      _held(),
      items: const [],
      held: false,
      status: _status(),
      now: _now,
      caller: _alex,
      callerState: CallerState.known,
    );
    expect(view.itemHold?.refusal, contains('sam holds this item'));
  });

  group('the store', () {
    Future<(ModelFixture, FactoryStore)> started(FactoryItem item) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [item],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      return (fixture, factory);
    }

    void answer(ModelFixture fixture, FakeReply reply) => fixture
        .bridges['local']!
        .reply('POST', '/api/factory/items/item-1/commands', reply);

    Map<String, dynamic> sent(ModelFixture fixture) => jsonDecode(
      fixture.requests('local').lastWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;

    FakeReply ok() => FakeReply(
      200,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode({'item': _held(version: 2).toJson()}),
    );

    test('takes a hold with its reason and end time', () async {
      final (fixture, factory) = await started(
        factoryItem(state: 'implementing'),
      );
      answer(fixture, ok());
      await factory.hold(
        'local',
        'item-1',
        reason: 'by hand',
        until: DateTime.utc(2026, 11, 18),
        stopStep: true,
      );
      final body = sent(fixture);
      expect(body['kind'], 'hold');
      expect(body['reason'], 'by hand');
      expect(body['hold'], {
        'until': '2026-11-18T00:00:00.000Z',
        'stopStep': true,
      });
    });

    test('extends, releases and takes over the hold it names', () async {
      final (fixture, factory) = await started(_held());
      answer(fixture, ok());

      await factory.extendHold(
        'local',
        'item-1',
        holdID: 'hold-1',
        until: DateTime.utc(2026, 11, 18),
      );
      expect(sent(fixture)['kind'], 'extend_hold');

      await factory.releaseHold(
        'local',
        'item-1',
        holdID: 'hold-1',
        mode: FactoryReleaseMode.factoryReleaseFinished,
      );
      expect(sent(fixture)['hold'], {'holdId': 'hold-1', 'mode': 'finished'});

      await factory.takeOver(
        'local',
        'item-1',
        holdID: 'hold-1',
        reason: 'sam is away',
      );
      expect(sent(fixture)['kind'], 'take_over');
      expect(sent(fixture)['reason'], 'sam is away');
    });

    test('a version conflict is thrown to the sheet that sent it', () async {
      final (fixture, factory) = await started(_held());
      answer(
        fixture,
        const FakeReply(409, body: '{"error":"factory conflict"}'),
      );
      await expectLater(
        factory.takeOver(
          'local',
          'item-1',
          holdID: 'hold-1',
          reason: 'sam is away',
        ),
        throwsA(isA<BridgeFailure>()),
      );
    });
  });
}
