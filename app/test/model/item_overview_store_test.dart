import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/item_overview_store.dart';

import '../support/fake_bridge.dart';
import '../support/overview_fixtures.dart';
import '../support/sockets.dart';
import 'support.dart';

const _path = '/api/factory/items/wo-overview/overview';

void main() {
  Future<(ModelFixture, ItemOverviewStore)> open() async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal')],
        factoryItems: [overviewItem(OverviewStage.review)],
      ),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    final store = ItemOverviewStore(
      host: 'local',
      id: 'wo-overview',
      factory: factory,
      now: fixture.clock.now,
    );
    addTearDown(store.dispose);
    return (fixture, store);
  }

  void answer(ModelFixture fixture, int status, [String? body]) =>
      fixture.bridges['local']!.reply(
        'GET',
        _path,
        FakeReply(
          status,
          body:
              body ?? jsonEncode(overviewAnswer(OverviewStage.review).toJson()),
        ),
      );

  test('a read that answers the same tells nobody', () async {
    final (fixture, store) = await open();
    answer(fixture, 200);
    var told = 0;
    store.addListener(() => told++);
    await store.load();
    await store.load();
    expect(store.status, ItemOverviewStatus.ready);
    expect(told, 1);
  });

  test('a failed refresh keeps the answer and calls it stale', () async {
    final (fixture, store) = await open();
    answer(fixture, 200);
    await store.load();
    answer(fixture, 500, '{"error":"the journal is busy"}');
    await store.load();
    expect(store.status, ItemOverviewStatus.stale);
    expect(store.view.data, isNotNull);
  });

  test('a failed first read is an error', () async {
    final (fixture, store) = await open();
    answer(fixture, 500, '{"error":"the journal is busy"}');
    await store.load();
    expect(store.status, ItemOverviewStatus.error);
  });

  test('a daemon without the route is unsupported', () async {
    final (fixture, store) = await open();
    answer(fixture, 404, '404 page not found');
    await store.load();
    expect(store.status, ItemOverviewStatus.unsupported);
  });

  test('an unknown item is a failure, not an old daemon', () async {
    HttpOverrides.global = null;
    final box = await socketBridge();
    box.bridge.reply(
      'GET',
      _path,
      const FakeReply(404, body: '{"error":"unknown factory item"}'),
    );
    await expectLater(
      BridgeClient(box.transport).factoryItemOverview('wo-overview'),
      throwsA(isA<BridgeFailure>()),
    );
  });
}
