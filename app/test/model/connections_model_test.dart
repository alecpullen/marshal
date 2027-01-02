import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart'
    show BridgeFailure, BridgeUnreachable, Request, Response, Transport;
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// A models document as GET /api/models answers it, with the fast slot set so
/// a test can see whether a slot write left it alone.
String _modelsJson({String defaultSlot = ''}) => jsonEncode({
  'providers': {
    'local': {
      'type': 'ollama',
      'baseUrl': 'http://127.0.0.1:11434',
      'toolCalling': true,
      'hasKey': false,
      'keySource': 'none',
    },
  },
  'models': {'default': defaultSlot, 'fast': 'local/small'},
  'overrides': <String, dynamic>{},
  'discovered': <String, dynamic>{},
  'customAgents': <String>[],
  'budgets': {
    'dailyUsd': 0,
    'perAgentUsd': 0,
    'onDailyCap': 'pause',
    'onAgentCap': 'pause',
  },
});

/// A connections model over a fake bridge that answers the reads `load`
/// makes.
Future<(ConnectionsModel, FakeBridge)> _model({String defaultSlot = ''}) async {
  final box = await socketBridge();
  final bridge = box.bridge;
  bridge
    ..reply('GET', '/api/repos', const FakeReply(200, body: '[]'))
    ..reply('GET', '/api/credentials', const FakeReply(200, body: '[]'))
    ..reply(
      'GET',
      '/api/models',
      FakeReply(200, body: _modelsJson(defaultSlot: defaultSlot)),
    )
    ..reply('PUT', '/api/models/routing', const FakeReply(200, body: '{}'));
  final model = ConnectionsModel(BridgeClient(box.transport));
  await model.load();
  return (model, bridge);
}

