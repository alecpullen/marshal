import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_store.dart' show DefaultReach;
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/inference_section.dart';

import '../../support/inference.dart';
import '../../support/kit.dart';

const _ollama = 'ollama-cloud/deepseek-v4.1-flash:1214';
const _opencode = 'opencode-go/deepseek-v4.1-flash';
const _openscale = 'openscale.so/deepseek/deepseek-v4.1-flash';

class _GroupBridge implements Transport {
  _GroupBridge({this.opencodeBuild = '0105'}) {
    settings['modelGroups'] = [
      {
        'name': 'DeepSeek V4.1 Flash',
        'models': [
          {'model': _ollama, 'build': '1214'},
          {'model': _opencode, 'build': '1214'},
        ],
      },
    ];
    settings['providerPools'] = [
      {
        'name': 'factory',
        'routes': [
          {'model': _ollama},
          {'model': _opencode},
          {'model': _openscale},
        ],
        'groups': [
          {'name': 'DeepSeek V4.1 Flash'},
        ],
      },
      {
        'name': 'reviews',
        'routes': [
          {'model': _ollama},
        ],
      },
    ];
    settings['defaultImplementerPool'] = 'factory';
    settings['defaultReviewerPool'] = 'reviews';
    models = ModelsConfig(
      budgets: inferenceModels.budgets,
      customAgents: const [],
      providers: inferenceModels.providers,
      models: const ModelSlots(default_: _ollama),
      overrides: const {},
      discovered: {
        'ollama-cloud': const [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash:1214',
            build: '1214',
            thinkingLevels: ['low', 'high'],
          ),
        ],
        'opencode-go': [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash',
            build: opencodeBuild,
            thinkingLevels: ['low', 'high'],
          ),
        ],
        'openscale.so': const [
          DiscoveredModel(
            id: 'deepseek/deepseek-v4.1-flash',
            thinkingLevels: ['low', 'high', 'max'],
          ),
        ],
      },
    );
  }

  late final String opencodeBuild;
  Map<String, dynamic> settings = inferenceSettings.toJson();
  late ModelsConfig models;
  var version = 1;
  (int, String)? refuse;
  var matchesFail = false;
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
        body = models.toJson();
      case '/api/factory/defaults':
        body = {
          ...inferenceRouting().defaults.values.single.toJson(),
          'fields': const {
            'implementerPool': {
              'value': 'factory',
              'source': 'projectFactoryDefaults',
            },
            'reviewerPool': {
              'value': 'reviews',
              'source': 'projectFactoryDefaults',
            },
          },
        };
      case '/api/models/similar':
        if (matchesFail) return const Response(status: 500);
        body = const ModelMatches(
          model: _ollama,
          matches: [
            ModelMatch(
              model: 'opencode-go/deepseek-v4.1-flash',
              name: 'DeepSeek V4.1 Flash',
              build: '1214',
              match: 'build',
            ),
            ModelMatch(
              model: 'openscale.so/deepseek/deepseek-v4.1-flash',
              match: 'name',
            ),
            ModelMatch(model: 'local/qwen3-coder', match: 'near'),
          ],
        ).toJson();
      default:
        return const Response(status: 404);
    }
    return Response(status: 200, body: jsonEncode(body));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  FactoryHostSettings get stored => FactoryHostSettings.fromJson(settings);
}

