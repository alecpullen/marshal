import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/order_model.dart';

import '../support/inference.dart';

const _ollama = 'ollama-cloud/deepseek-v4.1-flash';
const _openscale = 'openscale.so/deepseek-v4.1-flash';
const _local = 'local/qwen3-coder';

/// The factory routes the Order tab reads and writes, over one stored set of
/// settings.
class _Bridge implements Transport {
  Map<String, dynamic> settings = inferenceSettings.toJson();
  var version = 1;

  /// The pools the project's defaults name, and whether reading them fails.
  Map<String, String> named = {
    'implementerPool': 'factory',
    'reviewerPool': 'reviews',
  };
  var defaultsFail = false;

  /// The status and words the next write is refused with.
  (int, String)? refuse;
  final writes = <Request>[];

  Map<String, dynamic> get _state => {
    'settings': settings,
    'slotLimit': 8,
    'effective': 2,
    'laneCeiling': 8,
    'etag': '"$version"',
  };

  @override
  Future<Response> send(Request request) async {
    final Object body;
    switch (request.path) {
      case '/api/factory/host-settings' when request.method == 'PUT':
        writes.add(request);
        final refused = refuse;
        refuse = null;
        if (refused != null) {
          return Response(
            status: refused.$1,
            body: jsonEncode({'error': refused.$2}),
          );
        }
        settings = jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;
        version++;
        body = _state;
      case '/api/factory/host-settings':
        body = _state;
      case '/api/models':
        body = inferenceModels.toJson();
      case '/api/factory/defaults':
        if (defaultsFail) return const Response(status: 500);
        body = {
          ...inferenceRouting().defaults.values.single.toJson(),
          'fields': {
            for (final e in named.entries)
              e.key: {'value': e.value, 'source': 'project'},
          },
        };
      default:
        return const Response(status: 404);
    }
    return Response(status: 200, body: jsonEncode(body));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  FactoryHostSettings get stored => FactoryHostSettings.fromJson(settings);

  FactoryProviderPool pool(String name) =>
      stored.providerPools!.firstWhere((p) => p.name == name);
}

void main() {
  late _Bridge bridge;
  late OrderModel model;

  setUp(() async {
    bridge = _Bridge();
    model = OrderModel(
      client: BridgeClient(bridge),
      host: 'local',
      projects: () => ['/home/u/marshal'],
    );
    await model.load();
  });
  tearDown(() => model.dispose());

  test('with no stated order the lists show the one the bridge follows', () {
    expect(model.order('high'), [_ollama, _openscale, _local]);
    expect(model.order('normal'), [_openscale, _local, _ollama]);
  });

  test('a move is written to both pools, and nothing else changes', () async {
    await model.move('high', 1, 0);
    final wanted = [_openscale, _ollama, _local];
    expect(bridge.pool('factory').orders!['high'], wanted);
    expect(bridge.pool('reviews').orders!['high'], wanted);
    expect(bridge.pool('factory').orders!.keys, ['high']);
    expect(bridge.writes.single.headers['If-Match'], '"1"');
    expect(bridge.stored.lanes, 2);
    expect(bridge.stored.providerSpillPercent, 80);
    expect(bridge.stored.providerBudgets!.length, 3);
  });

  test('a stale write is not made and the settings are read again', () async {
    bridge
      ..refuse = (412, 'the settings changed')
      ..version = 4;
    await model.move('low', 0, 1);
    expect(bridge.pool('factory').orders, isNull);
    expect(model.note, contains('was not saved'));
    await model.setSpillPercent(60);
    expect(bridge.writes.last.headers['If-Match'], '"4"');
  });

  test('a refusal is shown in the bridge\'s words', () async {
    bridge.refuse = (
      400,
      'host settings provider pool "factory" has no provider for low priority',
    );
    await model.remove('low', 0);
    expect(model.refusal, contains('has no provider for low priority'));
  });

  test('never review takes this machine out of the reviewer pool', () async {
    expect(model.neverReviewsLocally, isFalse);
    await model.setNeverReviewLocally(true);
    expect(
      [for (final r in bridge.pool('reviews').routes) r.model],
      [_ollama, _openscale],
    );
    expect(bridge.pool('factory').routes.length, 3);
    expect(model.neverReviewsLocally, isTrue);
    await model.setNeverReviewLocally(false);
    expect(bridge.pool('reviews').routes.length, 3);
  });

  test('the rules are written one field at a time', () async {
    await model.setWaitForFullSpeed(true);
    await model.setFullSpeedTurns('openscale.so', 4);
    expect(bridge.stored.waitForFullSpeed, isTrue);
    expect(bridge.stored.providerBudgets!['openscale.so']!.fullSpeedTurns, 4);
    expect(bridge.stored.providerBudgets!['ollama-cloud']!.turns, 3);
  });

  test('one shared pool cannot drop this machine from reviews alone', () {
    final shared = orderFixture(
      routing: inferenceRouting(reviewerPool: 'factory'),
    );
    addTearDown(shared.dispose);
    expect(shared.neverReviewBlocked, contains('share one pool'));
    final none = orderFixture(routing: inferenceRouting(reviewerPool: ''));
    addTearDown(none.dispose);
    expect(none.neverReviewBlocked, contains('reviewer model'));
    expect(
      none.poolWords,
      'Only builds use this order. Reviews use each project\u2019s own '
      'reviewer.',
    );
    expect(shared.poolWords, 'Builds and reviews both use this order.');
  });

  test(
    'projects that arrive late are read, and nothing is edited before',
    () async {
      List<String>? projects;
      final changes = ValueNotifier(0);
      final late = OrderModel(
        client: BridgeClient(bridge),
        host: 'local',
        projects: () => projects,
        changes: changes,
      );
      addTearDown(late.dispose);
      await late.load();
      expect(late.loading, isTrue);
      expect(late.routing, isNull);
      await late.move('high', 1, 0);
      expect(bridge.writes, isEmpty);

      projects = ['/home/u/marshal'];
      changes.value++;
      await pumpEventQueue();
      expect(late.pools.choices, isEmpty);
      expect([for (final p in late.pools.reviewer) p.name], ['reviews']);
    },
  );

  test('a failed defaults read is said, and nothing is saved', () async {
    bridge.defaultsFail = true;
    await model.load();
    expect(model.unread, ['/home/u/marshal']);
    await model.move('high', 1, 0);
    expect(bridge.writes, isEmpty);
  });

  test('a host with no pool named offers the choice and writes one', () async {
    bridge.named = {};
    await model.load();
    expect(model.unread, isEmpty);
    expect(model.pools.choices, ['factory', 'reviews']);
    await model.move('high', 1, 0);
    expect(bridge.pool('factory').orders, isNotNull);
    expect(bridge.pool('reviews').orders, isNull);
  });

  test(
    'a real host: Normal is written to both pools and nothing else',
    () async {
      bridge
        ..settings =
            jsonDecode(jsonEncode(realHostSettings)) as Map<String, dynamic>
        ..named = {'implementerPool': 'by-priority', 'reviewerPool': 'reviews'};
      await model.load();
      expect(model.metered, ['ollama-cloud']);
      expect(model.spillPercent, 80);
      await model.move('normal', 1, 0);

      final sent = jsonDecode(
        jsonEncode(bridge.writes.single.body),
      ) as Map<String, dynamic>;
      for (final pool in sent['providerPools'] as List) {
        expect((pool as Map).remove('orders'), {
          'normal': [
            'ollama-cloud/deepseek-v4.1-flash:1214',
            'openscale.so/deepseek/deepseek-v4.1-flash',
          ],
        });
      }
      expect(sent, realHostSettings);
    },
  );
}
