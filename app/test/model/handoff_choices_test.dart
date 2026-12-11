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

/// The host's models, as GET /api/models answers them.
ModelsConfig _models({
  Map<String, Map<String, Binding>> profiles = const {},
  String defaultProfile = '',
  String activePreset = '',
  Set<String> presets = const {},
}) => ModelsConfig(
  providers: const {},
  models: const ModelSlots(),
  overrides: const {},
  discovered: const {},
  presets: {
    for (final name in presets)
      name: const Preset(provider: 'local', model: 'fast'),
  },
  profiles: profiles,
  customAgents: const [],
  defaultProfile: defaultProfile,
  activePreset: activePreset,
  roles: const [],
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

  test('a repository on another forge says the factory is GitHub only', () {
    final choices = HandoffChoices.of(
      repos: [_repo(credRef: 'cred-1', forge: 'gitea')],
      credentials: [_credential()],
      models: _models(),
    );

    expect(
      _only(choices).problem,
      'The factory works on GitHub repositories only.',
    );
  });

  test('the forge is stated before the credential', () {
    // The bridge refuses a forge it cannot drive before it ever looks at the
    // credential, and the sheet says the first thing that stops it.
    final choices = HandoffChoices.of(
      repos: [_repo(forge: 'gitea')],
      credentials: const [],
      models: _models(),
    );

    expect(
      _only(choices).problem,
      'The factory works on GitHub repositories only.',
    );
  });

  test('the default profile is listed first, the rest sorted', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        profiles: const {
          'reviewer': {'build': Binding(preset: 'local')},
          'single': {'build': Binding(preset: 'local')},
          'planner': {'build': Binding(preset: 'local')},
        },
        defaultProfile: 'single',
      ),
    );

    expect(choices.profiles, ['single', 'planner', 'reviewer']);
    expect(choices.defaultProfile, 'single');
    expect(choices.hasProfile('planner'), isTrue);
    expect(choices.hasProfile('gone'), isFalse);
  });

  test('an implicit default is listed when an active preset implies it', () {
    // A host may name a profile it does not store: the preset in force is what
    // the bridge resolves that name through, so the sheet may offer it.
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(defaultProfile: 'single', activePreset: 'work'),
    );

    expect(choices.profiles, ['single']);
    expect(choices.defaultProfile, 'single');
  });

  test('an implicit default is listed when exactly one preset implies it', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(defaultProfile: 'single', presets: const {'local'}),
    );

    expect(choices.profiles, ['single']);
  });

  test('an implicit default is left out when nothing implies it', () {
    // No preset is in force and the host states several, so nothing resolves
    // the name: offering it would hand over a route the bridge refuses.
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        defaultProfile: 'single',
        presets: const {'local', 'work'},
      ),
    );

    expect(choices.profiles, isEmpty);
    expect(choices.defaultProfile, '');
  });

  test('a host with stored profiles is listed without an implicit default', () {
    // The stated default is not stored and nothing implies it, so the stored
    // profiles are what the sheet offers, and its first one is the default.
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        profiles: const {
          'reviewer': {'build': Binding(preset: 'local')},
          'single': {'build': Binding(preset: 'local')},
        },
        defaultProfile: 'gone',
      ),
    );

    expect(choices.profiles, ['reviewer', 'single']);
    expect(choices.defaultProfile, 'reviewer');
  });

  test('a stored default is listed first even without a preset', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(
        profiles: const {
          'alpha': {'build': Binding(preset: 'local')},
          'zeta': {'build': Binding(preset: 'local')},
        },
        defaultProfile: 'zeta',
      ),
    );

    expect(choices.profiles, ['zeta', 'alpha']);
    expect(choices.defaultProfile, 'zeta');
  });

  test('a host with no models offers no profile', () {
    final choices = HandoffChoices.of(
      repos: const [],
      credentials: const [],
      models: _models(),
    );

    expect(choices.profiles, isEmpty);
    expect(choices.defaultProfile, '');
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
}
