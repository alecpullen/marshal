import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';

/// A transport that answers the usage route with [answer] and records what was
/// asked of it.
class Scripted implements Transport {
  Scripted(this.answer);

  /// One provider answer, or a status to fail with.
  Object answer;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final answer = this.answer;
    if (answer is int) {
      return Response(
        status: answer,
        body: jsonEncode({'error': 'the host did not answer'}),
      );
    }
    return Response(status: 200, body: jsonEncode(answer));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Map<String, dynamic> usageBody(List<Map<String, dynamic>> providers) => {
  'providers': providers,
};

Map<String, dynamic> providerBody({
  String provider = 'opencode-go',
  String? plan = 'Pro',
  List<Map<String, dynamic>>? windows,
  String observedAt = '2026-12-20T10:00:00Z',
}) => {
  'provider': provider,
  'plan': ?plan,
  'windows': ?windows,
  'observedAt': observedAt,
  'source': 'poll',
};

/// A model over [hosts] whose clients all answer [transport], with the clock
/// pinned at [now] and the timer inert unless [onTick] captures its tick.
ProviderUsageModel modelOn(
  Scripted transport, {
  List<String> hosts = const ['local'],
  DateTime Function()? now,
  void Function(void Function())? onTick,
}) {
  final model = ProviderUsageModel(
    clientFor: (_) => BridgeClient(transport),
    allHosts: () => hosts,
    now: now,
    timer: (every, tick) {
      onTick?.call(tick);
      return Timer(every, () {});
    },
  );
  addTearDown(model.dispose);
  return model;
}

void main() {
  final at = DateTime.utc(2026, 12, 20, 10, 5);

  test('a read on construction fills the answer', () async {
    final transport = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': '5 hours', 'used': 0.61},
          ],
        ),
      ]),
    );
    final model = modelOn(transport, now: () => at);

    await pumpEventQueue();

    expect(model.loaded, isTrue);
    expect(model.hosts, hasLength(1));
    expect(model.hosts.single.host, 'local');
    expect(model.hosts.single.answer!.providers, hasLength(1));
    expect(model.error, isNull);
    // The reading is fresh until ten minutes have passed.
    expect(model.stale, isFalse);
  });

  test(
    'a host listed after construction is read at once, and only once',
    () async {
      final transport = Scripted(
        usageBody([
          providerBody(
            windows: [
              {'label': 'week', 'used': 0.38},
            ],
          ),
        ]),
      );
      final hosts = <String>[];
      final listed = ValueNotifier(0);
      addTearDown(listed.dispose);
      final model = ProviderUsageModel(
        clientFor: (_) => BridgeClient(transport),
        allHosts: () => hosts,
        hostsChanged: listed,
        now: () => at,
        timer: (every, tick) => Timer(every, () {}),
      );
      await pumpEventQueue();
      expect(transport.requests, isEmpty);
      expect(model.fullest, isNull);

      hosts.add('local');
      listed.value++;
      await pumpEventQueue();
      expect(model.fullest!.fraction, 0.38);
      expect(transport.requests, hasLength(1));

      // The list notifies for a host's state too; that asks nothing.
      listed.value++;
      await pumpEventQueue();
      expect(transport.requests, hasLength(1));

      model.dispose();
      hosts.add('studio');
      listed.value++;
      await pumpEventQueue();
      expect(transport.requests, hasLength(1));
    },
  );

  test('the fullest window is the largest across hosts, and a limited one '
      'is a fault', () async {
    final local = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.95},
          ],
        ),
      ]),
    );
    final studio = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.5},
          ],
        ),
      ]),
    );
    final model = ProviderUsageModel(
      clientFor: (host) => BridgeClient(host == 'studio' ? studio : local),
      allHosts: () => const ['local', 'studio'],
      now: () => at,
      timer: (every, tick) => Timer(every, () {}),
    );
    addTearDown(model.dispose);
    await pumpEventQueue();

    expect(model.hosts.map((host) => host.host), ['local', 'studio']);
    expect(model.fullest!.fraction, 0.95);
    expect(model.fullest!.fault, isTrue);

    // A limited window is a fault however full it is.
    final limited = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.94, 'limited': true},
          ],
        ),
      ]),
    );
    final limitedModel = modelOn(limited, now: () => at);
    await pumpEventQueue();
    expect(limitedModel.fullest!.fraction, 0.94);
    expect(limitedModel.fullest!.fault, isTrue);

    // A window below 90% is not a fault.
    final calm = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.61},
          ],
        ),
      ]),
    );
    final calmModel = modelOn(calm, now: () => at);
    await pumpEventQueue();
    expect(calmModel.fullest!.fraction, 0.61);
    expect(calmModel.fullest!.fault, isFalse);
  });

  test('a failed read keeps the last answer', () async {
    final transport = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.95},
          ],
        ),
      ]),
    );
    final model = modelOn(transport, now: () => at);
    await pumpEventQueue();
    expect(model.fullest!.fraction, 0.95);

    transport.answer = 503;
    await model.read();

    expect(model.hosts.single.answer!.providers, hasLength(1));
    expect(model.fullest!.fraction, 0.95);
    expect(model.error, isNotNull);
  });

  test('a reading older than ten minutes is stale, and a timer tick reads '
      'again', () async {
    late void Function() tick;
    final transport = Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.3},
          ],
        ),
      ]),
    );
    final model = modelOn(
      transport,
      now: () => at,
      onTick: (callback) => tick = callback,
    );
    await pumpEventQueue();
    expect(transport.requests, hasLength(1));

    tick();
    await pumpEventQueue();
    expect(transport.requests, hasLength(2));

    // A reading observed twenty minutes before now is stale.
    transport.answer = usageBody([
      providerBody(
        windows: [
          {'label': 'week', 'used': 0.3},
        ],
        observedAt: at.subtract(const Duration(minutes: 20)).toIso8601String(),
      ),
    ]);
    final aged = modelOn(
      Scripted(
        usageBody([
          providerBody(
            windows: [
              {'label': 'week', 'used': 0.3},
            ],
            observedAt: at
                .subtract(const Duration(minutes: 20))
                .toIso8601String(),
          ),
        ]),
      ),
      now: () => at,
    );
    await pumpEventQueue();
    expect(aged.stale, isTrue);
    expect(model.stale, isFalse);
  });
}