void main() {
  group('credentialIDFor', () {
    test('a plain repository id gets -token', () {
      expect(credentialIDFor('acme-widgets'), 'acme-widgets-token');
    });

    test('a repository named by its path becomes one the bridge accepts', () {
      final id = credentialIDFor('/home/me/projects/app');
      expect(id, 'home-me-projects-app-token');
      expect(credentialIDProblem(id), isNull);
    });

    test('a long id is cut to 64 and still accepted', () {
      final id = credentialIDFor('/${'a' * 50}/${'b' * 50}');
      expect(id.length, lessThanOrEqualTo(64));
      expect(id, endsWith('-token'));
      expect(credentialIDProblem(id), isNull);
    });

    test('an id with nothing usable still gives a valid one', () {
      expect(credentialIDFor('///'), 'repository-token');
    });
  });

  test('credentialIDProblem names what the bridge refuses', () {
    expect(credentialIDProblem('a/b'), isNotNull);
    expect(credentialIDProblem('-leading'), isNotNull);
    expect(credentialIDProblem('x' * 65), isNotNull);
    expect(credentialIDProblem('ok.id_1-2'), isNull);
  });

  group('a repository\'s factory capability report', () {
    ConnectionsModel modelWith(ForgeCapabilityReport report) =>
        ConnectionsModel.fixture(
          repos: const [
            Repo(
              id: 'acme-widgets',
              url: 'https://git.example.com/acme/widgets.git',
              ownerID: 'o',
              forge: 'forgejo',
              apiBase: 'https://git.example.com/api/v1',
              credRef: 'tok',
            ),
          ],
          credentials: const [Credential(id: 'tok', kind: 'pat', set: true)],
          capabilities: {'acme-widgets': report},
        );

    test('says what the forge offers, and why a required one is missing', () {
      final model = modelWith(
        const ForgeCapabilityReport(
          forge: 'forgejo',
          product: 'Forgejo',
          version: '9.0.1',
          operations: [
            ForgeOperation(name: 'observe CI', supported: true, required: true),
            ForgeOperation(name: 'CI logs', supported: false, required: false),
            ForgeOperation(
              name: 'merge with head guard',
              supported: false,
              required: true,
              reason: 'merge is disabled',
            ),
          ],
        ),
      );
      addTearDown(model.dispose);
      final row = model.items.single;
      expect(row.description, contains('Forgejo 9.0.1'));
      expect(row.value, contains('1 of 3 operations'));
      expect(row.value, contains('missing merge with head guard'));
      expect(
        row.facts,
        contains(('API base', 'https://git.example.com/api/v1')),
      );
      expect(row.facts, contains(('Can', 'observe CI')));
      expect(
        row.facts,
        contains(('Cannot', 'merge with head guard — merge is disabled')),
      );
      // An optional operation's absence changes nothing, so it is not a fact.
      expect(row.facts, isNot(contains(('Cannot', 'CI logs — '))));
    });

    test('a forge that could not be asked is a reason, not a failure', () {
      final model = modelWith(
        const ForgeCapabilityReport(
          forge: 'gitea',
          error: 'gitea credential unavailable',
        ),
      );
      addTearDown(model.dispose);
      final row = model.items.single;
      expect(row.value, contains('The forge could not be asked'));
      expect(row.facts, contains(('Factory', 'gitea credential unavailable')));
    });

    test('the summary names every required operation the forge lacks', () {
      const report = ForgeCapabilityReport(
        forge: 'gitea',
        operations: [
          ForgeOperation(name: 'read', supported: true, required: true),
          ForgeOperation(name: 'draft', supported: true, required: true),
          ForgeOperation(name: 'merge', supported: false, required: true),
        ],
      );
      expect(report.summary, '2 of 3 operations · missing merge');
      expect(report.presentCount, 2);
    });
  });

  test('using a model sets only the default slot', () async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final (model, bridge) = await _model();
    addTearDown(model.dispose);

    // The write is followed by a re-read, which now answers the document the
    // bridge would hold afterwards.
    bridge.replyOnce(
      'GET',
      '/api/models',
      FakeReply(200, body: _modelsJson(defaultSlot: 'local/qwen3-8b')),
    );

    await model.useAsDefault('local', 'qwen3-8b');

    final writes = bridge.requests
        .where((r) => r.method == 'PUT' && r.uri == '/api/models/routing')
        .toList();
    expect(writes, hasLength(1));
    // Only the default slot is sent: the fast slot the document already
    // holds is a null here, and a null leaves a slot as it was.
    expect(jsonDecode(writes.single.body), {'default': 'local/qwen3-8b'});
    expect(model.defaultModel, 'local/qwen3-8b');
  });

  group('creating a provider', () {
    const localView = {
      'type': 'ollama',
      'baseUrl': 'http://127.0.0.1:11434',
      'toolCalling': true,
      'hasKey': false,
      'keySource': 'none',
    };
    const addedView = {
      'type': 'openai_compatible',
      'baseUrl': 'http://127.0.0.1:1234/v1',
      'toolCalling': true,
      'hasKey': true,
      'keySource': 'config',
      'headerNames': ['X-Wait-For-Slot'],
    };

    String modelsJson(Map<String, dynamic> providers) => jsonEncode({
      'providers': providers,
      'models': <String, dynamic>{},
      'overrides': <String, dynamic>{},
      'discovered': <String, dynamic>{},
      'customAgents': <String>[],
      'budgets': {
        'dailyUsd': 0,
        'perAgentUsd': 0,
        'onDailyCap': 'pause',
        'onAgentCap': 'pause',
      },
    });

    const request = ProviderCreate(
      name: 'lmstudio',
      type: 'openai_compatible',
      baseURL: 'http://127.0.0.1:1234/v1',
      apiKey: 'sk-1',
      headers: {'X-Wait-For-Slot': '1'},
      toolCalling: true,
    );

    test('one write carries the key and headers, then a re-read', () async {
      HttpOverrides.global = null;
      final (model, bridge) = await _model();
      addTearDown(model.dispose);
      bridge
        ..reply(
          'POST',
          '/api/models/providers',
          FakeReply(
            201,
            body: jsonEncode({'name': 'lmstudio', 'provider': addedView}),
          ),
        )
        ..replyOnce(
          'GET',
          '/api/models',
          FakeReply(
            200,
            body: modelsJson({'local': localView, 'lmstudio': addedView}),
          ),
        );

      final created = await model.createProvider(request);
      expect(created.name, 'lmstudio');

      final writes = bridge.requests
          .where((r) => r.method == 'POST' && r.uri == '/api/models/providers')
          .toList();
      expect(writes, hasLength(1));
      final body = jsonDecode(writes.single.body) as Map<String, dynamic>;
      // The key and the static header are in the one create.
      expect(body['apiKey'], 'sk-1');
      expect(body['headers'], {'X-Wait-For-Slot': '1'});
      // Nothing sent the key on its own.
      expect(bridge.requests.where((r) => r.uri.endsWith('/key')), isEmpty);
      // The row says what the host holds now, and carries neither the key
      // nor the header value.
      final row = model.items.firstWhere(
        (one) => one.isProvider && one.id == 'lmstudio',
      );
      expect(row.value, contains('Key stored'));
      expect(row.value.contains('sk-1'), isFalse);
      expect(row.value.contains('X-Wait-For-Slot'), isFalse);
      for (final fact in row.facts) {
        expect(fact.$2.contains('sk-1'), isFalse);
        expect(fact.$2.contains('X-Wait-For-Slot'), isFalse);
        expect(fact.$2, isNot('1'));
      }
    });

    test(
      'a duplicate name is a conflict that leaves the provider alone',
      () async {
        HttpOverrides.global = null;
        final (model, bridge) = await _model();
        addTearDown(model.dispose);
        bridge.reply(
          'POST',
          '/api/models/providers',
          const FakeReply(
            409,
            body:
                '{"error":"provider \\"local\\" already exists",'
                '"code":"provider_exists"}',
          ),
        );

        await expectLater(
          model.createProvider(
            const ProviderCreate(
              name: 'local',
              type: 'ollama',
              baseURL: 'https://other.example/v1',
            ),
          ),
          throwsA(isA<ProviderNameTaken>()),
        );
        // The existing provider is untouched: its own endpoint is still what it
        // holds, and nothing else was written.
        final row = model.items.single;
        expect(row.description, contains('http://127.0.0.1:11434'));
        expect(row.facts, contains(('Base URL', 'http://127.0.0.1:11434')));
        expect(
          bridge.requests.where(
            (r) => r.method != 'GET' && r.uri == '/api/models/providers',
          ),
          hasLength(1),
        );
      },
    );

    test(
      'a create whose answer was lost is reconciled, not rewritten',
      () async {
        final transport = _LostCreate();
        final model = ConnectionsModel(BridgeClient(transport));
        addTearDown(model.dispose);
        await model.load();

        await expectLater(
          model.createProvider(request),
          throwsA(isA<ProviderNameTaken>()),
        );
        // The create was attempted once, and the list was read again: the
        // host's own list said the name landed, so nothing wrote over it.
        expect(
          transport.requests.where(
            (r) => r.method == 'POST' && r.path == '/api/models/providers',
          ),
          hasLength(1),
        );
        expect(
          transport.requests.where(
            (r) => r.method == 'GET' && r.path == '/api/models',
          ),
          hasLength(2),
        );
        expect(transport.readAgain, isTrue);
      },
    );

    test('a lost answer that did not land keeps the create failure', () async {
      final transport = _LostCreate(landed: false);
      final model = ConnectionsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      await expectLater(
        model.createProvider(request),
        throwsA(isA<BridgeUnreachable>()),
      );
      // The list was still read to check, and the host did not hold it.
      expect(transport.readAgain, isTrue);
    });
  });

  group('a provider\'s plan reading', () {
    final now = DateTime.utc(2026, 12, 20, 10, 5);

    /// A models document with opencode-go configured beside the local provider.
    ModelsConfig planConfig() {
      final json = jsonDecode(_modelsJson()) as Map<String, dynamic>;
      (json['providers'] as Map<String, dynamic>)['opencode-go'] = {
        'type': 'opencode-go',
        'baseUrl': 'https://opencode.ai',
        'toolCalling': true,
        'hasKey': true,
        'keySource': 'config',
      };
      return ModelsConfig.fromJson(json);
    }

    test('a provider with two windows fills its connection\'s windows', () {
      final usage = ProviderUsageModel.fixture(
        hosts: [
          HostPlanUsage(
            host: 'local',
            answer: ProviderUsageAnswer(
              providers: [
                ProviderUsage(
                  provider: 'opencode-go',
                  plan: 'Pro',
                  observedAt: now
                      .subtract(const Duration(minutes: 4))
                      .toIso8601String(),
                  windows: [
                    UsageWindow(label: '5 hours', used: .61),
                    UsageWindow(label: 'week', used: .94),
                  ],
                  balances: [
                    UsageBalance(
                      label: 'included',
                      remaining: 72.5,
                      currency: 'USD',
                    ),
                  ],
                ),
              ],
            ),
          ),
        ],
        now: () => now,
      );
      addTearDown(usage.dispose);
      final model = ConnectionsModel.fixture(
        host: 'local',
        models: planConfig(),
        usage: usage,
      );
      addTearDown(model.dispose);

      final row = model.items.firstWhere((c) => c.id == 'opencode-go');
      expect(row.windows, hasLength(2));
      expect(row.windows[0].label, '5 hours');
      expect(row.windows[1].label, 'week');
      expect(row.balances, hasLength(1));
      expect(row.balances.single.remaining, 72.5);
      expect(row.usageAge, '4m');
    });

    test('a provider with no reading leaves an empty list rather than '
        'removing the connection', () {
      final usage = ProviderUsageModel.fixture(now: () => now);
      addTearDown(usage.dispose);
      final model = ConnectionsModel.fixture(
        host: 'local',
        models: planConfig(),
        usage: usage,
      );
      addTearDown(model.dispose);

      final row = model.items.firstWhere((c) => c.id == 'opencode-go');
      expect(row.windows, isEmpty);
      expect(row.balances, isEmpty);
      expect(row.usageAge, isNull);
      expect(row.usageError, isNull);
    });
  });

  group('a whole read', () {
    final now = DateTime.utc(2026, 12, 20, 10, 5);

    Map<String, dynamic> repoJson(String id, {String? credRef}) => {
      'id': id,
      'url': 'github.com/acme/$id',
      'ownerId': 'o',
      'forge': 'github',
      'credRef': ?credRef,
    };

    const credentialsJson = '[{"id":"tok","kind":"pat","set":true}]';

    /// A model wired to a usage model, so a reading landing mid-load is what
    /// the test can trigger.
    Future<(ConnectionsModel, FakeBridge, ProviderUsageModel)> heldModel({
      required String repos,
      bool holdCredentials = false,
      String? models,
      ProviderUsageModel? usage,
    }) async {
      HttpOverrides.global = null;
      final box = await socketBridge();
      final bridge = box.bridge;
      bridge
        ..reply('GET', '/api/repos', FakeReply(200, body: repos))
        ..reply(
          'GET',
          '/api/models',
          FakeReply(200, body: models ?? _modelsJson()),
        );
      if (holdCredentials) {
        bridge
          ..reply(
            'GET',
            '/api/credentials',
            FakeReply(200, body: credentialsJson),
          )
          ..replyOnce(
            'GET',
            '/api/credentials',
            FakeReply(
              200,
              body: credentialsJson,
              delay: const Duration(milliseconds: 500),
            ),
          );
      } else {
        bridge.reply(
          'GET',
          '/api/credentials',
          FakeReply(200, body: credentialsJson),
        );
      }
      final usageModel = usage ?? ProviderUsageModel.fixture(now: () => now);
      addTearDown(usageModel.dispose);
      final model = ConnectionsModel(
        BridgeClient(box.transport),
        host: 'local',
        usage: usageModel,
      );
      addTearDown(model.dispose);
      return (model, bridge, usageModel);
    }

    Future<void> waitForCredentials(FakeBridge bridge, int count) async {
      for (var i = 0; i < 200; i++) {
        final seen = bridge.requests
            .where((r) => r.method == 'GET' && r.uri == '/api/credentials')
            .length;
        if (seen >= count) return;
        await Future<void>.delayed(const Duration(milliseconds: 5));
      }
      fail('the credentials request never reached the bridge');
    }

    test('a usage reading after a whole read rebuilds the rows', () async {
      final json = jsonDecode(_modelsJson()) as Map<String, dynamic>;
      (json['providers'] as Map<String, dynamic>)['opencode-go'] = {
        'type': 'opencode-go',
        'baseUrl': 'https://opencode.ai',
        'toolCalling': true,
        'hasKey': true,
        'keySource': 'config',
      };
      final heldUsage = _HeldUsage();
      final usage = ProviderUsageModel(
        clientFor: (_) => BridgeClient(heldUsage),
        allHosts: () => const ['local'],
        now: () => now,
        timer: (every, _) => Timer(every, () {}),
      );
      final (model, _, _) = await heldModel(
        repos: jsonEncode([repoJson('acme', credRef: 'tok')]),
        models: jsonEncode(json),
        usage: usage,
      );
      await model.load();
      final before = model.items.firstWhere((c) => c.id == 'opencode-go');
      expect(before.windows, isEmpty);

      heldUsage.release({
        'providers': [
          {
            'provider': 'opencode-go',
            'plan': 'Pro',
            'observedAt': now
                .subtract(const Duration(minutes: 4))
                .toIso8601String(),
            'windows': [
              {'label': 'week', 'used': 0.94},
            ],
          },
        ],
      });
      await pumpEventQueue();

      final after = model.items.firstWhere((c) => c.id == 'opencode-go');
      expect(after.windows, hasLength(1));
      expect(after.usageAge, '4m');
    });

    test('a usage reading during the first load draws no rows', () async {
      final (model, bridge, usage) = await heldModel(
        repos: jsonEncode([repoJson('acme', credRef: 'tok')]),
        holdCredentials: true,
      );
      final loading = model.load();
      await waitForCredentials(bridge, 1);
      await usage.read();

      expect(model.items, isEmpty);
      expect(model.loading, isTrue);

      await loading;
      expect(model.items, isNotEmpty);
    });

    test('a usage reading during a refresh keeps the last whole rows', () async {
      final (model, bridge, usage) = await heldModel(
        repos: jsonEncode([repoJson('acme', credRef: 'tok')]),
      );
      await model.load();
      expect(model.items, hasLength(2));

      // The next read changes the repository list and holds credentials:
      // between the two answers a usage reading lands.
      bridge
        ..reply(
          'GET',
          '/api/repos',
          FakeReply(
            200,
            body: jsonEncode([
              repoJson('acme', credRef: 'tok'),
              repoJson('other'),
            ]),
          ),
        )
        ..replyOnce(
          'GET',
          '/api/credentials',
          FakeReply(
            200,
            body: credentialsJson,
            delay: const Duration(milliseconds: 500),
          ),
        );
      final refresh = model.load();
      await waitForCredentials(bridge, 2);
      await usage.read();

      // The last whole rows are still there, credential and provider included,
      // and the half-read repository is not drawn.
      final acme = model.items.firstWhere((one) => !one.isProvider);
      expect(acme.value, isNot('No credential — cannot push'));
      expect(acme.credentialID, 'tok');
      expect(model.items.where((one) => one.isProvider), hasLength(1));
      expect(model.items.where((one) => one.id == 'other'), isEmpty);

      await refresh;
      expect(model.items.where((one) => one.id == 'other'), hasLength(1));
    });

    test('a refresh that fails half way keeps the last whole rows', () async {
      final (model, bridge, _) = await heldModel(
        repos: jsonEncode([repoJson('acme', credRef: 'tok')]),
      );
      await model.load();
      final before = model.items;

      // Repositories change, then the models read fails.
      bridge
        ..reply(
          'GET',
          '/api/repos',
          FakeReply(200, body: jsonEncode([repoJson('other')])),
        )
        ..reply(
          'GET',
          '/api/models',
          const FakeReply(500, body: '{"error":"the host did not answer"}'),
        );
      await model.load();

      expect(model.error, isNotNull);
      expect(model.items, hasLength(before.length));
      final acme = model.items.firstWhere((one) => !one.isProvider);
      expect(acme.id, 'acme');
      expect(acme.credentialID, 'tok');
      expect(acme.value, isNot('No credential — cannot push'));
      expect(model.items.where((one) => one.isProvider), hasLength(1));
      expect(model.items.where((one) => one.id == 'other'), isEmpty);
    });
  });

  group('a subscription provider', () {
    Future<(ConnectionsModel, FakeBridge)> modelFor(
      Map<String, Map<String, dynamic>> providers, {
      FakeReply Function()? templates,
      FakeReply Function()? signIn,
    }) async {
      final box = await socketBridge();
      final bridge = box.bridge;
      bridge
        ..reply('GET', '/api/repos', const FakeReply(200, body: '[]'))
        ..reply('GET', '/api/credentials', const FakeReply(200, body: '[]'))
        ..reply(
          'GET',
          '/api/models',
          FakeReply(
            200,
            body: jsonEncode({
              'providers': providers,
              'models': <String, dynamic>{},
              'overrides': <String, dynamic>{},
              'discovered': <String, dynamic>{},
              'customAgents': <String>[],
              'budgets': {
                'dailyUsd': 0,
                'perAgentUsd': 0,
                'onDailyCap': 'pause',
                'onAgentCap': 'pause',
              },
            }),
          ),
        )
        ..reply(
          'GET',
          '/api/models/templates',
          (templates ??
              () => FakeReply(
                200,
                body: jsonEncode([
                  {
                    'id': 'openai-codex',
                    'label': 'OpenAI (ChatGPT subscription)',
                    'type': 'openai_codex',
                    'baseUrl': 'https://chatgpt.com/backend-api',
                    'auth': 'oauth',
                    'toolCalling': true,
                  },
                ]),
              ))(),
        )
        ..reply(
          'PUT',
          '/api/models/providers',
          const FakeReply(200, body: '{}'),
        );
      if (signIn != null) {
        for (final name in ['codex-sub', 'openai-codex']) {
          bridge.reply('GET', '/api/models/providers/$name/sign-in', signIn());
        }
        bridge.reply(
          'DELETE',
          '/api/models/providers/codex-sub/sign-in',
          FakeReply(200, body: jsonEncode({'state': 'out', 'kept': 'file'})),
        );
      }
      final model = ConnectionsModel(BridgeClient(box.transport));
      await model.load();
      return (model, bridge);
    }

    Map<String, Map<String, dynamic>> codexProvider() => {
      'codex-sub': {
        'type': 'openai_codex',
        'baseUrl': 'https://chatgpt.com/backend-api',
        'toolCalling': true,
        'template': 'openai-codex',
        'auth': 'oauth',
        'hasKey': false,
        'keySource': 'none',
      },
    };

    test('a subscription that is signed out needs attention', () async {
      HttpOverrides.global = null;
      final (model, _) = await modelFor(
        codexProvider(),
        signIn: () =>
            FakeReply(200, body: jsonEncode({'state': 'out', 'kept': 'file'})),
      );
      addTearDown(model.dispose);
      final row = model.items.singleWhere((one) => one.id == 'codex-sub');
      expect(row.signIn?.state, 'out');
      expect(row.needsAttention, isTrue);
      expect(row.value, 'Signed out');
      expect(row.facts, contains(('Kept in', 'a private file')));
      expect(row.facts.any((fact) => fact.$1 == 'Key'), isFalse);
    });

    test('removing a subscription signs it out first', () async {
      HttpOverrides.global = null;
      final (model, bridge) = await modelFor(
        codexProvider(),
        signIn: () => FakeReply(
          200,
          body: jsonEncode({'state': 'in', 'kept': 'file', 'plan': 'plus'}),
        ),
      );
      addTearDown(model.dispose);
      await model.removeProvider('codex-sub');

      final writes = bridge.requests
          .where((r) => r.method != 'GET')
          .map((r) => '${r.method} ${r.uri}')
          .toList();
      expect(writes.first, 'DELETE /api/models/providers/codex-sub/sign-in');
      expect(writes.last, 'PUT /api/models/providers');

      // A sign-out that fails stops the removal and is shown.
      final box = await socketBridge();
      final failing = box.bridge
        ..reply('GET', '/api/repos', const FakeReply(200, body: '[]'))
        ..reply('GET', '/api/credentials', const FakeReply(200, body: '[]'))
        ..reply(
          'GET',
          '/api/models',
          FakeReply(
            200,
            body: jsonEncode({
              'providers': codexProvider(),
              'models': <String, dynamic>{},
              'overrides': <String, dynamic>{},
              'discovered': <String, dynamic>{},
              'customAgents': <String>[],
              'budgets': {
                'dailyUsd': 0,
                'perAgentUsd': 0,
                'onDailyCap': 'pause',
                'onAgentCap': 'pause',
              },
            }),
          ),
        )
        ..reply(
          'GET',
          '/api/models/templates',
          FakeReply(
            200,
            body: jsonEncode([
              {
                'id': 'openai-codex',
                'label': 'OpenAI (ChatGPT subscription)',
                'type': 'openai_codex',
                'auth': 'oauth',
              },
            ]),
          ),
        )
        ..reply(
          'GET',
          '/api/models/providers/codex-sub/sign-in',
          FakeReply(200, body: jsonEncode({'state': 'in', 'kept': 'file'})),
        )
        ..reply(
          'DELETE',
          '/api/models/providers/codex-sub/sign-in',
          const FakeReply(500, body: '{"error":"the host did not answer"}'),
        );
      final second = ConnectionsModel(BridgeClient(box.transport));
      addTearDown(second.dispose);
      await second.load();
      await expectLater(
        second.removeProvider('codex-sub'),
        throwsA(isA<BridgeFailure>()),
      );
      expect(
        failing.requests.where(
          (r) => r.method == 'PUT' && r.uri == '/api/models/providers',
        ),
        isEmpty,
      );
    });

    test('an older host offers no subscription', () async {
      HttpOverrides.global = null;
      final (model, _) = await modelFor(
        const {},
        signIn: () => const FakeReply(501, body: '{"error":"not found"}'),
      );
      addTearDown(model.dispose);
      expect(model.subscriptionsSupported, isFalse);
      expect(model.templates.single.subscription, isFalse);
      expect(model.items, isEmpty);
    });
  });
}

