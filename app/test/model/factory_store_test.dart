import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/transport.dart'
    show
        BridgeFailure,
        BridgeUnreachable,
        Request,
        Response,
        Transport,
        unixTransport;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/nav_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

/// An answer command as a screen sends one: only the fields it sets.
FactoryCommand answerCommand() => FactoryCommand.fromJson({
  'requestId': '',
  'kind': 'answer',
  'decisionId': 'decision-1',
  'answer': 'the rounds',
  'reason': '',
  'expectedVersion': 0,
  'additionalRounds': 0,
  'replacement': null,
  'implementerRouting': null,
  'reviewerRouting': null,
  'confirmPreviousWorkerStopped': false,
});

FactoryItemStatus derivedStatus(String id, String cause) => FactoryItemStatus(
  itemID: id,
  cause: cause,
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '2026-11-17T09:45:00Z',
  waitingSince: '2026-11-17T09:45:00Z',
);

FactoryStatuses statusesBody(String id, String cause) =>
    FactoryStatuses(statuses: {id: derivedStatus(id, cause)});

/// A status that says who has the item's next move, which is what the Floor's
/// sections are drawn from (floor-attention D3).
FactoryItemStatus waitingStatus(String id, String waitingOn) =>
    FactoryItemStatus(
      itemID: id,
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '2026-11-17T09:45:00Z',
      waitingOn: waitingOn,
      waitingSince: '2026-11-17T09:45:00Z',
    );

FactoryHealth fixtureHealth() => FactoryHealth(
  scheduler: 'running',
  lastPassAt: '2026-11-17T09:55:00Z',
  failures: 0,
  lastError: '',
  lastErrorAt: '',
  forgePausedTil: '',
  failingItems: 0,
  idleItems: 0,
);

const timelineOpenEnd = '0001-01-01T00:00:00Z';

FactoryTimelineSpan timelineSpan(
  String kind,
  String start,
  String end, {
  String? effectID,
  String? decisionID,
}) => FactoryTimelineSpan(
  kind: kind,
  start: start,
  end: end,
  effectID: effectID,
  decisionID: decisionID,
);

FactoryTimeline fixtureTimeline(
  String id,
  String since,
  String until,
  List<FactoryTimelineSpan> spans, {
  Map<String, int> totals = const {},
}) => FactoryTimeline(
  itemID: id,
  since: since,
  until: until,
  spans: spans,
  totals: totals,
);

int statusReads(ModelFixture fixture, String host) => fixture
    .requests(host)
    .where((request) => request.uri == '/api/factory/statuses')
    .length;

int healthReads(ModelFixture fixture, String host) => fixture
    .requests(host)
    .where((request) => request.uri == '/api/factory/health')
    .length;

/// Holds timeline replies until the test releases them, and measures how many
/// are actually in flight rather than assuming that from request order.
class GatedTimelinesTransport implements Transport {
  GatedTimelinesTransport(this._inner);

  final Transport _inner;
  final requests = <Request>[];
  final _pending = <(Request, Completer<Response>)>[];
  var active = 0;
  var maximumActive = 0;

  @override
  Future<Response> send(Request request) {
    if (request.method != 'GET' || !request.path.endsWith('/timeline')) {
      return _inner.send(request);
    }
    requests.add(request);
    active++;
    if (active > maximumActive) maximumActive = active;
    final answer = Completer<Response>();
    _pending.add((request, answer));
    return answer.future.whenComplete(() => active--);
  }

  /// Answers every currently held request with an empty one-hour timeline.
  void answerAll() {
    final answering = List.of(_pending);
    _pending.clear();
    for (final (request, answer) in answering) {
      final id = Uri.decodeComponent(request.path.split('/')[4]);
      final since = request.query['since']!;
      final until = DateTime.parse(since)
          .add(const Duration(hours: 1))
          .toIso8601String();
      answer.complete(
        Response(
          status: 200,
          body: jsonEncode(
            fixtureTimeline(id, since, until, const []).toJson(),
          ),
        ),
      );
    }
  }

  @override
  Stream<String> lines(Request request) => _inner.lines(request);
}

/// Holds item-list replies behind [gate], so a test can stop a store while a
/// read is still in flight. The count is taken before the gate, which makes a
/// request visible before its answer is released.
class HeldItemsTransport implements Transport {
  HeldItemsTransport(this._inner, this._gate);

  final Transport _inner;
  final Future<void> _gate;

  /// How many item-list requests have reached this transport.
  int itemRequests = 0;

  @override
  Future<Response> send(Request request) async {
    if (request.method == 'GET' && request.path == '/api/factory/items') {
      itemRequests++;
      await _gate;
    }
    return _inner.send(request);
  }

  @override
  Stream<String> lines(Request request) => _inner.lines(request);
}

/// Drops item-list requests while [dropping] is set, as a browser does when the
/// connection goes: no answer at all, the platform's own error.
class DroppedItemsTransport implements Transport {
  DroppedItemsTransport(this._inner);

  final Transport _inner;
  bool dropping = false;

  @override
  Future<Response> send(Request request) {
    if (dropping && request.path == '/api/factory/items') {
      throw const BridgeUnreachable('TypeError: Failed to fetch');
    }
    return _inner.send(request);
  }

  @override
  Stream<String> lines(Request request) => _inner.lines(request);
}

/// Holds an item-list answer after the bridge has chosen it, so the test can
/// forget the host that asked while that snapshot is still on its way back.
class LateItemsTransport implements Transport {
  LateItemsTransport(this._inner, this._gate);

  final Transport _inner;
  final Future<void> _gate;

  int itemRequests = 0;

  @override
  Future<Response> send(Request request) async {
    final response = await _inner.send(request);
    if (request.method == 'GET' && request.path == '/api/factory/items') {
      itemRequests++;
      await _gate;
    }
    return response;
  }

  @override
  Stream<String> lines(Request request) => _inner.lines(request);
}

