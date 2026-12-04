import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

/// One work item as these tests write one: the fixture's own item, with the
/// queue's edges on it. Needs and not-alongside travel as the item carries
/// them, so the programme order is read from the same field the bridge reads.
FactoryItem item({
  required String id,
  String title = '',
  String state = 'draft',
  int version = 1,
  List<String> needs = const [],
  List<String> notAlongside = const [],
}) {
  final json = factoryItem(
    id: id,
    title: title.isEmpty ? 'The work of $id' : title,
    state: state,
    version: version,
  ).toJson();
  if (needs.isNotEmpty) json['needs'] = needs;
  if (notAlongside.isNotEmpty) json['notAlongside'] = notAlongside;
  return FactoryItem.fromJson(json);
}

/// One queue entry as the bridge answers it.
Map<String, Object?> entry(
  String itemID, {
  String? rank,
  bool lane = false,
  String? waiting,
  List<String>? on,
}) => {
  'itemId': itemID,
  'rank': ?rank,
  'lane': lane,
  'waiting': ?waiting,
  'on': ?on,
};

/// One queue as the bridge answers it.
Map<String, Object?> queueStatus(
  List<Map<String, Object?>> items, {
  int lanes = 2,
  int held = 0,
}) => {'lanes': lanes, 'held': held, 'items': items};

/// The command answer the bridge gives for one item.
FakeReply answered(FactoryItem item) =>
    FakeReply(200, body: jsonEncode({'item': item.toJson()}));

