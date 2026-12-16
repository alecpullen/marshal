import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show ModelsConfig;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/models_model.dart';
import 'package:marshal_app/src/ui/factory/handoff_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/connection_forms.dart';
import 'package:marshal_app/src/ui/settings/models_section.dart';

/// Provider setup's acceptance journey (docs/studio-flutter/
/// provider-setup-design.md): a keyless local Ollama profile added from a
/// fresh Studio through Models and routing, and a hosted OpenAI-compatible
/// profile with a key and an inert custom header on a second host whose first
/// probe refuses and whose retry succeeds.
///
/// Both journeys run on a fixture host: no account, credential or endpoint is
/// real, the header is inert, and setup reaches the selected host alone. The
/// Factory picker is the handoff sheet's implementer model menu, reading the
/// host's config anew as `main.dart` does when it opens the sheet.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// The row the handoff sheet draws [field] in: its name, its source and its
  /// control.
  Finder row(String field) => find
      .ancestor(of: find.text(field).first, matching: find.byType(Column))
      .first;

  /// Opens the menu the handoff sheet draws for [field] and picks [choice],
  /// as a hand does: the control is what the test presses.
  Future<void> chooseField(
    WidgetTester tester,
    String field,
    String choice,
  ) async {
    final anchor = find.descendant(of: row(field), matching: find.byType(Btn));
    await tester.ensureVisible(anchor);
    await tester.pump();
    await tester.tap(anchor);
    await tester.pumpAndSettle();
    await tester.tap(find.text(choice).last);
    await tester.pumpAndSettle();
  }

  testWidgets('a fresh Studio adds a keyless local Ollama profile and the '
      'Factory picker sees its model', (tester) async {
    final host = _Host(_fresh());
    final models = ModelsModel(BridgeClient(host));
    final connections = ConnectionsModel(BridgeClient(host), host: 'local');
    addTearDown(models.dispose);
    addTearDown(connections.dispose);
    await models.load();
    await connections.load();

    await pump(
      tester,
      ModelsSection(
        model: models,
        host: 'local',
        onAddProvider: (context) => showProviderSheet(
          context,
          connections,
          host: 'local',
          onChanged: () => unawaited(models.load()),
        ),
      ),
    );

    // Models and routing is the first-run state: no provider is configured,
    // the empty slots still make the list nonempty, and Add provider is
    // offered beside the heading.
    expect(find.text('No provider is configured yet'), findsOneWidget);
    expect(find.text('Add override'), findsNothing);
    await tester.tap(find.text('Add provider'));
    await tester.pumpAndSettle();
    expect(find.text('On local'), findsOneWidget);

    // A keyless local Ollama profile: its native local URL, no key, and the
    // daemon discovers the models it answers with.
    host.probeModels = [
      {'id': 'qwen3-coder', 'contextWindow': 131072},
    ];
    await tester.enterText(find.widgetWithText(Field, 'Name'), 'ollama');
    await tester.tap(find.text('OpenAI-compatible'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Ollama').last);
    await tester.pumpAndSettle();
    expect(find.text('No authentication'), findsOneWidget);
    expect(find.widgetWithText(Field, 'API key'), findsNothing);
    await tester.tap(find.text('Save and discover models'));
    await tester.pumpAndSettle();
    expect(find.text('1 model discovered'), findsOneWidget);
    expect(find.text('ollama/qwen3-coder'), findsOneWidget);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // Setup changed no slot and wrote nothing but the create and the probe:
    // no routing, budget or Factory pool setting moved.
    expect(
      models.items.firstWhere((row) => row.id == 'slot/default').value,
      '',
    );
    expect(
      [for (final request in host.writes) '${request.method} ${request.path}'],
      ['POST /api/models/providers', 'POST /api/models/probe'],
    );

    // The Factory handoff picker reads the host's config anew: the discovered
    // model is offered in its implementer menu without a restart.
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: ModelsConfig.fromJson(host.config),
    );
    expect(choices.defaultModel, '');
    expect(choices.configuredProviders, {'ollama'});
    final handoff = HandoffModel(
      defaults: const ProjectDefaults(maxRounds: 3),
      projectRoot: '/home/u/marshal',
      title: 'Work item thread',
      plan: '## Task 1\nRead the item.\n',
      spec: 'Ship the work item thread.',
      choices: choices,
      create: (draft) async => throw StateError('the journey never approves'),
    );
    addTearDown(handoff.dispose);
    await pump(tester, handoffSheet(handoff));
    await tester.pump();

    await chooseField(tester, HandoffField.implementer, 'ollama/qwen3-coder');
    expect(handoff.valueOf(HandoffField.implementer), 'ollama/qwen3-coder');
    // Choosing a model for this pass wrote nothing: no slot and no Factory
    // setting changed.
    expect(
      [for (final request in host.writes) '${request.method} ${request.path}'],
      ['POST /api/models/providers', 'POST /api/models/probe'],
    );
  });

  testWidgets('a populated second host adds a hosted OpenAI-compatible '
      'profile, retries discovery and keeps its slots', (tester) async {
    final local = _Host(_populated());
    final studio = _Host(_populated());
    final localModels = ModelsModel(BridgeClient(local));
    final studioModels = ModelsModel(BridgeClient(studio));
    final studioConnections = ConnectionsModel(
      BridgeClient(studio),
      host: 'studio',
    );
    addTearDown(localModels.dispose);
    addTearDown(studioModels.dispose);
    addTearDown(studioConnections.dispose);
    await localModels.load();
    await studioModels.load();
    await studioConnections.load();
    // The other host's own read is all it has done: nothing the setup does
    // reaches it.
    final localRead = local.requests.length;

    await pump(
      tester,
      ModelsSection(
        model: studioModels,
        host: 'studio',
        onAddProvider: (context) => showProviderSheet(
          context,
          studioConnections,
          host: 'studio',
          onChanged: () => unawaited(studioModels.load()),
        ),
      ),
    );
    expect(find.text('Add override'), findsOneWidget);

    await tester.tap(find.text('Add provider'));
    await tester.pumpAndSettle();
    expect(find.text('On studio'), findsOneWidget);

    // A hosted OpenAI-compatible endpoint: a custom base URL, a write-only
    // key, and an inert static header beside tool calling.
    await tester.enterText(
      find.widgetWithText(Field, 'Name'),
      'openrouter',
    );
    await tester.enterText(
      find.widgetWithText(Field, 'Base URL'),
      'https://openrouter.ai/api/v1',
    );
    await tester.enterText(
      find.widgetWithText(Field, 'API key'),
      'sk-live-secret',
    );
    await tester.tap(find.text('Advanced'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add header'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(Field, 'Header name'),
      'X-Wait-For-Slot',
    );
    await tester.enterText(
      find.widgetWithText(Field, 'Header value'),
      'inert-1',
    );
    await tester.pump();

    // The first probe refuses: the provider is saved, the failure is said, and
    // Retry discovery is offered without rewriting it.
    studio.probeError = 'connection refused';
    await tester.tap(find.text('Save and discover models'));
    await tester.pumpAndSettle();
    expect(find.text('openrouter is saved'), findsOneWidget);
    expect(find.text('Discovery failed: connection refused'), findsOneWidget);
    expect(find.textContaining('sk-live-secret'), findsNothing);

    // The retry discovers the model and never writes the provider again.
    studio
      ..probeError = null
      ..probeModels = [
        {'id': 'gpt-5', 'contextWindow': 400000},
      ];
    await tester.tap(find.text('Retry discovery'));
    await tester.pumpAndSettle();
    expect(find.text('1 model discovered'), findsOneWidget);
    expect(find.text('openrouter/gpt-5'), findsOneWidget);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // Only the selected host was reached: the other host saw no request.
    expect(local.requests, hasLength(localRead));
    expect(local.writes, isEmpty);
    expect(
      [for (final request in studio.writes) '${request.method} ${request.path}'],
      [
        'POST /api/models/providers',
        'POST /api/models/probe',
        'POST /api/models/probe',
      ],
    );
    final create =
        jsonDecode(jsonEncode(studio.writes.first.body))
            as Map<String, dynamic>;
    expect(create['name'], 'openrouter');
    expect(create['apiKey'], 'sk-live-secret');
    expect(create['headers'], {'X-Wait-For-Slot': 'inert-1'});

    // The default slot is the one the host held, and the Factory picker reads
    // the selected host's config anew: its new model is offered and the slot
    // selections stay as they were.
    expect(
      studioModels.items.firstWhere((row) => row.id == 'slot/default').value,
      'local/qwen3-coder',
    );
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: ModelsConfig.fromJson(studio.config),
    );
    expect(choices.defaultModel, 'local/qwen3-coder');
    expect(choices.reviewerModel, 'local/qwen3-coder');
    expect(
      choices.models.map((choice) => choice.ref),
      contains('openrouter/gpt-5'),
    );
  });
}

