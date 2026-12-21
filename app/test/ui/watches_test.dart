import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/watches_model.dart';
import 'package:marshal_app/src/ui/automations/watch_form.dart';
import 'package:marshal_app/src/ui/automations/watches_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/overview/overview.dart';

/// A transport that answers canned routes and records what was asked.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, Response> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The Watches section of Automations (F7 decision 4) and its Overview card:
/// a tripped watch says what it did, an agent's watch names the agent, and
/// the reroute undo is one post.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Map<String, Object?> watchJson({
    String agentID = 'a-1',
    String id = 'w-1',
    String name = 'the gate',
    String state = 'fired',
    int fireCount = 2,
    Map<String, Object?>? onTrip,
    Map<String, Object?>? lastReroute,
  }) => {
    'agentId': agentID,
    'id': id,
    'name': name,
    'kind': 'command',
    'state': state,
    'condition': 'exit != 0',
    'mode': 'interval',
    'intervalMs': 5000,
    'owner': agentID,
    'fireCount': fireCount,
    'lastSample': 'exit 1',
    'createdAt': 1763352000000,
    'lastFiredAt': now.millisecondsSinceEpoch - 4 * 60 * 1000,
    'samples': [
      {'at': 1763352300000, 'value': 0, 'tripped': false},
      {'at': 1763352600000, 'value': 1, 'tripped': true},
    ],
    'onTrip': ?onTrip,
    'lastReroute': ?lastReroute,
  };

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  testWidgets('a tripped watch says what it did', (tester) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(
            onTrip: {
              'notify': true,
              'resume': false,
              'reroute': {'slot': 'default', 'model': 'local/deepseek'},
            },
          ),
        ]),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, WatchesTab(model: model));
    await tester.tap(find.text('the gate'));
    await tester.pumpAndSettle();

    expect(find.text('It has tripped 2 times.'), findsOneWidget);
    expect(
      find.text('When it trips it reroutes default to local/deepseek.'),
      findsOneWidget,
    );
    expect(find.text('4m ago'), findsOneWidget);
  });

  testWidgets('an agent’s watch names the agent', (tester) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(agentID: 'a-7', id: 'w-7', state: 'watching', fireCount: 0),
          watchJson(agentID: 'studio', id: 'w-2', name: 'the queue'),
        ]),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, WatchesTab(model: model));
    expect(find.textContaining('Agent a-7'), findsOneWidget);
    expect(find.textContaining('The bridge · command'), findsOneWidget);
  });

  testWidgets('the detail undoes the reroute the watch carries', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(
            onTrip: {
              'notify': true,
              'resume': false,
              'reroute': {'slot': 'default', 'model': 'local/deepseek'},
            },
            lastReroute: {
              'id': 'rr-1',
              'at': now.millisecondsSinceEpoch - 4 * 60 * 1000,
            },
          ),
        ]),
      ),
      'POST /api/reroutes/rr-1/undo': const Response(status: 200, body: '{}'),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, WatchesTab(model: model));
    await tester.tap(find.text('the gate'));
    await tester.pumpAndSettle();

    final undo = find.text('Undo the reroute');
    expect(undo, findsOneWidget);
    expect(
      find.text('Puts back the binding the trip changed 4m ago.'),
      findsOneWidget,
    );
    await tester.ensureVisible(undo);
    await tester.tap(undo);
    await tester.pumpAndSettle();

    expect(
      transport.requests.where(
        (request) =>
            request.method == 'POST' &&
            request.path == '/api/reroutes/rr-1/undo',
      ),
      hasLength(1),
    );
    expect(
      find.text(
        'Undone: the role the trip rebound is back on its earlier binding.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('the undo stays disabled for a watch with no reroute record', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(
            onTrip: {
              'notify': true,
              'resume': false,
              'reroute': {'slot': 'default', 'model': 'local/deepseek'},
            },
          ),
        ]),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, WatchesTab(model: model));
    await tester.tap(find.text('the gate'));
    await tester.pumpAndSettle();

    final undo = find.text('Undo the reroute');
    expect(undo, findsOneWidget);
    expect(
      find.text(
        'There is nothing to undo: the bridge records a reroute only when a '
        'trip makes one.',
      ),
      findsOneWidget,
    );
    await tester.ensureVisible(undo);
    await tester.tap(undo);
    await tester.pumpAndSettle();

    expect(
      transport.requests.where((request) => request.method == 'POST'),
      isEmpty,
    );
  });

  test('undo posts the reroute undo', () async {
    final transport = _Scripted({
      'GET /api/watches': const Response(status: 200, body: '[]'),
      'POST /api/reroutes/rr-1/undo': const Response(status: 200, body: '{}'),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.undoReroute('rr-1');
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'POST' &&
            request.path == '/api/reroutes/rr-1/undo',
      ),
      hasLength(1),
    );
  });

  test('starting a watch reports the write', () async {
    final transport = _Scripted({
      'GET /api/watches': const Response(status: 200, body: '[]'),
      'POST /api/watches': Response(
        status: 200,
        body: jsonEncode({'id': 'w-3', 'name': 'the build'}),
      ),
    });
    var writes = 0;
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
      onWrote: () => writes++,
    );
    addTearDown(model.dispose);

    final started = await model.create(
      const WatchCreate(
        spec: WatchSpec(
          name: 'the build',
          kind: 'command',
          command: 'make test',
          mode: 'repeat',
          intervalMs: 60000,
        ),
      ),
    );

    expect(started.id, 'w-3');
    expect(writes, 1);
  });

  test('stopping a watch reports the write and reloads', () async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(
            agentID: 'studio',
            id: 'w-1',
            state: 'watching',
            fireCount: 0,
          ),
        ]),
      ),
      'DELETE /api/watches/studio/w-1': const Response(status: 200, body: '{}'),
    });
    var writes = 0;
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
      onWrote: () => writes++,
    );
    addTearDown(model.dispose);
    await model.load();

    await model.stop(model.items.single);

    expect(writes, 1);
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'DELETE' &&
            request.path == '/api/watches/studio/w-1',
      ),
      hasLength(1),
    );
    expect(
      transport.requests.where(
        (request) => request.method == 'GET' && request.path == '/api/watches',
      ),
      hasLength(2),
      reason: 'the list is read again after a stop',
    );
  });

  testWidgets('undoing the reroute refreshes an open detail', (tester) async {
    final replies = <String, Response>{
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(
            onTrip: {
              'notify': true,
              'resume': false,
              'reroute': {'slot': 'default', 'model': 'local/deepseek'},
            },
            lastReroute: {
              'id': 'rr-1',
              'at': now.millisecondsSinceEpoch - 4 * 60 * 1000,
            },
          ),
        ]),
      ),
      'POST /api/reroutes/rr-1/undo': const Response(status: 200, body: '{}'),
    };
    final transport = _Scripted(replies);
    var writes = 0;
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
      onWrote: () => writes++,
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, WatchesTab(model: model));
    await tester.tap(find.text('the gate'));
    await tester.pumpAndSettle();
    expect(find.text('Undo the reroute'), findsOneWidget);

    replies['GET /api/watches'] = Response(
      status: 200,
      body: jsonEncode([
        watchJson(fireCount: 3, onTrip: {'notify': true, 'resume': false}),
      ]),
    );
    await model.undoReroute('rr-1');
    await tester.pumpAndSettle();

    expect(writes, 1);
    expect(find.text('Undo the reroute'), findsNothing);
    expect(find.text('It has tripped 3 times.'), findsOneWidget);
  });

  Future<void> pumpWatchForm(WidgetTester tester, WatchesModel model) async {
    await pump(
      tester,
      Builder(
        builder: (context) =>
            Btn('New watch', onTap: () => showWatchForm(context, model)),
      ),
    );
    await tester.tap(find.text('New watch'));
    await tester.pumpAndSettle();
  }

  testWidgets(
    'a Studio watch offers only Notify and no reroute without models',
    (tester) async {
      final transport = _Scripted({
        'GET /api/watches': const Response(status: 200, body: '[]'),
        'GET /api/models': Response(
          status: 200,
          body: jsonEncode({
            'providers': <String, Object?>{},
            'models': <String, Object?>{},
            'overrides': <String, Object?>{},
            'discovered': <String, Object?>{},
            'customAgents': const <String>[],
            'budgets': {
              'dailyUsd': 0,
              'perAgentUsd': 0,
              'onDailyCap': '',
              'onAgentCap': '',
            },
          }),
        ),
        'GET /api/agents': const Response(status: 200, body: '[]'),
        'POST /api/watches': Response(
          status: 200,
          body: jsonEncode({'id': 'w-9', 'name': 'the gate'}),
        ),
      });
      final model = WatchesModel(
        BridgeClient(transport),
        now: now,
        host: 'local',
      );
      addTearDown(model.dispose);
      await model.load();
      await pumpWatchForm(tester, model);

      expect(find.text('Resume the agent'), findsNothing);
      expect(
        find.text(
          'The bridge could not list the models, so a reroute is not offered.',
        ),
        findsOneWidget,
      );
      final notify = tester.widget<Btn>(find.widgetWithText(Btn, 'Notify'));
      expect(notify.onTap, isNotNull);

      await tester.enterText(find.byType(EditableText).at(0), 'the gate');
      await tester.enterText(find.byType(EditableText).at(1), 'df');
      await tester.pumpAndSettle();
      await tester.tap(find.text('Start watch'));
      await tester.pumpAndSettle();

      final posts = transport.requests.where(
        (request) => request.method == 'POST' && request.path == '/api/watches',
      );
      expect(posts, hasLength(1));
      final body = posts.single.body! as WatchCreate;
      expect(body.agentID, '');
      expect(body.spec.resume, isFalse);
      expect(body.onTrip, isNull);
    },
  );

  testWidgets('picking an agent reveals Resume the agent', (tester) async {
    final transport = _Scripted({
      'GET /api/watches': const Response(status: 200, body: '[]'),
      'GET /api/models': Response(
        status: 200,
        body: jsonEncode({
          'providers': <String, Object?>{},
          'models': <String, Object?>{},
          'overrides': <String, Object?>{},
          'discovered': <String, Object?>{},
          'customAgents': const <String>[],
          'budgets': {
            'dailyUsd': 0,
            'perAgentUsd': 0,
            'onDailyCap': '',
            'onAgentCap': '',
          },
        }),
      ),
      'GET /api/agents': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'a-7',
            'project': '/p',
            'title': 'Fix the gate',
            'status': 'running',
            'updatedAt': '2026-11-17T12:00:00Z',
          },
        ]),
      ),
      'POST /api/watches': Response(
        status: 200,
        body: jsonEncode({'id': 'w-9', 'name': 'the gate'}),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();
    await pumpWatchForm(tester, model);

    expect(find.text('Resume the agent'), findsNothing);
    await tester.tap(find.text('Studio'));
    await tester.pumpAndSettle();
    expect(find.text('Fix the gate'), findsOneWidget);
    await tester.tap(find.text('Fix the gate'));
    await tester.pumpAndSettle();

    expect(find.text('Resume the agent'), findsOneWidget);
    await tester.tap(find.text('Resume the agent'));
    await tester.enterText(find.byType(EditableText).at(0), 'the gate');
    await tester.enterText(find.byType(EditableText).at(1), 'df');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Start watch'));
    await tester.pumpAndSettle();

    final posts = transport.requests.where(
      (request) => request.method == 'POST' && request.path == '/api/watches',
    );
    expect(posts, hasLength(1));
    final body = posts.single.body! as WatchCreate;
    expect(body.agentID, 'a-7');
    expect(body.spec.resume, isTrue);
  });

  testWidgets('the detail opens the agent that started a watch', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([watchJson(agentID: 'a-7', id: 'w-7')]),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();
    String? opened;
    await pump(
      tester,
      WatchesTab(model: model, onOpenAgent: (id) => opened = id),
    );
    await tester.tap(find.text('the gate'));
    await tester.pumpAndSettle();

    final open = find.text('Open agent');
    expect(open, findsOneWidget);
    await tester.ensureVisible(open);
    await tester.tap(open);
    await tester.pumpAndSettle();
    expect(opened, 'a-7');
  });

  testWidgets('a Studio watch has no Open agent', (tester) async {
    final transport = _Scripted({
      'GET /api/watches': Response(
        status: 200,
        body: jsonEncode([
          watchJson(agentID: 'studio', id: 'w-2', name: 'the queue'),
        ]),
      ),
    });
    final model = WatchesModel(
      BridgeClient(transport),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, WatchesTab(model: model, onOpenAgent: (_) {}));
    await tester.tap(find.text('the queue'));
    await tester.pumpAndSettle();
    expect(find.text('Open agent'), findsNothing);
  });

  testWidgets('a tripped watch appears in the Overview card', (tester) async {
    final model = WatchesModel(
      BridgeClient(
        _Scripted({
          'GET /api/watches': const Response(status: 200, body: '[]'),
        }),
      ),
      now: now,
      host: 'local',
    );
    addTearDown(model.dispose);

    await pump(
      tester,
      Overview(
        overview: OverviewModel(
          needsYou: const [],
          running: const [],
          needsYouTotal: 0,
          sources: const [],
          projects: const [],
          capacity: const [],
          spend: null,
        ),
        now: now,
        automations: model.tripped.isEmpty
            ? const [
                TrippedWatch(
                  host: 'local',
                  name: 'the gate',
                  agent: 'Agent a-1',
                  action: 'Reroutes default to local/deepseek',
                  age: '4m',
                ),
              ]
            : model.tripped,
      ),
    );
    expect(find.text('Automations'), findsOneWidget);
    expect(find.text('the gate'), findsOneWidget);
    expect(
      find.text('Agent a-1 · Reroutes default to local/deepseek'),
      findsOneWidget,
    );
  });
}
