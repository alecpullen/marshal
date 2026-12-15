import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/plan_usage_model.dart';

/// A transport that answers the usage route with [answer] and records what was
/// asked of it.
class _Scripted implements Transport {
  _Scripted(this.answer);

  /// One provider answer, or a status to fail with.
  Object answer;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (answer is int) {
      return Response(
        status: answer as int,
        body: jsonEncode({'error': 'the host did not answer'}),
      );
    }
    return Response(status: 200, body: jsonEncode(answer));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// One provider's answer on the wire: `GET /api/models/usage`'s shape.
Map<String, dynamic> usageBody(List<Map<String, dynamic>> providers) => {
  'providers': providers,
};

Map<String, dynamic> providerBody({
  String provider = 'ollama-cloud',
  String? plan = 'Pro',
  List<Map<String, dynamic>>? windows,
  List<Map<String, dynamic>>? balances,
  int ageSeconds = 0,
  String? error,
}) => {
  'provider': provider,
  'plan': ?plan,
  'windows': ?windows,
  'balances': ?balances,
  'observedAt': '2026-12-13T08:00:00Z',
  'source': 'poll',
  'ageSeconds': ageSeconds,
  'error': ?error,
};

void main() {
  final at = DateTime.utc(2026, 12, 13, 8, 0);

  /// A model wired to [transport], with the clock pinned at [at].
  PlanUsageModel modelOn(
    _Scripted transport, {
    DateTime Function()? now,
    Duration every = planUsageRefreshEvery,
  }) => PlanUsageModel(
    (_) => BridgeClient(transport),
    now: now ?? () => at,
    pollEvery: every,
  );

  test('it holds each provider reading, per host', () async {
    final local = _Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': '5 hours', 'used': 0.72},
          ],
        ),
      ]),
    );
    final studio = _Scripted(
      usageBody([
        providerBody(
          provider: 'chatgpt',
          plan: 'plus',
          windows: [
            {'label': 'week', 'used': 0.25},
          ],
        ),
      ]),
    );
    final model = PlanUsageModel(
      (host) => BridgeClient(host == 'local' ? local : studio),
      now: () => at,
    );
    addTearDown(model.dispose);

    model.watch({'local', 'studio'});
    await pumpEventQueue();

    expect(model.hosts, ['local', 'studio']);
    expect(model.on('local').single.provider, 'ollama-cloud');
    expect(model.on('local').single.windows.single.label, '5 hours');
    expect(model.on('studio').single.windows.single.used, .25);
    expect(model.forProvider('studio', 'chatgpt')?.plan, 'plus');
  });

  test('a host that fails keeps its last reading, with the error', () async {
    final transport = _Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.4},
          ],
        ),
      ]),
    );
    final model = modelOn(transport);
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();
    expect(model.on('local').single.windows.single.used, .4);
    expect(model.on('local').single.error, isNull);

    // The same host now refuses.
    transport.answer = 503;
    await model.refresh();

    final held = model.on('local').single;
    expect(held.windows.single.used, .4, reason: 'the last good numbers stay');
    expect(held.error, 'the host did not answer');
  });

  test(
    'a provider\'s own error stays beside the numbers its host answers',
    () async {
      final transport = _Scripted(
        usageBody([
          providerBody(
            windows: [
              {'label': '5 hours', 'used': 0.99},
            ],
            // The bridge's sentence for the newest attempt at this provider
            // failing, with the last reading that succeeded beside it.
            error: 'the balance endpoint answered 429',
          ),
        ]),
      );
      final model = modelOn(transport);
      addTearDown(model.dispose);

      model.watch({'local'});
      await pumpEventQueue();

      // The host answered, so there is no host-level failure to speak for the
      // reading: the provider's own sentence has to survive the read.
      expect(
        model.on('local').single.error,
        'the balance endpoint answered 429',
      );
      expect(model.readings.single.error, 'the balance endpoint answered 429');
      expect(model.on('local').single.windows.single.used, .99);
    },
  );

  test('windows at or above 90% are the warnings', () async {
    final transport = _Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': '5 hours', 'used': 0.91},
            {'label': 'week', 'used': 0.2},
            {'label': 'month', 'used': 0.9},
          ],
        ),
      ]),
    );
    final model = modelOn(transport);
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();

    final warnings = model.warnings;
    expect(warnings.map((w) => w.window.label), ['5 hours', 'month']);
    expect(warnings.first.reading.provider, 'ollama-cloud');
    expect(warnings.first.reading.host, 'local');
  });

  test('nothing is read while no view is open', () async {
    final transport = _Scripted(usageBody([providerBody()]));
    final model = modelOn(transport);
    addTearDown(model.dispose);

    // Constructed and never watched: a Studio with no view of the plans makes
    // no request at all.
    await pumpEventQueue();
    expect(transport.requests, isEmpty);

    model.watch({'local'});
    await pumpEventQueue();
    expect(transport.requests, hasLength(1));

    // Closing the view stops the poll: no further read arrives.
    model.stop();
    final after = transport.requests.length;
    await model.refresh();
    expect(
      transport.requests,
      hasLength(after),
      reason: 'a closed scope reads nothing, even when asked',
    );
  });

  test('a provider with nothing to draw is not held', () async {
    final transport = _Scripted(
      usageBody([
        providerBody(provider: 'nothing-reported'),
        providerBody(
          provider: 'ollama-cloud',
          windows: [
            {'label': 'week', 'used': 0.1},
          ],
        ),
      ]),
    );
    final model = modelOn(transport);
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();

    expect(model.on('local').map((r) => r.provider), ['ollama-cloud']);
  });

  test('a balance reads as money, and only counts against a limit it is out '
      'of', () async {
    final transport = _Scripted(
      usageBody([
        providerBody(
          balances: [
            {
              'label': 'included',
              'remaining': 72.5,
              'allowance': 100,
              'currency': 'USD',
            },
            {'label': 'purchased', 'remaining': 25, 'currency': 'USD'},
          ],
        ),
      ]),
    );
    final model = modelOn(transport);
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();

    final balances = model.on('local').single.balances;
    expect(balances.first.words, 'Included \$72.50 of \$100');
    expect(balances.last.words, 'Purchased \$25');
    // A reading with balances and no window still draws: money left is a
    // reading, not an empty meter.
    expect(model.on('local').single.reports, isTrue);
    expect(model.warnings, isEmpty);
  });

  test('a reading goes stale at ten minutes, and its age is drawn before '
      'that', () async {
    final transport = _Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.5},
          ],
        ),
      ]),
    );
    var clock = at;
    final model = modelOn(transport, now: () => clock);
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();

    final fresh = model.on('local').single;
    expect(fresh.staleAt(clock), isFalse);
    expect(planAgeWords(fresh, clock), isNull);

    clock = at.add(const Duration(minutes: 4));
    expect(model.on('local').single.staleAt(clock), isFalse);
    expect(planAgeWords(model.on('local').single, clock), '4m');

    clock = at.add(const Duration(minutes: 10));
    expect(model.on('local').single.staleAt(clock), isTrue);
  });

  test('a window is labelled with its reset in the clock it is read at', () {
    final window = PlanWindow(
      label: '5 hours',
      used: .5,
      resetAt: DateTime(2026, 12, 13, 14),
    );
    expect(window.meterLabel(at), '5 hours · resets 14:00');
    // Another day names the day, so a reset is never mistaken for today's.
    expect(
      window.meterLabel(DateTime(2026, 12, 12, 9)),
      '5 hours · resets 13 Dec 14:00',
    );
  });

  test('an open view reads again on its own clock, and not twice at once', () async {
    // The numbers decision 1 fixes: a minute between reads, ten before a
    // reading is stale (U5).
    expect(planUsageRefreshEvery, const Duration(minutes: 1));
    expect(planUsageStaleAfter, const Duration(minutes: 10));

    final transport = _Scripted(
      usageBody([
        providerBody(
          windows: [
            {'label': 'week', 'used': 0.3},
          ],
        ),
      ]),
    );
    // A clock short enough to watch in a test: the same tick that reads once a
    // minute in the Studio.
    final model = modelOn(transport, every: const Duration(milliseconds: 20));
    addTearDown(model.dispose);

    model.watch({'local'});
    await pumpEventQueue();
    final first = transport.requests.length;
    expect(first, 1);

    await Future<void>.delayed(const Duration(milliseconds: 90));
    expect(
      transport.requests.length,
      greaterThan(first + 1),
      reason: 'an open view reads again each minute without being asked',
    );

    // Closing the view is what stops it.
    model.stop();
    await Future<void>.delayed(const Duration(milliseconds: 60));
    final stopped = transport.requests.length;
    await Future<void>.delayed(const Duration(milliseconds: 60));
    expect(transport.requests.length, stopped);
  });
}
