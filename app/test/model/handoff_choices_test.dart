import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';

/// One registered repository, as the bridge answers it.
Repo _repo({
  String id = 'repo-1',
  String? branch = 'main',
  String? credRef,
  String? forge = 'github',
}) => Repo(
  id: id,
  url: 'https://github.com/acme/$id',
  branch: branch,
  credRef: credRef,
  ownerID: 'owner-1',
  forge: forge,
);

/// One credential, as the bridge answers it: a reference, a kind, and whether
/// the secret it points at can be read now.
Credential _credential({
  String id = 'cred-1',
  String kind = 'pat',
  bool set = true,
}) => Credential(id: id, kind: kind, set: set);

/// One provider, as GET /api/models reports it.
const _provider = ProviderView(
  type: 'ollama',
  baseURL: 'http://127.0.0.1:11434',
  toolCalling: true,
  hasKey: false,
  keySource: 'none',
);

/// The host's models, as GET /api/models answers them.
ModelsConfig _models({
  Map<String, ProviderView> providers = const {'local': _provider},
  ModelSlots slots = const ModelSlots(),
  Map<String, List<DiscoveredModel>> discovered = const {},
}) => ModelsConfig(
  providers: providers,
  models: slots,
  overrides: const {},
  discovered: discovered,
  customAgents: const [],
  budgets: const Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'pause',
    onAgentCap: 'pause',
  ),
);

/// The one repository [choices] offers.
HandoffRepository _only(HandoffChoices choices) => choices.repositories.single;

void main() {
  test('a token credential is ready', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1')],
      credentials: [_credential(kind: 'pat')],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.ready);
    expect(_only(choices).problem, isNull);
    expect(_only(choices).branch, 'main');
    expect(_only(choices).forge, 'github');
  });

  test('a vault credential is ready', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1')],
      credentials: [_credential(kind: 'vault')],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.ready);
    expect(_only(choices).problem, isNull);
  });

  test('a repository with no credential says where to add one', () {
    final choices = HandoffChoices.of(
      repos: [_repo()],
      credentials: const [],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.none);
    expect(
      _only(choices).problem,
      'repo-1 has no credential. Add one in Settings, under Connections.',
    );
  });

  test('a credential reference the host does not know is no credential', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'gone')],
      credentials: [_credential(id: 'cred-1')],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.none);
  });

  test('a credential that holds no secret says so', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1')],
      credentials: [_credential(set: false)],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.missing);
    expect(
      _only(choices).problem,
      "repo-1's credential holds no secret. Set it in Settings, under "
      'Connections.',
    );
  });

  test('an ssh credential can push but cannot open pull requests', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1')],
      credentials: [_credential(kind: 'ssh')],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.pushOnly);
    expect(
      _only(choices).problem,
      "repo-1's credential can push but cannot open pull requests. "
      'Use a token.',
    );
  });

  test('a credential kind the factory cannot use is no credential', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1')],
      credentials: [_credential(kind: 'carrier-pigeon')],
      models: _models(),
    );

    expect(_only(choices).credential, RepositoryCredential.none);
  });

  test('a Gitea repository is one the factory can drive', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1', forge: 'gitea')],
      credentials: [_credential()],
      models: _models(),
    );

    expect(_only(choices).problem, isNull);
  });

  test('the forge is stated before the credential', () {
    // The bridge refuses a forge it cannot drive before it ever looks at the
    // credential, and the sheet says the first thing that stops it.
    final choices = HandoffChoices.of(
      repos: [_repo(forge: 'bitbucket')],
      credentials: const [],
      models: _models(),
    );

    expect(
      _only(choices).problem,
      'The factory cannot drive a bitbucket repository yet. It works on '
      'GitHub, Gitea and Forgejo repositories.',
    );
  });

  test('the default slot names what a pass that states nothing runs', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(slots: const ModelSlots(default_: 'local/qwen3-coder')),
    );

    expect(choices.defaultModel, 'local/qwen3-coder');
    expect(
      [for (final model in choices.models) model.ref],
      ['local/qwen3-coder'],
    );
  });

  test('a review pass starts on the reviewer slot', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        slots: const ModelSlots(
          default_: 'local/qwen3-coder',
          reviewer: 'local/reviewer',
        ),
      ),
    );

    expect(choices.reviewerModel, 'local/reviewer');
    expect(choices.defaultModel, 'local/qwen3-coder');
  });

  test('with no reviewer slot the reviewer follows the default', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(slots: const ModelSlots(default_: 'local/qwen3-coder')),
    );

    expect(choices.reviewerModel, 'local/qwen3-coder');
  });

  test('a model ref is offered when its provider is configured', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        slots: const ModelSlots(default_: 'local/qwen3-coder'),
        discovered: {
          'local': [const DiscoveredModel(id: 'qwen3-coder')],
        },
      ),
    );

    expect(choices.configuredProviders, {'local'});
    expect(choices.hasProviderFor('local/qwen3-coder'), isTrue);
    // The provider the ref names is what decides: a host that configures no
    // `remote` could never resolve a ref that names it.
    expect(choices.hasProviderFor('remote/strong'), isFalse);
    // A bare name is not a ref at all.
    expect(choices.hasProviderFor('local'), isFalse);
    expect(choices.hasProviderFor(''), isFalse);
  });

  test('a host with no models offers nothing', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(providers: const {}),
    );

    expect(choices.models, isEmpty);
    expect(choices.defaultModel, '');
    expect(choices.reviewerModel, '');
    expect(choices.repositories, isEmpty);
  });

  test('a repository is looked up by its id', () {
    final choices = HandoffChoices.of(
      repos: [
        _repo(id: 'repo-1', credRef: 'cred-1'),
        _repo(id: 'repo-2'),
      ],
      credentials: [_credential()],
      models: _models(),
    );

    expect(choices.repository('repo-2')?.id, 'repo-2');
    expect(choices.repository('repo-3'), isNull);
  });

  // A host's implementer pools travel with its choices (factory provider
  // pools design): the sheet offers them, and a pool the host does not define
  // is refused before the handoff is sent.
  test('the host pools are offered and looked up by name', () {
    const pool = FactoryProviderPool(
      name: 'pilot',
      routes: [
        FactoryProviderPoolRoute(
          model: 'openscale/deepseek/deepseek-v4.1-flash',
          thinking: 'high',
        ),
        FactoryProviderPoolRoute(
          model: 'ollama-cloud/deepseek-v4.1-flash:1214',
        ),
      ],
    );
    final choices = HandoffChoices.of(
      repos: [_repo(id: 'repo-1')],
      credentials: [_credential()],
      models: _models(),
      pools: const [pool],
    );

    expect(choices.providerPools, hasLength(1));
    expect(choices.hasPool('pilot'), isTrue);
    expect(choices.pool('pilot')?.routes.first.model, contains('openscale'));
    expect(choices.pool(' pilot ')?.name, 'pilot', reason: 'trimmed');
    expect(choices.hasPool('ghost'), isFalse);
    // A host that defines no pool offers none: the sheet then draws the
    // model alone, exactly as a bridge that omits pool support always did.
    const plain = HandoffChoices();
    expect(plain.providerPools, isEmpty);
    expect(plain.hasPool('pilot'), isFalse);
  });
}
