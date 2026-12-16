import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show
        ModelOverridesUpdate,
        ModelsConfig,
        ProviderKey,
        RoutingUpdate;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/models_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/connection_forms.dart';
import 'package:marshal_app/src/ui/settings/models_section.dart';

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

/// Settings' Models and routing section: a save goes to the user's global
/// config, a slot names a `provider/model`, an override is sparse, and a
/// provider's key is never read back.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// A global config with one provider, the default slot set, one override
  /// and one discovered model.
  Map<String, dynamic> configBody() => {
    'providers': {
      'anthropic': {
        'type': 'anthropic',
        'baseUrl': 'https://api.anthropic.com',
        'toolCalling': true,
        'hasKey': false,
        'keySource': 'none',
      },
    },
    'models': {'default': 'local/qwen3-coder'},
    'overrides': {
      'local/qwen3-coder': {'contextWindow': 131072, 'thinking': 'high'},
    },
    'discovered': {
      'local': [
        {
          'id': 'qwen3-coder',
          'contextWindow': 131072,
          'maxOutputTokens': 8192,
          'thinkingLevels': ['low', 'high'],
        },
      ],
    },
    'customAgents': <String>[],
    // The deprecated preset-era keys are still required by the contract
    // until M6 deletes them; the section never reads them.
    'presets': <String, dynamic>{},
    'profiles': <String, dynamic>{},
    'defaultProfile': '',
    'activePreset': '',
    'roles': <String>[],
    'budgets': {
      'dailyUsd': 5,
      'perAgentUsd': 2,
      'onDailyCap': 'warn',
      'onAgentCap': 'block',
    },
  };

  testWidgets('a slot saves to the global routing', (tester) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
      'PUT /api/models/routing': const Response(status: 200, body: '{}'),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));
    expect(find.text('Saved to your global config'), findsOneWidget);

    await tester.tap(find.text('Fast model'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('local/qwen3-coder'),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' && request.path == '/api/models/routing')
          request,
    ];
    expect(puts, hasLength(1));
    final body = puts.single.body! as RoutingUpdate;
    // Only the edited slot is written: a null leaves the others as they are.
    expect(body.fast, 'local/qwen3-coder');
    expect(body.default_, isNull);
    expect(
      model.items.firstWhere((row) => row.id == 'slot/fast').value,
      'local/qwen3-coder',
    );
  });

  testWidgets('a slot with no model of its own follows the default', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));

    expect(
      model.items.firstWhere((row) => row.id == 'slot/reviewer').shownValue,
      'Follows default',
    );
    expect(
      model.items.firstWhere((row) => row.id == 'slot/embedding').shownValue,
      'Not set',
    );
    expect(find.text('Follows default'), findsNWidgets(2));
  });

  testWidgets('an override keeps the tuning it does not edit', (tester) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
      'PUT /api/models/overrides': const Response(status: 200, body: '{}'),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));

    // The default slot shows the same ref as its value, so the last match is
    // the override row itself.
    await tester.tap(find.text('local/qwen3-coder').last);
    await tester.pumpAndSettle();
    await tester.enterText(
      find
          .descendant(
            of: find.byType(Sheet),
            matching: find.byType(EditableText),
          )
          .last,
      '0.2',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' && request.path == '/api/models/overrides')
          request,
    ];
    expect(puts, hasLength(1));
    final body = puts.single.body! as ModelOverridesUpdate;
    final tuned = body.overrides['local/qwen3-coder']!;
    // What the test did not touch is kept: thinking is still set, and the
    // context window the config held survives.
    expect(tuned.thinking, 'high');
    expect(tuned.contextWindow, 131072);
    expect(tuned.temperature, closeTo(0.2, 1e-9));
  });

  testWidgets('a key cannot be read back', (tester) async {
    const key = 'sk-live-never-shown';
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
      'PUT /api/models/providers/anthropic/key': const Response(
        status: 200,
        body: '{}',
      ),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));
    await tester.tap(find.text('anthropic key'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(EditableText), key);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.path == '/api/models/providers/anthropic/key') request,
    ];
    expect(puts, hasLength(1));
    expect((puts.single.body! as ProviderKey).key, key);

    // Nothing on screen, and nothing the model holds, is the key again.
    expect(find.textContaining(key), findsNothing);
    expect(find.text('A key is stored'), findsOneWidget);
    for (final row in model.items) {
      expect(row.value.contains(key), isFalse);
      expect(row.description.contains(key), isFalse);
    }
  });

  testWidgets('the page is grouped as models, overrides, keys and spending', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));

    // The four labels, one each, over the rows that answer them.
    for (final label in ['MODELS', 'OVERRIDES', 'KEYS', 'SPENDING']) {
      expect(find.text(label), findsOneWidget, reason: label);
    }
    expect(find.byType(Rows), findsNWidgets(4));

    double top(String text) => tester.getTopLeft(find.text(text)).dy;
    expect(top('MODELS'), lessThan(top('Default model')));
    expect(top('Default model'), lessThan(top('OVERRIDES')));
    expect(top('OVERRIDES'), lessThan(top('KEYS')));
    expect(top('KEYS'), lessThan(top('anthropic key')));
    expect(top('anthropic key'), lessThan(top('SPENDING')));
    expect(top('SPENDING'), lessThan(top('Daily cap')));
  });

  testWidgets('a new override names the model it tunes before it can save', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
      'PUT /api/models/overrides': const Response(status: 200, body: '{}'),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, ModelsSection(model: model));
    await tester.tap(find.text('Add override'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Choose a model'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('local/qwen3-coder'),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' && request.path == '/api/models/overrides')
          request,
    ];
    expect(puts, hasLength(1));
    expect((puts.single.body! as ModelOverridesUpdate).overrides.keys, [
      'local/qwen3-coder',
    ]);
  });

  testWidgets('the first-run Models state offers Add provider', (tester) async {
    final body = configBody()..['providers'] = <String, dynamic>{};
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(body)),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    expect(model.hasProvider, isFalse);

    await pump(
      tester,
      ModelsSection(
        model: model,
        host: 'local',
        onAddProvider: (context) async {},
      ),
    );

    // No provider configured: the empty slots still make rows, and the
    // first-run state offers Add provider rather than Add override.
    expect(find.text('No provider is configured yet'), findsOneWidget);
    expect(find.text('Add provider'), findsOneWidget);
    expect(find.text('Add override'), findsNothing);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Add provider')).onTap,
      isNotNull,
    );
  });

  testWidgets('a configured host keeps Add override beside Add provider', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(
      tester,
      ModelsSection(
        model: model,
        host: 'studio',
        onAddProvider: (context) async {},
      ),
    );

    // Both are offered, and the first-run note is not shown.
    expect(find.text('Add provider'), findsOneWidget);
    expect(find.text('Add override'), findsOneWidget);
    expect(find.text('No provider is configured yet'), findsNothing);
  });

  testWidgets('a stale or read-only Models host disables Add provider', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/models': Response(status: 200, body: jsonEncode(configBody())),
    });
    final model = ModelsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(
      tester,
      ModelsSection(
        model: model,
        state: StateKind.stale,
        onAddProvider: (context) async {},
      ),
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Add provider')).onTap,
      isNull,
    );
    expect(find.text('Add override'), findsOneWidget);

    // A fixture has no bridge, so nothing can be written.
    final fixture = ModelsModel.fixture(ModelsConfig.fromJson(configBody()));
    addTearDown(fixture.dispose);
    await pump(
      tester,
      ModelsSection(
        model: fixture,
        onAddProvider: (context) async {},
      ),
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Add provider')).onTap,
      isNull,
    );
  });

  testWidgets('a provider added from Models is discovered and its catalog read '
      'again', (tester) async {
    final bridge = _SetupBridge(configBody())
      ..probeModels = [
        {'id': 'qwen3-coder', 'contextWindow': 131072},
      ];
    final model = ModelsModel(BridgeClient(bridge));
    final connections = ConnectionsModel(BridgeClient(bridge), host: 'local');
    addTearDown(model.dispose);
    addTearDown(connections.dispose);
    await model.load();
    await connections.load();

    await pump(
      tester,
      ModelsSection(
        model: model,
        host: 'local',
        onAddProvider: (context) => showProviderSheet(
          context,
          connections,
          host: 'local',
          onChanged: () => unawaited(model.load()),
        ),
      ),
    );
    await tester.tap(find.text('Add provider'));
    await tester.pumpAndSettle();
    expect(find.text('On local'), findsOneWidget);

    await tester.enterText(find.widgetWithText(Field, 'Name'), 'lmstudio');
    await tester.pump();
    await tester.tap(find.text('Save and discover models'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // The Models rows read the host again: the new key row is there, the
    // discovered model is offered, and the default slot is unchanged.
    expect(
      model.items.any(
        (row) => row.kind == ModelRowKind.key && row.subject == 'lmstudio',
      ),
      isTrue,
    );
    expect(
      model.items.firstWhere((row) => row.id == 'slot/default').value,
      'local/qwen3-coder',
    );
    expect(
      model.choices.any((choice) => choice.ref == 'lmstudio/qwen3-coder'),
      isTrue,
    );

    // The Factory handoff picker reads the same host's config anew, so the
    // new model is offered without a restart and the slots stay as chosen.
    final handoff = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: ModelsConfig.fromJson(bridge.config),
    );
    expect(
      handoff.models.any((choice) => choice.ref == 'lmstudio/qwen3-coder'),
      isTrue,
    );
    expect(handoff.defaultModel, 'local/qwen3-coder');
  });
}

