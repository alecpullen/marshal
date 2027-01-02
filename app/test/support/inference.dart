// The fixtures of the Inference panel and page: one host with a quota
// provider, an unmetered one, a model on the host and one nothing is routed
// to.
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/model/usage_model.dart';

const poolRoutes = [
  FactoryProviderPoolRoute(model: 'ollama-cloud/deepseek-v4.1-flash'),
  FactoryProviderPoolRoute(model: 'openscale.so/deepseek-v4.1-flash'),
  FactoryProviderPoolRoute(model: 'local/qwen3-coder'),
];

const inferenceSettings = FactoryHostSettings(
  lanes: 2,
  providerPools: [
    FactoryProviderPool(name: 'factory', routes: poolRoutes),
    FactoryProviderPool(name: 'reviews', routes: poolRoutes),
  ],
  providerBudgets: {
    'ollama-cloud': FactoryProviderBudget(turns: 3, kind: 'metered'),
    'openscale.so': FactoryProviderBudget(
      turns: 6,
      kind: 'unlimited',
      fullSpeedTurns: 2,
    ),
    'local': FactoryProviderBudget(turns: 1, kind: 'unlimited'),
  },
  providerSpillPercent: 80,
);

ProviderView _provider(String url) => ProviderView(
  type: 'openai',
  baseURL: url,
  toolCalling: true,
  hasKey: true,
  keySource: 'config',
);

final inferenceModels = ModelsConfig(
  budgets: const Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: '',
    onAgentCap: '',
  ),
  customAgents: const [],
  providers: {
    'ollama-cloud': _provider('https://ollama.example/v1'),
    'openscale.so': _provider('https://openscale.example/v1'),
    'local': _provider('http://127.0.0.1:8080/v1'),
    'opencode-go': _provider('https://go.example/v1'),
  },
  models: const ModelSlots(default_: 'ollama-cloud/deepseek-v4.1-flash'),
  overrides: const {},
  discovered: const {},
);

InferenceRouting inferenceRouting({
  FactoryHostSettings settings = inferenceSettings,
  String reviewerPool = 'reviews',
}) => InferenceRouting(
  settings: FactoryHostSettingsState(
    settings: settings,
    slotLimit: 8,
    effective: 2,
    laneCeiling: 8,
    eTag: '"one"',
  ),
  models: inferenceModels,
  defaults: {
    '/home/u/marshal': FactoryDefaultsView(
      required: const [],
      repositories: const [],
      settingsVersion: 'one',
      fields: {
        'implementerPool': const FactoryDefaultField(
          value: 'factory',
          source: 'projectFactoryDefaults',
        ),
        if (reviewerPool.isNotEmpty)
          'reviewerPool': FactoryDefaultField(
            value: reviewerPool,
            source: 'projectFactoryDefaults',
          ),
      },
    ),
  },
);

String _at(DateTime at) => at.toUtc().toIso8601String();

/// One day of a provider's week or month, for a share fixture.
ProviderDay shareDayFixture({
  String window = 'week',
  bool on = true,
  double share = .15,
  double room = .15,
  double today = .15,
  double later = .11,
  int daysLeft = 5,
  int? added,
  bool? ignored,
  bool used = true,
  List<ProviderDayUse>? past,
}) => ProviderDay(
  window: window,
  on: on,
  share: share,
  room: room,
  today: today,
  later: later,
  daysLeft: daysLeft,
  past: past,
  added: added,
  ignored: ignored,
  used: used,
  until: '2026-12-15T14:00:00Z',
);

/// The plan readings: Ollama nearly full for the week, Claude's agent at its
/// limit when [limited], and a provider nothing is routed to.
ProviderUsageModel inferencePlans(
  DateTime now, {
  double week = .82,
  bool limited = false,
  ProviderDay? day,
}) => ProviderUsageModel.fixture(
  now: () => now,
  hosts: [
    HostPlanUsage(
      host: 'local',
      answer: ProviderUsageAnswer(
        providers: [
          ProviderUsage(
            provider: 'ollama-cloud',
            plan: 'pro',
            observedAt: _at(now),
            source: 'poll',
            day: day,
            windows: [
              UsageWindow(
                label: '5 hours',
                used: .26,
                resetAt: _at(now.add(const Duration(hours: 3))),
              ),
              UsageWindow(
                label: 'week',
                used: week,
                resetAt: _at(now.add(const Duration(days: 3))),
              ),
            ],
          ),
          if (limited)
            ProviderUsage(
              provider: 'agent:claude',
              plan: 'max',
              observedAt: _at(now),
              source: 'poll',
              windows: [
                UsageWindow(
                  label: '5 hours',
                  used: 1,
                  limited: true,
                  resetAt: _at(now.add(const Duration(hours: 2))),
                ),
              ],
            ),
          ProviderUsage(
            provider: 'opencode-go',
            observedAt: _at(now),
            source: 'poll',
            windows: [UsageWindow(label: 'month', used: .82)],
          ),
        ],
      ),
    ),
  ],
);