/// One host the acceptance journeys drive: its config, its probe answers, and
/// every request it received, so a journey can assert what reached it.
class _Host implements Transport {
  _Host(this.config);

  /// The host's config document: every read answers it, and a create mutates
  /// it, so the next read says what the host holds now.
  final Map<String, dynamic> config;

  List<Map<String, dynamic>> probeModels = const [];
  String? probeError;
  final requests = <Request>[];

  /// Every write the host received, oldest first.
  Iterable<Request> get writes =>
      requests.where((request) => request.method != 'GET');

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    switch (key) {
      case 'GET /api/repos':
      case 'GET /api/credentials':
      case 'GET /api/models/templates':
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
        final headers = body['headers'];
        final view = <String, dynamic>{
          'type': body['type'],
          'baseUrl': body['baseUrl'],
          'toolCalling': body['toolCalling'] == true,
          'hasKey': body['apiKey'] != null,
          'keySource': body['apiKey'] != null ? 'config' : 'none',
          if (headers is Map)
            'headerNames': [
              for (final header in headers.keys) header.toString(),
            ],
        };
        providers[name] = view;
        return Response(
          status: 201,
          body: jsonEncode({'name': name, 'provider': view}),
        );
      case 'POST /api/models/probe':
        final body =
            jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;
        final name = body['name'] as String;
        final error = probeError;
        if (error != null) {
          return Response(
            status: 200,
            body: jsonEncode({
              'models': <Map<String, dynamic>>[],
              'error': error,
            }),
          );
        }
        final discovered = config['discovered'] as Map<String, dynamic>;
        discovered[name] = <Map<String, dynamic>>[
          for (final model in probeModels) {...model},
        ];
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

/// A fresh host's config: no provider and no model in any slot.
Map<String, dynamic> _fresh() => <String, dynamic>{
  'providers': <String, dynamic>{},
  'models': <String, dynamic>{},
  'overrides': <String, dynamic>{},
  'discovered': <String, dynamic>{},
  'customAgents': <String>[],
  'budgets': {
    'dailyUsd': 0,
    'perAgentUsd': 0,
    'onDailyCap': 'warn',
    'onAgentCap': 'warn',
  },
};

/// A populated host's config: one local provider, its default slot and its
/// discovered model.
Map<String, dynamic> _populated() => <String, dynamic>{
  'providers': <String, dynamic>{
    'local': <String, dynamic>{
      'type': 'ollama',
      'baseUrl': 'http://127.0.0.1:11434',
      'toolCalling': true,
      'hasKey': false,
      'keySource': 'none',
    },
  },
  'models': <String, dynamic>{'default': 'local/qwen3-coder'},
  'overrides': <String, dynamic>{},
  'discovered': <String, dynamic>{
    'local': [
      {'id': 'qwen3-coder', 'contextWindow': 131072},
    ],
  },
  'customAgents': <String>[],
  'budgets': {
    'dailyUsd': 5,
    'perAgentUsd': 2,
    'onDailyCap': 'warn',
    'onAgentCap': 'block',
  },
};
