import 'dart:async';
import 'dart:convert';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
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
  String? priority,
  String? effectivePriority,
  String? inheritedFrom,
}) => {
  'itemId': itemID,
  'rank': ?rank,
  'lane': lane,
  'waiting': ?waiting,
  'on': ?on,
  'priority': ?priority,
  'effectivePriority': ?effectivePriority,
  'inheritedFrom': ?inheritedFrom,
};

/// One queue as the bridge answers it.
Map<String, Object?> queueStatus(
  List<Map<String, Object?>> items, {
  int lanes = 2,
  int held = 0,
  int? free,
  List<Map<String, Object?>> next = const [],
  bool paused = false,
}) => {
  'lanes': lanes,
  'held': held,
  'free': free ?? (lanes - held < 0 ? 0 : lanes - held),
  'next': next,
  'items': items,
  'paused': paused,
};

/// The command answer the bridge gives for one item.
FakeReply answered(FactoryItem item) =>
    FakeReply(200, body: jsonEncode({'item': item.toJson()}));

/// A clock fake time can advance without a real delay.
class _FakeClock {
  _FakeClock(this.start);

  final DateTime start;
  int _millis = 0;

  DateTime now() => start.add(Duration(milliseconds: _millis));

  void advance(FakeAsync async, int to) {
    final from = _millis;
    _millis = to;
    if (to > from) async.elapse(Duration(milliseconds: to - from));
    async.flushMicrotasks();
  }
}

/// A bridge that answers the store's and the queue's routes in memory, so a
/// fake clock is never held up by real socket traffic.
class _QueueMemoryTransport implements Transport {
  _QueueMemoryTransport({
    required this.now,
    List<FactoryItem> items = const [],
    FactoryQueueStatus? queue,
    this._queueReplies,
    this._queueDelayFor,
    this._queueReplyFor,
    this._commandReplyFor,
  }) : _items = List.of(items),
       _queue = queue ?? _emptyQueueStatus();

  final DateTime Function() now;
  List<FactoryItem> _items;
  final FactoryQueueStatus _queue;
  final List<FactoryQueueStatus>? _queueReplies;
  final Duration Function(int read)? _queueDelayFor;
  final FakeReply? Function(int read)? _queueReplyFor;
  final FakeReply Function(Request request)? _commandReplyFor;
  final List<DateTime> queueReads = [];
  final List<Request> commandRequests = [];
  int _activeQueueReads = 0;

  /// The largest number of queue reads overlapping at any point: a read that
  /// is waiting for its answer is still in flight.
  int maxConcurrentQueueReads = 0;

  void setItems(List<FactoryItem> items) => _items = List.of(items);

  @override
  Future<Response> send(Request request) async {
    switch (request.path) {
      case '/api/factory/items':
        return _json({
          'items': [for (final item in _items) item.toJson()],
        });
      case '/api/factory/statuses':
        return _json({'statuses': <String, dynamic>{}});
      case '/api/factory/health':
        return const Response(
          status: 404,
          body: '{"error":"factory health is not available"}',
        );
      // The Floor's per-host lanes and each host's capacity report: this
      // bridge answers neither, as an older daemon does, so they are reads
      // that failed rather than commands the test counts.
      case '/api/factory/host-settings':
      case '/api/factory/hosts/capacity':
        return const Response(status: 404, body: '{"error":"no such route"}');
      case '/api/factory/queue':
        return _queueReply();
      default:
        final reply = _commandReplyFor?.call(request);
        if (reply != null) {
          commandRequests.add(request);
          final delay = reply.delay ?? Duration.zero;
          if (delay > Duration.zero) await Future<void>.delayed(delay);
          return Response(
            status: reply.status,
            headers: reply.headers,
            body: reply.body,
          );
        }
        return const Response(status: 404, body: '{"error":"no such route"}');
    }
  }

  Future<Response> _queueReply() async {
    final read = queueReads.length;
    queueReads.add(now());
    _activeQueueReads++;
    if (_activeQueueReads > maxConcurrentQueueReads) {
      maxConcurrentQueueReads = _activeQueueReads;
    }
    try {
      final scripted = _queueReplyFor?.call(read);
      final delay =
          scripted?.delay ?? _queueDelayFor?.call(read) ?? Duration.zero;
      if (delay > Duration.zero) await Future<void>.delayed(delay);
      if (scripted != null) {
        return Response(
          status: scripted.status,
          headers: scripted.headers,
          body: scripted.body,
        );
      }
      final replies = _queueReplies;
      final status = replies == null || replies.isEmpty
          ? _queue
          : replies[read < replies.length ? read : replies.length - 1];
      return _json(status.toJson());
    } finally {
      _activeQueueReads--;
    }
  }

