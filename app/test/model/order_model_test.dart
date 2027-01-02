import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inference_model.dart';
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
  String defaultSource = 'projectFactoryDefaults';
  var defaultsFail = false;

  /// The models the host reports, which tests change to offer decision models.
  ModelsConfig models = inferenceModels;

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
        body = models.toJson();
      case '/api/factory/defaults':
        if (defaultsFail) return const Response(status: 500);
        body = {
          ...inferenceRouting().defaults.values.single.toJson(),
          'fields': {
            for (final e in named.entries)
              e.key: {'value': e.value, 'source': defaultSource},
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

  test('builds and reviews are written apart', () async {
    expect(model.hasSides, isTrue);
    expect(model.poolWords, startsWith('Work you approve from now on'));
    await model.move('high', 1, 0);
    final wanted = [_openscale, _ollama, _local];
    expect(bridge.pool('factory').orders!['high'], wanted);
    expect(bridge.pool('reviews').orders, isNull);
    expect(bridge.pool('factory').orders!.keys, ['high']);
    expect(bridge.writes.single.headers['If-Match'], '"1"');
    expect(bridge.stored.lanes, 2);
    expect(bridge.stored.providerSpillPercent, 80);
    expect(bridge.stored.providerBudgets!.length, 3);

    model.chooseSide(OrderSide.reviews);
    expect(model.order('high'), [_ollama, _openscale, _local]);
    await model.move('high', 0, 1);
    expect(bridge.pool('reviews').orders!['high'], [
      _openscale,
      _ollama,
      _local,
    ]);
    expect(bridge.pool('factory').orders!['high'], wanted);
  });

  test('a shared pool has no sides and writes both', () async {
    bridge.named = {'implementerPool': 'factory', 'reviewerPool': 'factory'};
    await model.load();
    expect(model.hasSides, isFalse);
    model.chooseSide(OrderSide.reviews);
    expect(model.side, OrderSide.builds);
    expect(model.poolWords, 'Builds and reviews both use this order.');
    await model.move('low', 0, 1);
    expect(bridge.pool('factory').orders!['low'], isNotEmpty);
  });

  test('adding to one list leaves the others as they were', () async {
    final before = {
      for (final tier in ['normal', 'low']) tier: model.order(tier),
    };
    final usage = inferenceFixture(DateTime.utc(2026, 12, 26, 10));
    addTearDown(usage.dispose);
    await model.addRoute('high', 'opencode-go/glm-5', '');
    final factory = bridge.pool('factory');
    expect(factory.routes.map((r) => r.model), contains('opencode-go/glm-5'));
    expect(factory.orders!['high']!.last, 'opencode-go/glm-5');
    for (final tier in ['normal', 'low']) {
      expect(factory.orders![tier], before[tier]);
      expect(model.order(tier), isNot(contains('opencode-go/glm-5')));
    }
  });

  test('a provider\'s model changes in every list of its side', () async {
    await model.move('high', 1, 0);
    await model.move('normal', 0, 1);
    await model.changeRoute(_ollama, 'ollama-cloud/glm-5', 'low');
    final factory = bridge.pool('factory');
    expect(factory.orders!['high'], [_openscale, 'ollama-cloud/glm-5', _local]);
    expect(factory.orders!['normal'], [
      _local,
      _openscale,
      'ollama-cloud/glm-5',
    ]);
    expect(factory.routes.first.model, 'ollama-cloud/glm-5');
    expect(factory.routes.first.thinking, 'low');
    expect(bridge.pool('reviews').routes.first.model, _ollama);
  });

  test('agents and this machine are not offered for reviews', () async {
    final base = inferenceRouting();
    final withLocal = InferenceRouting(
      settings: base.settings,
      defaults: base.defaults,
      models: ModelsConfig(
        budgets: inferenceModels.budgets,
        customAgents: const [],
        providers: inferenceModels.providers,
        models: const ModelSlots(default_: _ollama, fast: _local),
        overrides: const {},
        discovered: const {},
      ),
    );
    final agented = OrderModel.fixture(
      host: 'local',
      routing: withLocal,
      agents: {'claude': claudeAgent},
      identity: null,
    );
    addTearDown(agented.dispose);
    final usage = inferenceFixture(DateTime.utc(2026, 12, 26, 10));
    addTearDown(usage.dispose);
    final claude = agented
        .additions('high', usage)
        .firstWhere((a) => a.agent, orElse: () => throw StateError('no agent'));
    final builds = [for (final a in agented.additions('high', usage)) a.id];
    expect(builds, contains('agent:claude'));
    expect(builds, contains('local'));
    agented.chooseSide(OrderSide.reviews);
    final reviews = [for (final a in agented.additions('high', usage)) a.id];
    expect(reviews, isNot(contains('agent:claude')));
    expect(reviews, isNot(contains('local')));
    expect(claude.models.map((m) => m.model), ['haiku', 'sonnet']);
  });

  test('each state has its words', () {
    final now = DateTime.utc(2026, 12, 26, 10);
    final usage = inferenceFixture(
      now,
      choices: [
        FactoryPoolChoice(
          pool: 'factory',
          tier: 'high',
          rows: const [
            FactoryPoolChoiceRow(
              model: _ollama,
              state: 'paused',
              until: '2026-12-26T12:00:00Z',
            ),
            FactoryPoolChoiceRow(model: _openscale, state: 'slower'),
            FactoryPoolChoiceRow(model: _local, state: 'full'),
          ],
        ),
      ],
    );
    addTearDown(usage.dispose);
    final rows = model.rows('high', usage);
    expect(rows.map((r) => r.state), [
      startsWith('Full until'),
      'Both full-speed lanes busy, runs slower',
      'No lane free',
    ]);
    expect(rows.map((r) => r.tight), [true, false, false]);
    expect(rows.map((r) => r.next), [false, false, false]);
  });

  test('an older daemon shows usage and no next', () {
    final usage = inferenceFixture(DateTime.utc(2026, 12, 26, 10));
    addTearDown(usage.dispose);
    final rows = model.rows('high', usage);
    expect(rows.first.state, '82% of the week used');
    expect(rows.first.tight, isTrue);
    expect(rows.every((r) => !r.next), isTrue);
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

  test('turning a share on keeps the budget\'s other fields', () async {
    await model.setDailyShare('ollama-cloud', true);
    expect(bridge.stored.providerBudgets!['ollama-cloud']!.dailyShare, isTrue);
    expect(bridge.stored.providerBudgets!['ollama-cloud']!.turns, 3);
    expect(model.dailyShare('ollama-cloud'), isTrue);

    // Turning it off removes the field, and a budget that is then empty.
    await model.setDailyShare('ollama-cloud', false);
    expect(bridge.stored.providerBudgets!['ollama-cloud']!.dailyShare, isNull);
    expect(bridge.stored.providerBudgets!['ollama-cloud']!.turns, 3);
    await model.setDailyShare('opencode-go', true);
    await model.setDailyShare('opencode-go', false);
    expect(bridge.stored.providerBudgets!.containsKey('opencode-go'), isFalse);
  });

  test('urgent work may go over, unless the host holds it too', () async {
    expect(model.urgentMayGoOver, isTrue);
    await model.setUrgentMayGoOver(false);
    expect(bridge.stored.urgentKeepsShare, isTrue);
    expect(model.urgentMayGoOver, isFalse);
    await model.setUrgentMayGoOver(true);
    expect(bridge.stored.urgentKeepsShare, isFalse);
    expect(model.urgentMayGoOver, isTrue);
  });

  test('a share row reads today\'s share used and is tight', () {
    final usage = inferenceFixture(
      DateTime.utc(2026, 12, 14, 12),
      choices: [
        FactoryPoolChoice(
          pool: 'factory',
          tier: 'high',
          rows: const [FactoryPoolChoiceRow(model: _ollama, state: 'share')],
        ),
      ],
    );
    addTearDown(usage.dispose);
    final row = model.rows('high', usage).firstWhere((r) => r.model == _ollama);
    expect(row.state, 'Today\u2019s share used');
    expect(row.tight, isTrue);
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
    expect(model.poolWords, contains('Work you approve from now on'));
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
    'a real host: Normal is written to the builders\' pool and nothing else',
    () async {
      bridge
        ..settings =
            jsonDecode(jsonEncode(realHostSettings)) as Map<String, dynamic>
        ..named = {'implementerPool': 'by-priority', 'reviewerPool': 'reviews'};
      await model.load();
      expect(model.metered, ['ollama-cloud']);
      expect(model.spillPercent, 80);
      await model.move('normal', 1, 0);

      expect(bridge.pool('by-priority').orders!['normal'], [
        'ollama-cloud/deepseek-v4.1-flash:1214',
        'openscale.so/deepseek/deepseek-v4.1-flash',
      ]);
      expect(bridge.pool('reviews').orders, isNull);
      expect(bridge.stored.lanes, 2);
      expect(bridge.stored.providerSpillPercent, 80);
    },
  );

  test('adding Claude stores its route and its place', () async {
    await model.addRoute('high', 'agent:claude/haiku', 'low');
    final factory = bridge.pool('factory');
    expect(
      factory.routes
          .firstWhere((r) => r.model == 'agent:claude/haiku')
          .thinking,
      'low',
    );
    expect(factory.orders!['high']!.last, 'agent:claude/haiku');
    expect(factory.orders!['normal'], isNot(contains('agent:claude/haiku')));
    expect(
      bridge.pool('reviews').routes.map((r) => r.model),
      isNot(contains('agent:claude/haiku')),
    );
  });

  test('a kept row says so, and urgent is drawn with high\'s rows', () {
    final now = DateTime.utc(2026, 12, 26, 10);
    final usage = inferenceFixture(
      now,
      choices: [
        for (final tier in ['high', 'normal'])
          FactoryPoolChoice(
            pool: 'factory',
            tier: tier,
            rows: [
              FactoryPoolChoiceRow(
                model: _ollama,
                state: tier == 'normal' ? 'kept' : 'open',
                next: tier == 'high',
              ),
              const FactoryPoolChoiceRow(model: _openscale, state: 'open'),
            ],
          ),
      ],
    );
    addTearDown(usage.dispose);
    final kept = model
        .rows('normal', usage)
        .firstWhere((r) => r.model == _ollama);
    expect(kept.state, endsWith('kept for high priority'));
    expect(kept.tight, isTrue);
    expect(kept.next, isFalse);

    final high = model.rows('high', usage);
    final urgent = model.rows('urgent', usage);
    expect(urgent.map((r) => r.state), high.map((r) => r.state));
    expect(urgent.map((r) => r.next), high.map((r) => r.next));
    expect(urgent.first.next, isTrue);
  });

  test('a pause a day or more away names its day, with no preposition', () {
    final now = DateTime.utc(2026, 12, 26, 10);
    final usage = inferenceFixture(
      now,
      choices: [
        FactoryPoolChoice(
          pool: 'factory',
          tier: 'high',
          rows: [
            FactoryPoolChoiceRow(
              model: _ollama,
              state: 'paused',
              until: now.add(const Duration(days: 3)).toIso8601String(),
            ),
            FactoryPoolChoiceRow(
              model: _openscale,
              state: 'paused',
              until: now.add(const Duration(hours: 3)).toIso8601String(),
            ),
          ],
        ),
      ],
    );
    addTearDown(usage.dispose);
    final rows = model.rows('high', usage);
    expect(rows[0].state, startsWith('Full until '));
    expect(rows[0].state, isNot(contains(' on ')));
    expect(rows[0].state, isNot(contains('Full until on')));
    final today = now.add(const Duration(hours: 3));
    expect(
      rows[1].state,
      'Full until ${resetWhen(today, now).substring('at '.length)}',
    );
  });

  test('a change rewrites only a route its pool holds', () async {
    // The reviewer pool does not hold openscale: a change of the model must not
    // give it a route there, even though the side is shown.
    final settings = inferenceSettings.toJson();
    settings['providerPools'] = [
      for (final pool in settings['providerPools'] as List)
        if ((pool as Map)['name'] == 'reviews')
          {
            ...Map<String, dynamic>.from(pool),
            'routes': [
              for (final route in pool['routes'] as List)
                if (!(route as Map)['model'].toString().startsWith('openscale'))
                  route,
            ],
          }
        else
          pool,
    ];
    bridge.settings = settings;
    await model.load();
    model.chooseSide(OrderSide.reviews);
    await model.changeRoute(_openscale, 'openscale.so/other-model', '');
    expect(
      bridge.pool('reviews').routes.map((r) => r.model),
      isNot(contains('openscale.so/other-model')),
    );
    expect(bridge.pool('reviews').routes.map((r) => r.model), [
      _ollama,
      _local,
    ]);
  });

  test(
    'changing a row opens its provider even when the add list leaves it out',
    () {
      model.chooseSide(OrderSide.reviews);
      final addition = model.changing(_local);
      expect(addition.id, 'local');
      expect(addition.model, _local);
      expect(addition.name, isNotEmpty);
      expect(addition.models, isNotEmpty);
    },
  );

  test(
    'a change for an agent that is gone still opens, with nothing offered',
    () {
      final addition = model.changing('agent:gone/haiku');
      expect(addition.id, 'agent:gone');
      expect(addition.agent, isTrue);
      expect(addition.models, isEmpty);
    },
  );

  test('decision models are the discovered ones and the stored ones', () async {
    bridge.models = ModelsConfig(
      budgets: inferenceModels.budgets,
      customAgents: inferenceModels.customAgents,
      providers: inferenceModels.providers,
      models: inferenceModels.models,
      overrides: inferenceModels.overrides,
      discovered: const {
        'ollama-cloud': [
          DiscoveredModel(id: 'clef-2:35b-a3b'),
          DiscoveredModel(id: 'deepseek-v4.1-flash'),
          DiscoveredModel(id: 'my-decision-model'),
        ],
        'opencode-go': [
          DiscoveredModel(id: 'jev-1.14'),
          DiscoveredModel(id: 'clef:27b'),
        ],
      },
    );
    await model.load();
    expect(model.decisionModels, [
      'ollama-cloud/clef-2:35b-a3b',
      'ollama-cloud/my-decision-model',
      'opencode-go/clef:27b',
      'opencode-go/jev-1.14',
    ]);
    // A stored model that discovery no longer lists is still offered.
    bridge.settings = {
      ...bridge.settings,
      'quickDecisions': {'model': 'ollama-cloud/old-decision'},
    };
    await model.load();
    expect(model.decisionModels, contains('ollama-cloud/old-decision'));
  });

  test('a quick decisions model and fallback are set and cleared', () async {
    await model.setQuickDecisions(
      'ollama-cloud/clef:27b',
      'opencode-go/jev-1.14',
    );
    expect(model.quickDecisions!.model, 'ollama-cloud/clef:27b');
    expect(model.quickDecisions!.fallback, 'opencode-go/jev-1.14');
    expect(bridge.stored.quickDecisions!.model, 'ollama-cloud/clef:27b');
    expect(bridge.stored.lanes, 2);
    expect(bridge.stored.providerSpillPercent, 80);
    expect(bridge.stored.providerPools!.length, 2);

    // Choosing the fallback as the model clears the fallback.
    await model.setQuickDecisions(
      'opencode-go/jev-1.14',
      'opencode-go/jev-1.14',
    );
    expect(model.quickDecisions!.model, 'opencode-go/jev-1.14');
    expect(model.quickDecisions!.fallback, isNull);

    // Clearing the model removes quickDecisions from the stored bytes.
    await model.setQuickDecisions('', '');
    expect(bridge.settings.containsKey('quickDecisions'), isFalse);
    expect(model.quickDecisions, isNull);
  });

  test('an agent whose thinking option is thought_level offers its levels', () {
    final agent = ExternalAgent(
      command: 'agy',
      title: 'Antigravity',
      plans: false,
      options: const [
        AgentOption(
          id: 'model',
          category: 'model',
          name: 'Model',
          values: [
            AgentOptionValue(value: 'gemini-4-carbon', name: 'Gemini 4 Carbon'),
            AgentOptionValue(value: 'claude-sonnet-4', name: 'Claude Sonnet 4'),
          ],
        ),
        AgentOption(
          id: 'thought_level',
          category: 'thought_level',
          name: 'Effort',
          values: [
            AgentOptionValue(value: 'low', name: 'Low'),
            AgentOptionValue(value: 'high', name: 'High'),
          ],
        ),
      ],
    );
    final model = OrderModel.fixture(
      host: 'local',
      routing: inferenceRouting(),
      agents: {'antigravity': agent},
      identity: null,
    );
    addTearDown(model.dispose);
    final usage = inferenceFixture(DateTime.utc(2026, 12, 26, 10));
    addTearDown(usage.dispose);
    final addition = model
        .additions('high', usage)
        .firstWhere((a) => a.agent, orElse: () => throw StateError('no agent'));
    expect(addition.models.map((m) => m.model), [
      'gemini-4-carbon',
      'claude-sonnet-4',
    ]);
    for (final choice in addition.models) {
      expect(choice.thinkingLevels, ['low', 'high']);
    }
  });

  test('moving a row keeps the pool\'s groups', () async {
    bridge.settings['providerPools'] = [
      {
        'name': 'factory',
        'routes': [
          {'model': _ollama},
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
          {'model': _openscale},
        ],
      },
    ];
    bridge.named = {'implementerPool': 'factory', 'reviewerPool': 'reviews'};
    await model.load();
    await model.move('high', 1, 0);
    final factory = bridge.pool('factory');
    expect(factory.groups?.map((g) => g.name), ['DeepSeek V4.1 Flash']);
    expect(factory.orders!['high'], [_openscale, _ollama]);
  });

  test('a default that exists is used and not copied', () async {
    bridge.settings
      ..['modelGroups'] = [
        {
          'name': 'DeepSeek V4.1 Flash',
          'models': [
            {'model': _ollama},
            {'model': _openscale},
          ],
        },
      ]
      ..['providerPools'] = [
        {
          'name': 'factory',
          'routes': [
            {'model': _ollama},
            {'model': _openscale},
          ],
          'orders': {
            'high': [_ollama, _openscale],
          },
          'groups': [
            {'name': 'DeepSeek V4.1 Flash', 'thinking': 'low'},
          ],
        },
      ]
      ..['defaultImplementerPool'] = 'factory';
    await model.load();
    await model.setDefault(
      OrderSide.builds,
      group: 'DeepSeek V4.1 Flash',
      thinking: 'low',
    );
    expect(bridge.stored.defaultImplementerPool, 'factory');
    expect(bridge.stored.providerPools!.length, 1);
    expect(bridge.pool('factory').orders!['high'], [_ollama, _openscale]);
    expect(model.defaultFor(OrderSide.builds).group, 'DeepSeek V4.1 Flash');
  });

  test('a new effort keeps the order', () async {
    bridge.settings
      ..['modelGroups'] = [
        {
          'name': 'DeepSeek V4.1 Flash',
          'models': [
            {'model': _ollama},
            {'model': _openscale},
          ],
        },
      ]
      ..['providerPools'] = [
        {
          'name': 'factory',
          'routes': [
            {'model': _ollama},
            {'model': _openscale},
          ],
          'orders': {
            'high': [_ollama, _openscale],
          },
          'groups': [
            {'name': 'DeepSeek V4.1 Flash'},
          ],
        },
      ]
      ..['defaultImplementerPool'] = 'factory';
    await model.load();
    await model.setDefault(
      OrderSide.builds,
      group: 'DeepSeek V4.1 Flash',
      thinking: 'low',
    );
    final made = bridge.stored.providerPools!.last;
    expect(made.name, 'DeepSeek V4.1 Flash, low effort');
    expect(made.groups!.single.thinking, 'low');
    expect(made.orders!['high'], [_ollama, _openscale]);
    expect(bridge.stored.defaultImplementerPool, made.name);
  });

  test('a renamed group is renamed in its pools', () async {
    bridge.settings
      ..['modelGroups'] = [
        {
          'name': 'Old name',
          'models': [
            {'model': _ollama},
          ],
        },
      ]
      ..['providerPools'] = [
        {
          'name': 'factory',
          'routes': [
            {'model': _ollama},
          ],
          'groups': [
            {'name': 'Old name'},
          ],
        },
      ];
    await model.load();
    await model.saveGroup(
      const FactoryModelGroup(
        name: 'New name',
        models: [FactoryGroupModel(model: _ollama)],
      ),
      was: 'Old name',
    );
    expect(bridge.stored.modelGroups!.single.name, 'New name');
    expect(bridge.pool('factory').groups!.single.name, 'New name');
  });

  test('a group a default uses cannot be deleted', () async {
    bridge.settings
      ..['modelGroups'] = [
        {
          'name': 'DeepSeek V4.1 Flash',
          'models': [
            {'model': _ollama},
          ],
        },
      ]
      ..['providerPools'] = [
        {
          'name': 'factory',
          'routes': [
            {'model': _ollama},
          ],
          'groups': [
            {'name': 'DeepSeek V4.1 Flash'},
          ],
        },
      ]
      ..['defaultImplementerPool'] = 'factory';
    await model.load();
    expect(
      model.deleteBlocked('DeepSeek V4.1 Flash'),
      'Builds use it by default',
    );
    await model.deleteGroup('DeepSeek V4.1 Flash');
    expect(model.refusal, 'Builds use it by default');
    expect(bridge.stored.modelGroups, hasLength(1));
    expect(bridge.stored.providerPools, hasLength(1));
    expect(bridge.stored.defaultImplementerPool, 'factory');
  });

  test('a new group cannot take a name another group has', () async {
    bridge.settings['modelGroups'] = [
      {
        'name': 'DeepSeek V4.1 Flash',
        'models': [
          {'model': _ollama},
        ],
      },
    ];
    await model.load();
    await model.saveGroup(
      const FactoryModelGroup(
        name: 'DeepSeek V4.1 Flash',
        models: [FactoryGroupModel(model: _openscale)],
      ),
    );
    expect(model.refusal, contains('already exists'));
    expect(bridge.writes, isEmpty);
    expect(bridge.stored.modelGroups!.single.models.single.model, _ollama);
  });

  test('a renamed group cannot take a name another group has', () async {
    bridge.settings['modelGroups'] = [
      {
        'name': 'One',
        'models': [
          {'model': _ollama},
        ],
      },
      {
        'name': 'Two',
        'models': [
          {'model': _openscale},
        ],
      },
    ];
    await model.load();
    await model.saveGroup(
      const FactoryModelGroup(
        name: 'Two',
        models: [FactoryGroupModel(model: _ollama)],
      ),
      was: 'One',
    );
    expect(model.refusal, contains('already exists'));
    expect(bridge.writes, isEmpty);
    expect(bridge.stored.modelGroups!.map((g) => g.name), ['One', 'Two']);
  });

  test('steps say what is shared', () async {
    bridge.settings
      ..['modelGroups'] = [
        {
          'name': 'DeepSeek V4.1 Flash',
          'models': [
            {'model': _ollama},
            {'model': 'opencode-go/deepseek-v4.1-flash'},
          ],
        },
      ]
      ..['providerPools'] = [
        {
          'name': 'factory',
          'routes': [
            {'model': _ollama},
            {'model': 'opencode-go/deepseek-v4.1-flash'},
            {'model': _openscale},
          ],
        },
        {
          'name': 'reviews',
          'routes': [
            {'model': _ollama},
          ],
        },
      ];
    bridge.named = {'implementerPool': 'factory', 'reviewerPool': 'reviews'};
    await model.load();
    expect(model.steps('normal').map((s) => s.words), [
      'Openscale\u2019s full-speed lanes',
      'Ollama Cloud and Opencode Go, shared',
      'Openscale, slower',
    ]);
    expect(model.steps('normal').map((s) => s.shared), [false, true, false]);
    expect(model.steps('high').map((s) => s.words), [
      'Ollama Cloud and Opencode Go, shared',
      'Openscale',
    ]);
    await model.setWaitForFullSpeed(true);
    expect(model.steps('normal').map((s) => s.words), [
      'Openscale\u2019s full-speed lanes',
      'Ollama Cloud and Opencode Go, shared',
    ]);
  });

  test('the host\'s defaults name the pools', () async {
    bridge
      ..named = {}
      ..settings['defaultImplementerPool'] = 'factory';
    await model.load();
    expect(model.pools.implementer.map((p) => p.name), ['factory']);
    expect(model.pools.shown?.name, 'factory');
  });

  test(
    'a project that only inherits the host defaults is not its own',
    () async {
      bridge.defaultSource = 'hostDefaults';
      await model.load();
      expect(model.ownDefaults, isEmpty);
    },
  );

  test('a change that names no stored group says it was not saved', () async {
    await model.setDefault(OrderSide.builds, group: 'gone');
    expect(model.refusal, 'That group does not exist any more.');
    expect(bridge.writes, isEmpty);
    await model.acceptBuild('gone', _ollama);
    expect(model.refusal, 'This group no longer has that model.');
    expect(bridge.writes, isEmpty);
  });

  test('moving a row leaves the host default pool alone', () async {
    bridge.settings
      ..['providerPools'] = [
        ...(bridge.settings['providerPools'] as List),
        {
          'name': 'host-default',
          'routes': [
            {'model': _ollama},
            {'model': _openscale},
          ],
          'orders': {
            'high': [_ollama, _openscale],
          },
        },
      ]
      ..['defaultImplementerPool'] = 'host-default';
    await model.load();
    expect(model.pools.shown?.name, 'factory');
    await model.move('high', 1, 0);
    final untouched = bridge.stored.providerPools!.firstWhere(
      (p) => p.name == 'host-default',
    );
    expect(untouched.orders!['high'], [_ollama, _openscale]);
    expect(untouched.orders!.keys, ['high']);
  });
}
