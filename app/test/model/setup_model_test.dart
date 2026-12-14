import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/setup_model.dart';

/// One provider, as GET /api/models reports it.
const _provider = ProviderView(
  type: 'ollama',
  baseURL: 'http://127.0.0.1:11434',
  toolCalling: true,
  hasKey: false,
  keySource: 'none',
);

/// A host's models, as GET /api/models answers them.
ModelsConfig _models({
  Map<String, ProviderView> providers = const {'local': _provider},
  String defaultSlot = '',
}) => ModelsConfig(
  providers: providers,
  models: ModelSlots(default_: defaultSlot),
  overrides: const {},
  discovered: const {},
  customAgents: const [],
  budgets: const Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'pause',
    onAgentCap: 'pause',
  ),
);

void main() {
  test('a new daemon shows every step, in order', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(providers: const {}),
      hasProject: false,
    );

    expect(setup.missing, [
      SetupStep.provider,
      SetupStep.model,
      SetupStep.project,
    ]);
    expect(setup.canStart, isFalse);
    expect(setup.complete, isFalse);
    expect(setup.startBlocker, 'Connect a model provider.');
  });

  test('a provider with no default leaves the model step', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(),
      hasProject: true,
    );

    expect(setup.missing, [SetupStep.model]);
    expect(
      setup.wordsFor(setup.missing.single),
      'Choose the model agents run.',
    );
    expect(setup.canStart, isFalse);
  });

  test('a default whose provider is gone is not ready', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(defaultSlot: 'gone/qwen3-8b'),
      hasProject: true,
    );

    expect(setup.missing, [SetupStep.model]);
    expect(setup.canStart, isFalse);
    // The reference is read even though it cannot resolve, so a surface can
    // name what the slot holds while it says it will not run.
    expect(setup.defaultProvider, 'gone');
    expect(setup.defaultModelName, 'qwen3-8b');
  });

  test('a configured provider and its default run, with a project left', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(defaultSlot: 'local/qwen3-8b'),
      hasProject: false,
    );

    expect(setup.canStart, isTrue);
    expect(setup.missing, [SetupStep.project]);
    expect(setup.startBlocker, isNull);
    expect(setup.complete, isFalse);
  });

  test('everything done is complete and says nothing', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(defaultSlot: 'local/qwen3-8b'),
      hasProject: true,
    );

    expect(setup.missing, isEmpty);
    expect(setup.complete, isTrue);
    expect(setup.canStart, isTrue);
  });

  test('an unreachable host is only unreachable', () {
    final setup = HostSetup.of(
      host: 'build',
      reachable: false,
      models: _models(defaultSlot: 'local/qwen3-8b'),
      hasProject: true,
    );

    expect(setup.missing, [SetupStep.reachable]);
    expect(setup.wordsFor(SetupStep.reachable), 'build did not answer.');
    expect(setup.canStart, isFalse);
  });

  test('a failed models read leaves the model step undone', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: null,
      hasProject: true,
    );

    expect(setup.missing, [SetupStep.provider, SetupStep.model]);
    expect(setup.canStart, isFalse);
  });

  test('an external agent host runs with no provider of its own', () {
    final setup = HostSetup.of(
      host: 'laptop',
      reachable: true,
      models: _models(providers: const {}),
      hasProject: true,
      externalAgent: true,
    );

    expect(setup.missing, isEmpty);
    expect(setup.canStart, isTrue);
  });
}