  @override
  Stream<String> lines(Request request) => Stream<String>.empty();

  Response _json(Object body) => Response(
    status: 200,
    headers: const {'content-type': 'application/json'},
    body: jsonEncode(body),
  );
}

FactoryQueueStatus _emptyQueueStatus() => FactoryQueueStatus(
  lanes: 2,
  held: 0,
  free: 2,
  next: const [],
  items: const [],
  paused: false,
);

FactoryQueueStatus _queueState(
  List<Map<String, Object?>> items, {
  int lanes = 2,
  int held = 0,
}) => FactoryQueueStatus.fromJson(<String, dynamic>{
  ...queueStatus(items, lanes: lanes, held: held),
});

FakeReply _queueFailure({Duration delay = Duration.zero}) => FakeReply(
  500,
  headers: const {'content-type': 'application/json'},
  body: '{"error":"queue is down"}',
  delay: delay,
);

/// The in-memory fixture the fake-time queue tests drive.
class _QueueTimeFixture {
  _QueueTimeFixture({
    required this.async,
    required this.clock,
    required this.registry,
    required this.factory,
    required this.localTransport,
    this.otherTransport,
    required this.queue,
  });

  final FakeAsync async;
  final _FakeClock clock;
  final HostRegistry registry;
  final FactoryStore factory;
  final _QueueMemoryTransport localTransport;
  final _QueueMemoryTransport? otherTransport;
  final QueueModel queue;

  List<int> get readOffsets => [
    for (final at in localTransport.queueReads)
      at.difference(clock.start).inMilliseconds,
  ];

  void dispose() {
    queue.dispose();
    factory.dispose();
    registry.dispose();
  }
}

_QueueTimeFixture _startQueueFixture(
  FakeAsync async, {
  required Map<String, List<FactoryItem>> items,
  List<FactoryQueueStatus>? queueReplies,
  Duration Function(int read)? queueDelayFor,
  FakeReply? Function(int read)? queueReplyFor,
  FakeReply Function(Request request)? commandReplyFor,
}) {
  final clock = _FakeClock(DateTime.utc(2026, 11, 17, 4));
  final queue = _emptyQueueStatus();
  final transports = <String, _QueueMemoryTransport>{
    for (final entry in items.entries)
      entry.key: _QueueMemoryTransport(
        now: clock.now,
        items: entry.value,
        queue: entry.key == 'local' && queueReplies == null ? queue : null,
        queueReplies: entry.key == 'local' ? queueReplies : null,
        queueDelayFor: entry.key == 'local' ? queueDelayFor : null,
        queueReplyFor: entry.key == 'local' ? queueReplyFor : null,
        commandReplyFor: entry.key == 'local' ? commandReplyFor : null,
      ),
  };
  final clients = <String, BridgeClient>{
    for (final entry in transports.entries)
      entry.key: BridgeClient(entry.value),
  };
  final transportsByClient = <BridgeClient, Transport>{
    for (final entry in clients.entries) entry.value: transports[entry.key]!,
  };
  final registry = HostRegistry(
    discovery: () async => [
      for (final entry in clients.entries)
        HostSpec(name: entry.key, kind: HostKind.local, client: entry.value),
    ],
    fleetFor: (client) => EventStream(
      transportsByClient[client]!,
      '/api/events',
      now: clock.now,
      // A parked wait keeps the fleet stream from opening a timer.
      wait: (_) => Completer<void>().future,
    ),
  );
  unawaited(registry.discover());
  async.flushMicrotasks();

  final factory = FactoryStore(registry, now: clock.now);
  unawaited(factory.refresh());
  async.flushMicrotasks();

  final model = QueueModel(registry, factory, host: 'local', now: clock.now);
  unawaited(model.refresh());
  async.flushMicrotasks();

  return _QueueTimeFixture(
    async: async,
    clock: clock,
    registry: registry,
    factory: factory,
    localTransport: transports['local']!,
    otherTransport: transports['other'],
    queue: model,
  );
}

