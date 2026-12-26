import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/expected_checks.dart';
import 'package:marshal_app/src/model/handoff_model.dart' show FieldSource;
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/section_model.dart' show SaveState;
import 'package:marshal_app/src/model/model_choices.dart';

/// The settings the fixture bridge holds: an agent profile, a mode, an intake
/// and a factory default block, with no role override of its own. Expected
/// checks are read and written exactly, so the fixture states them as the
/// wire does.
ProjectSettings stored({
  int maxRounds = 3,
  String agentProfile = 'balanced',
  String? agent,
  List<Map<String, Object>> expectedChecks = const [],
  Map<String, Object?>? ocr,
  List<Map<String, Object?>> ocrProfiles = const [],
  Map<String, Object?>? pictureReview,
}) => ProjectSettings.fromJson({
  'routing': {'profile': agentProfile, 'model': 'kept'},
  'mode': 'act',
  'agent': ?agent,
  'auto': true,
  'shipTarget': 'merge',
  'intake': {
    'repoId': 'repo-1',
    'labels': ['studio'],
  },
  'factoryDefaults': {
    'targetBranch': 'main',
    'maxRounds': maxRounds,
    'ciPollSeconds': 30,
    'ciWaitSeconds': 900,
    if (expectedChecks.isNotEmpty) 'expectedChecks': expectedChecks,
    'ocr': ?ocr,
  },
  if (ocrProfiles.isNotEmpty) 'ocrProfiles': ocrProfiles,
  'pictureReview': ?pictureReview,
});

/// One safe Open Code Review profile descriptor, as the host offers it on a
/// settings read: the alias a project may name and the destination it sends a
/// shadow run's change to.
Map<String, Object?> ocrProfile(
  String alias, {
  String digest = 'a1',
  String origin = 'http://127.0.0.1:11434',
  String model = 'qwen3-coder',
  String version = '0.1.0',
  bool available = true,
}) => {
  'alias': alias,
  'digest': digest,
  'origin': origin,
  'model': model,
  'version': version,
  'available': available,
};

/// A model over [settings], whose reads and writes a test scripts.
class Scripted {
  Scripted({
    ProjectSettings? settings,
    String etag = 'v1',
    Future<ProjectSettingsVersion> Function(ProjectSettings, String?)? write,
  }) : current = settings ?? stored(),
       currentTag = etag,
       // Dart has no private named parameter.
       // ignore: prefer_initializing_formals
       _write = write;

  ProjectSettings current;
  String currentTag;
  final Future<ProjectSettingsVersion> Function(ProjectSettings, String?)?
  _write;

  /// Every write the model sent, oldest first: the document and the tag.
  final writes = <({ProjectSettings settings, String? etag})>[];

  ProjectModel model({
    Future<ExternalAgents> Function()? readAgents,
    Future<String?> Function()? person,
    Future<List<ModelChoice>> Function()? readModels,
    Future<String?> Function()? readQuickDecisions,
    Future<void> Function(String ref, String value)? putSecret,
  }) => ProjectModel(
    root: '/home/u/alpha',
    name: 'alpha',
    now: () => DateTime.utc(2026, 11, 17, 4, 12),
    read: () async =>
        ProjectSettingsVersion(settings: current, etag: currentTag),
    write: (settings, etag) async {
      writes.add((settings: settings, etag: etag));
      final scripted = _write;
      if (scripted != null) return scripted(settings, etag);
      current = settings;
      currentTag = 'v2';
      return ProjectSettingsVersion(settings: settings, etag: currentTag);
    },
    readAgents: readAgents,
    person: person,
    readModels: readModels,
    readQuickDecisions: readQuickDecisions,
    putSecret: putSecret,
  );
}

/// A host whose Claude agent has two accounts, Sam's and Bob's.
ExternalAgents claudeAccounts() => ExternalAgents.fromJson({
  'agents': {
    'claude': {'command': 'claude', 'title': 'Claude Agent', 'plans': true},
    'claude@sam': {
      'command': 'claude',
      'title': 'Claude Agent (Sam)',
      'plans': true,
      'accountOf': 'claude',
      'person': 'sam@example.com',
    },
    'claude@bob': {
      'command': 'claude',
      'title': 'Claude Agent (Bob)',
      'plans': true,
      'accountOf': 'claude',
      'person': 'bob@example.com',
    },
  },
  'detected': <Object?>[],
  'projects': <Object?>[],
  'keyStore': 'keychain',
});

/// One host's configured external agents, as the bridge lists them: the
/// catalog's title for a known program, and the entry's name beside it.
ExternalAgents configured(Map<String, String> agents) =>
    ExternalAgents.fromJson({
      'agents': {
        for (final MapEntry(key: name, value: title) in agents.entries)
          name: {'command': name, 'title': title, 'plans': false},
      },
      'detected': <Object?>[],
      'projects': <Object?>[],
      'keyStore': 'keychain',
    });