void main() {
  test('the queue joins the store\u2019s items in the bridge\u2019s order', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item(id: 'item-1'), item(id: 'item-2')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve(
      'local',
      '/api/factory/queue',
      queueStatus(
        [
          entry('item-1', rank: 'a0', lane: true),
          entry('item-2', rank: 'a1', waiting: 'need', on: ['item-1']),
        ],
        held: 1,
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

    expect(queue.loaded, isTrue);
    expect(queue.lanes, 2);
    expect(queue.held, 1);
    expect(queue.rows.map((row) => row.itemID), ['item-1', 'item-2']);
    // The row names the work, not just its id, because the store is joined in.
    expect(queue.rows.first.title, 'The work of item-1');
    expect(queue.rows.first.lane, isTrue);
    expect(queue.rows.last.waiting, 'need');
    expect(queue.rows.last.on, ['item-1']);
    expect(queue.rowOf('item-2')?.rank, 'a1');
  });

  test('move sends rank with its neighbour', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item(id: 'item-1'), item(id: 'item-2')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve(
      'local',
      '/api/factory/queue',
      queueStatus([
        entry('item-1', rank: 'a0', lane: true),
        entry('item-2', rank: 'a1'),
      ], held: 1),
    );
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-2/commands',
      answered(item(id: 'item-2', version: 2)),
    );
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);
    await queue.refresh();

    await queue.move('item-2', after: 'item-1');

    final sent = fixture.requests('local').where((r) => r.method == 'POST');
    expect(sent, hasLength(1));
    expect(sent.single.uri, '/api/factory/items/item-2/commands');
    final body = jsonDecode(sent.single.body) as Map<String, dynamic>;
    expect(body['kind'], 'rank');
    // The neighbour is the placement: after item-1, and nothing before it.
    expect(body['queue'], {'after': 'item-1'});
    // The version on hand is what the move is decided against.
    expect(body['expectedVersion'], 1);
    expect((body['requestId'] as String), isNotEmpty);
    // The queue itself moved, so it is read again rather than reordered here.
    expect(
      fixture
          .requests('local')
          .where((r) => r.uri == '/api/factory/queue' && r.method == 'GET'),
      hasLength(2),
    );
    expect(queue.failureOf('item-2'), isNull);
  });

  test('set edges sends both lists', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item(id: 'item-1'), item(id: 'item-2')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-2/commands',
      answered(item(id: 'item-2', version: 2, needs: ['item-1'])),
    );
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);

    await queue.setEdges(
      'item-2',
      needs: ['item-1'],
      notAlongside: ['item-3'],
    );

    final body =
        jsonDecode(
              fixture
                  .requests('local')
                  .firstWhere((r) => r.method == 'POST')
                  .body,
            )
            as Map<String, dynamic>;
    expect(body['kind'], 'set_edges');
    expect(body['queue'], {
      'needs': ['item-1'],
      'notAlongside': ['item-3'],
      'itemId': 'item-2',
    });
  });

  test('approve together sends needs first', () async {
    // The list names the dependent first; its need is approved first all the
    // same, because a plan cannot start on work that is not approved.
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          item(id: 'item-2', needs: ['item-1']),
          item(id: 'item-1'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    for (final id in ['item-1', 'item-2']) {
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/$id/commands',
        answered(item(id: id, state: 'queued', version: 2)),
      );
    }
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);

    final steps = await queue.approveTogether(['item-2', 'item-1']).toList();

    expect(steps.map((step) => step.itemID), ['item-1', 'item-2']);
    expect(
      steps.map((step) => step.state),
      everyElement(ProgrammeStepState.approved),
    );
    final sends = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .toList();
    expect(sends.map((request) => request.uri), [
      '/api/factory/items/item-1/commands',
      '/api/factory/items/item-2/commands',
    ]);
    final bodies = [
      for (final request in sends) jsonDecode(request.body) as Map<String, dynamic>,
    ];
    expect(bodies.map((body) => body['kind']), ['approve', 'approve']);
    // One request id per item, and it is the action's and the item's, so the
    // same programme is recognisable on a repeat.
    final action = queue.action!;
    expect(bodies.first['requestId'], '$action:item-1');
    expect(bodies.last['requestId'], '$action:item-2');
    expect([for (final step in queue.steps) step.state], [
      ProgrammeStepState.approved,
      ProgrammeStepState.approved,
    ]);
  });

  test('approve together resumes after a refusal', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          item(id: 'item-1'),
          item(id: 'item-2'),
          item(id: 'item-3'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    for (final id in ['item-1', 'item-2', 'item-3']) {
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/$id/commands',
        answered(item(id: id, state: 'queued', version: 2)),
      );
    }
    // The second approval is refused once, in the bridge's words.
    fixture.bridges['local']!.replyOnce(
      'POST',
      '/api/factory/items/item-2/commands',
      const FakeReply(
        409,
        body: '{"error":"item-2 moved while you were deciding","code":"conflict"}',
      ),
    );
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);

    final first = await queue.approveTogether([
      'item-1',
      'item-2',
      'item-3',
    ]).toList();

    // It stopped at the refusal: nothing after it was sent.
    expect(first.map((step) => step.itemID), ['item-1', 'item-2']);
    expect(first.first.state, ProgrammeStepState.approved);
    expect(first.last.state, ProgrammeStepState.refused);
    expect(first.last.failure, contains('item-2 moved'));
    expect([for (final step in queue.steps) step.state], [
      ProgrammeStepState.approved,
      ProgrammeStepState.refused,
      ProgrammeStepState.waiting,
    ]);

    // Running the same programme again replays the approval it made and
    // continues: item-1's command is sent again verbatim, which is what the
    // bridge answers from what it stored.
    final second = await queue.approveTogether([
      'item-1',
      'item-2',
      'item-3',
    ]).toList();

    expect(second.map((step) => step.itemID), [
      'item-1',
      'item-2',
      'item-3',
    ]);
    expect(
      second.map((step) => step.state),
      everyElement(ProgrammeStepState.approved),
    );
    final sends = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .toList();
    final itemOne = [
      for (final request in sends)
        if (request.uri == '/api/factory/items/item-1/commands')
          jsonDecode(request.body) as Map<String, dynamic>,
    ];
    expect(itemOne, hasLength(2));
    expect(itemOne.last, itemOne.first);
    final itemThree = [
      for (final request in sends)
        if (request.uri == '/api/factory/items/item-3/commands')
          jsonDecode(request.body) as Map<String, dynamic>,
    ];
    expect(itemThree, hasLength(1));
    expect(itemThree.single['kind'], 'approve');
  });

  test('a bridge with no queue route is unavailable, not an error', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    // A live bridge of an older build: it answers everything else, and has no
    // queue route to answer with.
    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/queue',
      const FakeReply(404, body: '{"error":"no such route"}'),
    );
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);

    await queue.refresh();

    expect(queue.loaded, isFalse);
    expect(queue.failure, isNotNull);
    expect(
      queue.unavailable,
      isTrue,
      reason: 'a bridge with no queue route offers no queue here',
    );

    // A bridge that does serve the queue is not unavailable.
    fixture.serve('local', '/api/factory/queue', queueStatus(const []));
    await queue.refresh();
    expect(queue.loaded, isTrue);
    expect(queue.unavailable, isFalse);
    expect(queue.failure, isNull);
  });
}
