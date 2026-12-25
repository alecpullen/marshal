import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

void main() {
  const closeOnly = FactoryCheckKey(
    kind: 'commit_status',
    name: 'Delete preview Worker',
    appID: 0,
  );

  test('adds the check and keeps the rest of the settings', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    final bridge = fixture.bridges['local']!;
    const json = {'content-type': 'application/json'};
    final stored = {
      'workspace': 'ws://published/alpha',
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {
        'targetBranch': 'main',
        'expectedChecks': [
          {'kind': 'commit_status', 'name': 'build', 'appId': 0},
        ],
        'checksNotWaited': [
          {'kind': 'commit_status', 'name': 'already', 'appId': 0},
        ],
      },
    };
    bridge
      ..reply(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: const {...json, 'etag': '"v1"'},
          body: jsonEncode(stored),
        ),
      )
      ..reply(
        'PUT',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: const {...json, 'etag': '"v2"'},
          body: jsonEncode(stored),
        ),
      );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.doNotWaitFor('local', '/home/u/alpha', closeOnly);

    final put = bridge.requests.singleWhere((r) => r.method == 'PUT');
    expect(put.headers['if-match'], '"v1"');
    final body = jsonDecode(put.body) as Map<String, dynamic>;
    expect(body['workspace'], 'ws://published/alpha');
    final defaults = body['factoryDefaults'] as Map<String, dynamic>;
    expect(defaults['targetBranch'], 'main');
    expect(defaults['expectedChecks'], [
      {'kind': 'commit_status', 'name': 'build', 'appId': 0},
    ]);
    expect(defaults['checksNotWaited'], [
      {'kind': 'commit_status', 'name': 'already', 'appId': 0},
      {'kind': 'commit_status', 'name': 'Delete preview Worker', 'appId': 0},
    ]);
  });

  test('a stale write is read again and tried once', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    final bridge = fixture.bridges['local']!;
    const json = {'content-type': 'application/json'};
    final stored = {
      'workspace': 'alpha',
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {'targetBranch': 'main'},
    };
    bridge
      ..reply(
        'GET',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: const {...json, 'etag': '"v1"'},
          body: jsonEncode(stored),
        ),
      )
      ..replyOnce(
        'PUT',
        '/api/projects/settings',
        const FakeReply(412, body: '{"error":"stale"}'),
      )
      ..reply(
        'PUT',
        '/api/projects/settings',
        FakeReply(
          200,
          headers: const {...json, 'etag': '"v2"'},
          body: jsonEncode(stored),
        ),
      );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    await factory.doNotWaitFor('local', '/home/u/alpha', closeOnly);

    final puts = bridge.requests.where((r) => r.method == 'PUT').toList();
    expect(puts, hasLength(2));
    final gets = bridge.requests
        .where(
          (r) =>
              r.method == 'GET' && r.uri.startsWith('/api/projects/settings'),
        )
        .toList();
    expect(gets, hasLength(2));
  });

  test('the rest of the settings survive an empty list removal', () {
    final settings = ProjectSettings.fromJson({
      'workspace': 'alpha',
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {'targetBranch': 'main'},
    });
    final json = ProjectSettings.fromJson(settings.toJson()).toJson();
    expect(json['workspace'], 'alpha');
    expect(
      (json['factoryDefaults'] as Map<String, dynamic>).containsKey(
        'checksNotWaited',
      ),
      isFalse,
    );
  });

  test('the list names the check it waits for', () {
    final now = DateTime.utc(2026, 12, 26, 12);
    final item = factoryItem(id: 'item-1', state: 'checking');
    final orders = buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'local',
      queueRows: [
        QueueRow(
          entry: FactoryQueueEntry.fromJson({
            'itemId': 'item-1',
            'lane': false,
            'waiting': 'ci',
          }),
          item: item,
          on: const [],
        ),
      ],
    ).allOrders;
    final status = FactoryItemStatus(
      itemID: 'item-1',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: now.toIso8601String(),
      waitingOn: 'checks',
      waitingSince: now.toIso8601String(),
      optionalCheck: const FactoryOptionalCheck(
        key: closeOnly,
        url: 'https://forge.example/owner/repo/actions/runs/12/jobs/34',
      ),
    );
    final rows = floorListGroups(
      orders,
      {('local', 'item-1'): status},
      FloorGrouping.waitingOn,
      now,
    ).expand((group) => group.rows);
    final row = rows.single;
    expect(row.group, FloorWaitGroup.checks);
    expect(
      row.nowLine,
      "Waiting for Delete preview Worker, which this project doesn't require",
    );
  });
}