void main() {
  test('reads a host\u2019s items and keeps them', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(
            id: 'item-1',
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
          factoryItem(id: 'item-2', project: '/home/u/beta'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    expect(factory.items(host: 'local').map((item) => item.id), [
      'item-1',
      'item-2',
    ]);
    expect(factory.items(projectRoot: '/home/u/alpha'), hasLength(1));
    expect(factory.byId('local', 'item-2')?.projectRoot, '/home/u/beta');
    expect(factory.workerAgentIds, {'agent-1'});
    expect(factory.loaded('local'), isTrue);
    expect(factory.failure('local'), isNull);
  });

  group('an implementer’s plan-task progress', () {
    const plan = '## Task 1\nOne.\n## Task 2\nTwo.\n';

    int progressReads(ModelFixture fixture) => fixture
        .requests('local')
        .where((r) => r.uri == '/api/factory/items/item-1/progress')
        .length;

    Future<(ModelFixture, FactoryStore)> start({
      String state = 'reviewing',
      List<FactoryWorker>? workers,
    }) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(
              id: 'item-1',
              state: state,
              plan: plan,
              workers:
                  workers ??
                  [factoryWorker(agentId: 'a-1', role: 'implementer')],
            ),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      return (fixture, factory);
    }

    test(
      'is read once for an item that has an implementer and tasks',
      () async {
        final (fixture, factory) = await start();
        fixture.serve('local', '/api/factory/items/item-1/progress', {
          'itemId': 'item-1',
          'known': true,
          'tasksDone': [1],
        });

        await factory.refresh('local');
        await eventually(() => factory.progressOf('local', 'item-1') != null);
        await factory.refresh('local');
        await settle();

        expect(factory.progressOf('local', 'item-1')!.tasksDone, [1]);
        // The item did not move, and it is not being implemented, so the
        // reading is kept rather than asked for again.
        expect(progressReads(fixture), 1);
      },
    );

    test('is not asked for without an implementer or for a draft', () async {
      final (fixture, factory) = await start(
        workers: [factoryWorker(agentId: 'a-1', role: 'reviewer')],
      );
      await factory.refresh('local');
      await settle();
      expect(progressReads(fixture), 0);
      expect(factory.progressOf('local', 'item-1'), isNull);

      final (draft, drafts) = await start(state: 'draft');
      await drafts.refresh('local');
      await settle();
      expect(progressReads(draft), 0);
    });

    test(
      'an implementing item’s count is read again once it is stale',
      () async {
        final (fixture, factory) = await start(state: 'implementing');
        fixture.serve('local', '/api/factory/items/item-1/progress', {
          'itemId': 'item-1',
          'known': true,
        });
        await factory.refresh('local');
        await eventually(() => factory.progressOf('local', 'item-1') != null);
        expect(progressReads(fixture), 1);

        // A commit lands; the item's version has not moved.
        fixture.serve('local', '/api/factory/items/item-1/progress', {
          'itemId': 'item-1',
          'known': true,
          'tasksDone': [1],
        });
        await factory.refresh('local');
        await settle();
        expect(progressReads(fixture), 1, reason: 'a fresh reading is kept');

        fixture.clock.advance(const Duration(seconds: 20));
        await factory.refresh('local');
        await eventually(
          () => factory.progressOf('local', 'item-1')?.tasksDone?.length == 1,
        );
        expect(progressReads(fixture), 2);
      },
    );

    test('a read that fails is unknown, not zero', () async {
      final (fixture, factory) = await start();
      fixture.bridges['local']!.reply(
        'GET',
        '/api/factory/items/item-1/progress',
        const FakeReply(404, body: '{"error":"no such route"}'),
      );

      await factory.refresh('local');
      await eventually(() => progressReads(fixture) == 1);
      await settle();

      expect(factory.progressOf('local', 'item-1'), isNull);
    });

    test('worker hint refreshes unchanged item version', () async {
      final (fixture, factory) = await start(state: 'implementing');
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1],
      });

      await factory.refresh('local');
      await eventually(() => factory.progressOf('local', 'item-1') != null);
      expect(factory.progressOf('local', 'item-1')!.tasksDone, [1]);
      expect(progressReads(fixture), 1);

      // The item's version does not move while the turn commits. Only the
      // implementer's telemetry rechecks it; the frame itself says nothing
      // about tasks.
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1, 2],
      });
      fixture.delta('local', {
        'kind': 'telemetry',
        'sessionId': 'a-1',
        'todosDone': 1,
        'todosTotal': 2,
        'todoCurrent': 'Task 2',
      });
      await eventually(
        () => factory.progressOf('local', 'item-1')?.tasksDone?.length == 2,
      );
      expect(progressReads(fixture), 2);

      // A todo update alone is not a completion. Even when it opens another
      // check, the count is whatever the bridge answers, never the frame's
      // own todo number.
      fixture.clock.advance(const Duration(seconds: 2));
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1, 2],
      });
      fixture.delta('local', {
        'kind': 'todos',
        'sessionId': 'a-1',
        'todosDone': 3,
        'todosTotal': 3,
        'todoCurrent': '',
      });
      await eventually(() => progressReads(fixture) == 3);
      expect(factory.progressOf('local', 'item-1')!.tasksDone, [1, 2]);
    });

    test('replacement worker rejects old response', () async {
      final (fixture, factory) = await start(state: 'implementing');
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1],
      });

      await factory.refresh('local');
      factory.open('local', 'item-1');
      await eventually(() => factory.isFull('local', 'item-1'));
      await eventually(
        () => factory.progressOf('local', 'item-1')?.tasksDone?.single == 1,
      );
      expect(progressReads(fixture), 1);

      // Hold a-1's next answer behind the worker replacement. The reply is
      // chosen when the request arrives, so the later [3] route belongs to
      // a-2's read only.
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [2],
      }, delay: const Duration(milliseconds: 250));
      fixture.delta('local', {
        'kind': 'telemetry',
        'sessionId': 'a-1',
        'todosDone': 1,
        'todosTotal': 2,
      });
      await eventually(() => progressReads(fixture) == 2);

      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [3],
      });
      final replacement = factoryItem(
        id: 'item-1',
        state: 'implementing',
        plan: plan,
        version: 2,
        workers: [factoryWorker(agentId: 'a-2', role: 'implementer')],
      );
      fixture.bridges['local']!.reply(
        'GET',
        '/api/factory/items/item-1',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({'item': replacement.toJson()}),
        ),
      );
      fixture.delta('local', {
        'kind': 'factory_item',
        'itemId': 'item-1',
        'version': 2,
      });

      await eventually(
        () =>
            factory.byId('local', 'item-1')?.version == 2 &&
            factory.progressOf('local', 'item-1')?.tasksDone?.single == 3,
      );
      fixture.clock.advance(const Duration(seconds: 16));
      await Future<void>.delayed(const Duration(milliseconds: 300));
      await settle();

      expect(factory.progressOf('local', 'item-1')!.tasksDone, [3]);
      expect(progressReads(fixture), 3);
    });

    test('busy hints cause one trailing read', () async {
      final (fixture, factory) = await start(state: 'implementing');
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1],
      });

      await factory.refresh('local');
      await eventually(
        () => factory.progressOf('local', 'item-1')?.tasksDone?.single == 1,
      );
      expect(progressReads(fixture), 1);

      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [2],
      }, delay: const Duration(milliseconds: 400));
      fixture.delta('local', {
        'kind': 'telemetry',
        'sessionId': 'a-1',
        'todosDone': 1,
        'todosTotal': 2,
      });
      await eventually(() => progressReads(fixture) == 2);

      // Hints arriving while the key is busy leave it dirty once. Advancing
      // the fixture clock past the rate window lets completion drain exactly
      // one trailing read.
      for (final kind in ['activity', 'telemetry', 'todos']) {
        fixture.delta('local', {
          'kind': kind,
          'sessionId': 'a-1',
          'activity': 'working',
          'todosDone': 2,
          'todosTotal': 2,
        });
      }
      // Let the frames reach the shared stream before its clock jumps: a
      // stream that goes stale first would drop the pending frames with it.
      await settle();
      fixture.clock.advance(const Duration(seconds: 16));
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [3],
      });

      var lastReads = 0;
      Object? lastTasks;
      for (var i = 0; i < 200; i++) {
        lastReads = progressReads(fixture);
        lastTasks = factory.progressOf('local', 'item-1')?.tasksDone;
        if (lastReads == 3 &&
            factory.progressOf('local', 'item-1')?.tasksDone?.single == 3) {
          break;
        }
        await pumpEventQueue();
        await Future<void>.delayed(const Duration(milliseconds: 5));
      }
      if (lastReads != 3 ||
          factory.progressOf('local', 'item-1')?.tasksDone?.single != 3) {
        fail('busy hints: reads=$lastReads tasks=$lastTasks');
      }
      await settle();

      expect(progressReads(fixture), 3);
      expect(factory.progressOf('local', 'item-1')!.tasksDone, [3]);
    });

    test('host removal cancels progress', () async {
      final (fixture, factory) = await start(state: 'implementing');
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [2],
      }, delay: const Duration(milliseconds: 250));

      await factory.refresh('local');
      await eventually(() => progressReads(fixture) == 1);
      fixture.registry.forget('local');
      fixture.clock.advance(const Duration(seconds: 16));
      await Future<void>.delayed(const Duration(milliseconds: 300));
      await settle();

      expect(factory.progressOf('local', 'item-1'), isNull);
      expect(progressReads(fixture), 1);
    });

    test('silent worker falls back', () async {
      final (fixture, factory) = await start(state: 'implementing');
      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [1],
      });

      await factory.refresh('local');
      await eventually(
        () => factory.progressOf('local', 'item-1')?.tasksDone?.single == 1,
      );
      expect(progressReads(fixture), 1);

      fixture.serve('local', '/api/factory/items/item-1/progress', {
        'itemId': 'item-1',
        'known': true,
        'tasksDone': [2],
      }, delay: const Duration(milliseconds: 50));
      fixture.clock.advance(const Duration(seconds: 16));
      await factory.refresh('local');

      await eventually(
        () =>
            progressReads(fixture) == 2 &&
            factory.progressOf('local', 'item-1')?.tasksDone?.single == 2,
      );
      await settle();

      expect(progressReads(fixture), 2);
      expect(factory.progressOf('local', 'item-1')!.tasksDone, [2]);
    });
  });

  test('a worker is not an independent agent', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [agent(id: 'agent-1')],
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(
            id: 'item-1',
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await fixture.refresh();
    await factory.refresh('local');

    final nav = buildNavModel(
      const Place.overview(),
      fixture.store,
      factory: factory,
    );

    expect(nav.projects.single.current.map((thread) => thread.id), ['item-1']);
    expect(nav.projects.single.current.single.kind, ThreadKind.workItem);
    expect(nav.projects.single.current.single.status, ThreadStatus.running);
  });

  test('a historical worker is not an independent agent', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        agents: [agent(id: 'agent-1')],
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(
            id: 'item-1',
            state: 'closed',
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await fixture.refresh();
    await factory.refresh('local');

    final nav = buildNavModel(
      const Place.overview(),
      fixture.store,
      factory: factory,
    );

    // The summary list leaves a closed item out, so the row does not list it;
    // the agent is still the factory's, which the list says beside the items
    // (closedWorkerIds), so it is not an independent agent row of its own.
    expect(factory.items(host: 'local'), isEmpty);
    expect(factory.workerAgentIds, {'agent-1'});
    expect(
      nav.projects.expand((row) => row.current).map((thread) => thread.id),
      isNot(contains('agent-1')),
    );
  });

  test('a version conflict reloads the item and keeps the action', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', version: 3)],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');

    final bridge = fixture.bridges['local']!;
    bridge
      ..reply(
        'POST',
        '/api/factory/items/item-1/commands',
        const FakeReply(
          409,
          headers: {'content-type': 'application/json'},
          body: '{"error":"conflict","code":"conflict"}',
        ),
      )
      ..reply(
        'GET',
        '/api/factory/items/item-1',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'item': factoryItem(id: 'item-1', version: 4).toJson(),
          }),
        ),
      );

    final item = await factory.command('local', 'item-1', answerCommand());

    expect(item.version, 4);
    expect(factory.byId('local', 'item-1')?.version, 4);
    expect(factory.conflictOf('local', 'item-1'), FactoryStore.conflictWords);

    final post = fixture
        .requests('local')
        .lastWhere((request) => request.method == 'POST');
    final body = jsonDecode(post.body) as Map<String, dynamic>;
    // The command named the version that was on screen, and a fresh request
    // id, so the bridge can refuse a decision made against a moved item.
    expect(body['expectedVersion'], 3);
    expect(body['requestId'], isNotEmpty);
    expect(body['decisionId'], 'decision-1');

    factory.clearConflict('local', 'item-1');
    expect(factory.conflictOf('local', 'item-1'), isNull);
  });

  group('a refused command', () {
    /// A host with one ready item the person is about to merge.
    Future<(ModelFixture, FactoryStore)> ready({int version = 3}) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(
              id: 'item-1',
              state: 'ready',
              version: version,
              prs: [factoryPR()],
              approvals: const [],
            ),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      return (fixture, factory);
    }

    void refuse(
      ModelFixture fixture, {
      required String reason,
      required int currentVersion,
      required FactoryItem now,
      bool stale = false,
    }) {
      fixture.bridges['local']!
        ..reply(
          'POST',
          '/api/factory/items/item-1/commands',
          FakeReply(
            409,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({
              'error': 'factory conflict: $reason',
              'code': 'conflict',
              'reason': reason,
              'itemId': 'item-1',
              'currentVersion': currentVersion,
              if (stale) 'stale': true,
            }),
          ),
        )
        ..reply(
          'GET',
          '/api/factory/items/item-1',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({'item': now.toJson()}),
          ),
        );
    }

    test('a merge on an item that closed reads it again and says so', () async {
      final (fixture, factory) = await ready();
      refuse(
        fixture,
        reason:
            'the item moved on: it is at version 5, and the command was '
            'made against version 3',
        currentVersion: 5,
        stale: true,
        now: factoryItem(
          id: 'item-1',
          state: 'closed',
          version: 5,
          prs: [factoryPR(state: 'merged')],
        ),
      );

      final item = await factory.mergeAndComplete('local', 'item-1');

      // The store holds the live item, so every surface draws it: not the
      // ready card the person pressed on.
      expect(item.state, 'closed');
      expect(factory.byId('local', 'item-1')?.state, 'closed');
      expect(factory.byId('local', 'item-1')?.version, 5);
      expect(
        factory.conflictOf('local', 'item-1'),
        'It was merged and closed.',
        reason: 'the version moved, so the words say what happened',
      );
      // The Floor draws an item that closed as departed, not as an order.
      final model = buildFloorModel(
        items: [(host: 'local', item: factory.byId('local', 'item-1')!)],
        independentAgents: const [],
        hosts: const [],
        needsYouCount: 0,
        readyPullCount: 0,
      );
      expect(model.allOrders, isEmpty);
      expect(model.departed.keys, contains(('local', 'item-1')));
    });

    test('the item moving to checks is said as that', () async {
      final (fixture, factory) = await ready();
      refuse(
        fixture,
        reason: 'the item moved on',
        currentVersion: 4,
        stale: true,
        now: factoryItem(id: 'item-1', state: 'checking', version: 4),
      );

      await factory.mergeAndComplete('local', 'item-1');

      expect(factory.conflictOf('local', 'item-1'), 'It moved to checks.');
    });

    test('an unchanged version shows the bridge\u2019s reason', () async {
      final (fixture, factory) = await ready();
      refuse(
        fixture,
        reason:
            'a worker is still recorded active and its runtime cannot be '
            'observed',
        currentVersion: 3,
        now: factoryItem(
          id: 'item-1',
          state: 'ready',
          version: 3,
          prs: [factoryPR()],
        ),
      );

      await factory.mergeAndComplete('local', 'item-1');

      expect(
        factory.conflictOf('local', 'item-1'),
        'A worker is still recorded active and its runtime cannot be '
        'observed.',
        reason: 'nothing changed, so "this changed" would be false',
      );
    });

    test(
      'a stale version with nothing to name says the general words',
      () async {
        final (fixture, factory) = await ready();
        refuse(
          fixture,
          reason:
              'the item moved on: it is at version 4, and the command was '
              'made against version 3',
          currentVersion: 4,
          stale: true,
          now: factoryItem(
            id: 'item-1',
            state: 'ready',
            version: 4,
            prs: [factoryPR()],
          ),
        );

        await factory.mergeAndComplete('local', 'item-1');

        expect(
          factory.conflictOf('local', 'item-1'),
          FactoryStore.conflictWords,
          reason: 'version numbers are not words for a person',
        );
      },
    );

    test('a thrown conflict carries the same words', () async {
      final (fixture, factory) = await ready();
      refuse(
        fixture,
        reason: 'the round allowance is spent; grant rounds to retry',
        currentVersion: 3,
        now: factoryItem(
          id: 'item-1',
          state: 'ready',
          version: 3,
          prs: [factoryPR()],
        ),
      );

      await expectLater(
        factory.command(
          'local',
          'item-1',
          answerCommand(),
          rethrowConflict: true,
        ),
        throwsA(
          isA<BridgeFailure>().having(
            (failure) => failure.message,
            'message',
            'The round allowance is spent; grant rounds to retry.',
          ),
        ),
      );
    });

    test('a refusal that is not a conflict still reads the item', () async {
      final (fixture, factory) = await ready();
      fixture.bridges['local']!
        ..reply(
          'POST',
          '/api/factory/items/item-1/commands',
          const FakeReply(
            422,
            headers: {'content-type': 'application/json'},
            body: '{"error":"unsupported","code":"unsupported"}',
          ),
        )
        ..reply(
          'GET',
          '/api/factory/items/item-1',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({
              'item': factoryItem(
                id: 'item-1',
                state: 'closed',
                version: 6,
              ).toJson(),
            }),
          ),
        );

      var notified = 0;
      factory.addListener(() => notified++);

      await expectLater(
        factory.command('local', 'item-1', answerCommand()),
        throwsA(isA<BridgeFailure>()),
      );
      expect(factory.byId('local', 'item-1')?.state, 'closed');
      expect(notified, greaterThan(0), reason: 'the screens are told');
    });

    test('a merge under way is read every few seconds, not every minute', () {
      final batch = FactoryCompletion.fromJson({
        'status': 'open',
        'links': [],
        'records': [],
        'batch': {
          'id': 'batch-1',
          'requestId': 'r',
          'state': 'active',
          'completeAfter': true,
          'steps': [],
        },
      });
      expect(
        isActiveItem(
          factoryItem(state: 'ready', completion: batch, prs: [factoryPR()]),
        ),
        isTrue,
      );
      final completed = FactoryCompletion.fromJson({
        'status': 'complete',
        'links': [],
        'records': [],
        'batch': {
          'id': 'batch-1',
          'requestId': 'r',
          'state': 'complete',
          'completeAfter': true,
          'steps': [],
        },
      });
      expect(
        isActiveItem(
          factoryItem(
            state: 'ready',
            completion: completed,
            prs: [factoryPR()],
          ),
        ),
        isTrue,
        reason: 'a completed merge awaiting closure stays on the fast poll',
      );
      expect(
        isActiveItem(
          factoryItem(
            state: 'closed',
            completion: completed,
            prs: [factoryPR(state: 'merged')],
          ),
        ),
        isFalse,
      );
      expect(isActiveItem(factoryItem(state: 'ready')), isFalse);
    });
  });

  test('dropping a need names the need in the queue payload', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({'item': factoryItem(id: 'item-1').toJson()}),
      ),
    );

    await factory.dropNeed('local', 'item-1', 'item-2');

    final post = fixture
        .requests('local')
        .lastWhere((request) => request.method == 'POST');
    final body = jsonDecode(post.body) as Map<String, dynamic>;
    // `drop_need` reads the need from the queue payload, which is where the
    // bridge's factoryApplyDropNeed takes it (web/bridge/factory_queue.go).
    expect(body['kind'], 'drop_need');
    expect(body['queue'], {'itemId': 'item-2'});
    expect(body['expectedVersion'], 1, reason: 'the version on screen');
  });

  group('observedChecks', () {
    /// A store over one host whose bridge reports [items].
    Future<FactoryStore> storeOf(List<FactoryItem> items) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: items,
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      return factory;
    }

    test('keeps the greatest observation of each check', () async {
      final factory = await storeOf([
        factoryItem(
          rounds: [
            factoryRound(
              number: 1,
              ci: factoryCI(
                checks: [factoryCheck(observedAt: '2026-11-17T09:10:00Z')],
              ),
            ),
            factoryRound(
              number: 2,
              ci: factoryCI(
                checks: [factoryCheck(observedAt: '2026-11-17T09:40:00Z')],
              ),
            ),
          ],
        ),
      ]);

      final observed = factory.observedChecks(projectRoot: '/home/u/alpha');

      expect(observed, hasLength(1));
      expect(observed.single.observedAt, '2026-11-17T09:40:00Z');
      expect(observed.single.revision, 2, reason: 'the round that saw it');
    });

    test('equal observations keep the one first seen', () async {
      // The bridge stamps UTC, so RFC3339 sorts as text. Two observations
      // stamped alike are equal, and the first in bridge order is kept.
      final factory = await storeOf([
        factoryItem(
          id: 'item-1',
          rounds: [
            factoryRound(
              number: 2,
              ci: factoryCI(
                checks: [factoryCheck(observedAt: '2026-11-17T09:10:00Z')],
              ),
            ),
          ],
        ),
        factoryItem(
          id: 'item-2',
          rounds: [
            factoryRound(
              number: 5,
              ci: factoryCI(
                checks: [factoryCheck(observedAt: '2026-11-17T09:10:00Z')],
              ),
            ),
          ],
        ),
      ]);

      final observed = factory.observedChecks(projectRoot: '/home/u/alpha');

      expect(observed, hasLength(1));
      expect(observed.single.revision, 2);
    });

    test('the same name under different apps stays distinct', () async {
      final factory = await storeOf([
        factoryItem(
          rounds: [
            factoryRound(
              ci: factoryCI(
                checks: [
                  factoryCheck(appID: 42),
                  factoryCheck(appID: 7),
                  factoryCheck(kind: 'commit_status', appID: 0),
                ],
              ),
            ),
          ],
        ),
      ]);

      final observed = factory.observedChecks(projectRoot: '/home/u/alpha');

      expect(observed, hasLength(3));
      expect(
        observed
            .map((each) => (each.check.kind, each.check.name, each.check.appID))
            .toSet(),
        {
          ('check_run', 'build', 42),
          ('check_run', 'build', 7),
          ('commit_status', 'build', 0),
        },
      );
    });

    test('reads only the project asked about', () async {
      final factory = await storeOf([
        factoryItem(
          id: 'item-1',
          rounds: [
            factoryRound(
              ci: factoryCI(checks: [factoryCheck(name: 'build')]),
            ),
          ],
        ),
        factoryItem(
          id: 'item-2',
          project: '/home/u/beta',
          rounds: [
            factoryRound(
              ci: factoryCI(checks: [factoryCheck(name: 'other')]),
            ),
          ],
        ),
      ]);

      final observed = factory.observedChecks(projectRoot: '/home/u/alpha');

      expect(observed.map((each) => each.check.name), ['build']);
    });

    test('reads only the repository asked about, or every one', () async {
      final factory = await storeOf([
        factoryItem(
          id: 'item-1',
          repo: 'repo-1',
          rounds: [
            factoryRound(
              ci: factoryCI(checks: [factoryCheck(name: 'build')]),
            ),
          ],
        ),
        factoryItem(
          id: 'item-2',
          repo: 'repo-2',
          rounds: [
            factoryRound(
              ci: factoryCI(checks: [factoryCheck(name: 'other')]),
            ),
          ],
        ),
      ]);

      expect(
        factory
            .observedChecks(projectRoot: '/home/u/alpha', repoID: 'repo-1')
            .map((each) => each.check.name),
        ['build'],
      );
      expect(
        factory
            .observedChecks(projectRoot: '/home/u/alpha', repoID: 'repo-2')
            .map((each) => each.check.name),
        ['other'],
      );
      // A project that names no repository has no repository filter to apply.
      expect(
        factory
            .observedChecks(projectRoot: '/home/u/alpha')
            .map((each) => each.check.name),
        ['build', 'other'],
      );
    });

    test('a round without CI is no evidence, and changes nothing', () async {
      final factory = await storeOf([
        factoryItem(
          rounds: [
            factoryRound(number: 1),
            factoryRound(number: 2, ci: factoryCI(checks: const [])),
          ],
        ),
      ]);
      var notified = 0;
      factory.addListener(() => notified++);
      final before = factory.items();

      final observed = factory.observedChecks(projectRoot: '/home/u/alpha');

      expect(observed, isEmpty);
      expect(notified, 0, reason: 'reading evidence notifies nobody');
      expect(
        identical(factory.items().single, before.single),
        isTrue,
        reason: 'the items it read are not rebuilt',
      );
      expect(factory.byId('local', 'item-1')!.rounds, hasLength(2));
    });
  });

  test('a host that appears after start is read at once', () async {
    // In a browser the hosts are discovered after the store has started, so
    // its first read finds none. Plan 22's item on alec-strix stayed out of
    // the Studio until the next idle poll, a minute later.
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final client = fixture.registry.hosts.single.client;
    var discovered = false;
    final registry = HostRegistry(
      discovery: () async => [
        if (discovered)
          HostSpec(name: 'local', kind: HostKind.local, client: client),
      ],
      fleetFor: (_) => fixture.registry.hosts.single.fleet,
    );
    addTearDown(registry.dispose);
    final factory = FactoryStore(
      registry,
      idlePoll: const Duration(hours: 1),
      now: fixture.clock.now,
    );
    addTearDown(factory.dispose);

    factory.start();
    await settle();
    expect(factory.items(), isEmpty, reason: 'no host is known yet');

    discovered = true;
    await registry.discover();
    await settle();

    expect([for (final item in factory.items()) item.id], ['item-1']);
    expect(factory.loaded('local'), isTrue);
  });

  /// How many times the fixture's item list has been read for [host].
  int itemReads(ModelFixture fixture, String host) => fixture
      .requests(host)
      .where((request) => request.uri.startsWith('/api/factory/items?'))
      .length;

  /// How many times one item's detail route has been read for [host].
  int detailReads(ModelFixture fixture, String host, String id) => fixture
      .requests(host)
      .where((request) => request.uri == '/api/factory/items/$id')
      .length;

  /// How many times an item's own status route has been read for [host], and
  /// for one item when [id] names it.
  int itemStatusReads(ModelFixture fixture, String host, [String? id]) =>
      fixture
          .requests(host)
          .where(
            (request) =>
                request.uri.startsWith('/api/factory/items/') &&
                request.uri.endsWith('/status') &&
                (id == null || request.uri == '/api/factory/items/$id/status'),
          )
          .length;

  /// Serves one item's detail route, as the drill-in reads it.
  void serveDetail(
    ModelFixture fixture,
    String host,
    FactoryItem item, {
    Duration delay = Duration.zero,
  }) => fixture.bridges[host]!.reply(
    'GET',
    '/api/factory/items/${item.id}',
    FakeReply(
      200,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode({'item': item.toJson()}),
      delay: delay,
    ),
  );

  /// How many times one item's progress route has been read for [host].
  int progressReadsFor(ModelFixture fixture, String host, String id) => fixture
      .requests(host)
      .where((request) => request.uri == '/api/factory/items/$id/progress')
      .length;

  test('burst is bounded', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(
            id: 'item-1',
            state: 'implementing',
            workers: [
              factoryWorker(agentId: 'a-1', role: 'implementer'),
              factoryWorker(agentId: 'reviewer-1', role: 'reviewer'),
            ],
          ),
          factoryItem(
            id: 'unrelated',
            state: 'implementing',
            workers: [factoryWorker(agentId: 'other', role: 'implementer')],
          ),
        ],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/home/u/beta')],
        factoryItems: [
          factoryItem(
            id: 'item-2',
            state: 'repairing',
            project: '/home/u/beta',
            workers: [factoryWorker(agentId: 'a-1', role: 'implementer')],
          ),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh();
    // Refresh starts its progress pass without awaiting it; let those reads
    // land before the baselines are taken.
    await settle();

    for (final entry in {'local': 'item-1', 'studio': 'item-2'}.entries) {
      fixture.serve(entry.key, '/api/factory/items/${entry.value}/progress', {
        'itemId': entry.value,
        'known': true,
        'tasksDone': [1],
      });
    }

    final localItems = itemReads(fixture, 'local');
    final studioItems = itemReads(fixture, 'studio');
    final localProgress = progressReadsFor(fixture, 'local', 'item-1');
    final studioProgress = progressReadsFor(fixture, 'studio', 'item-2');
    final unrelatedProgress = progressReadsFor(fixture, 'local', 'unrelated');

    // One worker, equal agent ids on two hosts, and frames from a reviewer
    // and an unrelated item: a burst is a hint, never a list read.
    for (var i = 0; i < 100; i++) {
      final kind = switch (i % 3) {
        0 => 'activity',
        1 => 'telemetry',
        _ => 'todos',
      };
      for (final host in ['local', 'studio']) {
        fixture.delta(host, {
          'kind': kind,
          'sessionId': 'a-1',
          'activity': 'working',
          'todosDone': 1,
          'todosTotal': 2,
        });
      }
    }
    fixture.delta('local', {
      'kind': 'activity',
      'sessionId': 'reviewer-1',
      'activity': 'reviewing',
    });
    fixture.delta('local', {
      'kind': 'telemetry',
      'sessionId': 'not-a-worker',
      'todosDone': 2,
      'todosTotal': 2,
    });
    fixture.delta('local', {
      'kind': 'a_kind_this_build_ignores',
      'sessionId': 'a-1',
    });
    fixture.delta('local', {'kind': 'telemetry'});
    fixture.frames['local']!.write('data: not json\n\n');

    await eventually(
      () =>
          progressReadsFor(fixture, 'local', 'item-1') > localProgress &&
          progressReadsFor(fixture, 'studio', 'item-2') > studioProgress,
    );
    await settle();

    expect(itemReads(fixture, 'local'), localItems);
    expect(itemReads(fixture, 'studio'), studioItems);
    // One coalesced check per host, not one per hint. The fake clock does not
    // move, so the one-per-second key limit holds the rest for the stale tick.
    expect(progressReadsFor(fixture, 'local', 'item-1'), localProgress + 1);
    expect(progressReadsFor(fixture, 'studio', 'item-2'), studioProgress + 1);
    expect(progressReadsFor(fixture, 'local', 'unrelated'), unrelatedProgress);
  });

  /// A store over one host whose item-list replies wait on [gate]. Both the
  /// read that is in flight and the next one count, so a restart can be held
  /// back until the test has stopped or restarted the store.
  Future<(ModelFixture, HeldItemsTransport, Completer<void>, FactoryStore)>
  heldFixture() async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final gate = Completer<void>();
    final held = HeldItemsTransport(
      unixTransport(fixture.bridges['local']!.socketPath!),
      gate.future,
    );
    final registry = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'local',
          kind: HostKind.local,
          client: BridgeClient(held),
        ),
      ],
      fleetFor: (_) => fixture.registry.hosts.single.fleet,
    );
    addTearDown(registry.dispose);
    await registry.discover();
    final factory = FactoryStore(
      registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);
    return (fixture, held, gate, factory);
  }

  test('stop during refresh stays stopped', () async {
    final (fixture, held, gate, factory) = await heldFixture();

    factory.start();
    fixture.clock.advance(Duration.zero);
    await eventually(() => held.itemRequests == 1);

    factory.stop();
    gate.complete();
    await settle();

    expect(
      factory.loaded('local'),
      isTrue,
      reason: 'the read in flight is kept',
    );
    fixture.clock.advance(factory.activePoll + factory.idlePoll);
    await settle();
    expect(held.itemRequests, 1, reason: 'a stopped store arms no next read');
  });

  test('restart during blocked refresh owns one timer', () async {
    final (fixture, held, gate, factory) = await heldFixture();

    factory.start();
    fixture.clock.advance(Duration.zero);
    await eventually(() => held.itemRequests == 1);

    factory.stop();
    factory.start();
    gate.complete();
    await eventually(() => held.itemRequests == 2);
    await settle();

    // The restart's fresh pass is the only read between the old answer and
    // the next tick: a second poller would make this three.
    fixture.clock.advance(factory.activePoll);
    await eventually(() => held.itemRequests == 3);
    await settle();

    // One timer keeps the cadence past an active and an idle deadline; an old
    // wake-up from the stopped run would add a read here.
    fixture.clock.advance(factory.idlePoll);
    await eventually(() => held.itemRequests == 4);
    await settle();
    expect(held.itemRequests, 4, reason: 'one continuing cadence');
  });

  test('stopped host addition does not poll', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final client = fixture.registry.hosts.single.client;
    var discovered = false;
    final registry = HostRegistry(
      discovery: () async => [
        if (discovered)
          HostSpec(name: 'local', kind: HostKind.local, client: client),
      ],
      fleetFor: (_) => fixture.registry.hosts.single.fleet,
    );
    addTearDown(registry.dispose);
    final factory = FactoryStore(
      registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await settle();
    factory.stop();

    discovered = true;
    await registry.discover();
    await settle();
    expect(itemReads(fixture, 'local'), 0, reason: 'stop is not a host change');
    expect(factory.loaded('local'), isFalse);

    // An explicit read while stopped still updates the data, but it must not
    // arm the poller the stop turned off.
    await factory.refresh();
    expect(itemReads(fixture, 'local'), 1);
    expect(factory.loaded('local'), isTrue);
    fixture.clock.advance(factory.activePoll + factory.idlePoll);
    await settle();
    expect(itemReads(fixture, 'local'), 1, reason: 'no timer was armed');
  });

  test('late active discovery gets the next active tick', () async {
    // Discovery re-reads the host at once, but the tick that was armed for the
    // idle deadline still has to be replaced: otherwise the item first moves
    // a minute later. Advance the fixture clock to the exact millisecond.
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ]);
    final client = fixture.registry.hosts.single.client;
    var discovered = false;
    final registry = HostRegistry(
      discovery: () async => [
        if (discovered)
          HostSpec(name: 'local', kind: HostKind.local, client: client),
      ],
      fleetFor: (_) => fixture.registry.hosts.single.fleet,
    );
    addTearDown(registry.dispose);
    final factory = FactoryStore(
      registry,
      idlePoll: const Duration(hours: 1),
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await settle();
    expect(factory.items(), isEmpty, reason: 'no host is known yet');
    expect(itemReads(fixture, 'local'), 0);

    discovered = true;
    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1').toJson()],
    });
    await registry.discover();
    await settle();
    expect(factory.hasActiveItems, isTrue);
    expect(itemReads(fixture, 'local'), 1, reason: 'the host is read at once');

    fixture.serve('local', '/api/factory/items', {
      'items': [
        factoryItem(id: 'item-1', state: 'reviewing', version: 2).toJson(),
      ],
    });

    fixture.clock.advance(const Duration(milliseconds: 4999));
    await settle();
    expect(
      itemReads(fixture, 'local'),
      1,
      reason: 'five seconds have not passed',
    );

    fixture.clock.advance(const Duration(milliseconds: 1));
    await settle();
    expect(itemReads(fixture, 'local'), 2, reason: 'the active tick landed');
    expect(factory.byId('local', 'item-1')?.version, 2);
  });

  test('last active item closes', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await settle();
    expect(itemReads(fixture, 'local'), 1);
    expect(factory.hasActiveItems, isTrue);

    // The item closes on the next active tick: one final active read, then the
    // closed-only store settles onto the minute cadence.
    fixture.serve('local', '/api/factory/items', {
      'items': [
        factoryItem(id: 'item-1', state: 'closed', version: 2).toJson(),
      ],
    });
    fixture.clock.advance(const Duration(seconds: 5));
    await settle();
    expect(itemReads(fixture, 'local'), 2);
    expect(factory.hasActiveItems, isFalse);

    fixture.clock.advance(const Duration(milliseconds: 59999));
    await settle();
    expect(itemReads(fixture, 'local'), 2, reason: 'idle lasts sixty seconds');
    fixture.clock.advance(const Duration(milliseconds: 1));
    await settle();
    expect(itemReads(fixture, 'local'), 3);
  });

  test('command wakes idle store', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1', state: 'ready')],
      ),
    ]);
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await settle();
    expect(
      factory.hasActiveItems,
      isFalse,
      reason: 'a plain ready item is idle',
    );
    expect(itemReads(fixture, 'local'), 1);

    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(
            id: 'item-1',
            state: 'implementing',
            version: 2,
          ).toJson(),
        }),
      ),
    );

    await factory.command('local', 'item-1', answerCommand());
    await settle();
    expect(factory.hasActiveItems, isTrue);
    fixture.serve('local', '/api/factory/items', {
      'items': [
        factoryItem(id: 'item-1', state: 'implementing', version: 2).toJson(),
      ],
    });

    // The active result replaced the pending minute with a five-second tick.
    fixture.clock.advance(const Duration(milliseconds: 4999));
    await settle();
    expect(itemReads(fixture, 'local'), 1);
    fixture.clock.advance(const Duration(milliseconds: 1));
    await settle();
    expect(itemReads(fixture, 'local'), 2);
    expect(factory.byId('local', 'item-1')?.version, 2);
  });

  test('a successful read records when it happened', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    expect(factory.lastReadAt('local'), isNull);

    await factory.refresh('local');
    expect(factory.lastReadAt('local'), fixture.clock.now());

    // The store's clock, not the wall clock: the time it records is the one
    // the fixture moved.
    fixture.clock.advance(const Duration(minutes: 2));
    await factory.refresh('local');
    expect(
      factory.lastReadAt('local'),
      DateTime.utc(2026, 11, 17, 4, 2),
      reason: 'the injected clock is what a read time comes from',
    );
    expect(factory.lastReadAt('local'), fixture.clock.now());
  });

  test('a failed read keeps the time of the last one that worked', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    final read = factory.lastReadAt('local');
    expect(read, isNotNull);
    expect(factory.byId('local', 'item-1'), isNotNull);

    fixture.clock.advance(const Duration(minutes: 2));
    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/items',
      const FakeReply(
        500,
        headers: {'content-type': 'application/json'},
        body: '{"error":"offline"}',
      ),
    );
    await factory.refresh('local');

    // The age stays the last read that worked: that is what makes "2m old"
    // true, and a failed read is not a read of an emptier list.
    expect(factory.lastReadAt('local'), read);
    expect(factory.failure('local'), 'offline');
    expect(factory.byId('local', 'item-1'), isNotNull);
  });

  group('an item list that cannot be reached', () {
    Future<(ModelFixture, DroppedItemsTransport, FactoryStore)>
    dropped() async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final drop = DroppedItemsTransport(
        unixTransport(fixture.bridges['local']!.socketPath!),
      );
      final registry = HostRegistry(
        discovery: () async => [
          HostSpec(
            name: 'local',
            kind: HostKind.local,
            client: BridgeClient(drop),
          ),
        ],
        fleetFor: (_) => fixture.registry.hosts.single.fleet,
      );
      addTearDown(registry.dispose);
      await registry.discover();
      final factory = FactoryStore(registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      return (fixture, drop, factory);
    }

    test(
      'a first read that fails says so in plain words and loads nothing',
      () async {
        final (_, drop, factory) = await dropped();
        drop.dropping = true;
        await factory.refresh('local');

        // Nothing was read, so the floor is not known to be empty: the host
        // reads as failed and not loaded, which is what lets the screen draw
        // one error rather than an empty floor.
        expect(factory.loaded('local'), isFalse);
        expect(factory.items(host: 'local'), isEmpty);
        expect(
          factory.failure('local'),
          'The Studio could not reach the daemon to load the factory.',
          reason: 'the browser\'s own "Failed to fetch" is not for a reader',
        );
        expect(factory.failure('local'), isNot(contains('TypeError')));
      },
    );

    test('a refresh that fails keeps what was read and says why', () async {
      final (fixture, drop, factory) = await dropped();
      await factory.refresh('local');
      expect(factory.loaded('local'), isTrue);
      expect(factory.failure('local'), isNull);

      drop.dropping = true;
      fixture.clock.advance(const Duration(minutes: 3));
      await factory.refresh('local');

      expect(factory.byId('local', 'item-1'), isNotNull);
      expect(factory.loaded('local'), isTrue);
      expect(factory.failure('local'), contains('could not reach'));

      drop.dropping = false;
      await factory.refresh('local');
      expect(factory.failure('local'), isNull, reason: 'a good read clears it');
    });
  });

  test('a host that has not answered has no read time', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
      const FixtureHost(name: 'studio', kind: HostKind.server),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    expect(factory.lastReadAt('local'), isNotNull);
    expect(factory.lastReadAt('studio'), isNull);
    expect(factory.loaded('studio'), isFalse);
  });

  test("a forgotten host's items go", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/home/u/beta')],
        factoryItems: [factoryItem(id: 'item-2', project: '/home/u/beta')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh();
    expect([for (final item in factory.items()) item.id], ['item-1', 'item-2']);

    fixture.registry.forget('local');
    await settle();

    expect([for (final item in factory.items()) item.id], ['item-2']);
    expect(factory.items(host: 'local'), isEmpty);
    expect(factory.byId('local', 'item-1'), isNull);
    expect(
      factory.loaded('local'),
      isFalse,
      reason: 'a host that is gone is not one this store has read',
    );
  });

  test("a forgotten host's statuses go", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryStatuses: {
          'item-1': FactoryItemStatus(
            itemID: 'item-1',
            cause: 'report_rejected',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
          ),
        },
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/home/u/beta')],
        factoryItems: [factoryItem(id: 'item-2', project: '/home/u/beta')],
        factoryStatuses: {
          'item-2': FactoryItemStatus(
            itemID: 'item-2',
            cause: 'checks_blocked',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:46:00Z',
            waitingSince: '2026-11-17T09:46:00Z',
          ),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh();
    expect(factory.statusOf('local', 'item-1')?.cause, 'report_rejected');
    expect(factory.statusOf('studio', 'item-2')?.cause, 'checks_blocked');

    fixture.registry.forget('local');
    await settle();

    // A status describes one item of one host, so what the host that is gone
    // had derived describes nothing now. It must not outlive the host either:
    // a host added again under the same name would open on the previous host's
    // cause and unpushed work until its own statuses read landed.
    expect(factory.statusOf('local', 'item-1'), isNull);
    expect(factory.statusOf('studio', 'item-2')?.cause, 'checks_blocked');
  });

  test('statusOf returns the status the bridge served', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryStatuses: {
          'item-1': FactoryItemStatus(
            itemID: 'item-1',
            cause: 'report_rejected',
            next: 'publish',
            retryNeedsRounds: false,
            worker: FactoryWorkerStatus(
              agentID: 'c09b',
              role: 'implementer',
              state: 'parked',
            ),
            checkoutHead: '9f2c1ab',
            unpushed: 2,
            unpushedKnown: true,
            mergeable: 'conflicting',
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
          ),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    final status = factory.statusOf('local', 'item-1');
    expect(status?.cause, 'report_rejected');
    expect(status?.next, 'publish');
    expect(status?.worker?.state, 'parked');
    expect(status?.checkoutHead, '9f2c1ab');
    expect(status?.unpushed, 2);
    expect(status?.unpushedKnown, isTrue);
    expect(status?.mergeable, 'conflicting');
    // An item the bridge said nothing about has no status, which is not the
    // same as a status that says nothing stopped.
    expect(factory.statusOf('local', 'item-2'), isNull);
  });

  test(
    "a changed item's read takes its own status, not every status",
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(id: 'item-1'),
            factoryItem(id: 'item-2'),
          ],
          factoryStatuses: {
            'item-1': derivedStatus('item-1', 'report_rejected'),
            'item-2': derivedStatus('item-2', 'checks_blocked'),
          },
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      factory.open('local', 'item-1');
      await eventually(() => factory.isFull('local', 'item-1'));
      await settle();
      final statuses = statusReads(fixture, 'local');
      final oneStatus = itemStatusReads(fixture, 'local', 'item-1');
      final details = detailReads(fixture, 'local', 'item-1');

      // The item moves on. Its own status route answers the new line; the whole
      // statuses route is left holding what it held, so a store that reads it
      // instead cannot pass by accident.
      serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));
      fixture.serve(
        'local',
        '/api/factory/items/item-1/status',
        derivedStatus('item-1', 'approval_needed').toJson(),
      );
      fixture.delta('local', {
        'kind': 'factory_item',
        'itemId': 'item-1',
        'version': 2,
      });
      await eventually(
        () => factory.statusOf('local', 'item-1')?.cause == 'approval_needed',
      );
      await settle();

      expect(detailReads(fixture, 'local', 'item-1'), details + 1);
      expect(itemStatusReads(fixture, 'local', 'item-1'), oneStatus + 1);
      expect(
        statusReads(fixture, 'local'),
        statuses,
        reason: 'one item changed, so the bridge derives that item alone',
      );
      expect(
        factory.statusOf('local', 'item-2')?.cause,
        'checks_blocked',
        reason: 'an item nobody changed keeps the status it had',
      );
    },
  );

  test("a changed item's status moves its row alone", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': waitingStatus('item-1', 'worker'),
          'item-2': waitingStatus('item-2', 'worker'),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    await settle();

    // The Floor's own read of who has each next move: the statuses the store
    // holds, grouped exactly as the shell groups them (floor-attention D3).
    List<String> rowsIn(String group) {
      final items = [
        for (final item in factory.items()) (host: 'local', item: item),
      ];
      final statuses = {
        for (final entry in items)
          (entry.host, entry.item.id): ?factory.statusOf(
            entry.host,
            entry.item.id,
          ),
      };
      final groups = floorListGroups(
        buildFloorModel(
          items: items,
          independentAgents: const [],
          hosts: const <HostCapacity>[],
          needsYouCount: 0,
          readyPullCount: 0,
        ).allOrders,
        statuses,
        FloorGrouping.waitingOn,
        fixture.clock.now(),
      );
      for (final held in groups) {
        if (held.key != group) continue;
        return [for (final row in held.rows) row.order.item.id];
      }
      return const [];
    }

    expect(rowsIn(floorWorkingGroupKey), ['item-1', 'item-2']);
    expect(rowsIn(floorYouGroupKey), isEmpty);

    // The item stops for the person: its dot goes yellow at once, and its row
    // has to move with it rather than at the next whole statuses read.
    serveDetail(
      fixture,
      'local',
      factoryItem(id: 'item-1', version: 2, state: 'needs_input'),
    );
    fixture.serve(
      'local',
      '/api/factory/items/item-1/status',
      waitingStatus('item-1', 'person').toJson(),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(
      () => factory.statusOf('local', 'item-1')?.waitingOn == 'person',
    );
    await settle();

    expect(rowsIn(floorYouGroupKey), ['item-1']);
    expect(rowsIn(floorWorkingGroupKey), ['item-2']);
  });

  test("an older bridge's missing route falls back to the full read", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': derivedStatus('item-1', 'report_rejected'),
          'item-2': derivedStatus('item-2', 'checks_blocked'),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    factory.open('local', 'item-1');
    factory.open('local', 'item-2');
    await eventually(
      () =>
          factory.isFull('local', 'item-1') &&
          factory.isFull('local', 'item-2'),
    );
    await settle();
    // A bridge that predates the one-item route: the route answers 404 in
    // words that are not the unknown-item one.
    fixture.fail('local', '/api/factory/items/item-1/status', status: 404);
    fixture.fail('local', '/api/factory/items/item-2/status', status: 404);
    final statuses = statusReads(fixture, 'local');
    final oneStatus = itemStatusReads(fixture, 'local');

    fixture.serve(
      'local',
      '/api/factory/statuses',
      statusesBody('item-1', 'approval_needed').toJson(),
    );
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(
      () => factory.statusOf('local', 'item-1')?.cause == 'approval_needed',
    );
    await settle();

    expect(itemStatusReads(fixture, 'local'), oneStatus + 1);
    expect(
      statusReads(fixture, 'local'),
      statuses + 1,
      reason: 'a bridge without the route is answered by the whole read',
    );

    // The route is remembered as missing: a later change on that host reads
    // the whole set instead of asking the route again.
    serveDetail(fixture, 'local', factoryItem(id: 'item-2', version: 2));
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-2',
      'version': 2,
    });
    await eventually(() => factory.byId('local', 'item-2')?.version == 2);
    await settle();

    expect(
      itemStatusReads(fixture, 'local'),
      oneStatus + 1,
      reason: 'a host whose route is missing is not asked again',
    );
    expect(statusReads(fixture, 'local'), statuses + 2);
  });

  test('the poll still reads every status', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryStatuses: {'item-1': derivedStatus('item-1', 'report_rejected')},
      ),
    ]);
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);
    factory.start();
    fixture.clock.advance(Duration.zero);
    await eventually(() => statusReads(fixture, 'local') == 1);
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    await settle();
    final statuses = statusReads(fixture, 'local');

    // A change is answered by the item's own status…
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));
    fixture.serve(
      'local',
      '/api/factory/items/item-1/status',
      derivedStatus('item-1', 'approval_needed').toJson(),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(
      () => factory.statusOf('local', 'item-1')?.cause == 'approval_needed',
    );
    await settle();
    expect(statusReads(fixture, 'local'), statuses);

    // …and the poll still reads every status, which is what catches what no
    // frame announced: a fleet ask, a provider pause, a lane freeing.
    fixture.clock.advance(factory.activePoll);
    await eventually(() => statusReads(fixture, 'local') == statuses + 1);
    factory.stop();
  });

  test('a statuses read from before the change does not undo it', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': derivedStatus('item-1', 'report_rejected'),
          'item-2': derivedStatus('item-2', 'checks_blocked'),
        },
      ),
    ]);
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);
    factory.start();
    fixture.clock.advance(Duration.zero);
    await eventually(() => statusReads(fixture, 'local') == 1);
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    await settle();

    // The next poll's whole statuses read is in flight, derived from the
    // journal as it stood before the change: it still carries the old line.
    fixture.serve(
      'local',
      '/api/factory/statuses',
      FactoryStatuses(
        statuses: {
          'item-1': derivedStatus('item-1', 'report_rejected'),
          'item-2': derivedStatus('item-2', 'checks_blocked'),
        },
      ).toJson(),
      delay: const Duration(milliseconds: 300),
    );
    final whole = statusReads(fixture, 'local');
    fixture.clock.advance(factory.activePoll);
    await settle();
    expect(statusReads(fixture, 'local'), whole + 1);

    // The item moves while that read is still deriving, and its own route
    // answers the new line at once.
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));
    fixture.serve(
      'local',
      '/api/factory/items/item-1/status',
      derivedStatus('item-1', 'approval_needed').toJson(),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(
      () => factory.statusOf('local', 'item-1')?.cause == 'approval_needed',
    );

    // The whole read lands after it. It began before the change, so it must
    // not put the line it derived back.
    await Future<void>.delayed(const Duration(milliseconds: 400));
    await settle();
    expect(
      factory.statusOf('local', 'item-1')?.cause,
      'approval_needed',
      reason: 'a read that began before the change cannot undo it',
    );
    expect(
      factory.statusOf('local', 'item-2')?.cause,
      'checks_blocked',
      reason: 'the whole read still brings every item nobody changed',
    );
    factory.stop();
  });

  test('a burst of changes keeps the newest status', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryStatuses: {'item-1': derivedStatus('item-1', 'report_rejected')},
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    await settle();
    final one = itemStatusReads(fixture, 'local', 'item-1');

    // The first change's status read is slow and answers its own line…
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));
    fixture.serve(
      'local',
      '/api/factory/items/item-1/status',
      derivedStatus('item-1', 'checks_blocked').toJson(),
      delay: const Duration(milliseconds: 200),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(
      () => itemStatusReads(fixture, 'local', 'item-1') == one + 1,
    );

    // …and the next change moves the item on while it is still in flight.
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 3));
    fixture.serve(
      'local',
      '/api/factory/items/item-1/status',
      derivedStatus('item-1', 'approval_needed').toJson(),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 3,
    });
    await eventually(() => factory.byId('local', 'item-1')?.version == 3);
    await eventually(
      () => factory.statusOf('local', 'item-1')?.cause == 'approval_needed',
    );

    // The older change's answer lands last; it describes a version the item
    // has moved past, so it cannot be the newest word.
    await Future<void>.delayed(const Duration(milliseconds: 300));
    await settle();
    expect(
      factory.statusOf('local', 'item-1')?.cause,
      'approval_needed',
      reason: 'two changes to one item are read in the order they arrived',
    );
  });

  test('an item with no status line loses its entry', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': derivedStatus('item-1', 'report_rejected'),
          'item-2': derivedStatus('item-2', 'checks_blocked'),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    await settle();
    expect(factory.statusOf('local', 'item-1')?.cause, 'report_rejected');

    // The item is a draft that never ran, so the bridge has no line for it:
    // the route answers with its own unknown-item word, not the older-bridge
    // 404, and the item's entry goes the way the whole read leaves it.
    fixture.fail(
      'local',
      '/api/factory/items/item-1/status',
      status: 404,
      body: '{"error":"unknown factory item"}',
    );
    serveDetail(
      fixture,
      'local',
      factoryItem(id: 'item-1', version: 2, state: 'discarded'),
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    await eventually(() => factory.statusOf('local', 'item-1') == null);
    await settle();

    expect(factory.statusOf('local', 'item-1'), isNull);
    expect(
      factory.statusOf('local', 'item-2')?.cause,
      'checks_blocked',
      reason: 'one item losing its line says nothing about another',
    );
  });

  test('the items go up before their statuses are derived', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    // The statuses answer is held back: deriving one costs the bridge a git
    // read per item, and the list the screens draw must not queue behind it.
    fixture.serve(
      'local',
      '/api/factory/statuses',
      FactoryStatuses(
        statuses: {
          'item-1': FactoryItemStatus(
            itemID: 'item-1',
            cause: 'report_rejected',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
          ),
        },
      ).toJson(),
      delay: const Duration(milliseconds: 150),
    );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    // What each notification could see when it fired.
    final seen = <String>[];
    factory.addListener(() {
      if (factory.byId('local', 'item-1') == null) return;
      seen.add(factory.statusOf('local', 'item-1') == null ? 'items' : 'both');
    });

    await factory.refresh('local');

    expect(
      seen,
      contains('items'),
      reason: 'an item went up while its status was still being derived',
    );
    expect(factory.statusOf('local', 'item-1')?.cause, 'report_rejected');
  });

  test('a failed statuses read keeps the items readable', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/statuses',
      const FakeReply(500, body: '{"error":"derivation failed"}'),
    );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    // The items answered, so the host is readable and not failed: the statuses
    // are what the bridge could not derive, and they are simply absent.
    expect(factory.byId('local', 'item-1')?.id, 'item-1');
    expect(factory.failure('local'), isNull);
    expect(factory.statusOf('local', 'item-1'), isNull);
  });

  group('item timelines', () {
    test('a failed read keeps the last timeline as stale', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      const path = '/api/factory/items/item-1/timeline';
      final since = DateTime.utc(2026, 11, 17, 9);
      fixture.serve(
        'local',
        path,
        fixtureTimeline(
          'item-1',
          '2026-11-17T09:00:00Z',
          '2026-11-17T10:00:00Z',
          [
            timelineSpan(
              'working',
              '2026-11-17T09:15:00Z',
              '2026-11-17T09:45:00Z',
            ),
          ],
          totals: const {'working': 1800},
        ).toJson(),
      );
      var notified = 0;
      factory.addListener(() => notified++);

      await factory.readTimelines('local', ['item-1'], since);
      final first = factory.timelineOf('local', 'item-1');
      expect(first?.totals, {'working': 1800});
      expect(notified, 1, reason: 'the batch notifies once');

      fixture.fail('local', path);
      await factory.readTimelines('local', ['item-1'], since);

      expect(
        identical(factory.timelineOf('local', 'item-1'), first),
        isTrue,
        reason: 'the failed read did not replace the last good answer',
      );
      expect(factory.timelineIsStale('local', 'item-1'), isTrue);
      expect(factory.timelineFailure('local', 'item-1'), 'not available');
      expect(
        fixture.requests('local').last.uri,
        '$path?since=2026-11-17T10%3A00%3A00.000Z',
        reason: 'with no open span, only time after the last until is asked',
      );
      expect(notified, 2, reason: 'the failed batch also notifies only once');
    });

    test('reads run four at a time', () async {
      final fixture = await ModelFixture.start([
        const FixtureHost(name: 'local'),
      ]);
      final transport = GatedTimelinesTransport(
        unixTransport(fixture.bridges['local']!.socketPath!),
      );
      final registry = HostRegistry(
        discovery: () async => [
          HostSpec(
            name: 'local',
            kind: HostKind.local,
            client: BridgeClient(transport),
          ),
        ],
        fleetFor: (_) => fixture.registry.hosts.single.fleet,
      );
      addTearDown(registry.dispose);
      await registry.discover();
      final factory = FactoryStore(registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      var notified = 0;
      factory.addListener(() => notified++);
      final ids = [for (var n = 0; n < 10; n++) 'item-$n'];

      final reading = factory.readTimelines(
        'local',
        ids,
        DateTime.utc(2026, 11, 17, 9),
      );
      await eventually(() => transport.requests.length == 4);
      expect(transport.active, 4);
      expect(transport.maximumActive, 4);

      transport.answerAll();
      await eventually(() => transport.requests.length == 8);
      expect(transport.maximumActive, 4);
      transport.answerAll();
      await eventually(() => transport.requests.length == 10);
      expect(transport.maximumActive, 4);
      transport.answerAll();
      await reading;

      expect(transport.maximumActive, 4);
      expect(transport.active, 0);
      expect(
        ids.every((id) => factory.timelineOf('local', id) != null),
        isTrue,
      );
      expect(notified, 1, reason: 'ten answers still make one batch');
    });

    test(
      'a refresh asks only from the earliest open span, and keeps closed ones',
      () async {
        final fixture = await ModelFixture.start([
          FixtureHost(
            name: 'local',
            factoryItems: [
              factoryItem(id: 'item-1'),
              factoryItem(id: 'item-2'),
            ],
          ),
        ]);
        final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
        addTearDown(factory.dispose);
        const path = '/api/factory/items/item-1/timeline';
        final since = DateTime.utc(2026, 11, 17, 8);
        fixture.serve(
          'local',
          path,
          fixtureTimeline(
            'item-1',
            '2026-11-17T08:00:00Z',
            '2026-11-17T10:00:00Z',
            [
              timelineSpan(
                'working',
                '2026-11-17T08:00:00Z',
                '2026-11-17T08:30:00Z',
              ),
              timelineSpan('checks', '2026-11-17T09:00:00Z', timelineOpenEnd),
              timelineSpan('person', '2026-11-17T09:30:00Z', timelineOpenEnd),
            ],
            totals: const {'working': 1800, 'checks': 3600, 'person': 1800},
          ).toJson(),
        );
        await factory.readTimelines('local', ['item-1'], since);
        final first = factory.timelineOf('local', 'item-1')!;

        fixture.serve(
          'local',
          path,
          fixtureTimeline(
            'item-1',
            '2026-11-17T09:00:00Z',
            '2026-11-17T11:00:00Z',
            [
              timelineSpan(
                'checks',
                '2026-11-17T09:00:00Z',
                '2026-11-17T10:00:00Z',
              ),
              timelineSpan('person', '2026-11-17T09:30:00Z', timelineOpenEnd),
              timelineSpan(
                'lost',
                '2026-11-17T10:30:00Z',
                '2026-11-17T10:45:00Z',
              ),
            ],
          ).toJson(),
        );

        // The store's ordinary refresh, rather than another explicit batch,
        // is what refreshes the selection the Timeline screen installed.
        await factory.refresh('local');
        await eventually(
          () =>
              factory.timelineOf('local', 'item-1')?.until ==
              '2026-11-17T11:00:00Z',
        );

        final requests = fixture
            .requests('local')
            .where((request) => request.uri.startsWith(path))
            .toList();
        expect(requests, hasLength(2));
        expect(requests.last.uri, '$path?since=2026-11-17T09%3A00%3A00.000Z');
        final merged = factory.timelineOf('local', 'item-1')!;
        expect(merged.since, '2026-11-17T08:00:00Z');
        expect(merged.spans, hasLength(4));
        expect(
          identical(merged.spans.first, first.spans.first),
          isTrue,
          reason: 'the already-closed working span was kept, not re-read',
        );
        expect(merged.spans[1].kind, 'checks');
        expect(merged.spans[1].end, '2026-11-17T10:00:00Z');
        expect(merged.spans[2].kind, 'person');
        expect(merged.spans[2].end, timelineOpenEnd);
        expect(merged.totals, {
          'working': 1800,
          'checks': 3600,
          'person': 5400,
          'lost': 900,
        });
        expect(
          fixture
              .requests('local')
              .where(
                (request) => request.uri.startsWith(
                  '/api/factory/items/item-2/timeline',
                ),
              ),
          isEmpty,
          reason: 'an ordinary refresh never reads every item',
        );

        factory.hideTimelines('local');
        await factory.refresh('local');
        await settle();
        expect(
          fixture
              .requests('local')
              .where((request) => request.uri.startsWith(path)),
          hasLength(2),
          reason: 'a hidden Timeline selection no longer rides the poll',
        );
      },
    );

    test('hiding every timeline stops every host\'s selection', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
        FixtureHost(
          name: 'remote',
          factoryItems: [factoryItem(id: 'item-2')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      const localPath = '/api/factory/items/item-1/timeline';
      const remotePath = '/api/factory/items/item-2/timeline';
      for (final (host, path, id) in [
        ('local', localPath, 'item-1'),
        ('remote', remotePath, 'item-2'),
      ]) {
        fixture.serve(
          host,
          path,
          fixtureTimeline(
            id,
            '2026-11-17T00:00:00Z',
            '2026-11-17T02:00:00Z',
            const [],
          ).toJson(),
        );
      }

      final since = DateTime.utc(2026, 11, 17);
      await factory.readTimelines('local', ['item-1'], since);
      await factory.readTimelines('remote', ['item-2'], since);
      expect(factory.timelineOf('local', 'item-1'), isNotNull);
      expect(factory.timelineOf('remote', 'item-2'), isNotNull);

      factory.hideAllTimelines();
      await factory.refresh('local');
      await factory.refresh('remote');
      await settle();

      expect(
        factory.timelineOf('remote', 'item-2')?.until,
        '2026-11-17T02:00:00Z',
        reason: 'the cached timeline stays after its selection is dropped',
      );
      expect(
        fixture
            .requests('local')
            .where((request) => request.uri.startsWith(localPath)),
        hasLength(1),
        reason: 'the narrowed view stops polling the old range\'s rows',
      );
      expect(
        fixture
            .requests('remote')
            .where((request) => request.uri.startsWith(remotePath)),
        hasLength(1),
        reason: 'one call drops every host\'s selection, not just the read one',
      );
    });

    test('an open item timeline rides the poll until it closes', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      const path = '/api/factory/items/item-1/timeline';
      fixture.serve(
        'local',
        path,
        fixtureTimeline(
          'item-1',
          '2026-11-16T16:00:00Z',
          '2026-11-17T04:30:00Z',
          const [],
        ).toJson(),
      );

      factory.open('local', 'item-1');
      await eventually(() => factory.timelineOf('local', 'item-1') != null);
      expect(
        fixture
            .requests('local')
            .singleWhere((request) => request.uri.startsWith(path))
            .uri,
        '$path?since=2026-11-16T16%3A00%3A00.000Z',
      );

      fixture.serve(
        'local',
        path,
        fixtureTimeline(
          'item-1',
          '2026-11-17T04:30:00Z',
          '2026-11-17T05:00:00Z',
          const [],
        ).toJson(),
      );
      await factory.refresh('local');
      await eventually(
        () =>
            factory.timelineOf('local', 'item-1')?.until ==
            '2026-11-17T05:00:00Z',
      );
      expect(
        fixture
            .requests('local')
            .where((request) => request.uri.startsWith(path)),
        hasLength(2),
      );

      factory.close('local', 'item-1');
      await factory.refresh('local');
      await settle();
      expect(
        fixture
            .requests('local')
            .where((request) => request.uri.startsWith(path)),
        hasLength(2),
      );
    });

    test('an open item beside the Timeline keeps the view’s window', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [factoryItem(id: 'item-1')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      const path = '/api/factory/items/item-1/timeline';
      // An answer covering three days, with work from the first of them: the
      // span is what the axis draws and what a narrowing read would evict.
      fixture.serve(
        'local',
        path,
        fixtureTimeline(
          'item-1',
          '2026-11-14T05:00:00Z',
          '2026-11-16T17:00:00Z',
          [
            timelineSpan(
              'working',
              '2026-11-14T06:00:00Z',
              '2026-11-14T07:00:00Z',
            ),
          ],
        ).toJson(),
      );

      // The Timeline view opens on three days …
      await factory.readTimelines('local', [
        'item-1',
      ], DateTime.parse('2026-11-14T05:00:00Z'));
      expect(
        factory.timelineOf('local', 'item-1')?.since,
        '2026-11-14T05:00:00Z',
      );

      // … and an item panel (pinned or modal) opens over it, holding its own
      // twelve hours. Its read must not narrow what the axis is drawing.
      factory.open('local', 'item-1');
      fixture.serve(
        'local',
        path,
        fixtureTimeline(
          'item-1',
          '2026-11-16T16:00:00Z',
          '2026-11-17T04:00:00Z',
          const [],
        ).toJson(),
      );
      await factory.refresh('local');
      await eventually(
        () =>
            factory.timelineOf('local', 'item-1')?.until ==
            '2026-11-17T04:00:00Z',
      );

      final held = factory.timelineOf('local', 'item-1')!;
      expect(
        held.since,
        '2026-11-14T05:00:00Z',
        reason: 'the view’s three-day window survived the panel',
      );
      expect(
        held.spans.map((span) => span.start),
        contains('2026-11-14T06:00:00Z'),
        reason: 'the older span was merged over, not evicted',
      );
    });
  });

  test('healthOf returns what the bridge served', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryHealth: FactoryHealth(
          scheduler: 'running',
          lastPassAt: '2026-11-17T09:55:00Z',
          failures: 2,
          lastError: 'tick: item item-1 could not be advanced',
          lastErrorAt: '2026-11-17T09:56:00Z',
          forgePausedTil: '2026-11-17T10:15:00Z',
          failingItems: 1,
          idleItems: 0,
        ),
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    final health = factory.healthOf('local');
    expect(health?.scheduler, 'running');
    expect(health?.failures, 2);
    expect(health?.lastError, 'tick: item item-1 could not be advanced');
    expect(health?.forgePausedTil, '2026-11-17T10:15:00Z');
    expect(health?.failingItems, 1);
    expect(health?.restart, isNull);
  });

  test('an older bridge without health reads as null', () async {
    // The fixture answers 404 for a host with no health, which is what a bridge
    // that does not serve the route does: nothing to report, not a healthy
    // factory, and not a failure — the items still answered.
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    expect(factory.healthOf('local'), isNull);
    expect(factory.failure('local'), isNull);
    expect(factory.byId('local', 'item-1')?.id, 'item-1');
  });

  test('isHeld reads the bridge\u2019s daemon-update hold', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': FactoryItemStatus(
            itemID: 'item-1',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
            held: FactoryHold(
              reason: 'daemon_update',
              step: 'publish',
              drainID: 'drain-1',
              until: '0001-01-01T00:00:00Z',
            ),
          ),
          'item-2': FactoryItemStatus(
            itemID: 'item-2',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
          ),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    expect(factory.isHeld('local', 'item-1'), isTrue);
    expect(factory.isHeld('local', 'item-2'), isFalse);
    // An item the bridge said nothing about is not held.
    expect(factory.isHeld('local', 'item-9'), isFalse);
    expect(factory.heldItems, {('local', 'item-1')});
  });

  test('a reconcile that changes nothing leaves an outcome', () async {
    /// One recovery decision, as the bridge records one.
    FactoryDecision recovery(String id, String reason) =>
        FactoryDecision.fromJson({
          'id': id,
          'kind': 'recovery',
          'question': '',
          'reason': reason,
          'effectId': 'effect-1',
          'createdAt': '2026-11-17T09:40:00Z',
        });
    const reason = 'the seed may or may not have run';
    final before = factoryItem(
      id: 'item-1',
      state: 'recovering',
      decision: recovery('decision-1', reason),
    );
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [before],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');

    // The bridge takes the reconcile and re-raises the same decision under a
    // new id: the item moved, but its decision did not change.
    final bridge = fixture.bridges['local']!;
    bridge.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(
            id: 'item-1',
            state: 'recovering',
            version: 2,
            decision: recovery('decision-2', reason),
          ).toJson(),
        }),
      ),
    );

    await factory.reconcile('local', 'item-1');

    expect(factory.outcomeOf('local', 'item-1'), commandChangedNothing);

    // A read that serves a newer version has moved past the answer, so the
    // line goes (factory-legibility D5).
    bridge.reply(
      'GET',
      '/api/factory/items',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'items': [
            factoryItem(
              id: 'item-1',
              state: 'recovering',
              version: 3,
              decision: recovery('decision-2', reason),
            ).toJson(),
          ],
        }),
      ),
    );
    await factory.refresh('local');

    expect(factory.outcomeOf('local', 'item-1'), isNull);
  });

  test('slow statuses do not block items or health', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryHealth: fixtureHealth(),
      ),
    ]);
    fixture.serve(
      'local',
      '/api/factory/statuses',
      statusesBody('item-1', 'report_rejected').toJson(),
      delay: const Duration(milliseconds: 800),
    );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    final reading = factory.refresh('local');

    // A derivation costs the bridge a git read per item. The list and the
    // factory health must not wait for it, and a failed or late status says
    // nothing about whether the host answered.
    await eventually(
      () =>
          factory.byId('local', 'item-1') != null &&
          factory.healthOf('local') != null &&
          factory.statusOf('local', 'item-1') == null,
      reason: 'the list and health answered before the delayed status',
    );
    expect(factory.failure('local'), isNull);
    expect(factory.loaded('local'), isTrue);

    await reading;
    expect(factory.statusOf('local', 'item-1')?.cause, 'report_rejected');
  });

  test('host B completes while A waits', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'A',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-a')],
        factoryHealth: fixtureHealth(),
      ),
      FixtureHost(
        name: 'B',
        projects: [project('/home/u/beta')],
        factoryItems: [factoryItem(id: 'item-b')],
        factoryStatuses: {'item-b': derivedStatus('item-b', 'checks_blocked')},
        factoryHealth: fixtureHealth(),
      ),
    ]);
    fixture.serve(
      'A',
      '/api/factory/statuses',
      statusesBody('item-a', 'report_rejected').toJson(),
      delay: const Duration(milliseconds: 800),
    );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    final reading = factory.refresh();

    // A's status is held back, but B is not queued behind it on any route.
    await eventually(
      () =>
          factory.byId('B', 'item-b') != null &&
          factory.statusOf('B', 'item-b') != null &&
          factory.healthOf('B') != null &&
          factory.byId('A', 'item-a') != null &&
          factory.healthOf('A') != null &&
          factory.statusOf('A', 'item-a') == null,
      reason: 'host B completed every route while A waited for statuses',
    );

    await reading;
    expect(factory.statusOf('A', 'item-a')?.cause, 'report_rejected');
  });

  test('a targeted refresh stays targeted', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'A',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-a')],
      ),
      FixtureHost(
        name: 'B',
        projects: [project('/home/u/beta')],
        factoryItems: [factoryItem(id: 'item-b')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('A');

    expect(itemReads(fixture, 'A'), 1);
    expect(statusReads(fixture, 'A'), 1);
    expect(healthReads(fixture, 'A'), 1);
    expect(factory.loaded('A'), isTrue);
    expect(
      fixture
          .requests('B')
          .where((request) => request.uri.startsWith('/api/factory/')),
      isEmpty,
      reason: 'a request for A must not read B',
    );
    expect(factory.loaded('B'), isFalse);
  });

  test('repeat refresh is bounded', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
        factoryHealth: fixtureHealth(),
      ),
    ]);
    fixture.serve(
      'local',
      '/api/factory/statuses',
      statusesBody('item-1', 'report_rejected').toJson(),
      delay: const Duration(milliseconds: 800),
    );
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await eventually(
      () =>
          itemReads(fixture, 'local') == 1 &&
          statusReads(fixture, 'local') == 1 &&
          factory.byId('local', 'item-1') != null,
    );
    await settle();

    // Two item ticks while the first status is still held. Each tick asks for
    // a fresh pass, but the dirty flag leaves only one status follow-up.
    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });
    fixture.clock.advance(factory.activePoll);
    await eventually(() => factory.byId('local', 'item-1')?.version == 2);
    await settle();
    expect(statusReads(fixture, 'local'), 1);

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 3).toJson()],
    });
    fixture.clock.advance(factory.activePoll);
    await eventually(() => factory.byId('local', 'item-1')?.version == 3);
    await settle();
    expect(
      statusReads(fixture, 'local'),
      1,
      reason: 'the held status stayed single-flight through both item ticks',
    );
    expect(factory.statusOf('local', 'item-1'), isNull);

    // The original reply was chosen when the first request arrived. Changing
    // the route now releases the one follow-up without delaying the test.
    fixture.serve(
      'local',
      '/api/factory/statuses',
      statusesBody('item-1', 'report_rejected').toJson(),
    );
    await eventually(
      () =>
          statusReads(fixture, 'local') == 2 &&
          factory.statusOf('local', 'item-1') != null,
    );
    await settle();
    expect(
      statusReads(fixture, 'local'),
      2,
      reason: 'two refreshes leave one follow-up, not a queue',
    );
    factory.stop();
  });

  test('late list loses to command', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', version: 1)],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    expect(factory.byId('local', 'item-1')?.version, 1);

    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(id: 'item-1', version: 2).toJson(),
        }),
      ),
    );
    fixture.serve('local', '/api/factory/items', {
      'items': [
        factoryItem(id: 'item-1', version: 2).toJson(),
        factoryItem(id: 'item-2', version: 1).toJson(),
      ],
    });
    // The first reply after this is the stale snapshot already taken before
    // the command. The fallback is the list the fresh pass will read.
    fixture.bridges['local']!.replyOnce(
      'GET',
      '/api/factory/items',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'items': [factoryItem(id: 'item-1', version: 1).toJson()],
        }),
        delay: const Duration(milliseconds: 200),
      ),
    );

    final reading = factory.refresh('local');
    await eventually(() => itemReads(fixture, 'local') == 2);
    final answered = await factory.command('local', 'item-1', answerCommand());
    expect(answered.version, 2);
    await reading;
    await settle();

    expect(factory.byId('local', 'item-1')?.version, 2);
    expect(factory.byId('local', 'item-2'), isNotNull);
    expect(
      itemReads(fixture, 'local'),
      3,
      reason: 'the command queued one fresh list with the unrelated change',
    );
  });

  test('host name reused while reading', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', version: 1)],
      ),
    ]);
    final gate = Completer<void>();
    final late = LateItemsTransport(
      unixTransport(fixture.bridges['local']!.socketPath!),
      gate.future,
    );
    final oldClient = BridgeClient(late);
    final newClient = fixture.clientFor('local');
    var replaced = false;
    final registry = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'local',
          kind: HostKind.local,
          client: replaced ? newClient : oldClient,
        ),
      ],
      fleetFor: (_) => fixture.registry.hosts.single.fleet,
    );
    addTearDown(registry.dispose);
    await registry.discover();
    final factory = FactoryStore(registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    final reading = factory.refresh('local');
    await eventually(() => late.itemRequests == 1);
    registry.forget('local');
    // The waiter is released by the host going away, not by this answer.
    await reading.timeout(const Duration(milliseconds: 200));
    expect(factory.items(host: 'local'), isEmpty);

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });
    replaced = true;
    await registry.discover();
    await factory.refresh('local');
    expect(factory.byId('local', 'item-1')?.version, 2);

    gate.complete();
    await settle();

    // The stale answer belonged to the forgotten Host, so it cannot put its
    // old item back under the name the new Host now owns.
    expect(factory.byId('local', 'item-1')?.version, 2);
    expect(factory.byId('local', 'item-stale'), isNull);
  });

  test('failed health keeps last success', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', version: 1)],
        factoryHealth: fixtureHealth(),
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    final before = factory.healthOf('local');
    expect(before, isNotNull);

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });
    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/health',
      const FakeReply(500, body: '{"error":"health is down"}'),
    );

    await factory.refresh('local');

    // The item list answered, but the health derivation did not: what the
    // bridge last said about the factory stays on screen.
    expect(factory.byId('local', 'item-1')?.version, 2);
    expect(factory.failure('local'), isNull);
    expect(factory.healthOf('local'), same(before));
  });

  test('one host receives factory change', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'shared', version: 1)],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/home/u/beta')],
        factoryItems: [
          factoryItem(id: 'shared', version: 1, project: '/home/u/beta'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();

    // A change to an item a screen holds open reads its whole record; any
    // other change is read as a summary in the next list.
    factory.open('local', 'shared');
    await eventually(() => factory.isFull('local', 'shared'));
    final localReads = itemReads(fixture, 'local');
    final studioReads = itemReads(fixture, 'studio');
    final localDetails = detailReads(fixture, 'local', 'shared');

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'shared', version: 2).toJson()],
    });
    serveDetail(fixture, 'local', factoryItem(id: 'shared', version: 2));
    // A malformed frame, an unrelated kind, a missing id and a bad version
    // are all left with the other stores. None asks either host for items.
    fixture.frames['local']!.write('data: not json\n\n');
    fixture.delta('local', {
      'kind': 'activity',
      'sessionId': 'a-1',
      'activity': 'working',
    });
    fixture.delta('local', {'kind': 'factory_item', 'version': 9});
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'shared',
      'version': 0,
    });
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'shared',
      'version': 2,
    });
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'shared',
      'version': 2,
    });
    await eventually(() => factory.byId('local', 'shared')?.version == 2);
    await settle();

    expect(factory.byId('local', 'shared')?.version, 2);
    expect(factory.byId('studio', 'shared')?.version, 1);
    // An ordinary change reads the one changed item; the list is left alone,
    // as is every other host.
    expect(detailReads(fixture, 'local', 'shared'), localDetails + 1);
    expect(itemReads(fixture, 'local'), localReads);
    expect(itemReads(fixture, 'studio'), studioReads);
    expect(detailReads(fixture, 'studio', 'shared'), 0);
  });

  test('factory gap resyncs just once', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();
    final before = itemReads(fixture, 'local');
    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 2));

    // Both gaps and explicit resync frames ask for the same reconciliation;
    // a burst of them is one host read, not one read per frame.
    fixture.overflow('local');
    fixture.overflow('local');
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 2,
    });
    fixture.delta('local', {'kind': 'factory_item', 'resync': true});
    await eventually(() => factory.byId('local', 'item-1')?.version == 2);
    await settle();

    expect(itemReads(fixture, 'local'), before + 1);
  });

  test('legacy bridge still polls', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(
      fixture.registry,
      now: fixture.clock.now,
      wait: fixture.clock.wait,
    );
    addTearDown(factory.dispose);

    factory.start();
    fixture.clock.advance(Duration.zero);
    await settle();
    expect(itemReads(fixture, 'local'), 1);

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });
    fixture.clock.advance(factory.activePoll);
    await settle();

    expect(itemReads(fixture, 'local'), 2);
    expect(factory.byId('local', 'item-1')?.version, 2);
  });

  test('reconnect and replaced host', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();
    final before = itemReads(fixture, 'local');
    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 2).toJson()],
    });

    // The first live handshake belongs to the discovery read, not to a
    // second reconciliation.
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await settle();
    expect(itemReads(fixture, 'local'), before);

    await fixture.frames['local']!.end();
    await eventually(
      () => fixture.store.reach('local') == HostReach.unreachable,
    );
    fixture.frames['local']!
      ..reopen()
      ..write(': hb\n\n');
    fixture.clock.advance(const Duration(seconds: 2));
    await eventually(() => factory.byId('local', 'item-1')?.version == 2);
    await settle();
    final afterReconnect = itemReads(fixture, 'local');
    expect(afterReconnect, before + 1);

    // A forgotten host takes its wiring with it; a host discovered again
    // under the same name is a new lifetime and is followed afresh.
    await fixture.frames['local']!.end();
    fixture.frames['local']!.reopen();
    final oldHost = fixture.registry.hosts.single;
    fixture.registry.forget('local');
    await settle();
    expect(factory.items(host: 'local'), isEmpty);

    fixture.serve('local', '/api/factory/items', {
      'items': [factoryItem(id: 'item-1', version: 3).toJson()],
    });
    await fixture.registry.discover();
    expect(fixture.registry.hosts.single, isNot(same(oldHost)));
    await factory.refresh();
    expect(factory.byId('local', 'item-1')?.version, 3);
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 3));
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    final afterReplace = itemReads(fixture, 'local');

    final afterReplaceDetails = detailReads(fixture, 'local', 'item-1');
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 4));
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 4,
    });
    await eventually(() => factory.byId('local', 'item-1')?.version == 4);
    await settle();
    // The ordinary change reads the item, not the whole list.
    expect(detailReads(fixture, 'local', 'item-1'), afterReplaceDetails + 1);
    expect(itemReads(fixture, 'local'), afterReplace);
  });

  test('single transition reads one detail', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1', version: 8)],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        factoryItems: [
          factoryItem(id: 'item-1', version: 8, project: '/home/u/beta'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();

    // A change to an item a screen holds open reads its whole record; any
    // other change is read as a summary in the next list.
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    final localReads = itemReads(fixture, 'local');
    final localDetails = detailReads(fixture, 'local', 'item-1');
    final studioReads = itemReads(fixture, 'studio');

    // Hold the first detail answer at version 9: every replayed 9 and the
    // reordered 8 must be ignored, and only the newer 10 gets one follow-up.
    fixture.bridges['local']!.replyOnce(
      'GET',
      '/api/factory/items/item-1',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(id: 'item-1', version: 9).toJson(),
        }),
        delay: const Duration(milliseconds: 80),
      ),
    );
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 10));
    for (final version in [9, 9, 9, 9, 9, 9, 9, 9, 8]) {
      fixture.delta('local', {
        'kind': 'factory_item',
        'itemId': 'item-1',
        'version': version,
      });
    }
    await eventually(
      () => detailReads(fixture, 'local', 'item-1') == localDetails + 1,
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 10,
    });
    await eventually(() => factory.byId('local', 'item-1')?.version == 10);
    await settle();

    expect(factory.byId('local', 'item-1')?.version, 10);
    expect(
      detailReads(fixture, 'local', 'item-1'),
      localDetails + 2,
      reason: 'one detail for 9 and at most one follow-up for 10',
    );
    expect(itemReads(fixture, 'local'), localReads);
    expect(itemReads(fixture, 'studio'), studioReads);
    expect(detailReads(fixture, 'studio', 'item-1'), 0);
  });

  test('newer event during detail wins', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1', version: 8)],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();

    // A change to an item a screen holds open reads its whole record; any
    // other change is read as a summary in the next list.
    factory.open('local', 'item-1');
    await eventually(() => factory.isFull('local', 'item-1'));
    final before = itemReads(fixture, 'local');
    final details = detailReads(fixture, 'local', 'item-1');

    // The first reply is held at 9 while a 10 frame arrives. When it lands it
    // must not put 9 back; the queued 10 is the one follow-up read.
    fixture.bridges['local']!.replyOnce(
      'GET',
      '/api/factory/items/item-1',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(id: 'item-1', version: 9).toJson(),
        }),
        delay: const Duration(milliseconds: 100),
      ),
    );
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 10));
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 9,
    });
    await eventually(
      () => detailReads(fixture, 'local', 'item-1') == details + 1,
    );
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 10,
    });
    await eventually(() => factory.byId('local', 'item-1')?.version == 10);
    await settle();

    expect(factory.byId('local', 'item-1')?.version, 10);
    expect(detailReads(fixture, 'local', 'item-1'), details + 2);
    expect(itemReads(fixture, 'local'), before);
  });

  test('discard cannot resurrect', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        factoryItems: [factoryItem(id: 'item-1', version: 9)],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh();
    final before = itemReads(fixture, 'local');
    final details = detailReads(fixture, 'local', 'item-1');

    // The item is not held open, so a change to it is read as the list. The
    // authoritative list has discarded it: the row goes and no whole record is
    // read to bring it back.
    serveDetail(fixture, 'local', factoryItem(id: 'item-1', version: 10));
    fixture.serve('local', '/api/factory/items', {'items': []});
    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 10,
    });
    await eventually(() => factory.byId('local', 'item-1') == null);
    await Future<void>.delayed(const Duration(milliseconds: 180));
    await settle();

    expect(factory.byId('local', 'item-1'), isNull);
    expect(factory.items(host: 'local'), isEmpty);
    expect(detailReads(fixture, 'local', 'item-1'), details);
    expect(itemReads(fixture, 'local'), greaterThan(before));
  });

  group('discarding a draft', () {
    /// A host holding [items], refreshed into a store.
    Future<(ModelFixture, FactoryStore)> started(
      List<FactoryItem> items,
    ) async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: items,
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      return (fixture, factory);
    }

    FakeReply itemReply(FactoryItem item) => FakeReply(
      200,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode({'item': item.toJson()}),
    );

    test('discard sends the command', () async {
      final (fixture, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft', version: 3),
      ]);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        itemReply(factoryItem(id: 'item-1', state: 'discarded', version: 4)),
      );

      final item = await factory.discard(
        'local',
        'item-1',
        reason: 'the plan was wrong',
      );

      expect(item.state, 'discarded');
      // The answer is folded into the list, so the Floor and the queue stop
      // showing a draft that is gone.
      expect(factory.byId('local', 'item-1')?.state, 'discarded');

      final post = fixture
          .requests('local')
          .lastWhere((request) => request.method == 'POST');
      final body = jsonDecode(post.body) as Map<String, dynamic>;
      expect(body['kind'], 'discard');
      expect(body['reason'], 'the plan was wrong');
      expect(body['requestId'], isNotEmpty);
      // The version that was on screen: a draft approved between the read and
      // the command is refused rather than thrown away.
      expect(body['expectedVersion'], 3);
    });

    test('discard without a reason sends none', () async {
      final (fixture, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft'),
      ]);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        itemReply(factoryItem(id: 'item-1', state: 'discarded', version: 2)),
      );

      await factory.discard('local', 'item-1');

      final post = fixture
          .requests('local')
          .lastWhere((request) => request.method == 'POST');
      final body = jsonDecode(post.body) as Map<String, dynamic>;
      expect(body['reason'], '');
    });

    test('discardMany posts the request', () async {
      final (fixture, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft', version: 3),
        factoryItem(id: 'item-2', state: 'draft', version: 5),
      ]);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/discard',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'items': [
              factoryItem(
                id: 'item-1',
                state: 'discarded',
                version: 4,
              ).toJson(),
              factoryItem(
                id: 'item-2',
                state: 'discarded',
                version: 6,
              ).toJson(),
            ],
          }),
        ),
      );

      final items = await factory.discardMany('local', [
        'item-1',
        'item-2',
      ], reason: 'the plans were wrong');

      expect(items.map((item) => item.id), ['item-1', 'item-2']);
      expect(items.every((item) => item.state == 'discarded'), isTrue);
      expect(factory.byId('local', 'item-2')?.state, 'discarded');

      final post = fixture
          .requests('local')
          .lastWhere((request) => request.method == 'POST');
      expect(post.uri, '/api/factory/discard');
      final body = jsonDecode(post.body) as Map<String, dynamic>;
      expect(body['requestId'], isNotEmpty);
      expect(body['reason'], 'the plans were wrong');
      // Each item names the version this store read it at, so one request
      // cannot throw away a draft somebody approved meanwhile.
      expect(body['items'], [
        {'id': 'item-1', 'expectedVersion': 3},
        {'id': 'item-2', 'expectedVersion': 5},
      ]);
    });

    test('liveDependentsOf finds drafts and non-drafts', () async {
      final (_, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft'),
        // A draft that needs it, a running item that will not sit beside it,
        // an unrelated draft, and a discarded one whose edges are history.
        factoryItem(id: 'item-2', state: 'draft', needs: ['item-1']),
        factoryItem(
          id: 'item-3',
          state: 'implementing',
          notAlongside: ['item-1'],
        ),
        factoryItem(id: 'item-4', state: 'draft', needs: ['item-9']),
        factoryItem(id: 'item-5', state: 'discarded', needs: ['item-1']),
      ]);

      final dependents = factory.liveDependentsOf('local', {'item-1'});

      // Both a draft and an item that is not one are found: the sheet says
      // which of them can be discarded with it and which must have its edge
      // dropped first.
      expect(dependents.map((item) => item.id), ['item-2', 'item-3']);
    });

    test('liveDependentsOf leaves out the set being discarded', () async {
      final (_, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft'),
        factoryItem(id: 'item-2', state: 'draft', needs: ['item-1']),
      ]);

      // A chain goes in one request, so neither of its members blocks it.
      expect(factory.liveDependentsOf('local', {'item-1', 'item-2'}), isEmpty);
    });

    test('a discarded item is read by its id and in no list', () async {
      final (fixture, factory) = await started([
        factoryItem(id: 'item-1', state: 'draft', version: 3),
        factoryItem(id: 'item-2', state: 'draft', version: 3),
      ]);
      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        itemReply(factoryItem(id: 'item-1', state: 'discarded', version: 4)),
      );

      await factory.discard('local', 'item-1');

      // Its own page still answers, which is what a link to it needs
      // (factory-authoring 1 D4)...
      expect(factory.byId('local', 'item-1')?.state, 'discarded');
      // ...and it is in no list, so the Floor and the queue stop drawing it.
      expect(factory.items(host: 'local').map((item) => item.id), ['item-2']);
    });

    test('a list read does not drop a discarded item from its page', () async {
      final (fixture, factory) = await started([factoryItem(id: 'item-2')]);
      // The list leaves it out — the bridge does — but a link opened the page
      // by its id, so the page must not dissolve at the next poll.
      fixture.bridges['local']!.reply(
        'GET',
        '/api/factory/items/item-1',
        itemReply(factoryItem(id: 'item-1', state: 'discarded')),
      );
      final read = await factory.read('local', 'item-1');
      expect(read.state, 'discarded');

      await factory.refresh('local');

      expect(factory.byId('local', 'item-1')?.state, 'discarded');
      // And the list still carries only the live item: the detached row is
      // never drawn by the Floor or the queue.
      expect(factory.items(host: 'local').map((item) => item.id), ['item-2']);
    });
  });

  group('refreshing a draft’s sources', () {
    test('refresh sends the request and answers what moved', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(
              id: 'item-1',
              state: 'draft',
              version: 3,
              planFrom: {
                'ref': 'docs/x',
                'path': 'plans/7.md',
                'commit': '1a2b3c4d',
                'blob': 'blob-1',
              },
              specFrom: {
                'ref': 'docs/x',
                'path': 'docs/spec.md',
                'commit': '9f8e7d6c',
                'blob': 'blob-2',
              },
            ),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');

      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/sources/refresh',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'item': factoryItem(
              id: 'item-1',
              state: 'draft',
              version: 4,
              planFrom: {
                'ref': 'docs/x',
                'path': 'plans/7.md',
                'commit': '5e6f7a8b',
                'blob': 'blob-3',
              },
            ).toJson(),
            'refreshed': [
              {
                'field': 'plan',
                'oldCommit': '1a2b3c4d',
                'newCommit': '5e6f7a8b',
              },
            ],
          }),
        ),
      );

      final moved = await factory.refreshSources('local', 'item-1');

      // The answer names the field that moved and both commits, so a tab says
      // what changed rather than only that something did (spec 4 D2).
      expect(moved.map((each) => each.field), ['plan']);
      expect(moved.single.oldCommit, '1a2b3c4d');
      expect(moved.single.newCommit, '5e6f7a8b');
      expect(refreshNoticeWords(moved), 'Plan updated to 5e6f7a8');
      // The item the bridge answered is what the tab now draws.
      expect(factory.byId('local', 'item-1')?.version, 4);

      final post = fixture
          .requests('local')
          .lastWhere((request) => request.method == 'POST');
      expect(post.uri, '/api/factory/items/item-1/sources/refresh');
      final body = jsonDecode(post.body) as Map<String, dynamic>;
      expect(body['requestId'], isNotEmpty);
      // The version this store read, so a draft approved meanwhile is refused
      // rather than rewritten.
      expect(body['expectedVersion'], 3);
    });

    test('a refresh that moved nothing says so', () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [
            factoryItem(
              id: 'item-1',
              state: 'draft',
              planFrom: {
                'ref': 'docs/x',
                'path': 'plans/7.md',
                'commit': '1a2b3c4d',
                'blob': 'blob-1',
              },
            ),
          ],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');

      fixture.bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/sources/refresh',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'item': factoryItem(
              id: 'item-1',
              state: 'draft',
              planFrom: {
                'ref': 'docs/x',
                'path': 'plans/7.md',
                'commit': '1a2b3c4d',
                'blob': 'blob-1',
              },
            ).toJson(),
            'refreshed': <Object?>[],
          }),
        ),
      );

      final moved = await factory.refreshSources('local', 'item-1');

      // Every file still held what the draft recorded, and the bridge wrote
      // nothing: the tab says exactly that instead of claiming an update.
      expect(moved, isEmpty);
      expect(refreshNoticeWords(moved), 'Already current');
    });
  });
  test('setReview sends the choice as a set_review command', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', state: 'queued')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(
            id: 'item-1',
            state: 'queued',
            version: 2,
          ).toJson(),
        }),
      ),
    );
    await factory.setReview('local', 'item-1', skipIfClean: true);
    final body = jsonDecode(
      fixture.requests('local').firstWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;
    expect(body['kind'], 'set_review');
    expect(body['review'], {'skipIfClean': true});
  });

  test('repointItem sends only the role that moved', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', state: 'queued')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'item': factoryItem(
            id: 'item-1',
            state: 'queued',
            version: 2,
          ).toJson(),
        }),
      ),
    );
    await factory.repointItem(
      'local',
      'item-1',
      roles: const {RouteRole.implementer: RouteSpec(model: 'local/single')},
    );
    final body = jsonDecode(
      fixture.requests('local').firstWhere((r) => r.method == 'POST').body,
    ) as Map<String, dynamic>;
    expect(body['kind'], 'set_route');
    expect(body['implementerRouting'], {'model': 'local/single'});
    expect(body['reviewerRouting'], isNull);
    expect(body['followUpReviewerRouting'], isNull);
  });
  test(
    'repointItem throws a refusal rather than leaving it on the item',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          factoryItems: [factoryItem(id: 'item-1', state: 'queued')],
        ),
      ]);
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      await factory.refresh('local');
      fixture.bridges['local']!
        ..reply(
          'POST',
          '/api/factory/items/item-1/commands',
          FakeReply(
            409,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({
              'error': 'factory conflict: it moved',
              'code': 'conflict',
              'reason': 'it moved',
              'itemId': 'item-1',
              'currentVersion': 2,
            }),
          ),
        )
        ..reply(
          'GET',
          '/api/factory/items/item-1',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode(
              factoryItem(id: 'item-1', state: 'queued', version: 2).toJson(),
            ),
          ),
        );
      await expectLater(
        factory.repointItem(
          'local',
          'item-1',
          roles: const {
            RouteRole.implementer: RouteSpec(model: 'local/single'),
          },
        ),
        throwsA(isA<BridgeFailure>()),
      );
      expect(factory.conflictOf('local', 'item-1'), isNull);
    },
  );

  test('repointItem names nothing to send with an empty role map', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1', state: 'queued')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    await expectLater(
      factory.repointItem('local', 'item-1', roles: const {}),
      throwsA(isA<ArgumentError>()),
    );
    expect(fixture.requests('local').where((r) => r.method == 'POST'), isEmpty);
  });

  test('pausedItems names only pause holds, in the bridge words', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
        factoryStatuses: {
          'item-1': FactoryItemStatus(
            itemID: 'item-1',
            cause: '',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
            held: FactoryHold(
              reason: 'paused',
              step: 'implement',
              detail: 'Paused by alec: the forge is rate limiting',
              until: '0001-01-01T00:00:00Z',
            ),
          ),
          'item-2': FactoryItemStatus(
            itemID: 'item-2',
            cause: '',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '2026-11-17T09:45:00Z',
            waitingSince: '2026-11-17T09:45:00Z',
            held: FactoryHold(
              reason: 'daemon_update',
              step: 'review',
              drainID: 'drain-1',
              until: '0001-01-01T00:00:00Z',
            ),
          ),
        },
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.refresh('local');

    expect(factory.pausedItems, {
      ('local', 'item-1'): 'Paused by alec: the forge is rate limiting',
    });
    expect(factory.isHeld('local', 'item-2'), isTrue);
  });

  test('the reach leaves out projects of their own', () async {
    FactoryItem item(
      String id,
      String state,
      String project, {
      bool follows = true,
    }) {
      final raw = factoryItem(id: id, state: state, project: project).toJson();
      final config = (raw['draft'] as Map)['config'] as Map;
      config['implementerFollows'] = follows;
      config['implementerPool'] = 'builds';
      return FactoryItem.fromJson(raw);
    }

    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha'), project('/home/u/beta')],
        factoryItems: [
          item('working-one', 'implementing', '/home/u/alpha'),
          item('waiting-one', 'queued', '/home/u/alpha'),
          item('own-one', 'implementing', '/home/u/alpha', follows: false),
          item('beta-one', 'implementing', '/home/u/beta'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    expect(
      factory.defaultReach(
        'local',
        RouteRole.implementer,
        except: {'/home/u/beta'},
      ),
      (working: 1, waiting: 1, own: 1),
    );
  });

  test('a stopped item is not waiting for a turn', () async {
    FactoryItem item(String id, String state) {
      final raw = factoryItem(id: id, state: state).toJson();
      final config = (raw['draft'] as Map)['config'] as Map;
      config['implementerFollows'] = true;
      config['implementerPool'] = 'builds';
      return FactoryItem.fromJson(raw);
    }

    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          item('stopped-one', 'stopped'),
          item('queued-one', 'queued'),
        ],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    expect(factory.defaultReach('local', RouteRole.implementer), (
      working: 0,
      waiting: 1,
      own: 0,
    ));
  });

  test('a follow-up reviewer has no default role to give back', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    expect(
      () => factory.defaultReach('local', RouteRole.followUpReviewer),
      throwsArgumentError,
    );
    expect(
      () => factory.followDefault('local', RouteRole.followUpReviewer, [
        'item-1',
      ]),
      throwsArgumentError,
    );
  });

  test('giving a default back names no item with empty ids', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    expect(
      () => factory.followDefault('local', RouteRole.implementer, const []),
      throwsArgumentError,
    );
  });
}