FactoryHealth inferenceHealth(
  DateTime now, {
  bool paused = false,
  List<FactoryPoolChoice>? poolChoices,
}) => FactoryHealth(
  poolChoices: poolChoices,
  scheduler: 'running',
  lastPassAt: _at(now),
  failures: 0,
  lastErrorAt: '',
  forgePausedTil: '',
  failingItems: 0,
  idleItems: 0,
  providerPools: const [
    FactoryProviderPoolStatus(
      provider: 'ollama-cloud',
      reserved: 1,
      turns: 3,
      inFlight: 1,
      inFlightKnown: true,
    ),
    FactoryProviderPoolStatus(
      provider: 'openscale.so',
      reserved: 2,
      turns: 6,
      fullSpeedTurns: 2,
      inFlight: 2,
      inFlightKnown: true,
    ),
  ],
  providerPauses: [
    if (paused)
      FactoryProviderPause(
        provider: 'ollama-cloud',
        until: _at(now.add(const Duration(hours: 2))),
      ),
  ],
);

InferenceModel inferenceFixture(
  DateTime now, {
  ProviderUsageModel? plans,
  bool paused = false,
  InferenceRouting? routing,
  List<FactoryPoolChoice>? choices,
}) => InferenceModel.fixture(
  usage: plans ?? inferencePlans(now),
  routing: {'local': routing ?? inferenceRouting()},
  health: {'local': inferenceHealth(now, paused: paused, poolChoices: choices)},
  now: () => now,
);

/// Claude as the host's external agent: Haiku and Sonnet, each at its efforts.
final claudeAgent = ExternalAgent(
  command: 'claude',
  title: 'Claude',
  plans: false,
  options: const [
    AgentOption(
      id: 'model',
      category: 'model',
      name: 'Model',
      values: [
        AgentOptionValue(value: 'haiku', name: 'Haiku'),
        AgentOptionValue(value: 'sonnet', name: 'Sonnet'),
      ],
    ),
    AgentOption(
      id: 'effort',
      category: 'thought_level',
      name: 'Effort',
      values: [
        AgentOptionValue(value: 'low', name: 'Low'),
        AgentOptionValue(value: 'high', name: 'High'),
      ],
    ),
  ],
);

OrderModel orderFixture({
  InferenceRouting? routing,
  Map<String, ExternalAgent> agents = const {},
  OrderSide? side,
}) {
  final order = OrderModel.fixture(
    host: 'local',
    routing: routing ?? inferenceRouting(),
    agents: agents,
  );
  if (side != null) order.chooseSide(side);
  return order;
}

UsageReport _report(List<UsagePoint> series) => UsageReport(
  range: '7d',
  totals: const UsageTotals(
    costUSD: 97.98,
    promptTokens: 8100000000,
    completionTokens: 300000000,
    agentHours: 62,
    pRsShipped: 31,
  ),
  series: series,
);

UsageModel usageFixture(DateTime now) {
  String day(int back) {
    final at = now.toUtc().subtract(Duration(days: back));
    return '${at.year}-${at.month.toString().padLeft(2, '0')}-'
        '${at.day.toString().padLeft(2, '0')}';
  }

  return UsageModel.fixture(
    now: () => now,
    days: _report([
      // The bridge sends both ends of the range: one day more than it asked.
      for (final (i, tokens) in const [
        (7, 700000000),
        (6, 900000000),
        (5, 1400000000),
        (4, 1100000000),
        (3, 2100000000),
        (2, 800000000),
        (1, 1500000000),
        (0, 600000000),
      ])
        UsagePoint(key: day(i), costUSD: 14, tokens: tokens),
    ]),
    split: _report(const [
      UsagePoint(key: 'deepseek-v4.1-flash', costUSD: 40, tokens: 5500000000),
      UsagePoint(key: 'claude-sonnet-5', costUSD: 52, tokens: 2200000000),
      UsagePoint(key: 'qwen3-coder', costUSD: 0, tokens: 700000000),
    ]),
  );
}

/// A real host's settings: no stated order, one budget entry, and nothing on
/// this machine.
const realHostSettings = <String, Object?>{
  'lanes': 2,
  'providerPools': [
    {
      'name': 'by-priority',
      'routes': [
        {'model': 'ollama-cloud/deepseek-v4.1-flash:1214', 'thinking': 'low'},
        {
          'model': 'openscale.so/deepseek/deepseek-v4.1-flash',
          'thinking': 'low',
        },
      ],
    },
    {
      'name': 'reviews',
      'routes': [
        {'model': 'ollama-cloud/deepseek-v4.1-flash:1214'},
        {
          'model': 'openscale.so/deepseek/deepseek-v4.1-flash',
          'thinking': 'low',
        },
      ],
    },
  ],
  'providerBudgets': {
    'openscale.so': {'turns': 6, 'kind': 'unlimited', 'fullSpeedTurns': 2},
  },
  'providerSpillPercent': 80,
};

/// The Order tab over [realHostSettings].
OrderModel realOrderFixture() {
  final base = inferenceRouting(
    settings: FactoryHostSettings.fromJson(realHostSettings),
  );
  return orderFixture(
    routing: InferenceRouting(
      settings: base.settings,
      models: ModelsConfig(
        budgets: inferenceModels.budgets,
        customAgents: const [],
        providers: {
          'ollama-cloud': _provider('https://ollama.example/v1'),
          'openscale.so': _provider('https://openscale.example/v1'),
        },
        models: inferenceModels.models,
        overrides: const {},
        discovered: const {},
      ),
      defaults: {
        for (final view in base.defaults.values)
          '/home/u/marshal': FactoryDefaultsView(
            required: view.required,
            repositories: view.repositories,
            settingsVersion: view.settingsVersion,
            fields: const {
              'implementerPool': FactoryDefaultField(
                value: 'by-priority',
                source: 'project',
              ),
              'reviewerPool': FactoryDefaultField(
                value: 'reviews',
                source: 'project',
              ),
            },
          ),
      },
    ),
  );
}