void main() {
  final now = DateTime(2026, 12, 14, 12);

  Future<(_GroupBridge, OrderModel)> loaded({
    String opencodeBuild = '0105',
    List<String>? projects,
  }) async {
    final bridge = _GroupBridge(opencodeBuild: opencodeBuild);
    final order = OrderModel(
      client: BridgeClient(bridge),
      host: 'local',
      projects: () => projects ?? ['/home/u/marshal'],
    );
    await order.load();
    return (bridge, order);
  }

  Future<void> pumpOrder(
    WidgetTester tester,
    OrderModel order, {
    void Function(String root)? onOpenProject,
    DefaultReach? Function(OrderSide side, Set<String> except)? reachFor,
  }) async {
    final inference = inferenceFixture(now);
    final usage = usageFixture(now);
    addTearDown(inference.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    inference.tab.value = 1;
    await pumpKit(
      tester,
      SingleChildScrollView(
        child: SizedBox(
          width: 1000,
          child: InferenceSection(
            model: inference,
            usage: usage,
            order: order,
            host: 'local',
            onOpenProject: onOpenProject,
            reachFor: reachFor,
          ),
        ),
      ),
      width: 1100,
      height: 2400,
    );
  }

  testWidgets('adding a match needs a press', (tester) async {
    final (bridge, order) = await loaded();
    await pumpOrder(tester, order);
    await tester.tap(find.text('New group'));
    await tester.pumpAndSettle();
    // Add the first model from the models used today.
    await tester.tap(find.text('Add').first);
    await tester.pumpAndSettle();
    expect(find.text('Likely the same model'), findsOneWidget);
    expect(find.text('Similar, but not the same'), findsOneWidget);
    // The suggestions are drawn, and nothing was added without a press.
    expect(find.text('Remove'), findsOneWidget);
    expect(bridge.writes, isEmpty);
    await tester.tap(find.text('Add').first);
    await tester.pumpAndSettle();
    expect(find.text('Remove'), findsNWidgets(2));
    expect(bridge.writes, isEmpty);
  });

  testWidgets('the name a person typed stays', (tester) async {
    final (_, order) = await loaded();
    await pumpOrder(tester, order);
    await tester.tap(find.text('New group'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(Field, 'Name'), 'My name');
    await tester.tap(find.text('Add').first);
    await tester.pumpAndSettle();
    final field = tester.widget<Field>(find.widgetWithText(Field, 'Name'));
    expect(field.controller!.text, 'My name');
  });

  testWidgets('keep it writes the new build', (tester) async {
    final (bridge, order) = await loaded();
    await pumpOrder(tester, order);
    expect(
      find.text(
        'Opencode Go now serves build 0105 here. This group was made with '
        '1214.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Keep it'));
    await tester.pumpAndSettle();
    final group = bridge.stored.modelGroups!.single;
    expect(group.models[1].model, _opencode);
    expect(group.models[1].build, '0105');
  });

  testWidgets('remove it takes the model out', (tester) async {
    final (bridge, order) = await loaded();
    await pumpOrder(tester, order);
    await tester.tap(find.text('Remove it'));
    await tester.pumpAndSettle();
    final group = bridge.stored.modelGroups!.single;
    expect(group.models.map((m) => m.model), [_ollama]);
  });

  testWidgets('the switch writes inOrder', (tester) async {
    final (bridge, order) = await loaded();
    await pumpOrder(tester, order);
    final groupCard = find.byType(GroupCard);
    final toggle = find.descendant(
      of: groupCard,
      matching: find.byType(Toggle),
    );
    await tester.tap(toggle);
    await tester.pumpAndSettle();
    expect(bridge.stored.modelGroups!.single.inOrder, isTrue);
  });

  testWidgets('a tier\'s sheet moves a row', (tester) async {
    final (bridge, order) = await loaded();
    await pumpOrder(tester, order);
    // Builds, Reviews, then High's Change.
    await tester.tap(find.text('Change').at(2));
    await tester.pumpAndSettle();
    await tester.tap(
      find.byTooltip('Change, move or remove Ollama Cloud in High'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Move down'));
    await tester.pumpAndSettle();
    final orderHigh = bridge.stored.providerPools!
        .firstWhere((p) => p.name == 'factory')
        .orders!['high']!;
    expect(orderHigh.first, _opencode);
  });

  testWidgets('the default sheet says what changes', (tester) async {
    final (_, order) = await loaded();
    await pumpOrder(
      tester,
      order,
      reachFor: (side, except) =>
          side == OrderSide.builds ? (working: 3, waiting: 8, own: 2) : null,
    );
    await tester.tap(find.text('Change').first);
    await tester.pumpAndSettle();
    expect(find.text('Who builds by default'), findsOneWidget);
    expect(
      find.text(
        '11 items follow this default. 3 are working and change at their next '
        'turn, and 8 are waiting. 2 items have a model of their own and stay '
        'as they are.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a stored effort the models no longer offer is kept', (
    tester,
  ) async {
    final bridge = _GroupBridge();
    final pools = bridge.settings['providerPools'] as List;
    (pools.first as Map)['groups'] = [
      {'name': 'DeepSeek V4.1 Flash', 'thinking': 'max'},
    ];
    bridge.models = ModelsConfig(
      budgets: bridge.models.budgets,
      customAgents: const [],
      providers: bridge.models.providers,
      models: bridge.models.models,
      overrides: const {},
      discovered: {
        'ollama-cloud': const [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash:1214',
            build: '1214',
            thinkingLevels: ['low'],
          ),
        ],
        'opencode-go': const [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash',
            build: '1214',
            thinkingLevels: ['high'],
          ),
        ],
      },
    );
    final order = OrderModel(
      client: BridgeClient(bridge),
      host: 'local',
      projects: () => ['/home/u/marshal'],
    );
    await order.load();
    await pumpOrder(tester, order);
    await tester.tap(find.text('Change').first);
    await tester.pumpAndSettle();
    expect(find.text('Max'), findsOneWidget);
    await tester.tap(find.text('Change the default'));
    await tester.pumpAndSettle();
    expect(bridge.stored.providerPools!.length, 2);
    final factory = bridge.stored.providerPools!.firstWhere(
      (p) => p.name == 'factory',
    );
    expect(factory.groups!.single.thinking, 'max');
    expect(bridge.stored.defaultImplementerPool, 'factory');
  });

  testWidgets('a refused save stays in the sheet', (tester) async {
    final (bridge, order) = await loaded();
    bridge.refuse = (400, 'the host refused the group');
    await pumpOrder(tester, order);
    await tester.tap(find.text('Change').first);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Change the default'));
    await tester.pumpAndSettle();
    expect(find.textContaining('the host refused the group'), findsWidgets);
    expect(find.text('Who builds by default'), findsOneWidget);
  });

  testWidgets('a project of its own opens', (tester) async {
    final (_, order) = await loaded();
    String? opened;
    await pumpOrder(tester, order, onOpenProject: (root) => opened = root);
    expect(find.textContaining('Has its own:'), findsOneWidget);
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    expect(opened, '/home/u/marshal');
  });
}
