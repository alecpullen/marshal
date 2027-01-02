import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show ModelsConfig;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/connections_section.dart';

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

/// A scripted transport whose credentials answer waits until [hold] completes:
/// a read caught in the middle.
class _HeldCredentials extends _Scripted {
  _HeldCredentials(super.replies, {required this.hold});

  final Completer<void> hold;

  @override
  Future<Response> send(Request request) async {
    if (request.method == 'GET' && request.path == '/api/credentials') {
      await hold.future;
    }
    return super.send(request);
  }
}

/// Settings' Connections section (F7 decision 7): what a forge credential
/// permits, and what a provider answers when probed.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// A configuration with one provider and no presets.
  Map<String, dynamic> modelsBody() => {
    'providers': {
      'local': {
        'type': 'ollama',
        'baseUrl': 'http://127.0.0.1:11434',
        'toolCalling': true,
        'hasKey': false,
        'keySource': 'none',
      },
    },
    'models': <String, dynamic>{},
    'overrides': <String, dynamic>{},
    'discovered': <String, dynamic>{},
    'presets': <String, dynamic>{},
    'profiles': <String, dynamic>{},
    'customAgents': <String>[],
    'defaultProfile': 'default',
    'activePreset': '',
    'roles': ['implementer'],
    'budgets': {
      'dailyUsd': 0,
      'perAgentUsd': 0,
      'onDailyCap': 'warn',
      'onAgentCap': 'warn',
    },
  };

  testWidgets('no connection is said to need you while the page loads', (
    tester,
  ) async {
    final hold = Completer<void>();
    final transport = _HeldCredentials({
      'GET /api/repos': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'acme-widgets',
            'url': 'github.com/acme/widgets',
            'ownerId': 'o',
            'forge': 'github',
          },
        ]),
      ),
      'GET /api/credentials': const Response(status: 200, body: '[]'),
      'GET /api/models': Response(status: 200, body: jsonEncode(modelsBody())),
    }, hold: hold);
    final usage = ProviderUsageModel.fixture(
      now: () => DateTime.utc(2026, 12, 20),
    );
    addTearDown(usage.dispose);
    final model = ConnectionsModel(
      BridgeClient(transport),
      host: 'local',
      usage: usage,
    );
    addTearDown(model.dispose);
    unawaited(model.load());
    await tester.pump();
    // A usage reading lands while the credentials are still on their way.
    await usage.read();
    await pump(tester, ConnectionsSection(model: model));

    expect(find.textContaining('need you'), findsNothing);
    expect(find.textContaining('needs you'), findsNothing);
    expect(find.textContaining('No credential — cannot push'), findsNothing);
    expect(find.text('acme-widgets'), findsNothing);

    hold.complete();
    await tester.pumpAndSettle();
    expect(find.text('acme-widgets'), findsOneWidget);
    expect(find.textContaining('needs you'), findsOneWidget);
  });

  testWidgets('an ssh credential states its limits', (tester) async {
    final transport = _Scripted({
      'GET /api/repos': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'acme-widgets',
            'url': 'github.com/acme/widgets',
            'branch': 'main',
            'credRef': 'deploy',
            'ownerId': 'owner-1',
            'forge': 'github',
          },
        ]),
      ),
      'GET /api/credentials': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'deploy',
            'kind': 'ssh',
            'keyPath': '/home/u/.ssh/id_ed25519',
            'set': true,
          },
        ]),
      ),
      'GET /api/models': Response(status: 200, body: jsonEncode(modelsBody())),
    });
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ConnectionsSection(model: model));

    // The row says what an ssh key permits in one word, without opening
    // anything; the detail states what that word means.
    expect(find.textContaining('Push only'), findsOneWidget);

    await tester.tap(find.text('acme-widgets'));
    await tester.pumpAndSettle();

    expect(find.text('Can push to the repository'), findsOneWidget);
    expect(find.text('Cannot open pull requests'), findsOneWidget);
    expect(find.text('Cannot read checks'), findsOneWidget);
  });

  testWidgets('probe reports health', (tester) async {
    final transport = _Scripted({
      'GET /api/repos': const Response(status: 200, body: '[]'),
      'GET /api/credentials': const Response(status: 200, body: '[]'),
      'GET /api/models': Response(status: 200, body: jsonEncode(modelsBody())),
      'POST /api/models/probe': Response(
        status: 200,
        body: jsonEncode({
          'models': [
            {'id': 'qwen3-coder', 'contextWindow': 131072},
            {'id': 'llama3.3'},
          ],
        }),
      ),
    });
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ConnectionsSection(model: model));
    expect(find.text('No key · not probed'), findsOneWidget);

    await tester.tap(find.text('local'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Probe'));
    await tester.pumpAndSettle();

    // The probe asked the bridge, and its answer is in the detail and in the
    // row's health.
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'POST' && request.path == '/api/models/probe',
      ),
      hasLength(1),
    );
    expect(find.text('2 models'), findsOneWidget);
    expect(find.textContaining('qwen3-coder'), findsOneWidget);
    expect(model.items.single.value, 'No key · 2 models');
  });

  group('using a probed model', () {
    Map<String, dynamic> bodyWith({String defaultSlot = ''}) {
      final body = modelsBody();
      body['models'] = {if (defaultSlot.isNotEmpty) 'default': defaultSlot};
      return body;
    }

    Response probeAnswer() => Response(
      status: 200,
      body: jsonEncode({
        'models': [
          {'id': 'qwen3-coder'},
          {'id': 'llama3.3'},
        ],
      }),
    );

    Future<(ConnectionsModel, _Scripted)> openProbe(
      WidgetTester tester, {
      required String defaultSlot,
    }) async {
      final transport = _Scripted({
        'GET /api/repos': const Response(status: 200, body: '[]'),
        'GET /api/credentials': const Response(status: 200, body: '[]'),
        'GET /api/models': Response(
          status: 200,
          body: jsonEncode(bodyWith(defaultSlot: defaultSlot)),
        ),
        'POST /api/models/probe': probeAnswer(),
        'PUT /api/models/routing': const Response(status: 204, body: ''),
      });
      final model = ConnectionsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();
      await pump(tester, ConnectionsSection(model: model));
      await tester.tap(find.text('local'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Probe'));
      await tester.pumpAndSettle();
      return (model, transport);
    }

    testWidgets('one tap makes a probed model the default', (tester) async {
      final (_, used) = await openProbe(tester, defaultSlot: '');

      // Both models offer the action while the slot is empty.
      expect(find.text('Use as default'), findsNWidgets(2));

      await tester.tap(find.text('Use as default').first);
      await tester.pumpAndSettle();

      final writes = used.requests
          .where(
            (request) =>
                request.method == 'PUT' &&
                request.path == '/api/models/routing',
          )
          .toList();
      expect(writes, hasLength(1));
      expect(jsonDecode(jsonEncode(writes.single.body)), {
        'default': 'local/qwen3-coder',
      });
    });

    testWidgets('the default model says Default, and is not offered', (
      tester,
    ) async {
      await openProbe(tester, defaultSlot: 'local/llama3.3');

      expect(find.text('Default'), findsOneWidget);
      // The one model that is not the default still offers the action.
      expect(find.text('Use as default'), findsOneWidget);
    });

    testWidgets('replacing a default asks and names it', (tester) async {
      final (_, used) = await openProbe(tester, defaultSlot: 'local/llama3.3');

      await tester.tap(find.text('Use as default'));
      await tester.pumpAndSettle();

      // Nothing is written until the replacement is confirmed, and the
      // question names the model it replaces.
      expect(find.textContaining('instead of local/llama3.3'), findsOneWidget);
      expect(
        used.requests.where(
          (request) =>
              request.method == 'PUT' && request.path == '/api/models/routing',
        ),
        isEmpty,
      );

      await tester.tap(find.text('Use local/qwen3-coder'));
      await tester.pumpAndSettle();

      final writes = used.requests.where(
        (request) =>
            request.method == 'PUT' && request.path == '/api/models/routing',
      );
      expect(writes.single.body, isNotNull);
      expect(jsonDecode(jsonEncode(writes.single.body)), {
        'default': 'local/qwen3-coder',
      });
    });
  });

  group('adding a provider', () {
    Future<(ConnectionsModel, _Bridge)> openSheet(
      WidgetTester tester, {
      _Bridge? bridge,
      String host = 'local',
      StateKind? state,
    }) async {
      final fake = bridge ?? _Bridge();
      final model = ConnectionsModel(BridgeClient(fake), host: host);
      addTearDown(model.dispose);
      await model.load();
      await pump(tester, ConnectionsSection(model: model, state: state));
      await tester.tap(find.text('Add provider'));
      await tester.pumpAndSettle();
      return (model, fake);
    }

    Future<void> choose(
      WidgetTester tester,
      String anchor,
      String choice,
    ) async {
      await tester.tap(find.text(anchor));
      await tester.pumpAndSettle();
      await tester.tap(find.text(choice).last);
      await tester.pumpAndSettle();
    }

    testWidgets('Add provider is at the top and opens the one sheet', (
      tester,
    ) async {
      final seed = _Bridge()
        ..providers['local'] = {
          'type': 'ollama',
          'baseUrl': 'http://127.0.0.1:11434',
          'toolCalling': true,
          'hasKey': false,
          'keySource': 'none',
        };
      final (_, bridge) = await openSheet(tester, bridge: seed);

      // One action at the top; the footer offers the repository alone.
      expect(find.text('Add provider'), findsOneWidget);
      expect(find.text('Add a model provider'), findsNothing);
      expect(find.text('Connect a repository'), findsOneWidget);

      // The sheet names the host it applies to and offers the profile's
      // fields and the explicit auth choices.
      expect(find.text('On local'), findsOneWidget);
      expect(find.text('Name'), findsOneWidget);
      expect(find.text('Protocol'), findsOneWidget);
      expect(find.text('Base URL'), findsOneWidget);
      expect(find.text('Authentication'), findsOneWidget);
      expect(find.text('Save and discover models'), findsOneWidget);
      expect(bridge.sent('POST', '/api/models/providers'), isEmpty);
    });

    testWidgets(
      'a keyless local Ollama profile is created once and discovered',
      (tester) async {
        final bridge = _Bridge()
          ..probeModels = [
            {'id': 'qwen3-coder', 'contextWindow': 131072},
          ];
        await openSheet(tester, bridge: bridge);

        await tester.enterText(find.widgetWithText(Field, 'Name'), 'ollama');
        await choose(tester, 'OpenAI-compatible', 'Ollama');

        // Ollama's native local URL and no key: the key field is gone.
        expect(
          tester
              .widget<Field>(find.widgetWithText(Field, 'Base URL'))
              .controller!
              .text,
          'http://127.0.0.1:11434',
        );
        expect(find.text('No authentication'), findsOneWidget);
        expect(find.widgetWithText(Field, 'API key'), findsNothing);

        await tester.tap(find.text('Save and discover models'));
        await tester.pumpAndSettle();

        final create = bridge.sent('POST', '/api/models/providers').single;
        expect(create['name'], 'ollama');
        expect(create['type'], 'ollama');
        expect(create['baseUrl'], 'http://127.0.0.1:11434');
        expect(create['apiKey'], isNull);
        expect(create['apiKeyEnv'], isNull);
        expect(create['headers'], isNull);
        expect(create['toolCalling'], isTrue);

        // The daemon discovered the models on that provider, and the sheet
        // shows the IDs and closes.
        expect(bridge.sent('POST', '/api/models/probe').single, {
          'name': 'ollama',
        });
        expect(find.text('ollama is saved'), findsOneWidget);
        expect(find.text('1 model discovered'), findsOneWidget);
        expect(find.text('ollama/qwen3-coder'), findsOneWidget);
        expect(find.text('131072 tokens'), findsOneWidget);
        // The connection list was read again after the create.
        expect(bridge.count('GET', '/api/models'), 2);

        await tester.tap(find.text('Close'));
        await tester.pumpAndSettle();
        expect(find.text('Model providers'), findsOneWidget);
        expect(find.text('ollama'), findsOneWidget);
      },
    );

    testWidgets('the key is masked and one create carries key and headers', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..probeModels = [
          {'id': 'gpt-5'},
        ];
      final (model, _) = await openSheet(tester, bridge: bridge);

      await tester.enterText(find.widgetWithText(Field, 'Name'), 'openrouter');
      await tester.enterText(
        find.widgetWithText(Field, 'Base URL'),
        'https://openrouter.ai/api/v1',
      );
      await tester.enterText(
        find.widgetWithText(Field, 'API key'),
        'sk-secret-key',
      );
      final key = tester.widget<EditableText>(
        find.descendant(
          of: find.widgetWithText(Field, 'API key'),
          matching: find.byType(EditableText),
        ),
      );
      expect(key.obscureText, isTrue);
      expect(key.autocorrect, isFalse);
      expect(key.enableSuggestions, isFalse);

      // The advanced area holds tool calling and the static headers.
      expect(find.text('Header name'), findsNothing);
      await tester.tap(find.text('Advanced'));
      await tester.pumpAndSettle();
      expect(find.text('Tool calling'), findsOneWidget);
      await tester.tap(find.text('Add header'));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.widgetWithText(Field, 'Header name'),
        'X-Wait-For-Slot',
      );
      await tester.enterText(find.widgetWithText(Field, 'Header value'), '1');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      final create = bridge.sent('POST', '/api/models/providers').single;
      expect(create['apiKey'], 'sk-secret-key');
      expect(create['apiKeyEnv'], isNull);
      expect(create['headers'], {'X-Wait-For-Slot': '1'});

      // The key and header value leave the sheet the moment the host stored
      // them, and neither is drawn in the saved state or the list.
      expect(find.textContaining('sk-secret-key'), findsNothing);
      expect(find.textContaining('X-Wait-For-Slot'), findsNothing);
      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.textContaining('sk-secret-key'), findsNothing);
      for (final row in model.items) {
        expect(row.value.contains('sk-secret-key'), isFalse);
        expect(row.description.contains('sk-secret-key'), isFalse);
        expect(row.value.contains('X-Wait-For-Slot'), isFalse);
        expect(row.description.contains('X-Wait-For-Slot'), isFalse);
      }
    });

    testWidgets('a double click creates the provider once', (tester) async {
      final bridge = _Bridge()
        ..probeModels = [
          {'id': 'qwen3-coder'},
        ];
      await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();

      final button = find.text('Save and discover models');
      await tester.tap(button);
      await tester.tap(button);
      await tester.pumpAndSettle();

      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      expect(bridge.sent('POST', '/api/models/probe'), hasLength(1));
    });

    testWidgets('a failed create keeps the form open with what was typed', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..refuseCreate = 'base URL must be http or https'
        ..refuseCreateStatus = 400;
      await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.enterText(
        find.widgetWithText(Field, 'Base URL'),
        'ftp://x/v1',
      );
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      expect(bridge.sent('POST', '/api/models/probe'), isEmpty);
      expect(bridge.providers, isEmpty);
      expect(find.text('base URL must be http or https'), findsOneWidget);
      expect(find.text('lmstudio'), findsWidgets);
      expect(find.text('ftp://x/v1'), findsWidgets);
      expect(find.text('lmstudio is saved'), findsNothing);
    });

    testWidgets('a duplicate name links to its detail and writes nothing over '
        'it', (tester) async {
      final bridge = _Bridge();
      bridge.providers['lmstudio'] = {
        'type': 'openai_compatible',
        'baseUrl': 'http://127.0.0.1:1234/v1',
        'toolCalling': true,
        'hasKey': false,
        'keySource': 'none',
      };
      final (model, _) = await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.enterText(
        find.widgetWithText(Field, 'Base URL'),
        'https://other.example/v1',
      );
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      expect(bridge.sent('POST', '/api/models/probe'), isEmpty);
      expect(
        find.text('A provider named lmstudio already exists'),
        findsOneWidget,
      );
      expect(find.textContaining('untouched'), findsOneWidget);
      expect(find.text('lmstudio is saved'), findsNothing);
      // The existing provider's endpoint is still the one it had.
      expect(
        bridge.providers['lmstudio']!['baseUrl'],
        'http://127.0.0.1:1234/v1',
      );

      await tester.tap(find.text('Open lmstudio'));
      await tester.pumpAndSettle();
      expect(find.text('Remove provider'), findsOneWidget);
      expect(
        model.items.any((one) => one.isProvider && one.id == 'lmstudio'),
        isTrue,
      );
    });

    testWidgets('a lost create answer is reconciled against the host list', (
      tester,
    ) async {
      // The host stored the profile and the answer was lost on the way back:
      // the host's list says it landed, and nothing writes over it again.
      final bridge = _Bridge()..loseCreate = const BridgeUnreachable();
      bridge.providers['lmstudio'] = {
        'type': 'openai_compatible',
        'baseUrl': 'http://127.0.0.1:1234/v1',
        'toolCalling': true,
        'hasKey': true,
        'keySource': 'config',
      };
      await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.enterText(find.widgetWithText(Field, 'API key'), 'sk-1');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      // The list was read again: the create, then the reconciliation.
      expect(bridge.count('GET', '/api/models'), 2);
      expect(bridge.sent('POST', '/api/models/probe'), isEmpty);
      expect(
        find.text('A provider named lmstudio already exists'),
        findsOneWidget,
      );
      expect(find.textContaining('could not reach'), findsNothing);
    });

    testWidgets('a lost create answer that did not land keeps the form open', (
      tester,
    ) async {
      final bridge = _Bridge()..loseCreate = const BridgeUnreachable();
      await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      expect(bridge.count('GET', '/api/models'), 2);
      expect(find.textContaining('could not reach the daemon'), findsOneWidget);
      expect(find.text('Save and discover models'), findsOneWidget);
    });

    testWidgets('a failed discovery retries without rewriting the provider', (
      tester,
    ) async {
      final bridge = _Bridge()..probeError = 'connection refused';
      await openSheet(tester, bridge: bridge);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      // Saved and said so; the discovery failure is separate.
      expect(find.text('lmstudio is saved'), findsOneWidget);
      expect(find.text('Discovery failed: connection refused'), findsOneWidget);

      bridge
        ..probeError = null
        ..probeModels = [
          {'id': 'qwen3-coder'},
        ];
      await tester.tap(find.text('Retry discovery'));
      await tester.pumpAndSettle();

      // Retried discovery only: the provider was not written over.
      expect(bridge.sent('POST', '/api/models/providers'), hasLength(1));
      expect(bridge.sent('POST', '/api/models/probe'), hasLength(2));
      expect(find.text('1 model discovered'), findsOneWidget);
      expect(find.text('lmstudio/qwen3-coder'), findsOneWidget);
    });

    testWidgets('an empty discovery is reported apart from a failure', (
      tester,
    ) async {
      await openSheet(tester);
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(find.text('lmstudio is saved'), findsOneWidget);
      expect(find.textContaining('no model was discovered'), findsOneWidget);
      expect(find.textContaining('lmstudio/<model>'), findsOneWidget);
      expect(find.text('Retry discovery'), findsNothing);
      expect(find.textContaining('Discovery failed'), findsNothing);
    });

    testWidgets('a manually edited URL survives a protocol switch', (
      tester,
    ) async {
      await openSheet(tester);
      await tester.enterText(
        find.widgetWithText(Field, 'Base URL'),
        'https://box.ts.net/v1',
      );
      await tester.pump();
      await choose(tester, 'OpenAI-compatible', 'Ollama');

      expect(
        tester
            .widget<Field>(find.widgetWithText(Field, 'Base URL'))
            .controller!
            .text,
        'https://box.ts.net/v1',
      );
    });

    testWidgets('a named second host is where setup lands', (tester) async {
      final local = _Bridge();
      final studio = _Bridge()
        ..probeModels = [
          {'id': 'qwen3-coder'},
        ];
      final localModel = ConnectionsModel(BridgeClient(local), host: 'local');
      final studioModel = ConnectionsModel(
        BridgeClient(studio),
        host: 'studio',
      );
      addTearDown(localModel.dispose);
      addTearDown(studioModel.dispose);
      await localModel.load();
      await studioModel.load();
      await pump(tester, ConnectionsSection(model: studioModel));
      await tester.tap(find.text('Add provider'));
      await tester.pumpAndSettle();
      expect(find.text('On studio'), findsOneWidget);

      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(studio.sent('POST', '/api/models/providers'), hasLength(1));
      expect(studio.sent('POST', '/api/models/probe'), hasLength(1));
      expect(local.sent('POST', '/api/models/providers'), isEmpty);
      expect(local.sent('POST', '/api/models/probe'), isEmpty);
    });

    testWidgets('a host switch while typing keeps the input on its host', (
      tester,
    ) async {
      final local = _Bridge()
        ..probeModels = [
          {'id': 'qwen3-coder'},
        ];
      final studio = _Bridge();
      final localModel = ConnectionsModel(BridgeClient(local), host: 'local');
      final studioModel = ConnectionsModel(
        BridgeClient(studio),
        host: 'studio',
      );
      addTearDown(localModel.dispose);
      addTearDown(studioModel.dispose);
      await localModel.load();
      await studioModel.load();
      final host = ValueNotifier('local');
      tester.view.physicalSize = const Size(1200, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: ValueListenableBuilder<String>(
            valueListenable: host,
            builder: (context, name, _) => ConnectionsSection(
              model: name == 'local' ? localModel : studioModel,
            ),
          ),
        ),
      );
      await tester.tap(find.text('Add provider'));
      await tester.pumpAndSettle();
      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.pump();

      // The shell switches host behind the sheet: the sheet was opened on
      // local and stays there, and no input reaches studio.
      host.value = 'studio';
      await tester.pumpAndSettle();
      expect(find.text('On local'), findsOneWidget);

      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      expect(local.sent('POST', '/api/models/providers'), hasLength(1));
      expect(local.sent('POST', '/api/models/probe'), hasLength(1));
      expect(studio.sent('POST', '/api/models/providers'), isEmpty);
      expect(studio.sent('POST', '/api/models/probe'), isEmpty);
    });

    testWidgets('a stale or read-only host has no provider write action', (
      tester,
    ) async {
      // Stale: the rows stay visible, and the add is disabled.
      final bridge = _Bridge()
        ..providers['local'] = {
          'type': 'ollama',
          'baseUrl': 'http://127.0.0.1:11434',
          'toolCalling': true,
          'hasKey': false,
          'keySource': 'none',
        };
      final model = ConnectionsModel(BridgeClient(bridge), host: 'local');
      addTearDown(model.dispose);
      await model.load();
      await pump(
        tester,
        ConnectionsSection(model: model, state: StateKind.stale),
      );
      expect(find.text('local'), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Add provider')).onTap,
        isNull,
      );
      await tester.tap(find.text('Add provider'));
      await tester.pumpAndSettle();
      expect(find.text('On local'), findsNothing);
      expect(bridge.sent('POST', '/api/models/providers'), isEmpty);

      // Read-only: a fixture has no bridge, so adding is disabled too.
      final fixture = ConnectionsModel.fixture(
        host: 'local',
        models: ModelsConfig.fromJson(modelsBody()),
      );
      addTearDown(fixture.dispose);
      await pump(tester, ConnectionsSection(model: fixture));
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Add provider')).onTap,
        isNull,
      );
    });
  });

  group('connecting', () {
    Future<(_Bridge, ConnectionsModel)> open(
      WidgetTester tester, {
      _Bridge? bridge,
    }) async {
      final fake = bridge ?? _Bridge();
      final model = ConnectionsModel(BridgeClient(fake), host: 'local');
      addTearDown(model.dispose);
      await model.load();
      await pump(tester, ConnectionsSection(model: model));
      return (fake, model);
    }

    testWidgets('a repository with no credential says it cannot push', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
          'forge': 'github',
        });
      await open(tester, bridge: bridge);

      expect(find.text('No credential — cannot push'), findsOneWidget);
      expect(
        find.text('1 connection needs you. Open it to fix it.'),
        findsOneWidget,
      );
      expect(find.text('Repositories'), findsOneWidget);
    });

    testWidgets('connecting a repository registers it and lists it', (
      tester,
    ) async {
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();

      await tester.enterText(
        find.byType(EditableText).first,
        'https://github.com/acme/widgets.git',
      );
      await tester.pump();
      await tester.tap(find.text('Connect the repository'));
      await tester.pumpAndSettle();

      final posted = bridge.sent('POST', '/api/repos').single;
      expect(posted['id'], 'acme-widgets');
      expect(posted['forge'], 'github');
      // The sheet closed and the row is there, saying what is missing.
      expect(find.text('Connect the repository'), findsNothing);
      expect(find.text('acme-widgets'), findsOneWidget);
      expect(
        find.textContaining('No credential — cannot push'),
        findsOneWidget,
      );
    });

    testWidgets('choosing Gitea pre-fills the API base from the URL', (
      tester,
    ) async {
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byType(EditableText).first,
        'https://git.example.com/acme/widgets.git',
      );
      await tester.pump();

      await tester.tap(find.text('GitHub').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Gitea').first);
      await tester.pumpAndSettle();

      expect(find.text('API base'), findsOneWidget);
      // The suggestion is there, as the field's value and its hint.
      expect(find.text('https://git.example.com/api/v1'), findsWidgets);
      // Nothing was sent just by choosing a forge.
      expect(bridge.sent('POST', '/api/repos'), isEmpty);
    });

    testWidgets('choosing Forgejo sends the forge and its API base', (
      tester,
    ) async {
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byType(EditableText).first,
        'https://git.example.com/acme/widgets.git',
      );
      await tester.pump();
      await tester.tap(find.text('GitHub').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Forgejo').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Connect the repository'));
      await tester.pumpAndSettle();

      final posted = bridge.sent('POST', '/api/repos').single;
      expect(posted['forge'], 'forgejo');
      expect(posted['apiBase'], 'https://git.example.com/api/v1');
    });

    testWidgets('an API base that cannot parse is refused before sending', (
      tester,
    ) async {
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byType(EditableText).first,
        'https://git.example.com/acme/widgets.git',
      );
      await tester.pump();
      await tester.tap(find.text('GitHub').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Gitea').first);
      await tester.pumpAndSettle();

      // The URL, the name, then the API base.
      await tester.enterText(find.byType(EditableText).at(2), 'not a url');
      await tester.pump();
      await tester.tap(find.text('Connect the repository'));
      await tester.pumpAndSettle();

      expect(find.textContaining('The API base is a full URL'), findsOneWidget);
      expect(bridge.sent('POST', '/api/repos'), isEmpty);
      // Still open, holding what was typed.
      expect(find.text('Connect the repository'), findsOneWidget);
      expect(find.text('not a url'), findsOneWidget);
    });

    testWidgets('a repository says what its forge offers the factory', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'https://git.example.com/acme/widgets.git',
          'ownerId': 'o',
          'forge': 'forgejo',
          'apiBase': 'https://git.example.com/api/v1',
          'credRef': 'tok',
        })
        ..credentials.add({'id': 'tok', 'kind': 'pat', 'set': true})
        ..capability = {
          'forge': 'forgejo',
          'product': 'Forgejo',
          'version': '9.0.1',
          'operations': [
            {'operation': 'observe CI', 'supported': true, 'required': true},
            {
              'operation': 'merge with head guard',
              'supported': false,
              'required': true,
              'reason': 'merge is disabled',
            },
          ],
        };
      await open(tester, bridge: bridge);

      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();

      expect(find.textContaining('1 of 2 operations'), findsWidgets);
      expect(find.text('Forgejo 9.0.1'), findsWidgets);
      expect(
        find.text('merge with head guard — merge is disabled'),
        findsOneWidget,
      );
    });

    testWidgets('a pasted token is stored, then the repository uses it', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
          'forge': 'github',
          'branch': 'main',
        });
      await open(tester, bridge: bridge);

      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Choose a credential'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('A new credential'));
      await tester.pumpAndSettle();

      await tester.enterText(find.widgetWithText(Field, 'Token'), 'ghp_secret');
      await tester.pump();
      await tester.tap(find.text('Save credential'));
      await tester.pumpAndSettle();

      // The secret first, so the credential never points at nothing.
      expect(bridge.order, [
        'PUT /api/secrets/git/acme-widgets-token',
        'POST /api/credentials',
        'POST /api/repos',
      ]);
      expect(bridge.sent('PUT', '/api/secrets/git/acme-widgets-token').single, {
        'value': 'ghp_secret',
      });
      final credential = bridge.sent('POST', '/api/credentials').single;
      expect(credential['kind'], 'vault');
      expect(credential['ref'], 'vault:git/acme-widgets-token');
      // The repo was registered again whole: its branch survived.
      final repo = bridge.sent('POST', '/api/repos').single;
      expect(repo['credRef'], 'acme-widgets-token');
      expect(repo['branch'], 'main');
      // The detail reads what is true now, and the row no longer needs you.
      expect(find.text('Change credential'), findsOneWidget);
      expect(find.textContaining('needs you'), findsNothing);
    });

    testWidgets('the credential in use is ticked', (tester) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
          'forge': 'github',
          'credRef': 'tok',
        })
        ..credentials.addAll([
          {'id': 'tok', 'kind': 'pat', 'set': true},
          {'id': 'other', 'kind': 'pat', 'set': true},
        ]);
      await open(tester, bridge: bridge);

      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Change credential'));
      await tester.pumpAndSettle();

      final menu = tester.widget<Menu>(find.byType(Menu));
      final selected = [
        for (final choice in menu.choices)
          if (choice.selected) choice.name,
      ];
      expect(selected, ['tok']);
    });

    testWidgets('a new credential can be made while a repository is being '
        'connected', (tester) async {
      // A credential was once made only in a repository's detail, so a token
      // for a repository that was not connected yet became a secret with no
      // credential naming it: the connect sheet's list never showed it.
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();

      await tester.enterText(
        find.byType(EditableText).first,
        'https://git.example.com/acme/widgets.git',
      );
      await tester.pump();
      await tester.tap(find.text('None yet'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('A new credential'));
      await tester.pumpAndSettle();

      // The credential is stored before the repository exists, so no repo was
      // registered with it yet, and the name follows the repository's id.
      await tester.enterText(find.widgetWithText(Field, 'Token'), 'tok_1');
      await tester.pump();
      await tester.tap(find.text('Save credential'));
      await tester.pumpAndSettle();

      expect(bridge.order, [
        'PUT /api/secrets/git/acme-widgets-token',
        'POST /api/credentials',
      ]);
      expect(
        bridge.sent('POST', '/api/credentials').single['id'],
        'acme-widgets-token',
      );
      expect(find.text('acme-widgets-token'), findsOneWidget);

      await tester.tap(find.text('Connect the repository'));
      await tester.pumpAndSettle();

      final repo = bridge.sent('POST', '/api/repos').single;
      expect(repo['id'], 'acme-widgets');
      expect(repo['credRef'], 'acme-widgets-token');
    });

    testWidgets('a token just attached asks the forge again', (tester) async {
      // A repository with no credential could not be asked at all. Attaching
      // one must not leave its row and detail saying so: the report on file
      // was the answer to a question the missing token prevented.
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'https://git.example.com/acme/widgets.git',
          'ownerId': 'o',
          'forge': 'gitea',
          'apiBase': 'https://git.example.com/api/v1',
        })
        ..capabilityWithoutCredential = 'gitea credential unavailable';
      await open(tester, bridge: bridge);

      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();
      expect(find.textContaining('gitea credential unavailable'), findsWidgets);

      await tester.tap(find.text('Choose a credential'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('A new credential'));
      await tester.pumpAndSettle();
      await tester.enterText(find.widgetWithText(Field, 'Token'), 'gt_secret');
      await tester.pump();
      await tester.tap(find.text('Save credential'));
      await tester.pumpAndSettle();

      // The new token earned a real answer, so nothing still reports the
      // refusal the old one caused.
      expect(find.textContaining('gitea credential unavailable'), findsNothing);
      expect(find.textContaining('2 of 2 operations'), findsWidgets);
    });

    testWidgets('a repository named by its path suggests an id the bridge '
        'accepts', (tester) async {
      // A repository registered by its local path once made the form suggest
      // `/home/me/projects/app-token`, whose secret path held a `//`: the
      // daemon redirected it, and a browser read that as a sign-out.
      final bridge = _Bridge()
        ..repos.add({
          'id': '/home/me/projects/app',
          'url': '/home/me/projects/app',
          'ownerId': 'o',
        });
      await open(tester, bridge: bridge);

      await tester.tap(find.text('/home/me/projects/app'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Choose a credential'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('A new credential'));
      await tester.pumpAndSettle();

      await tester.enterText(find.widgetWithText(Field, 'Token'), 'ghp_secret');
      await tester.pump();
      await tester.tap(find.text('Save credential'));
      await tester.pumpAndSettle();

      expect(bridge.order, [
        'PUT /api/secrets/git/home-me-projects-app-token',
        'POST /api/credentials',
        'POST /api/repos',
      ]);
      expect(
        bridge.sent('POST', '/api/credentials').single['id'],
        'home-me-projects-app-token',
      );
    });

    testWidgets('an id the bridge would refuse is refused before anything is '
        'sent', (tester) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
          'forge': 'github',
        });
      await open(tester, bridge: bridge);

      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Choose a credential'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('A new credential'));
      await tester.pumpAndSettle();

      await tester.enterText(find.widgetWithText(Field, 'Name'), 'a/b');
      await tester.enterText(find.widgetWithText(Field, 'Token'), 'ghp_secret');
      await tester.pump();
      await tester.tap(find.text('Save credential'));
      await tester.pumpAndSettle();

      // Nothing reached the bridge, so no secret was left without a
      // credential naming it, and the form says why.
      expect(bridge.order, isEmpty);
      expect(find.textContaining('A credential id is 1 to 64'), findsOneWidget);
      expect(find.text('Save credential'), findsOneWidget);
    });

    testWidgets('the bridge\'s refusal stays with what was typed', (
      tester,
    ) async {
      final bridge = _Bridge()..refuse = 'id must be 1-64 letters';
      await open(tester, bridge: bridge);
      await tester.tap(find.text('Connect a repository').first);
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(EditableText).first, 'github.com/a/b');
      await tester.pump();
      await tester.tap(find.text('Connect the repository'));
      await tester.pumpAndSettle();

      expect(find.textContaining('id must be 1-64 letters'), findsOneWidget);
      // Still open, still holding the URL.
      expect(find.text('Connect the repository'), findsOneWidget);
      expect(find.text('github.com/a/b'), findsOneWidget);
    });

    testWidgets('removing a repository asks first, naming what is lost', (
      tester,
    ) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
        });
      await open(tester, bridge: bridge);
      await tester.tap(find.text('acme-widgets'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remove repository'));
      await tester.pumpAndSettle();

      expect(bridge.sent('DELETE', '/api/repos/acme-widgets'), isEmpty);
      expect(find.text('Remove acme-widgets?'), findsOneWidget);

      await tester.tap(find.text('Remove the repository'));
      await tester.pumpAndSettle();

      expect(bridge.sent('DELETE', '/api/repos/acme-widgets'), hasLength(1));
      expect(find.text('acme-widgets'), findsNothing);
    });

    testWidgets('the forms fit a phone at twice the text size', (tester) async {
      final bridge = _Bridge()
        ..repos.add({
          'id': 'acme-widgets',
          'url': 'github.com/acme/widgets',
          'ownerId': 'o',
        })
        ..providers['local'] = {
          'type': 'ollama',
          'baseUrl': 'http://127.0.0.1:11434',
          'toolCalling': true,
          'hasKey': false,
          'keySource': 'none',
        };
      final model = ConnectionsModel(BridgeClient(bridge));
      addTearDown(model.dispose);
      await model.load();
      tester.view.physicalSize = const Size(390, 800);
      tester.view.devicePixelRatio = 1;
      tester.platformDispatcher.textScaleFactorTestValue = 2;
      addTearDown(tester.view.reset);
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: ConnectionsSection(model: model),
        ),
      );

      // The connect sheet, the inline credential form and the provider forms.
      Future<void> press(String text) async {
        await tester.ensureVisible(find.text(text).first);
        await tester.pump();
        await tester.tap(find.text(text).first);
        await tester.pumpAndSettle();
      }

      await press('Connect a repository');
      expect(find.text('Connect the repository'), findsOneWidget);
      expect(tester.takeException(), isNull);
      Navigator.of(tester.element(find.byType(EditableText).first)).pop();
      await tester.pumpAndSettle();

      await press('acme-widgets');
      await press('Choose a credential');
      await press('A new credential');
      expect(find.text('Save credential'), findsOneWidget);
      expect(tester.takeException(), isNull);
      Navigator.of(tester.element(find.text('Save credential'))).pop();
      await tester.pumpAndSettle();

      await press('local');
      await press('Set key');
      expect(find.text('Save key'), findsOneWidget);
      expect(tester.takeException(), isNull);
      Navigator.of(tester.element(find.text('Save key'))).pop();
      await tester.pumpAndSettle();

      // The setup sheet, with its advanced area open, fits a phone too.
      await press('Add provider');
      expect(find.text('Save and discover models'), findsOneWidget);
      await press('Advanced');
      await press('Add header');
      expect(find.text('Remove header'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('a provider added appears in the list with its key stored', (
      tester,
    ) async {
      final (bridge, _) = await open(tester);
      await tester.tap(find.text('Add provider'));
      await tester.pumpAndSettle();

      await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
      await tester.enterText(find.widgetWithText(Field, 'API key'), 'sk-1');
      await tester.pump();
      await tester.tap(find.text('Save and discover models'));
      await tester.pumpAndSettle();

      final create = bridge.sent('POST', '/api/models/providers').single;
      expect(create['type'], 'openai_compatible');
      expect(create['baseUrl'], 'http://127.0.0.1:1234/v1');
      expect(create['apiKey'], 'sk-1');
      // The key went in the one create, never in a second request.
      expect(bridge.sent('PUT', '/api/models/providers/lmstudio/key'), isEmpty);

      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.text('Model providers'), findsOneWidget);
      expect(find.text('lmstudio'), findsOneWidget);
      expect(find.textContaining('sk-1'), findsNothing);
    });
  });

  group('a subscription provider', () {
    Map<String, dynamic> oauthModels() => {
      'providers': {
        'codex-sub': {
          'type': 'openai_codex',
          'baseUrl': 'https://chatgpt.com/backend-api',
          'toolCalling': true,
          'template': 'openai-codex',
          'auth': 'oauth',
          'hasKey': false,
          'keySource': 'none',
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
    };

    Future<(ConnectionsModel, _Scripted)> open(
      WidgetTester tester, {
      required String state,
      Response? signOutAnswer,
    }) async {
      final transport = _Scripted({
        'GET /api/repos': const Response(status: 200, body: '[]'),
        'GET /api/credentials': const Response(status: 200, body: '[]'),
        'GET /api/models': Response(
          status: 200,
          body: jsonEncode(oauthModels()),
        ),
        'GET /api/models/templates': Response(
          status: 200,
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
        ),
        'GET /api/models/providers/codex-sub/sign-in': Response(
          status: 200,
          body: jsonEncode({'state': state, 'kept': 'file', 'plan': 'plus'}),
        ),
        'DELETE /api/models/providers/codex-sub/sign-in':
            signOutAnswer ??
            Response(
              status: 200,
              body: jsonEncode({'state': 'out', 'kept': 'file'}),
            ),
        'PUT /api/models/providers': const Response(status: 204, body: ''),
      });
      final model = ConnectionsModel(BridgeClient(transport), host: 'local');
      addTearDown(model.dispose);
      await model.load();
      await pump(tester, ConnectionsSection(model: model));
      return (model, transport);
    }

    testWidgets('a signed out row offers to sign in again', (tester) async {
      await open(tester, state: 'out');
      expect(find.text('Signed out'), findsOneWidget);
      expect(find.text('Sign in again'), findsOneWidget);
      expect(find.text('Sign out'), findsNothing);
    });

    testWidgets('sign out asks first', (tester) async {
      final (_, transport) = await open(tester, state: 'in');

      await tester.tap(find.text('Sign out'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining(
          'Work that uses it waits until someone signs in again. This signs '
          'out on local only.',
        ),
        findsOneWidget,
      );
      expect(
        transport.requests.where(
          (request) =>
              request.method == 'DELETE' && request.path.endsWith('/sign-in'),
        ),
        isEmpty,
      );

      await tester.tap(find.text('Sign out').last);
      await tester.pumpAndSettle();
      expect(
        transport.requests.where(
          (request) =>
              request.method == 'DELETE' &&
              request.path == '/api/models/providers/codex-sub/sign-in',
        ),
        hasLength(1),
      );
    });

    testWidgets('a failed sign out from the row is shown', (tester) async {
      await open(
        tester,
        state: 'in',
        signOutAnswer: Response(
          status: 500,
          body: jsonEncode({'error': 'the host did not answer'}),
        ),
      );

      await tester.tap(find.text('Sign out'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Sign out').last);
      await tester.pumpAndSettle();

      expect(find.text('The sign-out did not finish'), findsOneWidget);
      expect(find.textContaining('the host did not answer'), findsOneWidget);

      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.text('Signed in'), findsNothing);
      expect(find.text('Sign out'), findsWidgets);
    });

    testWidgets('a subscription has no set key', (tester) async {
      await open(tester, state: 'in');
      await tester.tap(find.text('codex-sub'));
      await tester.pumpAndSettle();

      expect(find.text('Set key'), findsNothing);
      expect(find.text('Kept in'), findsOneWidget);
      expect(find.text('a private file'), findsOneWidget);
      expect(find.text('Plan'), findsOneWidget);
      expect(find.text('plus'), findsOneWidget);
      expect(find.text('Sign out'), findsWidgets);
      expect(find.text('Sign in again'), findsWidgets);
    });
  });
}

/// A bridge that keeps what it is told, so a write shows up in the next read.
class _Bridge implements Transport {
  final repos = <Map<String, dynamic>>[];
  final credentials = <Map<String, dynamic>>[];
  final providers = <String, Map<String, dynamic>>{};
  final discovered = <String, List<Map<String, dynamic>>>{};
  final order = <String>[];
  final _bodies = <String, List<Map<String, dynamic>>>{};

  /// What the repository's forge answers about the factory, or null for the
  /// two-operation default.
  Map<String, dynamic>? capability;

  /// When set, the capabilities route refuses while the repository has no
  /// credential, with these words: the state a token just clears.
  String? capabilityWithoutCredential;

  /// When set, every write is refused with this message.
  String? refuse;

  /// When set, the create route refuses with this message and status: a
  /// duplicate name is 409 with `code: provider_exists`.
  String? refuseCreate;
  int refuseCreateStatus = 400;

  /// When set, the create route throws this instead of answering: a create
  /// whose response was lost on the way back.
  Object? loseCreate;

  /// What a probe answers with, and whether it failed.
  List<Map<String, dynamic>> probeModels = const [];
  String? probeError;

  List<Map<String, dynamic>> sent(String method, String path) =>
      _bodies['$method $path'] ?? const [];

  /// How many requests reached [method] [path], reads included.
  int count(String method, String path) => _order(path, method);

  final _counts = <String, int>{};

  int _order(String path, String method) => _counts['$method $path'] ?? 0;

  Response _json(Object body, [int status = 200]) =>
      Response(status: status, body: jsonEncode(body));

  @override
  Future<Response> send(Request request) async {
    final key = '${request.method} ${request.path}';
    _counts[key] = (_counts[key] ?? 0) + 1;
    final raw = request.body;
    final body = raw == null
        ? null
        : jsonDecode(jsonEncode(raw)) as Map<String, dynamic>;
    if (request.method != 'GET') {
      order.add(key);
      (_bodies[key] ??= []).add(body ?? {});
      final message = refuse;
      if (message != null) return _json({'error': message}, 400);
    }
    switch (key) {
      case 'GET /api/repos':
        return _json(repos);
      case 'GET /api/credentials':
        return _json(credentials);
      case 'GET /api/models':
        return _json({
          'providers': providers,
          'models': <String, dynamic>{},
          'overrides': <String, dynamic>{},
          'discovered': discovered,
          'presets': <String, dynamic>{},
          'profiles': <String, dynamic>{},
          'customAgents': <String>[],
          'defaultProfile': 'default',
          'activePreset': '',
          'roles': <String>[],
          'budgets': {
            'dailyUsd': 0,
            'perAgentUsd': 0,
            'onDailyCap': 'warn',
            'onAgentCap': 'warn',
          },
        });
      case 'POST /api/repos':
        repos
          ..removeWhere((one) => one['id'] == body!['id'])
          ..add({...body!, 'ownerId': 'o'});
        return _json(repos.last);
      case 'GET /api/repos/acme-widgets/factory-capabilities':
        final repo = repos.firstWhere(
          (one) => one['id'] == 'acme-widgets',
          orElse: () => const {},
        );
        final refusal = capabilityWithoutCredential;
        if (refusal != null && ((repo['credRef'] as String?) ?? '').isEmpty) {
          return _json({'error': refusal}, 400);
        }
        return _json(
          capability ??
              {
                'forge': 'github',
                'operations': [
                  {
                    'operation': 'observe CI',
                    'supported': true,
                    'required': true,
                  },
                  {'operation': 'find', 'supported': true, 'required': true},
                ],
              },
        );
      case 'DELETE /api/repos/acme-widgets':
        repos.removeWhere((one) => one['id'] == 'acme-widgets');
        return const Response(status: 204, body: '');
      case 'POST /api/credentials':
        credentials
          ..removeWhere((one) => one['id'] == body!['id'])
          ..add({...body!, 'set': true});
        return _json(credentials.last);
      case 'PUT /api/models/providers':
        (body!['providers'] as Map).forEach((name, value) {
          if (value == null) {
            providers.remove(name);
          } else {
            providers[name as String] = {
              ...(value as Map<String, dynamic>),
              'hasKey': false,
              'keySource': 'none',
            };
          }
        });
        return const Response(status: 204, body: '');
      case 'POST /api/models/providers':
        final lost = loseCreate;
        if (lost != null) throw lost;
        final refusal = refuseCreate;
        if (refusal != null) {
          return _json({'error': refusal}, refuseCreateStatus);
        }
        final name = body!['name'] as String;
        if (providers.containsKey(name)) {
          return _json({
            'error': 'provider "$name" already exists',
            'code': 'provider_exists',
          }, 409);
        }
        final written = body['apiKey'];
        final env = body['apiKeyEnv'];
        final headers = body['headers'];
        final view = <String, dynamic>{
          'type': body['type'],
          'baseUrl': body['baseUrl'],
          'toolCalling': body['toolCalling'] == true,
          'hasKey': written != null,
          'keySource': written != null
              ? 'config'
              : env != null
              ? 'env'
              : 'none',
          'apiKeyEnv': ?env,
          if (headers is Map)
            'headerNames': [for (final key in headers.keys) key.toString()],
        };
        providers[name] = view;
        return _json({'name': name, 'provider': view}, 201);
      case 'POST /api/models/probe':
        final name = body?['name'] as String?;
        final error = probeError;
        if (error != null) {
          return _json({'models': <Map<String, dynamic>>[], 'error': error});
        }
        if (name != null && probeModels.isNotEmpty) {
          discovered[name] = [
            for (final model in probeModels) {...model},
          ];
        }
        return _json({'models': probeModels});
    }
    if (request.method == 'PUT') return const Response(status: 204, body: '');
    return _json({'error': 'no route $key'}, 404);
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