/// A transport whose create got no answer: the connection dropped on the way
/// back, and the host's own list says whether the profile landed.
class _LostCreate implements Transport {
  _LostCreate({this.landed = true});

  /// Whether the host holds the provider the lost create wrote.
  final bool landed;
  bool _probed = false;

  /// Whether the host's list was read after the lost answer.
  bool get readAgain => _probed;

  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    switch (key) {
      case 'GET /api/repos':
      case 'GET /api/credentials':
        return const Response(status: 200, body: '[]');
      case 'GET /api/models':
        if (requests.any(
          (r) => r.method == 'POST' && r.path == '/api/models/providers',
        )) {
          _probed = true;
        }
        return Response(
          status: 200,
          body: jsonEncode({
            'providers': {
              'local': {
                'type': 'ollama',
                'baseUrl': 'http://127.0.0.1:11434',
                'toolCalling': true,
                'hasKey': false,
                'keySource': 'none',
              },
              if (landed && _probed)
                'lmstudio': {
                  'type': 'openai_compatible',
                  'baseUrl': 'http://127.0.0.1:1234/v1',
                  'toolCalling': true,
                  'hasKey': true,
                  'keySource': 'config',
                },
            },
            'models': <String, dynamic>{},
            'overrides': <String, dynamic>{},
            'discovered': <String, dynamic>{},
            'customAgents': <String>[],
            'budgets': {
              'dailyUsd': 0,
              'perAgentUsd': 0,
              'onDailyCap': 'pause',
              'onAgentCap': 'pause',
            },
          }),
        );
      case 'POST /api/models/providers':
        throw const BridgeUnreachable();
    }
    return Response(status: 404, body: jsonEncode({'error': 'no route $key'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A usage route whose answer is held until the test releases it.
class _HeldUsage implements Transport {
  final _answer = Completer<Response>();

  void release(Map<String, Object?> body) =>
      _answer.complete(Response(status: 200, body: jsonEncode(body)));

  @override
  Future<Response> send(Request request) => _answer.future;

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
