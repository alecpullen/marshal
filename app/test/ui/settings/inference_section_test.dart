import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/inference_section.dart';

import '../../support/inference.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  testWidgets('the page has a Usage tab and an Order tab', (tester) async {
    final model = inferenceFixture(now);
    final usage = usageFixture(now);
    final order = orderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(find.text('8.4 billion in 7 days'), findsOneWidget);
    expect(find.text('Not in use: Opencode Go, 82% of the month'), findsOne);

    await tester.tap(find.text('Order'));
    await tester.pumpAndSettle();
    expect(model.tab.value, 1);
    for (final tier in ['High', 'Normal', 'Low']) {
      expect(find.text(tier), findsOneWidget);
    }
    expect(find.text('Never review on this machine'), findsNothing);
    expect(find.text('Builds'), findsOneWidget);
    expect(find.text('Reviews'), findsOneWidget);
    expect(find.byType(Toggle), findsOneWidget);
  });

  testWidgets('a real host: the metered rule, and nothing about this machine', (
    tester,
  ) async {
    final model = inferenceFixture(now);
    model.tab.value = 1;
    final usage = usageFixture(now);
    final order = realOrderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(find.text('Keep some for high priority'), findsOneWidget);
    expect(find.text('80%'), findsOneWidget);
    expect(find.text('Never review on this machine'), findsNothing);
    expect(find.text('Who does the work'), findsOneWidget);
    expect(find.text('Order for each priority'), findsOneWidget);
  });

  testWidgets('the switch shows each side\'s own lists', (tester) async {
    final model = inferenceFixture(now);
    final usage = usageFixture(now);
    final order = orderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    model.tab.value = 1;
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(order.side, OrderSide.builds);
    // Builds, Reviews, then High's Change opens the tier sheet.
    await tester.tap(find.text('Change').at(2));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Reviews').last);
    await tester.pumpAndSettle();
    expect(order.side, OrderSide.reviews);
    expect(find.text('Never review on this machine'), findsNothing);
  });

  testWidgets('a shared pool has no switch and says so', (tester) async {
    final model = inferenceFixture(now);
    final usage = usageFixture(now);
    final order = orderFixture(
      routing: inferenceRouting(reviewerPool: 'factory'),
    );
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    model.tab.value = 1;
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(order.hasSides, isFalse);
    expect(order.poolWords, 'Builds and reviews both use this order.');
  });

  testWidgets('a full agent is not next', (tester) async {
    final model = inferenceFixture(
      now,
      choices: [
        for (final tier in ['high', 'normal', 'low'])
          FactoryPoolChoice(
            pool: 'factory',
            tier: tier,
            rows: const [
              FactoryPoolChoiceRow(model: 'agent:claude/haiku', state: 'full'),
              FactoryPoolChoiceRow(
                model: 'ollama-cloud/deepseek-v4.1-flash',
                state: 'open',
                next: true,
              ),
            ],
          ),
      ],
    );
    final usage = usageFixture(now);
    final order = orderFixture(
      routing: inferenceRouting(
        settings: FactoryHostSettings.fromJson({
          ...inferenceSettings.toJson(),
          'providerPools': [
            {
              'name': 'factory',
              'routes': [
                {'model': 'agent:claude/haiku', 'thinking': 'low'},
                {'model': 'ollama-cloud/deepseek-v4.1-flash'},
              ],
            },
            {
              'name': 'reviews',
              'routes': [
                {'model': 'ollama-cloud/deepseek-v4.1-flash'},
              ],
            },
          ],
        }),
      ),
      agents: {'claude': claudeAgent},
    );
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    model.tab.value = 1;
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    // The open row is next; the full row is not.
    await tester.tap(find.text('Change').at(2));
    await tester.pumpAndSettle();
    expect(find.text('Next'), findsOneWidget);
    final fullRows = find.byWidgetPredicate(
      (w) =>
          w is Semantics && (w.properties.label ?? '').contains('No lane free'),
    );
    expect(fullRows, findsOneWidget);
    expect(
      find.descendant(of: fullRows, matching: find.text('Next')),
      findsNothing,
    );
  });

  testWidgets('a phone puts the sections in their order', (tester) async {
    final model = inferenceFixture(now);
    final usage = usageFixture(now);
    final order = orderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    model.tab.value = 1;
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 390,
      height: 1700,
    );
    final who = tester.getTopLeft(find.text('Who does the work'));
    final groups = tester.getTopLeft(find.text('Model groups'));
    final priority = tester.getTopLeft(find.text('Order for each priority'));
    expect(groups.dy, greaterThan(who.dy + 10));
    expect(priority.dy, greaterThan(groups.dy + 10));
  });

  testWidgets(
    'a reviews row opens its sheet even when the add list leaves it out',
    (tester) async {
      final model = inferenceFixture(now);
      final usage = usageFixture(now);
      final order = orderFixture(side: OrderSide.reviews);
      addTearDown(model.dispose);
      addTearDown(usage.dispose);
      addTearDown(order.dispose);
      model.tab.value = 1;
      await pumpKit(
        tester,
        SizedBox(
          width: 1000,
          height: 1600,
          child: InferenceSection(
            model: model,
            usage: usage,
            order: order,
            host: 'local',
          ),
        ),
        width: 1100,
        height: 1700,
      );
      // The local model is in the reviewer pool, which the add list does not
      // offer on the reviews side: its change must still open.
      final local = order
          .rows('high', model)
          .firstWhere((r) => r.model.startsWith('local/'));
      await tester.tap(find.text('Change').at(2));
      await tester.pumpAndSettle();
      await tester.tap(
        find.byTooltip('Change, move or remove ${local.provider} in High'),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Change model or effort'));
      await tester.pumpAndSettle();
      expect(find.text('Save'), findsOneWidget);
    },
  );

  testWidgets(
    'Add to this list opens the sheet for that list, and Cancel changes nothing',
    (tester) async {
      final model = inferenceFixture(now);
      final usage = usageFixture(now);
      final order = orderFixture();
      addTearDown(model.dispose);
      addTearDown(usage.dispose);
      addTearDown(order.dispose);
      model.tab.value = 1;
      await pumpKit(
        tester,
        SizedBox(
          width: 1000,
          height: 1600,
          child: InferenceSection(
            model: model,
            usage: usage,
            order: order,
            host: 'local',
          ),
        ),
        width: 1100,
        height: 1700,
      );
      final before = order.order('high');
      await tester.tap(find.text('Change').at(2));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add to this list').first);
      await tester.pumpAndSettle();
      expect(find.text('Add to High'), findsWidgets);
      expect(
        find.text('Builds. It goes at the end, and you can drag it up.'),
        findsOneWidget,
      );
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(
        find.text('Builds. It goes at the end, and you can drag it up.'),
        findsNothing,
      );
      expect(order.order('high'), before);
    },
  );

  Future<(OrderModel, _QuickBridge)> quickOrder({
    bool withModels = true,
    bool chosen = false,
  }) async {
    final bridge = _QuickBridge(
      models: ModelsConfig(
        budgets: inferenceModels.budgets,
        customAgents: inferenceModels.customAgents,
        providers: inferenceModels.providers,
        models: inferenceModels.models,
        overrides: inferenceModels.overrides,
        discovered: withModels
            ? const {
                'ollama-cloud': [
                  DiscoveredModel(id: 'clef-2:35b-a3b'),
                  DiscoveredModel(id: 'deepseek-v4.1-flash'),
                ],
                'opencode-go': [DiscoveredModel(id: 'jev-1.14')],
              }
            : const {},
      ),
    );
    if (chosen) {
      bridge.settings = {
        ...bridge.settings,
        'quickDecisions': {
          'model': 'ollama-cloud/clef-2:35b-a3b',
          'fallback': 'opencode-go/jev-1.14',
        },
      };
    }
    final order = OrderModel(
      client: BridgeClient(bridge),
      host: 'local',
      projects: () => ['/home/u/marshal'],
    );
    await order.load();
    return (order, bridge);
  }

  Future<void> pumpOrder(WidgetTester tester, OrderModel order) async {
    final model = inferenceFixture(now);
    model.tab.value = 1;
    final usage = usageFixture(now);
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 2400,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 2500,
    );
  }

  testWidgets('a quick decisions model can be chosen and cleared', (
    tester,
  ) async {
    final (order, bridge) = await quickOrder();
    await pumpOrder(tester, order);
    expect(find.text('Quick decisions'), findsOneWidget);

    await tester.tap(find.text('None').hitTestable().last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('ollama-cloud/clef-2:35b-a3b').hitTestable());
    await tester.pumpAndSettle();
    expect(order.quickDecisions!.model, 'ollama-cloud/clef-2:35b-a3b');
    expect(bridge.stored.quickDecisions!.model, 'ollama-cloud/clef-2:35b-a3b');

    await tester.tap(find.text('clef-2:35b-a3b').hitTestable());
    await tester.pumpAndSettle();
    await tester.tap(find.text('None').hitTestable().first);
    await tester.pumpAndSettle();
    expect(order.quickDecisions, isNull);
    expect(bridge.settings.containsKey('quickDecisions'), isFalse);
  });

  testWidgets('the fallback waits for a model', (tester) async {
    final (order, _) = await quickOrder();
    await pumpOrder(tester, order);
    expect(find.text('If it does not answer'), findsNothing);

    await tester.tap(find.text('None').hitTestable().last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('ollama-cloud/clef-2:35b-a3b').hitTestable());
    await tester.pumpAndSettle();
    expect(find.text('If it does not answer'), findsOneWidget);
  });

  testWidgets('a stored pair shows both rows', (tester) async {
    final (order, _) = await quickOrder(chosen: true);
    await pumpOrder(tester, order);
    expect(find.text('clef-2:35b-a3b'), findsOneWidget);
    expect(find.text('If it does not answer'), findsOneWidget);
    expect(find.text('jev-1.14'), findsOneWidget);
  });

  testWidgets('no decision model says so', (tester) async {
    final (order, _) = await quickOrder(withModels: false);
    await pumpOrder(tester, order);
    expect(
      find.text('None of your providers lists a decision model yet.'),
      findsOneWidget,
    );
  });

  group('spread the week out', () {
    Future<(OrderModel, _QuickBridge)> orderOver(DateTime now) async {
      final bridge = _QuickBridge(models: inferenceModels);
      final order = OrderModel(
        client: BridgeClient(bridge),
        host: 'local',
        projects: () => ['/home/u/marshal'],
      );
      await order.load();
      return (order, bridge);
    }

    Future<void> pumpShare(
      WidgetTester tester,
      InferenceModel model,
      OrderModel order,
    ) async {
      final usage = usageFixture(now);
      addTearDown(model.dispose);
      addTearDown(usage.dispose);
      addTearDown(order.dispose);
      model.tab.value = 1;
      await pumpKit(
        tester,
        SizedBox(
          width: 1000,
          height: 2400,
          child: InferenceSection(
            model: model,
            usage: usage,
            order: order,
            host: 'local',
          ),
        ),
        width: 1100,
        height: 2500,
      );
    }

    testWidgets('a switch saves the provider\'s daily share', (tester) async {
      final shareNow = DateTime(2026, 12, 15, 12);
      final model = inferenceFixture(
        shareNow,
        plans: inferencePlans(
          shareNow,
          day: shareDayFixture(used: true, daysLeft: 6),
        ),
      );
      final (order, bridge) = await orderOver(shareNow);
      await pumpShare(tester, model, order);
      expect(find.text('Spread the week out'), findsOneWidget);
      expect(
        find.text(
          'Work uses a day\u2019s share at most, then goes to the next '
          'provider. Work that is already running finishes.',
        ),
        findsOneWidget,
      );
      expect(find.text('Off: a busy day can use the whole week'), findsWidgets);
      await tester.tap(find.byTooltip('Spread the week out for Ollama Cloud'));
      await tester.pumpAndSettle();
      expect(
        bridge.stored.providerBudgets!['ollama-cloud']!.dailyShare,
        isTrue,
      );
      expect(find.text('On: about 15% of the week today'), findsOneWidget);

      await tester.tap(find.byTooltip('Urgent work may go over'));
      await tester.pumpAndSettle();
      expect(bridge.stored.urgentKeepsShare, isTrue);
    });

    testWidgets('the section is absent without a week or a month', (
      tester,
    ) async {
      final model = inferenceFixture(now);
      final (order, _) = await orderOver(now);
      await pumpShare(tester, model, order);
      expect(find.text('Spread the week out'), findsNothing);
      expect(find.text('Urgent work may go over'), findsNothing);
    });

    testWidgets('the priority rule names providers without a daily share', (
      tester,
    ) async {
      final model = inferenceFixture(now);
      final (order, _) = await orderOver(now);
      await pumpShare(tester, model, order);
      expect(
        find.text(
          'For providers without a daily share: normal and low work stops at '
          'this much of the week',
        ),
        findsOneWidget,
      );
    });
  });

  group('the usage tab\'s share choices', () {
    ProviderUsage shareReadingFor(String provider) => ProviderUsage(
      provider: provider,
      plan: 'pro',
      observedAt: '2026-12-15T12:00:00Z',
      source: 'poll',
      day: shareDayFixture(used: true),
      windows: const [
        UsageWindow(label: 'week', used: .82, resetAt: '2026-12-18T12:00:00Z'),
      ],
    );

    ProviderUsageAnswer answerOf(List<String> providers) => ProviderUsageAnswer(
      providers: [for (final id in providers) shareReadingFor(id)],
    );

    Future<void> pumpUsageShare(
      WidgetTester tester,
      _UsageShareBridge bridge,
    ) async {
      final plans = ProviderUsageModel(
        clientFor: (_) => BridgeClient(bridge),
        allHosts: () => ['local'],
        timer: (_, _) => Timer(const Duration(days: 1), () {}),
        now: () => now,
      );
      final model = InferenceModel(
        usage: plans,
        healthFor: (_) => null,
        projectsFor: (_) => const [],
        clientFor: (_) => BridgeClient(bridge),
        hosts: () => ['local'],
        now: () => now,
      );
      final usage = usageFixture(now);
      final order = orderFixture();
      addTearDown(model.dispose);
      addTearDown(plans.dispose);
      addTearDown(usage.dispose);
      addTearDown(order.dispose);
      bridge.plans = plans;
      await pumpKit(
        tester,
        SizedBox(
          width: 1000,
          height: 2400,
          child: InferenceSection(
            model: model,
            usage: usage,
            order: order,
            host: 'local',
          ),
        ),
        width: 1100,
        height: 2500,
      );
      await tester.pumpAndSettle();
    }

    testWidgets('a second press while a choice is in flight sends nothing', (
      tester,
    ) async {
      final bridge = _UsageShareBridge(
        answer: answerOf(['ollama-cloud', 'opencode-go']),
      )..hold = [];
      await pumpUsageShare(tester, bridge);
      final more = find.text('Use more today');
      expect(more, findsNWidgets(2));
      // Two presses land before the next frame: the second must not send.
      await tester.tap(more.first);
      await tester.tap(more.first);
      await tester.pump();
      final posts = bridge.calls
          .where((request) => request.path == '/api/models/usage/share')
          .toList();
      expect(posts, hasLength(1));
      bridge.hold!.single.complete();
      await tester.pumpAndSettle();
    });

    testWidgets('a refusal stays with its provider when the list changes', (
      tester,
    ) async {
      final bridge = _UsageShareBridge(
        answer: answerOf(['ollama-cloud', 'opencode-go']),
      )..refuse = true;
      await pumpUsageShare(tester, bridge);
      final more = find.text('Use more today');
      expect(more, findsNWidgets(2));
      await tester.tap(more.first);
      await tester.pumpAndSettle();
      expect(
        find.textContaining('the host refused the choice'),
        findsOneWidget,
      );
      // Ollama Cloud's reading goes away: only Opencode Go is left.
      bridge.answer = answerOf(['opencode-go']);
      await bridge.plans!.read();
      await tester.pumpAndSettle();
      expect(find.text('Use more today'), findsOneWidget);
      // Without a key the old refusal would be handed to Opencode Go's block.
      expect(find.textContaining('the host refused the choice'), findsNothing);
    });
  });
}

