import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show
        Budgets,
        DiscoveredModel,
        ModelOverride,
        ModelSlots,
        ModelsConfig,
        ProviderView;
import 'package:marshal_app/src/model/model_choices.dart';

/// The shared direct-model helpers: the `provider/model` choices a host
/// offers, and the `{model, thinking}` pair a session or a Factory pass runs
/// on.
void main() {
  const budgets = Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'warn',
    onAgentCap: 'warn',
  );

  ModelsConfig config({
    Map<String, List<DiscoveredModel>> discovered = const {},
    ModelSlots slots = const ModelSlots(),
    Map<String, ModelOverride> overrides = const {},
    Map<String, ProviderView> providers = const {},
  }) => ModelsConfig(
    providers: providers,
    models: slots,
    overrides: overrides,
    discovered: discovered,
    customAgents: const [],
    budgets: budgets,
  );

  group('ModelChoice', () {
    test('splits a ref at its first slash, so a model id may hold one', () {
      expect(ModelChoice.split('local/qwen3-coder'), ('local', 'qwen3-coder'));
      expect(ModelChoice.split('openrouter/meta-llama/llama-3'), (
        'openrouter',
        'meta-llama/llama-3',
      ));
    });

    test('a ref with no provider or no model is not a choice', () {
      expect(ModelChoice.split('local'), ('', 'local'));
      expect(ModelChoice.split('local/'), ('', 'local/'));
      expect(ModelChoice.split('/model'), ('', '/model'));
    });
  });

  group('RouteSpec', () {
    test('an empty spec is empty and inherits', () {
      const spec = RouteSpec();
      expect(spec.isEmpty, isTrue);
      expect(spec.toJson(), isEmpty);
      expect(spec.label, '');
    });

    test('reads the object a routing value holds', () {
      expect(
        RouteSpec.of({'model': 'local/qwen3', 'thinking': 'high'}),
        const RouteSpec(model: 'local/qwen3', thinking: 'high'),
      );
      expect(
        RouteSpec.of({'model': 'local/qwen3'}),
        const RouteSpec(model: 'local/qwen3'),
      );
    });

    test('reads a bare string as the model alone', () {
      expect(
        RouteSpec.of('local/qwen3'),
        const RouteSpec(model: 'local/qwen3'),
      );
    });

    test('anything else is no routing at all', () {
      expect(RouteSpec.of(null).isEmpty, isTrue);
      expect(RouteSpec.of(42).isEmpty, isTrue);
      expect(RouteSpec.of({'model': 7}).model, '');
    });

    test('toJson omits what it does not set', () {
      expect(const RouteSpec(model: 'local/qwen3', thinking: 'high').toJson(), {
        'model': 'local/qwen3',
        'thinking': 'high',
      });
      expect(const RouteSpec(model: 'local/qwen3').toJson(), {
        'model': 'local/qwen3',
      });
      expect(const RouteSpec(thinking: 'high').toJson(), {'thinking': 'high'});
    });

    test('labels the pair as a person reads it', () {
      expect(
        const RouteSpec(model: 'local/qwen3', thinking: 'high').label,
        'local/qwen3 (high)',
      );
      expect(const RouteSpec(model: 'local/qwen3').label, 'local/qwen3');
    });

    test('copyWith changes one field and keeps the other', () {
      const spec = RouteSpec(model: 'local/qwen3', thinking: 'high');
      expect(
        spec.copyWith(thinking: 'low'),
        const RouteSpec(model: 'local/qwen3', thinking: 'low'),
      );
      expect(
        spec.copyWith(model: 'local/other'),
        const RouteSpec(model: 'local/other', thinking: 'high'),
      );
    });

    test('keeps an external agent and its options', () {
      const raw = {
        'agent': 'claude',
        'options': {'model': 'haiku', 'effort': 'low'},
      };
      final spec = RouteSpec.of(raw);
      expect(spec.agent, 'claude');
      expect(spec.options, {'model': 'haiku', 'effort': 'low'});
      expect(spec.toJson(), raw);
      expect(spec.isEmpty, isFalse);
      // Option values that are not strings are ignored.
      expect(
        RouteSpec.of({
          'agent': 'claude',
          'options': {'model': 7},
        }).options,
        isEmpty,
      );
    });

    test('names an external agent', () {
      expect(const RouteSpec(agent: 'claude').label, 'claude');
      expect(
        const RouteSpec(agent: 'claude', options: {'model': 'haiku'}).label,
        'claude (haiku)',
      );
      expect(
        const RouteSpec(
          agent: 'claude',
          options: {'model': 'haiku', 'effort': 'low'},
        ).label,
        'claude (haiku, low)',
      );
      expect(
        const RouteSpec(
          agent: 'claude',
          options: {'model': 'haiku', 'effort': 'low', 'sandbox': 'read-only'},
        ).label,
        'claude (haiku, low, read-only)',
      );
      expect(
        const RouteSpec(
          agent: 'claude',
          options: {'model': 'haiku', 'thought_level': 'low'},
        ).label,
        'claude (haiku, low)',
      );
      expect(
        const RouteSpec(
          agent: 'antigravity',
          options: {
            'model': 'gemini-4-carbon',
            'thought_level': 'high',
            'sandbox': 'read-only',
          },
        ).label,
        'antigravity (gemini-4-carbon, high, read-only)',
      );
    });

    test('choosing a model replaces the agent', () {
      const spec = RouteSpec(agent: 'claude', options: {'model': 'haiku'});
      final next = spec.copyWith(model: 'local/qwen3');
      expect(next.agent, '');
      expect(next.options, isEmpty);
      expect(next.model, 'local/qwen3');
      expect(spec.copyWith(thinking: 'high').agent, '');
    });
  });

  group('modelChoicesOf', () {
    test('unions discovery, the four slots and the override keys', () {
      final choices = modelChoicesOf(
        config(
          discovered: {
            'local': [
              const DiscoveredModel(
                id: 'qwen3-coder',
                contextWindow: 131072,
                maxOutputTokens: 8192,
                thinkingLevels: ['low', 'high'],
              ),
            ],
          },
          slots: const ModelSlots(
            default_: 'local/qwen3-coder',
            fast: 'local/qwen3-small',
            reviewer: 'remote/strong',
            embedding: 'local/nomic-embed',
          ),
          overrides: {
            'remote/tuned': const ModelOverride(contextWindow: 32000),
          },
        ),
      );
      expect(
        [for (final choice in choices) choice.ref],
        [
          'local/nomic-embed',
          'local/qwen3-coder',
          'local/qwen3-small',
          'remote/strong',
          'remote/tuned',
        ],
      );
    });

    test('deduplicates a ref named twice, keeping the discovered facts', () {
      final choices = modelChoicesOf(
        config(
          discovered: {
            'local': [
              const DiscoveredModel(
                id: 'qwen3-coder',
                contextWindow: 131072,
                thinkingLevels: ['low', 'high'],
              ),
            ],
          },
          slots: const ModelSlots(default_: 'local/qwen3-coder'),
          overrides: {
            // A slot and its override name the same model: one row, not two.
            'local/qwen3-coder': const ModelOverride(
              contextWindow: 131072,
              thinking: 'high',
            ),
          },
        ),
      );
      expect(choices, hasLength(1));
      expect(choices.single.contextWindow, 131072);
      expect(choices.single.thinkingLevels, ['low', 'high']);
    });

    test('an override supplies the limits when discovery has none', () {
      final choices = modelChoicesOf(
        config(
          overrides: {
            'remote/tuned': const ModelOverride(
              contextWindow: 32000,
              maxOutputTokens: 4096,
            ),
          },
        ),
      );
      expect(choices.single.contextWindow, 32000);
      expect(choices.single.maxOutputTokens, 4096);
      expect(choices.single.provider, 'remote');
      expect(choices.single.model, 'tuned');
    });

    test('a ref that is not provider/model is not offered', () {
      final choices = modelChoicesOf(
        config(slots: const ModelSlots(default_: 'no-slash-here')),
      );
      expect(choices, isEmpty);
    });

    test('an empty config offers nothing', () {
      expect(modelChoicesOf(config()), isEmpty);
    });
  });

  group('thinkingLevelsFor', () {
    test('answers the levels the model advertises', () {
      final choices = [
        const ModelChoice(
          ref: 'local/qwen3',
          provider: 'local',
          model: 'qwen3',
          thinkingLevels: ['low', 'high'],
        ),
      ];
      expect(thinkingLevelsFor(choices, 'local/qwen3'), ['low', 'high']);
    });

    test('falls back to the whole ladder when the model says nothing', () {
      final choices = [
        const ModelChoice(
          ref: 'local/qwen3',
          provider: 'local',
          model: 'qwen3',
        ),
      ];
      expect(thinkingLevelsFor(choices, 'local/qwen3'), defaultThinkingLevels);
    });

    test('falls back for a model the list has never seen', () {
      expect(
        thinkingLevelsFor(const [], 'local/unknown'),
        defaultThinkingLevels,
      );
    });

    test('the ladder runs from off to max', () {
      expect(defaultThinkingLevels.first, 'off');
      expect(defaultThinkingLevels.last, 'max');
    });
  });

  test(
    'an agent\'s Claude model is in every picker and never a suggestion',
    () {
      const choices = [
        ModelChoice(
          ref: 'agent:antigravity/gemini-4-carbon',
          provider: 'agent:antigravity',
          model: 'gemini-4-carbon',
        ),
        ModelChoice(
          ref: 'agent:antigravity/claude-sonnet-4',
          provider: 'agent:antigravity',
          model: 'claude-sonnet-4',
        ),
        ModelChoice(
          ref: 'agent:antigravity/gpt-x',
          provider: 'agent:antigravity',
          model: 'gpt-x',
        ),
      ];
      expect(pickerModelChoices(choices).map((c) => c.model), [
        'gemini-4-carbon',
        'claude-sonnet-4',
        'gpt-x',
      ]);
      expect(suggestedModelChoices(choices).map((c) => c.model), [
        'gemini-4-carbon',
        'gpt-x',
      ]);
      expect(isAgentClaudeModel(choices[1]), isTrue);
      expect(isAgentClaudeModel(choices[2]), isFalse);
      expect(
        isAgentClaudeModelRef('agent:antigravity/claude-sonnet-4'),
        isTrue,
      );
      expect(
        isAgentClaudeModelRef('agent:antigravity/gemini-4-carbon'),
        isFalse,
      );
      expect(isAgentClaudeModelRef('provider/claude-sonnet-4'), isFalse);
      expect(
        isAgentClaudeModelRef('agent:antigravity@sam/claude-sonnet-4'),
        isTrue,
      );

      // Another agent's Claude model is not Antigravity's: Claude Agent's own
      // claude-* models stay in the suggestions.
      const claudeAgent = ModelChoice(
        ref: 'agent:claude/claude-sonnet-4',
        provider: 'agent:claude',
        model: 'claude-sonnet-4',
      );
      expect(isAgentClaudeModel(claudeAgent), isFalse);
      expect(isAgentClaudeModelRef('agent:claude/claude-sonnet-4'), isFalse);
      expect(
        suggestedModelChoices([...choices, claudeAgent]).map((c) => c.ref),
        [
          'agent:antigravity/gemini-4-carbon',
          'agent:antigravity/gpt-x',
          'agent:claude/claude-sonnet-4',
        ],
      );
    },
  );
}