void main() {
  test('a read fills the draft, and a save names the tag it read', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);

    await model.load();

    expect(model.settings, isNotNull);
    expect(model.etag, 'v1');
    expect(model.draft!.agentRoute, const RouteSpec(model: 'kept'));
    expect(model.dirty, isFalse);

    model.setRounds('5');
    expect(model.dirty, isTrue);
    expect(model.hasUnsavedEdits, isTrue);

    await model.save();

    expect(fixture.writes, hasLength(1));
    expect(fixture.writes.single.etag, 'v1');
    expect(fixture.writes.single.settings.factoryDefaults!.maxRounds, 5);
    expect(model.etag, 'v2');
    expect(model.dirty, isFalse);
    expect(model.saveState, SaveState.clean);
  });

  test('a stale save keeps the edit', () async {
    final fixture = Scripted(
      write: (settings, etag) async =>
          throw BridgeFailure(412, 'the settings changed elsewhere'),
    );
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setRounds('7');
    await model.save();

    expect(model.saveState, SaveState.stale);
    expect(model.stale, isTrue);
    expect(model.saveError, 'the settings changed elsewhere');
    // The edit is kept, so it can be saved against what is there now.
    expect(model.draft!.rounds, '7');
    expect(model.hasUnsavedEdits, isTrue);
  });

  test('a reload after a stale save keeps the edit', () async {
    final fixture = Scripted(
      write: (settings, etag) async =>
          throw BridgeFailure(412, 'the settings changed elsewhere'),
    );
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setRounds('7');
    await model.save();
    expect(model.stale, isTrue);

    // Another surface saved five rounds in between.
    fixture.current = stored(maxRounds: 5);
    fixture.currentTag = 'v2';

    await model.reloadAfterStale();

    expect(model.settings!.factoryDefaults!.maxRounds, 5);
    expect(model.etag, 'v2');
    expect(model.draft!.rounds, '7');
    expect(model.saveState, SaveState.dirty);
    expect(model.stale, isFalse);
  });

  test('pass overrides follow the agent route and reset', () async {
    final model = Scripted().model();
    addTearDown(model.dispose);
    await model.load();

    // With no route of its own, the implementer follows the agent default.
    expect(
      model.sourceOf(ProjectField.implementerRoute),
      FieldSource.inherited,
    );
    expect(model.draft!.effectiveImplementer, const RouteSpec(model: 'kept'));

    // An override is marked as one and takes effect at once.
    model.setImplementerRoute(const RouteSpec(model: 'local/deep'));
    expect(
      model.sourceOf(ProjectField.implementerRoute),
      FieldSource.overridden,
    );
    expect(
      model.draft!.effectiveImplementer,
      const RouteSpec(model: 'local/deep'),
    );
    expect(model.draft!.effectiveReviewer, const RouteSpec(model: 'kept'));

    // Reset puts it back on the agent default, which follows a later change.
    model.resetImplementerRoute();
    expect(
      model.sourceOf(ProjectField.implementerRoute),
      FieldSource.inherited,
    );
    model.setAgentRoute(const RouteSpec(model: 'local/fast'));
    expect(
      model.draft!.effectiveImplementer,
      const RouteSpec(model: 'local/fast'),
    );
    expect(
      model.draft!.effectiveReviewer,
      const RouteSpec(model: 'local/fast'),
    );
  });

  test('an unstated field is absent, not a fallback', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    // Clearing the counts and returning Auto to inherited store no value.
    model.setRounds('');
    model.setCIPoll('');
    model.setAuto(AutoChoice.inherit);
    model.setIsolation(IsolationChoice.inherit);
    model.setTargetBranch('');
    await model.save();

    final written = fixture.writes.single.settings.toJson();
    expect(written.containsKey('auto'), isFalse);
    expect(written.containsKey('isolated'), isFalse);
    final factory = written['factoryDefaults'] as Map<String, dynamic>;
    expect(factory.containsKey('maxRounds'), isFalse);
    expect(factory.containsKey('ciPollSeconds'), isFalse);
    expect(factory.containsKey('targetBranch'), isFalse);
    // A member this build does not edit is kept.
    expect((written['routing'] as Map<String, dynamic>)['model'], 'kept');
  });

  test('a pass override keeps the route members it did not set', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setImplementerRoute(const RouteSpec(model: 'local/deep'));
    await model.save();

    final factory =
        fixture.writes.single.settings.toJson()['factoryDefaults']
            as Map<String, dynamic>;
    expect(factory['implementerRouting'], {'model': 'local/deep'});

    // The agent's own route keeps its unknown member.
    final routing =
        fixture.writes.single.settings.toJson()['routing']
            as Map<String, dynamic>;
    expect(routing, {'profile': 'balanced', 'model': 'kept'});
  });

  test('a project\'s agent is saved', () async {
    final fixture = Scripted();
    final model = fixture.model(
      readAgents: () async => configured({'claude': 'Claude Agent'}),
    );
    addTearDown(model.dispose);
    await model.load();

    // The host's configured agents are what the row offers, by title.
    expect(
      [for (final agent in model.configuredAgents) (agent.name, agent.title)],
      [('claude', 'Claude Agent')],
    );
    // An unstated agent is Marshal's own, which the settings do not name.
    expect(model.draft!.agent, '');
    expect(model.sourceOf(ProjectField.agent), FieldSource.inherited);

    model.setAgent('claude');
    expect(model.sourceOf(ProjectField.agent), FieldSource.overridden);
    await model.save();

    final written = fixture.writes.single.settings.toJson();
    expect(written['agent'], 'claude');
    // Nothing else in the document moved.
    expect(written['mode'], 'act');
    expect((written['routing'] as Map<String, dynamic>)['model'], 'kept');
    expect(model.draft!.agent, 'claude');
    expect(model.dirty, isFalse);
  });

  test(
    'the account that belongs to you is preferred for the agent row',
    () async {
      final fixture = Scripted(settings: stored(agent: 'claude'));
      final model = fixture.model(
        readAgents: () async => claudeAccounts(),
        person: () async => 'sam@example.com',
      );
      addTearDown(model.dispose);
      await model.load();

      // The row shows and the picker starts on Sam's account, while the draft
      // and the stored default stay claude: nobody has chosen here.
      expect(model.draft!.agent, 'claude');
      expect(model.shownAgent, 'claude@sam');
      expect(model.sourceOf(ProjectField.agent), FieldSource.inherited);
      expect(model.dirty, isFalse);
      expect(
        [for (final agent in model.configuredAgents) (agent.name, agent.title)],
        [
          ('claude', 'Claude Agent'),
          ('claude@bob', 'Claude Agent (Bob)'),
          ('claude@sam', 'Claude Agent (Sam)'),
        ],
      );

      // Saving something else writes the stored default back, never one
      // person's account for everyone.
      model.setRounds('5');
      await model.save();
      expect(fixture.writes.single.settings.toJson()['agent'], 'claude');
      expect(model.draft!.agent, 'claude');

      // Picking an account is a choice, saved as one.
      model.setAgent('claude@sam');
      expect(model.shownAgent, 'claude@sam');
      expect(model.sourceOf(ProjectField.agent), FieldSource.overridden);
      await model.save();
      expect(fixture.writes.last.settings.toJson()['agent'], 'claude@sam');
      expect(model.draft!.agent, 'claude@sam');
    },
  );

  test('a preferred account with a problem is not shown', () async {
    final fixture = Scripted(settings: stored(agent: 'claude'));
    final model = fixture.model(
      readAgents: () async => ExternalAgents.fromJson({
        'agents': {
          'claude': {
            'command': 'claude',
            'title': 'Claude Agent',
            'plans': true,
          },
          'claude@sam': {
            'command': 'claude',
            'title': 'Claude Agent (Sam)',
            'plans': true,
            'accountOf': 'claude',
            'person': 'sam@example.com',
            'problem': 'its folder is gone',
          },
        },
        'detected': <Object?>[],
        'projects': <Object?>[],
        'keyStore': 'keychain',
      }),
      person: () async => 'sam@example.com',
    );
    addTearDown(model.dispose);
    await model.load();

    expect(model.draft!.agent, 'claude');
    expect(model.shownAgent, 'claude');
  });

  test('a choice of the agent itself is kept over the suggestion', () async {
    final fixture = Scripted(settings: stored(agent: 'claude'));
    final model = fixture.model(
      readAgents: () async => claudeAccounts(),
      person: () async => 'sam@example.com',
    );
    addTearDown(model.dispose);
    await model.load();

    expect(model.shownAgent, 'claude@sam');
    model.setAgent('claude');
    expect(model.shownAgent, 'claude');
    expect(model.sourceOf(ProjectField.agent), FieldSource.inherited);
  });

  test('an explicit plain-agent choice survives a stale reload', () async {
    final fixture = Scripted(settings: stored(agent: 'claude'));
    final model = fixture.model(
      readAgents: () async => claudeAccounts(),
      person: () async => 'sam@example.com',
    );
    addTearDown(model.dispose);
    await model.load();
    model.setAgent('claude');
    expect(model.draft!.agent, 'claude');
    expect(model.shownAgent, 'claude');

    await model.reloadAfterStale();

    expect(model.draft!.agent, 'claude');
    expect(
      model.shownAgent,
      'claude',
      reason:
          'the reload must not turn the explicit pick back into the '
          'suggested account',
    );
  });

  test("a draft's own account is not replaced", () async {
    final fixture = Scripted(settings: stored(agent: 'claude@bob'));
    final model = fixture.model(
      readAgents: () async => claudeAccounts(),
      person: () async => 'sam@example.com',
    );
    addTearDown(model.dispose);
    await model.load();

    expect(model.draft!.agent, 'claude@bob');
  });

  test('an unrelated save keeps an agent this host does not have', () async {
    // The entry was removed from the host after the project defaulted to it.
    final fixture = Scripted(settings: stored(agent: 'gone'));
    final model = fixture.model(
      readAgents: () async => configured({'claude': 'Claude Agent'}),
    );
    addTearDown(model.dispose);
    await model.load();

    expect(model.draft!.agent, 'gone');
    expect(
      [for (final agent in model.configuredAgents) agent.name],
      ['claude'],
    );

    // Saving something else writes the agent back as it was stored.
    model.setRounds('5');
    await model.save();

    expect(fixture.writes.single.settings.toJson()['agent'], 'gone');
    expect(model.draft!.agent, 'gone');
  });

  test('clearing the agent removes it', () async {
    final fixture = Scripted(settings: stored(agent: 'claude'));
    final model = fixture.model(
      readAgents: () async => configured({'claude': 'Claude Agent'}),
    );
    addTearDown(model.dispose);
    await model.load();

    expect(model.draft!.agent, 'claude');

    model.setAgent('');
    expect(model.draft!.agent, '');
    expect(model.sourceOf(ProjectField.agent), FieldSource.overridden);
    await model.save();

    // Marshal's own is an absent member, never an empty one.
    expect(
      fixture.writes.single.settings.toJson().containsKey('agent'),
      isFalse,
    );
    expect(model.settings!.agent, isNull);
    expect(model.draft!.agent, '');
  });

  test('the models a host serves are what the pickers offer', () async {
    final fixture = Scripted();
    final model = fixture.model(
      readModels: () async => [
        const ModelChoice(
          ref: 'local/deep',
          provider: 'local',
          model: 'deep',
          thinkingLevels: ['low', 'high'],
        ),
      ],
    );
    addTearDown(model.dispose);

    await model.load();

    expect(
      [for (final choice in model.modelChoices) choice.ref],
      ['local/deep'],
    );
    expect(model.modelChoices.single.thinkingLevels, ['low', 'high']);
  });

  test('a model list that will not read leaves the pickers empty', () async {
    // The Defaults tab draws what it has: the route sheet's field still names
    // a ref, so an unreadable list is empty rather than a failed page.
    final fixture = Scripted();
    final model = fixture.model(
      readModels: () async => throw StateError('the host said no'),
    );
    addTearDown(model.dispose);

    await model.load();

    expect(model.modelChoices, isEmpty);
    expect(model.settings, isNotNull, reason: 'the page still loaded');
  });

  test('an unsaved edit is discarded back to the stored document', () async {
    final model = Scripted().model();
    addTearDown(model.dispose);
    await model.load();

    model.setTargetBranch('release');
    expect(model.dirty, isTrue);

    model.discardEdits();

    expect(model.draft!.targetBranch, 'main');
    expect(model.dirty, isFalse);
  });

  test('expected checks keep their exact keys through a save', () async {
    final keys = [
      {'kind': 'check_run', 'name': 'build', 'appId': 42},
      {'kind': 'check_run', 'name': 'build', 'appId': 7},
      {'kind': 'commit_status', 'name': 'ci:lint', 'appId': 0},
      {'kind': 'check_run', 'name': 'Windows:Build', 'appId': 1234},
    ];
    final fixture = Scripted(settings: stored(expectedChecks: keys));
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    // The same name on two apps is two checks, a colon can belong to a name
    // or a context, and case is the forge's.
    final draft = model.draft!;
    expect(draft.expectedChecksChoice, ExpectedChecksChoice.custom);
    expect(draft.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 7),
      const ExpectedCheck(kind: 'commit_status', name: 'ci:lint'),
      const ExpectedCheck(
        kind: 'check_run',
        name: 'Windows:Build',
        appID: 1234,
      ),
    ]);
    // The text is the canonical raw lines, which parse back to the same keys.
    expect(
      draft.expectedChecksText,
      [
        'check_run:build:42',
        'check_run:build:7',
        'commit_status:ci:lint',
        'check_run:Windows:Build:1234',
      ].join('\n'),
    );
    expect(
      parseExpectedChecks(draft.expectedChecksText).checks,
      draft.expectedChecks,
    );
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.inherited);

    await model.save();

    // The write holds exactly the keys it read, and nothing else moved.
    final written = fixture.writes.single.settings.toJson();
    final factory = written['factoryDefaults'] as Map<String, dynamic>;
    expect(factory['expectedChecks'], keys);
    expect(factory['targetBranch'], 'main');
    expect(factory['ciPollSeconds'], 30);
    expect(written['mode'], 'act');
    expect((written['routing'] as Map<String, dynamic>)['model'], 'kept');
    expect((written['intake'] as Map<String, dynamic>)['repoId'], 'repo-1');
  });

  test('clearing the expected checks follows the defaults again', () async {
    final fixture = Scripted(
      settings: stored(
        expectedChecks: [
          {'kind': 'commit_status', 'name': 'ci', 'appId': 0},
        ],
      ),
    );
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.clearExpectedChecks();

    expect(model.draft!.expectedChecksChoice, ExpectedChecksChoice.inherit);
    expect(model.draft!.expectedChecks, isEmpty);
    expect(model.draft!.expectedChecksText, '');
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.overridden);

    await model.save();

    final factory =
        fixture.writes.single.settings.toJson()['factoryDefaults']
            as Map<String, dynamic>;
    // Inherit is the one state that clears a stored list.
    expect(factory.containsKey('expectedChecks'), isFalse);
    // The rest of the factory block survives the clearing.
    expect(factory['maxRounds'], 3);
    expect(factory['targetBranch'], 'main');
  });

  test('invalid raw check text is kept and the save is refused', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setExpectedChecksText('check_run:build:42\nxyz');

    // The text is kept verbatim, with the checks that parsed beside it.
    expect(model.draft!.expectedChecksText, 'check_run:build:42\nxyz');
    expect(model.draft!.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
    expect(model.dirty, isTrue);

    await model.save();

    // Nothing was sent, and the refusal is the parser's own words.
    expect(fixture.writes, isEmpty);
    expect(model.saveState, SaveState.failed);
    expect(
      model.saveError,
      'Each check must be check_run:<name>:<app id> or '
      'commit_status:<context>; "xyz" is neither.',
    );
    // The edit survives the refusal, so it can be fixed and saved.
    expect(model.draft!.expectedChecksText, 'check_run:build:42\nxyz');
    expect(model.dirty, isTrue);

    model.setExpectedChecksText('check_run:build:42');
    await model.save();
    expect(fixture.writes, hasLength(1));
    expect(model.saveState, SaveState.clean);
    final factory =
        fixture.writes.single.settings.toJson()['factoryDefaults']
            as Map<String, dynamic>;
    expect(factory['expectedChecks'], [
      {'kind': 'check_run', 'name': 'build', 'appId': 42},
    ]);
  });

  test('expected checks reset to the stored document', () async {
    final fixture = Scripted(
      settings: stored(
        expectedChecks: [
          {'kind': 'check_run', 'name': 'build', 'appId': 42},
        ],
      ),
    );
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.clearExpectedChecks();
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.overridden);

    model.reset(ProjectField.expectedChecks);

    // Reset restores the stored choice, list and text.
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.inherited);
    expect(model.draft!.expectedChecksChoice, ExpectedChecksChoice.custom);
    expect(model.draft!.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
    expect(model.draft!.expectedChecksText, 'check_run:build:42');

    // Resetting again restores the same stored state, whatever was typed.
    model.setExpectedChecks([
      const ExpectedCheck(kind: 'commit_status', name: 'ci'),
    ]);
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.overridden);
    model.reset(ProjectField.expectedChecks);
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.inherited);
    expect(model.draft!.expectedChecksChoice, ExpectedChecksChoice.custom);
    expect(model.draft!.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
    expect(model.draft!.expectedChecksText, 'check_run:build:42');
  });

  test('expected checks reset to inherit when none are stated', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setExpectedChecks([
      const ExpectedCheck(kind: 'commit_status', name: 'ci'),
    ]);
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.overridden);

    model.reset(ProjectField.expectedChecks);

    expect(model.draft!.expectedChecksChoice, ExpectedChecksChoice.inherit);
    expect(model.draft!.expectedChecks, isEmpty);
    expect(model.draft!.expectedChecksText, '');
  });

  test('a stale save keeps the checks edit', () async {
    final fixture = Scripted(
      write: (settings, etag) async =>
          throw BridgeFailure(412, 'the settings changed elsewhere'),
    );
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setExpectedChecksText('check_run:build:42');
    await model.save();

    // The refusal is a conflict, not a problem with the text: the edit is
    // kept to be saved against what is there now.
    expect(model.saveState, SaveState.stale);
    expect(model.stale, isTrue);
    expect(model.saveError, 'the settings changed elsewhere');
    expect(model.draft!.expectedChecksText, 'check_run:build:42');
    expect(model.draft!.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
  });

  test('an empty custom list is written, and only inherit clears it', () async {
    final fixture = Scripted();
    final model = fixture.model();
    addTearDown(model.dispose);
    await model.load();

    model.setExpectedChecks(const []);

    // A custom choice with no checks is a statement the person made.
    expect(model.draft!.expectedChecksChoice, ExpectedChecksChoice.custom);
    expect(model.sourceOf(ProjectField.expectedChecks), FieldSource.overridden);

    await model.save();

    final written =
        fixture.writes.single.settings.toJson()['factoryDefaults']
            as Map<String, dynamic>;
    expect(written['expectedChecks'], isEmpty);

    // Inherit is the one state that clears it entirely.
    model.clearExpectedChecks();
    await model.save();
    final cleared =
        fixture.writes.last.settings.toJson()['factoryDefaults']
            as Map<String, dynamic>;
    expect(cleared.containsKey('expectedChecks'), isFalse);
  });

  test('an inherit-only draft removes an empty factory block', () {
    final settings = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
      'factoryDefaults': {
        'expectedChecks': [
          {'kind': 'commit_status', 'name': 'ci', 'appId': 0},
        ],
      },
    });
    final draft = ProjectDraft.of(settings).copyWith(
      expectedChecksChoice: ExpectedChecksChoice.inherit,
      expectedChecks: const <ExpectedCheck>[],
      expectedChecksText: '',
    );

    // The checks switch runs before the empty-block branch, so inherit
    // alone still removes a factory block that held nothing else.
    expect(draft.toJson(settings).containsKey('factoryDefaults'), isFalse);
  });

  group('expected check text', () {
    test('colons in a context and a name survive the round trip', () {
      final checks = [
        const ExpectedCheck(kind: 'commit_status', name: 'ci:lint'),
        const ExpectedCheck(
          kind: 'check_run',
          name: 'Windows:Build',
          appID: 1234,
        ),
        const ExpectedCheck(kind: 'check_run', name: 'build:', appID: 7),
      ];
      final text = formatExpectedChecks(checks);
      expect(
        text,
        [
          'commit_status:ci:lint',
          'check_run:Windows:Build:1234',
          'check_run:build::7',
        ].join('\n'),
      );
      final parsed = parseExpectedChecks(text);
      expect(parsed.error, isNull);
      expect(parsed.checks, checks);
      expect(parsed.text, text);
    });

    test('blank lines are skipped, and empty text states no checks', () {
      final parsed = parseExpectedChecks(' \n\ncheck_run:build:42\n  \n');
      expect(parsed.error, isNull);
      expect(parsed.checks, [
        const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
      ]);
      final empty = parseExpectedChecks(' \n\t\n');
      expect(empty.checks, isEmpty);
      expect(empty.error, isNull);
      expect(empty.text, ' \n\t\n');
    });

    test('each way a line can be wrong is named', () {
      for (final line in [
        'xyz',
        'build:42',
        'Check_Run:build:42',
        'check_run:build',
        'check_run::42',
        'check_run:build:0',
        'check_run:build:-3',
        'check_run:build:x',
        'commit_status:',
        'commit_status',
      ]) {
        final parsed = parseExpectedChecks(line);
        expect(
          parsed.error,
          'Each check must be check_run:<name>:<app id> or '
          'commit_status:<context>; "$line" is neither.',
          reason: line,
        );
        expect(parsed.text, line, reason: line);
        expect(parsed.checks, isEmpty, reason: line);
      }
    });

    test('a bad line keeps the checks that parsed before it', () {
      final parsed = parseExpectedChecks('commit_status:ci:lint\nnope');
      expect(parsed.checks, [
        const ExpectedCheck(kind: 'commit_status', name: 'ci:lint'),
      ]);
      expect(
        parsed.error,
        'Each check must be check_run:<name>:<app id> or '
        'commit_status:<context>; "nope" is neither.',
      );
    });

    test('one check parses from one line, or refuses', () {
      expect(
        ExpectedCheck.parse('check_run:build:42'),
        const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
      );
      expect(() => ExpectedCheck.parse('xyz'), throwsFormatException);
      expect(() => ExpectedCheck.parse(''), throwsFormatException);
    });

    test('a wire key is read and written without loss', () {
      const check = ExpectedCheck(kind: 'check_run', name: 'Build', appID: 42);
      final key = check.toKey();
      expect(ExpectedCheck.of(key), check);
      expect(key.toJson(), {'kind': 'check_run', 'name': 'Build', 'appId': 42});
      expect(check.line, 'check_run:Build:42');
      expect(check.words, 'Build (App 42)');
      const status = ExpectedCheck(kind: 'commit_status', name: 'ci/lint');
      expect(status.line, 'commit_status:ci/lint');
      expect(status.words, 'ci/lint');
      // The same name on two apps is two checks, and case is the forge's.
      expect(
        check,
        isNot(const ExpectedCheck(kind: 'check_run', name: 'Build', appID: 43)),
      );
      expect(
        check,
        isNot(const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42)),
      );
    });

    test(
      'observed evidence says its round and how long ago, never a stamp',
      () {
        final now = DateTime.utc(2026, 11, 17, 4, 12);
        const check = ExpectedCheck(
          kind: 'check_run',
          name: 'build',
          appID: 42,
        );
        expect(
          const ObservedCheck(
            check: check,
            observedAt: '2026-11-17T03:00:00Z',
            revision: 2,
          ).provenance(now),
          'seen in round 2, 1h 12m ago',
        );
        expect(
          const ObservedCheck(
            check: check,
            observedAt: '2026-11-17T04:11:30Z',
            revision: 3,
          ).provenance(now),
          'seen in round 3, just now',
        );
        expect(
          const ObservedCheck(
            check: check,
            observedAt: 'not a time',
            revision: 4,
          ).provenance(now),
          'seen in round 4',
        );
      },
    );
  });

  test('the project\'s schedules are its own', () async {
    final fixture = Scripted();
    final model = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => DateTime.utc(2026, 11, 17, 4, 12),
      read: () async => ProjectSettingsVersion(
        settings: fixture.current,
        etag: fixture.currentTag,
      ),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: etag),
      // The bridge lists every schedule and every watch it holds; the project
      // takes the ones that are its own.
      readSchedules: () async => const [
        Schedule(
          id: 's-1',
          name: 'nightly gate',
          recipe: 'gate',
          project: '/home/u/alpha',
          cron: '0 3 * * *',
          enabled: true,
          lastResult: 'passed',
          ownerID: 'owner-1',
        ),
        Schedule(
          id: 's-2',
          name: 'weekly review',
          recipe: 'review',
          project: '/home/u/alpha',
          cron: '0 9 * * 1',
          enabled: false,
          ownerID: 'owner-1',
        ),
        Schedule(
          id: 's-3',
          name: 'another project\'s',
          recipe: 'gate',
          project: '/home/u/beta',
          cron: '0 1 * * *',
          enabled: true,
          ownerID: 'owner-1',
        ),
      ],
      readWatches: () async => [
        WatchInfo(
          agentID: 'a-1',
          id: 'w-1',
          name: 'the gate',
          kind: 'command',
          state: 'watching',
          mode: 'interval',
          intervalMs: 5000,
          fireCount: 0,
          createdAt: 1763352000000,
          samples: const [],
        ),
        WatchInfo(
          agentID: 'a-2',
          id: 'w-2',
          name: 'another project\'s watch',
          kind: 'file',
          state: 'watching',
          mode: 'interval',
          intervalMs: 5000,
          fireCount: 0,
          createdAt: 1763352000000,
          samples: const [],
        ),
      ],
      projectOfAgent: (agentID) => switch (agentID) {
        'a-1' => '/home/u/alpha',
        'a-2' => '/home/u/beta',
        _ => null,
      },
    );
    addTearDown(model.dispose);

    await model.load();

    expect(
      [for (final schedule in model.automationSchedules) schedule.id],
      ['s-1', 's-2'],
    );
    // A watch belongs to the project its agent belongs to, not to whoever
    // asked for the list.
    expect([for (final watch in model.automationWatches) watch.id], ['w-1']);
  });

  group('Open Code Review', () {
    test('a project that states no OCR writes no ocr member', () async {
      final fixture = Scripted();
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      expect(model.draft!.ocrMode, '');
      expect(model.ocrProblem, isNull);
      expect(model.ocrProfiles, isEmpty);

      model.setRounds('5');
      await model.save();

      final factory =
          fixture.writes.single.settings.toJson()['factoryDefaults']
              as Map<String, dynamic>;
      expect(factory.containsKey('ocr'), isFalse);
    });

    test(
      'choosing shadow stores the profile alias and never a descriptor',
      () async {
        final fixture = Scripted(
          settings: stored(ocrProfiles: [ocrProfile('local')]),
        );
        final model = fixture.model();
        addTearDown(model.dispose);
        await model.load();

        expect(model.ocrProfiles.single.alias, 'local');
        expect(model.ocrProfiles.single.origin, 'http://127.0.0.1:11434');
        expect(model.ocrProfiles.single.model, 'qwen3-coder');

        model.setOcrShadow('local');
        expect(model.draft!.ocrMode, 'shadow');
        expect(model.draft!.ocrProfile, 'local');
        expect(model.draft!.ocrDigest, 'a1');
        expect(model.ocrProblem, isNull);
        expect(model.ocrDestination, 'http://127.0.0.1:11434 with qwen3-coder');
        expect(model.ocrDisclosure, contains('http://127.0.0.1:11434'));

        await model.save();

        final json = fixture.writes.single.settings.toJson();
        final factory = json['factoryDefaults'] as Map<String, dynamic>;
        // A project default names a mode and a profile; the descriptor is the
        // host's and is never stored as one (factory OCR D2).
        expect(factory['ocr'], {'mode': 'shadow', 'profile': 'local'});
        // The host's profile choices ride a read and are never echoed back.
        expect(json.containsKey('ocrProfiles'), isFalse);
      },
    );

    test(
      'a host that offers no profile keeps OCR off and blocks shadow',
      () async {
        final fixture = Scripted();
        final model = fixture.model();
        addTearDown(model.dispose);
        await model.load();

        expect(model.ocrProfiles, isEmpty);
        model.setOcrShadow('local');
        expect(
          model.ocrProblem,
          contains('does not offer'),
          reason: 'a profile the host offers no descriptor for cannot run',
        );

        await model.save();
        expect(fixture.writes, isEmpty);
        expect(model.saveError, contains('does not offer'));

        // Turning it off is always saveable, which is what keeps an old host
        // usable with OCR off.
        model.setOcrOff();
        expect(model.ocrProblem, isNull);
        await model.save();
        expect(fixture.writes, hasLength(1));
      },
    );

    test('a stored profile the host no longer offers stays visible', () async {
      // The project chose `gone`, and the host now offers something else: the
      // saved name stays shown, and the profile is not silently switched to
      // the one the host still offers (factory OCR D2).
      final fixture = Scripted(
        settings: stored(
          ocr: {'mode': 'shadow', 'profile': 'gone'},
          ocrProfiles: [ocrProfile('local')],
        ),
      );
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      expect(model.draft!.ocrMode, 'shadow');
      expect(model.draft!.ocrProfile, 'gone');
      expect(model.ocrOffered, isNull);
      expect(model.ocrDestination, isNull);
      expect(model.ocrProblem, contains('gone'));

      await model.save();
      expect(fixture.writes, isEmpty);
    });

    test('a profile whose digest changed asks to be chosen again', () async {
      final fixture = Scripted(
        settings: stored(ocrProfiles: [ocrProfile('local', digest: 'd1')]),
      );
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      model.setOcrShadow('local');
      expect(model.ocrProblem, isNull);

      // The host now describes `local` with a different digest, another
      // destination and another model, and the page reads it again while
      // keeping the person's edit.
      fixture.current = stored(
        ocr: {'mode': 'shadow', 'profile': 'local'},
        ocrProfiles: [
          ocrProfile(
            'local',
            digest: 'd2',
            origin: 'https://ocr.example.com',
            model: 'other-coder',
          ),
        ],
      );
      await model.reloadAfterStale();

      expect(model.draft!.ocrProfile, 'local');
      expect(model.ocrProblem, contains('changed since it was chosen'));
      expect(model.ocrProblem, contains('https://ocr.example.com'));
      await model.save();
      expect(fixture.writes, isEmpty);

      // Choosing it again accepts the destination the host offers now.
      model.setOcrShadow('local');
      expect(model.draft!.ocrDigest, 'd2');
      expect(model.ocrProblem, isNull);
      await model.save();
      expect(fixture.writes, hasLength(1));
    });

    test(
      'turning it off keeps the profile named and writes mode off',
      () async {
        final fixture = Scripted(
          settings: stored(
            ocr: {'mode': 'shadow', 'profile': 'local'},
            ocrProfiles: [ocrProfile('local')],
          ),
        );
        final model = fixture.model();
        addTearDown(model.dispose);
        await model.load();

        model.setOcrOff();
        expect(model.draft!.ocrMode, 'off');
        expect(model.draft!.ocrProfile, 'local');
        expect(model.ocrProblem, isNull);
        expect(model.ocrDestination, isNull);
        expect(model.ocrDisclosure, isEmpty);

        await model.save();
        final factory =
            fixture.writes.single.settings.toJson()['factoryDefaults']
                as Map<String, dynamic>;
        expect(factory['ocr'], {'mode': 'off', 'profile': 'local'});
      },
    );

    test('resetting OCR puts the stored setting back', () async {
      final fixture = Scripted(
        settings: stored(
          ocr: {'mode': 'shadow', 'profile': 'local'},
          ocrProfiles: [ocrProfile('local')],
        ),
      );
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      model.setOcrShadow('other');
      expect(model.sourceOf(ProjectField.ocr), FieldSource.overridden);

      model.reset(ProjectField.ocr);
      expect(model.draft!.ocrMode, 'shadow');
      expect(model.draft!.ocrProfile, 'local');
      expect(model.sourceOf(ProjectField.ocr), FieldSource.inherited);
    });

    test('an unrelated edit keeps the stored OCR setting', () async {
      final fixture = Scripted(
        settings: stored(
          ocr: {'mode': 'shadow', 'profile': 'local'},
          ocrProfiles: [ocrProfile('local')],
        ),
      );
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      model.setRounds('5');
      await model.save();

      final factory =
          fixture.writes.single.settings.toJson()['factoryDefaults']
              as Map<String, dynamic>;
      expect(factory['ocr'], {'mode': 'shadow', 'profile': 'local'});
      expect(factory['maxRounds'], 5);
    });
  });

  group('Picture review', () {
    final full = {
      'enabled': true,
      'projectUrl': 'https://app.argos-ci.com/team/site',
      'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
      'model': 'ollama-cloud/glm-5.4',
    };

    test('the settings go out and come back', () async {
      final fixture = Scripted(settings: stored(pictureReview: full));
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      final draft = model.draft!;
      expect(draft.pictureReviewEnabled, isTrue);
      expect(
        draft.pictureReviewProjectUrl,
        'https://app.argos-ci.com/team/site',
      );
      expect(
        draft.pictureReviewTokenRef,
        'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
      );
      expect(draft.pictureReviewModel, 'ollama-cloud/glm-5.4');
      expect(model.pictureReviewModelName, 'glm-5.4');
      expect(model.sourceOf(ProjectField.pictureReview), FieldSource.inherited);

      model.setPictureReviewEnabled(false);
      model.setPictureReviewModel('test/vision');
      expect(
        model.sourceOf(ProjectField.pictureReview),
        FieldSource.overridden,
      );
      await model.save();

      final written = fixture.writes.single.settings.toJson();
      expect(written['pictureReview'], {
        'enabled': false,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'test/vision',
      });
    });

    test('members this build does not know are kept', () async {
      final withExtra = {...full, 'futureMember': 'kept'};
      final fixture = Scripted(settings: stored(pictureReview: withExtra));
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      model.setRounds('5');
      await model.save();

      final written = fixture.writes.single.settings.toJson();
      expect(written['pictureReview'], withExtra);
      expect((written['routing'] as Map<String, dynamic>)['model'], 'kept');
    });

    test('first look goes out only when it is not off', () async {
      final withFirstLook = {...full, 'firstLook': 'record'};
      final fixture = Scripted(settings: stored(pictureReview: withFirstLook));
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();
      expect(model.draft!.pictureReviewFirstLook, 'record');
      expect(model.sourceOf(ProjectField.pictureReview), FieldSource.inherited);

      model.setPictureReviewFirstLook('decide');
      expect(
        model.sourceOf(ProjectField.pictureReview),
        FieldSource.overridden,
      );
      await model.save();
      var written = fixture.writes.last.settings.toJson();
      expect((written['pictureReview'] as Map)['firstLook'], 'decide');

      model.setPictureReviewFirstLook('');
      await model.save();
      written = fixture.writes.last.settings.toJson();
      expect(
        (written['pictureReview'] as Map).containsKey('firstLook'),
        isFalse,
      );
    });

    test(
      'the quick decisions read reports a model, and fails closed',
      () async {
        final named = Scripted().model(
          readQuickDecisions: () async => ' ollama-cloud/clef:27b ',
        );
        addTearDown(named.dispose);
        await named.load();
        expect(named.hasQuickDecisionsModel, isTrue);

        final failed = Scripted().model(
          readQuickDecisions: () async => throw StateError('no settings'),
        );
        addTearDown(failed.dispose);
        await failed.load();
        expect(failed.hasQuickDecisionsModel, isFalse);
      },
    );

    test('off with nothing set writes no member', () async {
      final fixture = Scripted();
      final model = fixture.model();
      addTearDown(model.dispose);
      await model.load();

      model.setRounds('5');
      await model.save();

      final written = fixture.writes.single.settings.toJson();
      expect(written.containsKey('pictureReview'), isFalse);
    });

    test('the token reference names the project in lower case', () {
      expect(
        pictureReviewTokenRef('https://argos.example.com/Team One/My_Site'),
        'vault:argos/argos-2e-example-2e-com/-54-eam-20--4f-ne/-4d-y-5f--53-ite',
      );
      // The site is matched without case, the project path with it.
      expect(
        pictureReviewTokenRef('https://ARGOS.Example.com/Team/Site'),
        pictureReviewTokenRef('https://argos.example.com/Team/Site'),
      );
      expect(
        pictureReviewTokenRef('https://argos.example.com/Team/Site'),
        isNot(pictureReviewTokenRef('https://argos.example.com/team/site')),
      );
      // Two sites with the same project path, and two projects that would
      // collapse under a lossy slug, still name distinct secrets.
      expect(
        pictureReviewTokenRef('https://app.argos-ci.com/team/site'),
        isNot(
          pictureReviewTokenRef('https://argos.internal.example/team/site'),
        ),
      );
      expect(
        pictureReviewTokenRef('https://argos.example.com/a-b/c'),
        isNot(pictureReviewTokenRef('https://argos.example.com/a/b-c')),
      );
      expect(
        pictureReviewProjectName('https://app.argos-ci.com/team/site'),
        'team/site',
      );
      expect(
        pictureReviewSite('https://app.argos-ci.com/team/site'),
        'app.argos-ci.com',
      );
      expect(pictureReviewTokenRef('http://app.argos-ci.com/team/site'), '');
    });

    test('a token is stored before the settings name it', () async {
      final stored_ = <(String, String)>[];
      final fixture = Scripted();
      final model = fixture.model(
        putSecret: (ref, value) async => stored_.add((ref, value)),
      );
      addTearDown(model.dispose);
      await model.load();
      model.setPictureReviewProjectUrl('https://app.argos-ci.com/Team/Site');

      await model.storePictureReviewToken('the-secret');

      expect(stored_, [
        ('vault:argos/app-2e-argos-2d-ci-2e-com/-54-eam/-53-ite', 'the-secret'),
      ]);
      expect(
        model.draft!.pictureReviewTokenRef,
        'vault:argos/app-2e-argos-2d-ci-2e-com/-54-eam/-53-ite',
      );
      final draftJson = model.draft!.toJson(fixture.current);
      expect(jsonEncode(draftJson), isNot(contains('the-secret')));
    });

    test(
      'a token that cannot be stored leaves the draft without a ref',
      () async {
        final fixture = Scripted();
        final model = fixture.model(
          putSecret: (ref, value) async => throw StateError('no vault'),
        );
        addTearDown(model.dispose);
        await model.load();
        model.setPictureReviewProjectUrl('https://app.argos-ci.com/team/site');

        await expectLater(
          model.storePictureReviewToken('the-secret'),
          throwsA(isA<StateError>()),
        );
        expect(model.draft!.pictureReviewTokenRef, '');
      },
    );

    test('a token stored while the draft changes is not applied', () async {
      final gate = Completer<void>();
      final fixture = Scripted();
      final model = fixture.model(putSecret: (ref, value) => gate.future);
      addTearDown(model.dispose);
      await model.load();
      model.setPictureReviewProjectUrl('https://app.argos-ci.com/team/site');

      final pending = model.storePictureReviewToken('the-secret');
      // Another edit replaces the draft while the secret store awaits.
      model.setRounds('5');
      gate.complete();

      expect(await pending, isFalse);
      expect(model.draft!.pictureReviewTokenRef, '');
    });
  });

  test('the second look mode is saved and unknown members stay', () {
    final stored = ProjectSettings.fromJson({
      'intake': {'repoId': 'repo-1'},
      'quickChecks': {'nits': 'record', 'futureUse': 'keep-me'},
    });

    final on = ProjectDraft.of(stored)
        .copyWith(quickChecksNits: 'on')
        .toJson(stored);
    expect(on['quickChecks'], {'nits': 'on', 'futureUse': 'keep-me'});

    final off = ProjectDraft.of(stored)
        .copyWith(quickChecksNits: '')
        .toJson(stored);
    expect(off['quickChecks'], {'futureUse': 'keep-me'});
  });
}