/// A bridge that keeps the provider its create wrote, so the next read of the
/// config returns it and the discovered models its probe reported.
class _SetupBridge implements Transport {
  /// [body] is the document a configured host answers: its providers and
  /// discovered lists are rebuilt as typed maps, so a create can add to them.
  _SetupBridge(Map<String, dynamic> body)
    : config = <String, dynamic>{
        ...body,
        'providers': <String, dynamic>{
          for (final entry in (body['providers'] as Map).entries)
            entry.key as String: <String, dynamic>{
              ...(entry.value as Map).cast<String, dynamic>(),
            },
        },
        'discovered': <String, dynamic>{
          for (final entry in (body['discovered'] as Map).entries)
            entry.key as String: <Map<String, dynamic>>[
              for (final model in entry.value as List)
                <String, dynamic>{...(model as Map).cast<String, dynamic>()},
            ],
        },
      };

  /// The config the bridge answers, mutated by a create and by a probe's
  /// discovery, so the reads after them say what the host holds now.
  final Map<String, dynamic> config;
  List<Map<String, dynamic>> probeModels = const [];
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    switch (key) {
      // The Connections model reads the host's repositories and credentials
      // beside its config: the list it refreshes after a create carries all
      // three.
      case 'GET /api/repos':
      case 'GET /api/credentials':
        return const Response(status: 200, body: '[]');
      case 'GET /api/models':
        return Response(status: 200, body: jsonEncode(config));
      case 'POST /api/models/providers':
        final body =
            jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;
        final name = body['name'] as String;
        final providers = config['providers'] as Map<String, dynamic>;
        if (providers.containsKey(name)) {
          return Response(
            status: 409,
            body: jsonEncode({
              'error': 'provider "$name" already exists',
              'code': 'provider_exists',
            }),
          );
        }
        providers[name] = {
          'type': body['type'],
          'baseUrl': body['baseUrl'],
          'toolCalling': body['toolCalling'] == true,
          'hasKey': body['apiKey'] != null,
          'keySource': body['apiKey'] != null ? 'config' : 'none',
        };
        return Response(
          status: 201,
          body: jsonEncode({'name': name, 'provider': providers[name]}),
        );
      case 'POST /api/models/probe':
        final body =
            jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;
        final name = body['name'] as String;
        final discovered = config['discovered'] as Map<String, dynamic>;
        if (probeModels.isNotEmpty) {
          discovered[name] = <Map<String, dynamic>>[
            for (final model in probeModels) {...model},
          ];
        }
        return Response(
          status: 200,
          body: jsonEncode({'models': probeModels}),
        );
    }
    return Response(
      status: 404,
      body: jsonEncode({'error': 'no route $key'}),
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