class _UsageShareBridge implements Transport {
  _UsageShareBridge({required this.answer});

  ProviderUsageAnswer answer;
  final calls = <Request>[];
  bool refuse = false;
  List<Completer<void>>? hold;
  ProviderUsageModel? plans;

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  @override
  Future<Response> send(Request request) async {
    calls.add(request);
    if (request.path == '/api/models/usage/share') {
      final holding = hold;
      if (holding != null) {
        final waiting = Completer<void>();
        holding.add(waiting);
        await waiting.future;
      }
      if (refuse) {
        return const Response(
          status: 400,
          body: '{"error":"the host refused the choice"}',
        );
      }
      return Response(
        status: 200,
        body: jsonEncode(const ProviderUsageAnswer(providers: []).toJson()),
      );
    }
    if (request.path == '/api/models/usage') {
      return Response(status: 200, body: jsonEncode(answer.toJson()));
    }
    return const Response(status: 404, body: '{}');
  }
}

class _QuickBridge implements Transport {
  _QuickBridge({required this.models});

  Map<String, dynamic> settings = inferenceSettings.toJson();
  final ModelsConfig models;

  Map<String, dynamic> get _state => {
    'settings': settings,
    'slotLimit': 8,
    'effective': 2,
    'laneCeiling': 8,
    'etag': '"1"',
  };

  FactoryHostSettings get stored => FactoryHostSettings.fromJson(settings);

  @override
  Future<Response> send(Request request) async {
    final Object body;
    switch (request.path) {
      case '/api/factory/host-settings' when request.method == 'PUT':
        settings = jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>;
        body = _state;
      case '/api/factory/host-settings':
        body = _state;
      case '/api/models':
        body = models.toJson();
      case '/api/factory/defaults':
        body = {
          ...inferenceRouting().defaults.values.single.toJson(),
          'fields': {
            'implementerPool': {'value': 'factory', 'source': 'project'},
            'reviewerPool': {'value': 'reviews', 'source': 'project'},
          },
        };
      default:
        return const Response(status: 404);
    }
    return Response(status: 200, body: jsonEncode(body));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
