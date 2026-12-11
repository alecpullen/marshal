import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show ModelOverridesUpdate, ProviderKey, RoutingUpdate;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/models_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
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
    expect(
      (puts.single.body! as ModelOverridesUpdate).overrides.keys,
      ['local/qwen3-coder'],
    );
  });
}