void main() {
  test('the queue joins the store\u2019s items in the bridge\u2019s order', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          item(id: 'item-1'),
          item(id: 'item-2'),
        ],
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
        entry('item-2', rank: 'a1', waiting: 'need', on: ['item-1']),
      ], held: 1),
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
        factoryItems: [
          item(id: 'item-1'),
          item(id: 'item-2'),
        ],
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
        factoryItems: [
          item(id: 'item-1'),
          item(id: 'item-2'),
        ],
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

    await queue.setEdges('item-2', needs: ['item-1'], notAlongside: ['item-3']);

    final body = jsonDecode(
      fixture.requests('local').firstWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;
    expect(body['kind'], 'set_edges');
    expect(body['queue'], {
      'needs': ['item-1'],
      'notAlongside': ['item-3'],
      'itemId': 'item-2',
    });
  });

  test('set priority sends the tier as a set_priority command', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item(id: 'item-1', state: 'queued')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      answered(item(id: 'item-1', state: 'queued', version: 2)),
    );
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);
    await queue.refresh();

    await queue.setPriority(
      'item-1',
      FactoryPriority.high,
      reason: 'drop everything else',
    );

    final body = jsonDecode(
      fixture.requests('local').firstWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;
    expect(body['kind'], 'set_priority');
    expect(body['queue'], {'priority': 'high'});
    expect(body['reason'], 'drop everything else');
    expect(body['expectedVersion'], 1);
    expect(queue.failureOf('item-1'), isNull);
    expect(queue.moveFailure, isNull);
  });

  test('a refused set priority is kept on the row and above it', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item(id: 'item-1', state: 'queued')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      const FakeReply(
        409,
        body:
            '{"error":"factory conflict","reason":"item item-1 inherits urgent '
            'priority from item-2"}',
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

    await queue.setPriority('item-1', FactoryPriority.low);

    expect(queue.failureOf('item-1'), isNotNull);
    expect(queue.moveFailure, queue.failureOf('item-1'));
  });

  test('a batch priority move sends every item with its version', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          item(id: 'item-1', version: 3, state: 'queued'),
          item(id: 'item-2', version: 4, state: 'queued'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.serve('local', '/api/factory/queue', queueStatus([]));
    fixture.servePost('local', '/api/factory/priority', {
      'items': [
        item(id: 'item-1', version: 5, state: 'queued').toJson(),
        item(id: 'item-2', version: 6, state: 'queued').toJson(),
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

    final failure = await queue.setPriorityBatch(
      ['item-1', 'item-2'],
      FactoryPriority.low,
      reason: 'cleanup batch',
    );

    expect(failure, isNull);
    final body = jsonDecode(
      fixture.requests('local').firstWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;
    expect(body['priority'], 'low');
    expect(body['reason'], 'cleanup batch');
    expect(body['requestId'], isNotEmpty);
    expect(body['items'], [
      {'id': 'item-1', 'expectedVersion': 3},
      {'id': 'item-2', 'expectedVersion': 4},
    ]);
    // The queue is read again after the batch answered.
    expect(
      fixture
          .requests('local')
          .where((r) => r.uri == '/api/factory/queue' && r.method == 'GET'),
      hasLength(2),
    );
  });

  test(
    'a refused batch priority move returns the bridge\u2019s words',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [item(id: 'item-1', state: 'queued')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.serve('local', '/api/factory/queue', queueStatus([]));
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/priority',
        const FakeReply(
          409,
          body: '{"error":"factory conflict","reason":"stale version"}',
        ),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: 'local',
        now: fixture.clock.now,
      );
      addTearDown(queue.dispose);

      final failure = await queue.setPriorityBatch([
        'item-1',
      ], FactoryPriority.high);

      expect(failure, isNotNull);
      expect(failure, contains('stale version'));
      expect(queue.moveFailure, failure);
    },
  );

  test(
    'a row reads the bridge\u2019s derived priority and donor title',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            item(
              id: 'item-1',
              title: 'Fix the sign-in redirect',
              state: 'queued',
            ),
            item(id: 'item-2', title: 'Telemetry chips', state: 'queued'),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.serve(
        'local',
        '/api/factory/queue',
        queueStatus([
          entry(
            'item-2',
            rank: 'a0',
            priority: 'normal',
            effectivePriority: 'urgent',
            inheritedFrom: 'item-1',
          ),
        ]),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: 'local',
        now: fixture.clock.now,
      );
      addTearDown(queue.dispose);
      await queue.refresh();

      final row = queue.rowOf('item-2')!;
      expect(row.priority.own, FactoryPriority.normal);
      expect(row.priority.effective, FactoryPriority.urgent);
      expect(row.priority.inherited, isTrue);
      expect(row.priority.inheritedFromTitle, 'Fix the sign-in redirect');
      expect(
        row.priority.tooltip(),
        'Urgent — inherited from Fix the sign-in redirect. '
        'Own priority: Normal.',
      );
    },
  );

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
      for (final request in sends)
        jsonDecode(request.body) as Map<String, dynamic>,
    ];
    expect(bodies.map((body) => body['kind']), ['approve', 'approve']);
    // One request id per item, and it is the action's and the item's, so the
    // same programme is recognisable on a repeat.
    final action = queue.action!;
    expect(bodies.first['requestId'], '$action:item-1');
    expect(bodies.last['requestId'], '$action:item-2');
    expect(
      [for (final step in queue.steps) step.state],
      [ProgrammeStepState.approved, ProgrammeStepState.approved],
    );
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
    expect(
      [for (final step in queue.steps) step.state],
      [
        ProgrammeStepState.approved,
        ProgrammeStepState.refused,
        ProgrammeStepState.waiting,
      ],
    );

    // Running the same programme again replays the approval it made and
    // continues: item-1's command is sent again verbatim, which is what the
    // bridge answers from what it stored.
    final second = await queue.approveTogether([
      'item-1',
      'item-2',
      'item-3',
    ]).toList();

    expect(second.map((step) => step.itemID), ['item-1', 'item-2', 'item-3']);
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
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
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

  group('the queue follows the store’s items', () {
    const settle = Duration(milliseconds: 40);
    const quiet = Duration(milliseconds: 250);

    int queueReads(ModelFixture fixture) => fixture
        .requests('local')
        .where((r) => r.method == 'GET' && r.uri == '/api/factory/queue')
        .length;

    /// The host's item list, answered as the bridge would after the items
    /// moved: [versions] names each item's version.
    void serveItems(
      ModelFixture fixture,
      Map<String, int> versions, {
      String state = 'implementing',
    }) {
      fixture.serve('local', '/api/factory/items', {
        'items': [
          for (final e in versions.entries)
            item(id: e.key, state: state, version: e.value).toJson(),
        ],
      });
    }

    Future<(ModelFixture, FactoryStore, QueueModel)> start() async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            item(id: 'item-1', state: 'implementing'),
            item(id: 'item-2', state: 'implementing'),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      // The first read happened while item-2 was parked between steps, so the
      // queue showed it holding no lane.
      fixture.serve(
        'local',
        '/api/factory/queue',
        queueStatus([
          entry('item-1', rank: 'a0', lane: true),
          entry('item-2', rank: 'a1', waiting: 'lane'),
        ], held: 1),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: 'local',
        now: fixture.clock.now,
        rereadAfter: settle,
      );
      addTearDown(queue.dispose);
      await queue.refresh();
      expect(queueReads(fixture), 1);
      expect(queue.held, 1);
      expect(queue.rowOf('item-2')!.lane, isFalse);
      return (fixture, factory, queue);
    }

    test('an item moving reads the queue once and the lane flips', () async {
      final (fixture, factory, queue) = await start();
      fixture.serve(
        'local',
        '/api/factory/queue',
        queueStatus([
          entry('item-1', rank: 'a0', lane: true),
          entry('item-2', rank: 'a1', lane: true),
        ], held: 2),
      );

      serveItems(fixture, {'item-1': 1, 'item-2': 2});
      await factory.refresh('local');
      await eventually(() => queue.held == 2, reason: 'the queue is re-read');

      expect(queue.rowOf('item-2')!.lane, isTrue);
      expect(queueReads(fixture), 2);

      // The read changed the queue model, not the store: it is not followed
      // by another one.
      await Future<void>.delayed(quiet);
      expect(queueReads(fixture), 2);
    });

    test('a store that changed nothing reads nothing', () async {
      final (fixture, factory, _) = await start();

      // The same versions and states, polled again.
      await factory.refresh('local');
      await factory.refresh('local');
      await Future<void>.delayed(quiet);

      expect(queueReads(fixture), 1);
    });

    test('an item appearing or going reads the queue', () async {
      final (fixture, factory, queue) = await start();

      serveItems(fixture, {'item-1': 1, 'item-2': 1, 'item-3': 1});
      await factory.refresh('local');
      await eventually(() => queueReads(fixture) == 2, reason: 'appeared');

      serveItems(fixture, {'item-1': 1, 'item-3': 1});
      await factory.refresh('local');
      await eventually(() => queueReads(fixture) == 3, reason: 'went');
      await Future<void>.delayed(quiet);
      expect(queueReads(fixture), 3);
      expect(queue.loaded, isTrue);
    });

    test('a burst of item changes is one read', () {
      // Fake time: six refreshes over a real socket can outlast a real
      // settling window on a slow runner, which read the queue twice.
      fakeAsync((async) {
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1'), item(id: 'item-2')],
          },
        );
        try {
          expect(fixture.readOffsets, [0]);

          // Six polls in a row, each with every item one version on, all
          // inside the settling window.
          for (var version = 2; version <= 7; version++) {
            fixture.localTransport.setItems([
              item(id: 'item-1', version: version),
              item(id: 'item-2', version: version),
            ]);
            unawaited(fixture.factory.refresh('local'));
            async.flushMicrotasks();
          }

          fixture.clock.advance(async, 100);
          fixture.clock.advance(async, 1000);
          expect(fixture.readOffsets, [0, 100]);
        } finally {
          fixture.dispose();
        }
      });
    });

    test('continuous changes cannot starve the queue', () {
      fakeAsync((async) {
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1')],
          },
        );
        try {
          expect(fixture.readOffsets, [0]);

          var version = 1;
          void change() {
            version++;
            fixture.localTransport.setItems([
              item(id: 'item-1', version: version),
            ]);
            unawaited(fixture.factory.refresh('local'));
            async.flushMicrotasks();
          }

          // The first change opens a 100ms window; every later change in it
          // updates what the queue will see but keeps that window armed.
          change();
          for (var at = 20; at <= 180; at += 20) {
            fixture.clock.advance(async, at);
            change();
          }
          fixture.clock.advance(async, 190);
          change();

          // The window fires at 100ms even though changes continue through
          // 190ms, and those after it open the next window at 200ms.
          fixture.clock.advance(async, 200);
          expect(fixture.readOffsets, [0, 100, 200]);
        } finally {
          fixture.dispose();
        }
      });
    });

    test('busy queue reads the final stamp', () {
      fakeAsync((async) {
        final stale = _queueState([
          entry('item-1', rank: 'a0', lane: true),
          entry('item-2', rank: 'a1', waiting: 'lane'),
        ], held: 1);
        final fresh = _queueState([
          entry('item-2', rank: 'a0', lane: true),
          entry('item-1', rank: 'a1', waiting: 'lane'),
        ], held: 2);
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1'), item(id: 'item-2')],
          },
          queueReplies: [stale, fresh],
          queueDelayFor: (read) =>
              read == 0 ? const Duration(milliseconds: 250) : Duration.zero,
        );
        try {
          expect(fixture.readOffsets, [0]);
          expect(fixture.queue.loaded, isFalse);

          void change(int at, int one, int two) {
            fixture.clock.advance(async, at);
            fixture.localTransport.setItems([
              item(id: 'item-1', version: one),
              item(id: 'item-2', version: two),
            ]);
            unawaited(fixture.factory.refresh('local'));
            async.flushMicrotasks();
          }

          // Both windows expire while the first answer is still in flight.
          // They ask for one follow-up, not one per window.
          change(20, 2, 1);
          change(40, 2, 2);
          fixture.clock.advance(async, 120);
          expect(fixture.readOffsets, [0]);

          change(130, 3, 2);
          change(150, 4, 2);
          fixture.clock.advance(async, 230);
          expect(fixture.readOffsets, [0]);

          // The old answer lands, then the one follow-up reads the queue the
          // store's final stamp describes.
          fixture.clock.advance(async, 250);
          expect(fixture.readOffsets, [0, 250]);
          expect(fixture.localTransport.queueReads, hasLength(2));
          expect(fixture.localTransport.maxConcurrentQueueReads, 1);
          expect(fixture.queue.held, 2);
          expect(fixture.queue.rows.map((row) => row.itemID), [
            'item-2',
            'item-1',
          ]);

          fixture.clock.advance(async, 400);
          expect(fixture.readOffsets, [0, 250]);
        } finally {
          fixture.dispose();
        }
      });
    });

    test('failed refresh retains last queue', () {
      fakeAsync((async) {
        final stale = _queueState([
          entry('item-1', rank: 'a0', lane: true),
          entry('item-2', rank: 'a1', waiting: 'lane'),
        ], held: 1);
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1'), item(id: 'item-2')],
          },
          queueReplies: [stale],
          queueReplyFor: (read) => read == 0
              ? null
              : _queueFailure(
                  delay: read == 1
                      ? const Duration(milliseconds: 100)
                      : Duration.zero,
                ),
          commandReplyFor: (_) => answered(item(id: 'item-1', version: 2)),
        );
        try {
          expect(fixture.queue.held, 1);

          fixture.clock.advance(async, 20);
          unawaited(fixture.queue.refresh());
          async.flushMicrotasks();

          // The move lands while that read is still in flight. Its receipt
          // is newer than the read, which fails only after the move.
          fixture.clock.advance(async, 40);
          unawaited(fixture.queue.move('item-1'));
          async.flushMicrotasks();
          final move =
              fixture.localTransport.commandRequests.single.body
                  as Map<String, dynamic>;
          expect(move['expectedVersion'], 1);

          fixture.clock.advance(async, 120);
          expect(fixture.queue.failure, contains('queue is down'));
          expect(fixture.queue.held, 1);
          expect(fixture.queue.rows.map((row) => row.itemID), [
            'item-1',
            'item-2',
          ]);

          // A later command still decides against the move's answer, not the
          // store's older copy: the failed read did not clear the receipt.
          unawaited(fixture.queue.setEdges('item-1'));
          async.flushMicrotasks();
          final edges =
              fixture.localTransport.commandRequests.last.body
                  as Map<String, dynamic>;
          expect(edges['expectedVersion'], 2);
          expect(fixture.queue.failure, contains('queue is down'));
        } finally {
          fixture.dispose();
        }
      });
    });

    test('dispose cancels waiting window', () {
      fakeAsync((async) {
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1')],
          },
        );
        try {
          expect(fixture.readOffsets, [0]);
          fixture.clock.advance(async, 20);
          fixture.localTransport.setItems([item(id: 'item-1', version: 2)]);
          unawaited(fixture.factory.refresh('local'));
          async.flushMicrotasks();

          fixture.queue.dispose();
          fixture.clock.advance(async, 300);
          expect(fixture.readOffsets, [0]);
        } finally {
          fixture.dispose();
        }
      });

      fakeAsync((async) {
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1')],
          },
          queueReplies: [
            _queueState([entry('item-1', rank: 'a0', lane: true)], held: 1),
          ],
          queueReplyFor: (read) => read == 1
              ? _queueFailure(delay: const Duration(milliseconds: 100))
              : null,
        );
        var notices = 0;
        fixture.queue.addListener(() => notices++);
        try {
          fixture.clock.advance(async, 20);
          unawaited(fixture.queue.refresh());
          async.flushMicrotasks();
          expect(fixture.readOffsets, [0, 20]);

          fixture.queue.dispose();
          notices = 0;
          fixture.clock.advance(async, 300);

          // That read's failure arrives late. It neither fires after disposal
          // nor clears the rows the first answer left on screen.
          expect(notices, 0);
          expect(fixture.queue.failure, isNull);
          expect(fixture.queue.rows.map((row) => row.itemID), ['item-1']);
          expect(fixture.localTransport.queueReads, hasLength(2));
        } finally {
          fixture.dispose();
        }
      });
    });

    test('unchanged and other-host notifications stay quiet', () {
      fakeAsync((async) {
        final fixture = _startQueueFixture(
          async,
          items: {
            'local': [item(id: 'item-1')],
            'other': [item(id: 'other-1')],
          },
        );
        try {
          expect(fixture.readOffsets, [0]);

          // A local poll that changes nothing opens no window.
          unawaited(fixture.factory.refresh('local'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 150);
          expect(fixture.readOffsets, [0]);

          // Other-host additions, removals and state-only changes notify the
          // store, but this queue's own stamp is untouched.
          fixture.otherTransport!.setItems([
            item(id: 'other-1'),
            item(id: 'other-2'),
          ]);
          unawaited(fixture.factory.refresh('other'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 300);
          expect(fixture.readOffsets, [0]);

          fixture.otherTransport!.setItems([item(id: 'other-1')]);
          unawaited(fixture.factory.refresh('other'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 450);
          expect(fixture.readOffsets, [0]);

          fixture.otherTransport!.setItems([
            item(id: 'other-1', state: 'implementing'),
          ]);
          unawaited(fixture.factory.refresh('other'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 600);
          expect(fixture.readOffsets, [0]);
          expect(fixture.otherTransport!.queueReads, isEmpty);

          // The same three kinds of local change still invalidate this host's
          // queue, one read per settled window.
          fixture.localTransport.setItems([
            item(id: 'item-1'),
            item(id: 'item-2'),
          ]);
          unawaited(fixture.factory.refresh('local'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 700);
          expect(fixture.readOffsets, [0, 700]);

          fixture.localTransport.setItems([item(id: 'item-1')]);
          unawaited(fixture.factory.refresh('local'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 800);
          expect(fixture.readOffsets, [0, 700, 800]);

          fixture.localTransport.setItems([
            item(id: 'item-1', state: 'implementing'),
          ]);
          unawaited(fixture.factory.refresh('local'));
          async.flushMicrotasks();
          fixture.clock.advance(async, 900);
          expect(fixture.readOffsets, [0, 700, 800, 900]);
        } finally {
          fixture.dispose();
        }
      });
    });

    test('a failed re-read keeps the rows and says why', () async {
      final (fixture, factory, queue) = await start();
      fixture.bridges['local']!.reply(
        'GET',
        '/api/factory/queue',
        const FakeReply(500, body: '{"error":"queue is down"}'),
      );

      serveItems(fixture, {'item-1': 2, 'item-2': 2});
      await factory.refresh('local');
      await eventually(() => queue.failure != null, reason: 'the failure');

      expect(queue.failure, contains('queue is down'));
      expect(queue.rows.map((r) => r.itemID), ['item-1', 'item-2']);
      expect(queue.held, 1);
      await Future<void>.delayed(quiet);
      expect(queueReads(fixture), 2);
    });

    test('nothing is read after dispose', () async {
      final (fixture, factory, queue) = await start();

      serveItems(fixture, {'item-1': 2, 'item-2': 2});
      await factory.refresh('local');
      // The change is noted and the wait has begun; the model goes first.
      queue.dispose();
      await Future<void>.delayed(quiet);

      expect(queueReads(fixture), 1);
    });
  });

  group('a reviewed set is approved at the version that was reviewed', () {
    /// A queue of [ids] on one host, with every command answered.
    Future<(ModelFixture, QueueModel)> queueOf(
      List<String> ids, {
      Map<String, int> versions = const {},
    }) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            for (final id in ids) item(id: id, version: versions[id] ?? 1),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.serve('local', '/api/factory/queue', queueStatus([]));
      for (final id in ids) {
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
      return (fixture, queue);
    }

    /// The approve commands a fixture was sent, by item id, in order.
    List<Map<String, dynamic>> approvesOf(ModelFixture fixture, String id) => [
      for (final request in fixture.requests('local'))
        if (request.method == 'POST' &&
            request.uri == '/api/factory/items/$id/commands')
          jsonDecode(request.body) as Map<String, dynamic>,
    ];

    test(
      'the command carries the reviewed version, not the one on hand',
      () async {
        final (fixture, queue) = await queueOf(['item-1', 'item-2']);
        // The person reviewed item-1 at version 4; the queue holds version 1.
        fixture.bridges['local']!.replyOnce(
          'POST',
          '/api/factory/items/item-1/commands',
          const FakeReply(
            409,
            body:
                '{"error":"item-1 moved while you were deciding",'
                '"code":"conflict"}',
          ),
        );

        final steps = await queue
            .approveTogether(
              ['item-1', 'item-2'],
              versions: {'item-1': 4, 'item-2': 1},
            )
            .toList();

        // The bridge refused it against the reviewed version, and the programme
        // stopped there: nothing was sent for item-2.
        expect(steps.map((step) => step.itemID), ['item-1']);
        expect(steps.single.state, ProgrammeStepState.refused);
        expect(steps.single.failure, contains('item-1 moved'));
        final sends = approvesOf(fixture, 'item-1');
        expect(sends, hasLength(1));
        expect(sends.single['expectedVersion'], 4);
        expect(approvesOf(fixture, 'item-2'), isEmpty);
        expect(
          [for (final step in queue.steps) step.state],
          [ProgrammeStepState.refused, ProgrammeStepState.waiting],
        );
      },
    );

    test(
      'an id the queue no longer holds is refused before any command',
      () async {
        final (fixture, queue) = await queueOf(['item-1']);
        final steps = await queue
            .approveTogether(
              ['item-1', 'item-gone'],
              versions: {'item-1': 1, 'item-gone': 3},
            )
            .toList();

        expect(steps.map((step) => step.itemID), ['item-1', 'item-gone']);
        expect(steps.last.state, ProgrammeStepState.refused);
        expect(steps.last.failure, contains('The queue no longer holds'));
        // item-1 was approved at the version that was reviewed; no command
        // carried a version nobody reviewed.
        expect(approvesOf(fixture, 'item-1').single['expectedVersion'], 1);
        expect(approvesOf(fixture, 'item-gone'), isEmpty);
      },
    );

    test(
      'the fourth command is refused and the rest is left untouched',
      () async {
        final (fixture, queue) = await queueOf([
          'item-1',
          'item-2',
          'item-3',
          'item-4',
        ]);
        fixture.bridges['local']!.replyOnce(
          'POST',
          '/api/factory/items/item-4/commands',
          const FakeReply(
            409,
            body:
                '{"error":"item-4 moved while you were deciding",'
                '"code":"conflict"}',
          ),
        );

        final steps = await queue
            .approveTogether(
              ['item-1', 'item-2', 'item-3', 'item-4'],
              versions: {'item-1': 1, 'item-2': 1, 'item-3': 1, 'item-4': 1},
            )
            .toList();

        expect(steps.map((step) => step.itemID), [
          'item-1',
          'item-2',
          'item-3',
          'item-4',
        ]);
        expect(steps.take(3).map((step) => step.state), [
          ProgrammeStepState.approved,
          ProgrammeStepState.approved,
          ProgrammeStepState.approved,
        ]);
        expect(steps.last.state, ProgrammeStepState.refused);
        expect(steps.last.failure, contains('item-4 moved'));
      },
    );

    test('running the same programme again replays it without a second '
        'approval', () async {
      final (fixture, queue) = await queueOf([
        'item-1',
        'item-2',
        'item-3',
        'item-4',
      ]);
      fixture.bridges['local']!.replyOnce(
        'POST',
        '/api/factory/items/item-4/commands',
        const FakeReply(
          409,
          body:
              '{"error":"item-4 moved while you were deciding",'
              '"code":"conflict"}',
        ),
      );
      const reviewed = {'item-1': 1, 'item-2': 1, 'item-3': 1, 'item-4': 1};
      const ids = ['item-1', 'item-2', 'item-3', 'item-4'];

      final first = await queue
          .approveTogether(ids, versions: reviewed)
          .toList();
      expect(first.last.state, ProgrammeStepState.refused);

      // The same programme again: the three approvals it already made are
      // sent again exactly as they were, so the bridge replays them, and the
      // remainder is decided afresh.
      final second = await queue
          .approveTogether(ids, versions: reviewed)
          .toList();
      expect(
        second.map((step) => step.state),
        everyElement(ProgrammeStepState.approved),
      );
      for (final id in const ['item-1', 'item-2', 'item-3']) {
        final sends = approvesOf(fixture, id);
        expect(sends, hasLength(2), reason: id);
        // The same request id and the same reviewed version: what makes the
        // bridge answer a replay rather than approve a second time.
        expect(sends.last, sends.first, reason: id);
        expect(sends.last['expectedVersion'], 1, reason: id);
      }
      expect(approvesOf(fixture, 'item-4'), hasLength(2));
    });

    test(
      'a lost answer after the third keeps the ordering for the remainder',
      () async {
        final (fixture, queue) = await queueOf([
          'item-1',
          'item-2',
          'item-3',
          'item-4',
        ]);
        // The connection is lost on the fourth command: the bridge's answer
        // never arrives, so nothing says whether it stored the approval.
        fixture.bridges['local']!.replyOnce(
          'POST',
          '/api/factory/items/item-4/commands',
          const FakeReply(503, body: '{"error":"bridge is restarting"}'),
        );
        const reviewed = {'item-1': 1, 'item-2': 1, 'item-3': 1, 'item-4': 1};
        const ids = ['item-1', 'item-2', 'item-3', 'item-4'];

        final first = await queue
            .approveTogether(ids, versions: reviewed)
            .toList();
        expect(first.take(3).map((step) => step.state), [
          ProgrammeStepState.approved,
          ProgrammeStepState.approved,
          ProgrammeStepState.approved,
        ]);
        expect(first.last.state, ProgrammeStepState.refused);

        // After the reconnect the same programme is started again: the three
        // it already made keep their request ids and are replayed in the same
        // order, and the remainder is decided afresh.
        final second = await queue
            .approveTogether(ids, versions: reviewed)
            .toList();
        expect(second.map((step) => step.itemID), ids);
        expect(
          second.map((step) => step.state),
          everyElement(ProgrammeStepState.approved),
        );
        final replayOrder = [
          for (final id in const ['item-1', 'item-2', 'item-3'])
            approvesOf(fixture, id).first['requestId'] as String,
        ];
        for (final id in const ['item-1', 'item-2', 'item-3']) {
          final sends = approvesOf(fixture, id);
          expect(sends, hasLength(2), reason: id);
          expect(sends.last, sends.first, reason: id);
        }
        // The replay runs in the reviewed order: the first three before the
        // remainder the lost answer left.
        expect(replayOrder, [
          for (final id in const ['item-1', 'item-2', 'item-3'])
            'app-programme-'
                '${ids.join('+')}:$id',
        ]);
        expect(approvesOf(fixture, 'item-4'), hasLength(2));
      },
    );
  });
}
