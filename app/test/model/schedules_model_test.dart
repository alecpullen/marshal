import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/schedules_model.dart';
import 'package:marshal_app/src/model/section_model.dart';

/// A transport that answers canned routes and records what was asked, so a
/// model test exercises the client and its routes without a socket.
class _Scripted implements Transport {
  _Scripted(this._reply);

  /// `METHOD /route` to the answer it gets.
  final Response Function(Request request) _reply;

  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return _reply(request);
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Response _json(Object body, {int status = 200}) => Response(
  status: status,
  body: jsonEncode(body),
);

Map<String, Object?> _scheduleJson({
  String id = 's-1',
  String name = 'nightly gate',
  String recipe = 'gate',
  String? project = '/home/u/marshal',
  String? repoID,
  String? ref,
  Map<String, String>? inputs,
  String cron = '0 3 * * *',
  String? timezone,
  bool enabled = true,
  String? nextRun,
  String? lastRun,
  String? lastRunAgent,
  String? lastResult,
}) => {
  'id': id,
  'name': name,
  'recipe': recipe,
  'project': ?project,
  'repoId': ?repoID,
  'ref': ?ref,
  'inputs': ?inputs,
  'cron': cron,
  'timezone': ?timezone,
  'enabled': enabled,
  'nextRun': ?nextRun,
  'lastRun': ?lastRun,
  'lastRunAgent': ?lastRunAgent,
  'lastResult': ?lastResult,
  'ownerId': 'owner-1',
};

void main() {
  test('blank names the project it will run in and keeps no id', () {
    final schedule = SchedulesModel.blank(project: '/home/u/app');
    expect(schedule.project, '/home/u/app');
    expect(schedule.id, isEmpty);
    expect(schedule.name, isEmpty);
    expect(schedule.recipe, isEmpty);
    expect(schedule.cron, isEmpty);
    expect(schedule.enabled, isTrue);
  });

  test('blank with no project names none', () {
    final schedule = SchedulesModel.blank();
    expect(schedule.project, isNull);
    expect(schedule.id, isEmpty);
  });

  test('repos returns the registered repositories', () async {
    final transport = _Scripted(
      (_) => _json([
        {
          'id': 'acme/widgets',
          'url': 'https://example.com/acme/widgets.git',
          'ownerId': 'owner-1',
          'forge': 'github',
        },
      ]),
    );
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);

    final repos = await model.repos();

    expect(transport.requests.single.path, '/api/repos');
    expect(repos.map((repo) => repo.id), ['acme/widgets']);
  });

  test('a fixture section lists no repos', () async {
    final model = SchedulesModel.fixture(const <Schedule>[]);
    addTearDown(model.dispose);
    expect(await model.repos(), isEmpty);
  });

  test('runNow posts and reads the row the run updated', () async {
    var listed = 0;
    final transport = _Scripted((request) {
      if (request.method == 'POST' && request.path == '/api/schedules/s-1/run') {
        return _json({'agentId': 'a-9'}, status: 202);
      }
      if (request.method == 'GET' && request.path == '/api/schedules') {
        listed++;
        return _json([
          _scheduleJson(
            lastRun: listed >= 2 ? '2026-11-17T09:00:00Z' : null,
            lastRunAgent: listed >= 2 ? 'a-9' : null,
            lastResult: listed >= 2 ? 'running' : null,
          ),
        ]);
      }
      return Response(status: 404, body: '{"error":"no route"}');
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    expect(model.items.single.lastRun, isNull);

    await model.runNow(model.items.single);

    expect(
      transport.requests.where((request) => request.method == 'POST'),
      hasLength(1),
    );
    expect(model.items.single.lastRun, '2026-11-17T09:00:00Z');
    expect(model.items.single.lastRunAgent, 'a-9');
    expect(model.items.single.lastResult, 'running');
  });

  test('refreshIfLoaded reads again only when it was read', () async {
    var reads = 0;
    final transport = _Scripted((request) {
      if (request.method == 'GET' && request.path == '/api/schedules') {
        reads++;
        return _json([
          _scheduleJson(name: reads >= 2 ? 'renamed' : 'nightly gate'),
        ]);
      }
      return Response(status: 404, body: '{"error":"no route"}');
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);

    // A section nobody opened pays nothing for a schedules delta.
    await model.refreshIfLoaded();
    expect(reads, 0);

    await model.load();
    expect(reads, 1);
    await model.refreshIfLoaded();
    expect(reads, 2);
    expect(model.items.single.name, 'renamed');
  });

  test('refreshIfLoaded keeps an unsaved edit', () async {
    var reads = 0;
    final transport = _Scripted((request) {
      if (request.method == 'GET' && request.path == '/api/schedules') {
        reads++;
        return _json([
          _scheduleJson(name: reads >= 2 ? 'from the bridge' : 'nightly gate'),
        ]);
      }
      return Response(status: 404, body: '{"error":"no route"}');
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.edit(model.items.single);
    model.change(
      const Schedule(
        id: 's-1',
        name: 'my edit',
        recipe: 'gate',
        cron: '0 3 * * *',
        enabled: true,
        ownerID: 'owner-1',
      ),
    );
    expect(model.saveState, SaveState.dirty);

    await model.refreshIfLoaded();

    expect(model.items.single.name, 'from the bridge');
    expect(model.editing?.name, 'my edit');
    expect(model.saveState, SaveState.dirty);
  });

  test('an unedited detail follows its row when the list reads again', () async {
    var reads = 0;
    final transport = _Scripted((request) {
      if (request.method == 'GET' && request.path == '/api/schedules') {
        reads++;
        return _json([
          _scheduleJson(
            lastResult: reads >= 2 ? 'passed' : 'running',
          ),
        ]);
      }
      return Response(status: 404, body: '{"error":"no route"}');
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.edit(model.items.single);

    await model.refreshIfLoaded();

    expect(model.editing?.lastResult, 'passed');
    expect(model.saveState, SaveState.clean);
  });
}
