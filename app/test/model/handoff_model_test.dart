import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
import 'package:marshal_app/src/model/expected_checks.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';

/// The factory item a route answers with, built from the draft it was handed.
FactoryItem _item(String id, FactoryCreate draft) => FactoryItem.fromJson({
  'id': id,
  'title': draft.title,
  'state': 'draft',
  'stage': 'plan',
  'repoId': draft.config.repoID,
  'projectRoot': draft.config.projectRoot,
  'hostId': draft.config.hostID,
  'branch': 'factory/$id',
  'baseSha': 'base-1',
  'version': 1,
  'draft': {
    'requestId': draft.requestID,
    'title': draft.title,
    'plan': draft.plan,
    'spec': draft.spec,
    'config': draft.config.toJson(),
  },
  'approvals': <Object?>[],
  'grants': <Object?>[],
  'rounds': <Object?>[],
  'workers': <Object?>[],
  'prs': <Object?>[],
  'effects': <Object?>[],
  'history': <Object?>[],
  'createdAt': '2026-11-17T04:00:00Z',
  'approvedAt': '',
  'updatedAt': '2026-11-17T04:00:00Z',
});

/// The capture a planning thread froze, as its reply carries it.
const _snapshot = PlanSnapshot(
  id: 'snap-1',
  sha256: 'a1b2c3d4e5f6',
  baseCommit: 'c0ffee1',
  plan: '## Task 1\nFrozen plan.\n',
  spec: 'Frozen specification.',
  files: [
    PlannerSnapshotFile(
      path: 'lib/a.dart',
      operation: 'modify',
      baseSHA256: 'b1',
      contentSHA256: 'c1',
      executable: false,
      diff: '--- a/lib/a.dart\n+++ b/lib/a.dart\n',
    ),
    PlannerSnapshotFile(
      path: 'lib/new.dart',
      operation: 'create',
      contentSHA256: 'c2',
      executable: false,
      diff: '--- /dev/null\n+++ b/lib/new.dart\n',
    ),
  ],
  rejected: [
    PlannerRejection(path: '../etc/passwd', reason: 'outside the project'),
  ],
);

/// The one check these tests state: approval needs checks or an
/// acknowledgement, exactly as the bridge does.
const _build = [ExpectedCheck(kind: 'check_run', name: 'build', appID: 42)];

/// The host's choices: one repository the factory can use, registered with
/// `main`, and two profiles with `single` the default.
const _choices = HandoffChoices(
  repositories: [
    HandoffRepository(
      id: 'repo-1',
      url: 'https://github.com/acme/one',
      branch: 'main',
      forge: 'github',
      credential: RepositoryCredential.ready,
    ),
  ],
  models: [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
    ModelChoice(ref: 'local/reviewer', provider: 'local', model: 'reviewer'),
  ],
  defaultModel: 'local/single',
  reviewerModel: 'local/single',
  configuredProviders: {'local'},
);

/// [_choices] with the pilot's implementer pool (factory provider pools
/// design): OpenScale's route is the primary and Ollama Cloud the overflow.
HandoffChoices _pooledChoices() => HandoffChoices(
  repositories: _choices.repositories,
  models: _choices.models,
  defaultModel: _choices.defaultModel,
  reviewerModel: _choices.reviewerModel,
  configuredProviders: _choices.configuredProviders,
  providerPools: const [
    FactoryProviderPool(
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
    ),
  ],
);

/// A handoff on [_choices] for a project whose defaults name no repository:
/// what a project states before anything is chosen.
HandoffModel _handoff({
  List<FactoryCreate>? created,
  ProjectDefaults defaults = const ProjectDefaults(maxRounds: 3),
  HandoffChoices choices = _choices,
  String title = 'Work item thread',
  String plan = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  String spec = 'Ship the work item thread.',
  Future<FactoryItem> Function(FactoryCreate draft)? create,
  DraftsModel? drafts,
  WorkingDraftContent? restoring,
  PlanSnapshot? snapshot,
  String? agentID,
  Future<String> Function(String projectRoot)? readSettingsVersion,
  Future<FactoryItem> Function(
    String agentID,
    String snapshotID,
    FactoryCreate request,
  )?
  handoffSnapshot,
  Map<String, ExternalAgent> agents = const {},
  String? person,
}) {
  final drafts_ = created ?? <FactoryCreate>[];
  return HandoffModel(
    agents: agents,
    person: person,
    defaults: defaults,
    projectRoot: '/home/u/marshal',
    title: title,
    plan: plan,
    spec: spec,
    choices: choices,
    drafts: drafts,
    restoring: restoring,
    reviewedSnapshot: snapshot,
    agentID: agentID,
    handoffSnapshot: handoffSnapshot,
    readSettingsVersion: readSettingsVersion,
    create: (draft) async {
      drafts_.add(draft);
      return create == null ? _item('item-9', draft) : create(draft);
    },
  );
}

/// A project whose handoff is approvable: a repository, a stated check and the
/// host's default profile.
ProjectDefaults _approvable({
  String repoID = 'repo-1',
  String targetBranch = '',
  List<ExpectedCheck> expectedChecks = _build,
  int maxRounds = 3,
}) => ProjectDefaults(
  repoID: repoID,
  targetBranch: targetBranch,
  expectedChecks: expectedChecks,
  maxRounds: maxRounds,
);

void main() {
  test('fields default from the project', () {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        targetBranch: 'main',
        implementerRouting: {'model': 'local/single'},
        reviewerRouting: {'model': 'local/reviewer'},
        expectedChecks: [
          ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
          ExpectedCheck(kind: 'commit_status', name: 'unit'),
        ],
        maxRounds: 4,
      ),
    );
    addTearDown(model.dispose);

    expect(model.sourceOf(HandoffField.repository), FieldSource.inherited);
    expect(model.words(HandoffField.repository), 'repo-1');
    expect(model.words(HandoffField.branch), 'main');
    expect(model.words(HandoffField.implementer), 'local/single');
    expect(model.words(HandoffField.reviewer), 'local/reviewer');
    expect(model.words(HandoffField.checks), 'build (App 42), unit');
    expect(model.words(HandoffField.rounds), '4');
    expect(model.words(HandoffField.environment), 'On this host');
    // Nothing was overridden, so the draft is the project's own settings.
    final draft = model.draft;
    expect(draft.config.repoID, 'repo-1');
    expect(draft.config.targetBranch, 'main');
    expect(draft.config.maxRounds, 4);
    expect(
      draft.config.expectedChecks.map(
        (check) => (check.kind, check.name, check.appID),
      ),
      [('check_run', 'build', 42), ('commit_status', 'unit', 0)],
    );
  });

  test('an override is marked', () {
    final model = _handoff(defaults: _approvable());

    addTearDown(model.dispose);

    model.set(HandoffField.rounds, 7);

    expect(model.sourceOf(HandoffField.rounds), FieldSource.overridden);
    expect(model.words(HandoffField.rounds), '7');
    // Everything the person did not touch stays inherited.
    expect(model.sourceOf(HandoffField.repository), FieldSource.inherited);
    expect(model.draft.config.maxRounds, 7);
  });

  test('reset returns to inherited', () {
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);

    model.set(HandoffField.rounds, 7);
    model.reset(HandoffField.rounds);

    expect(model.sourceOf(HandoffField.rounds), FieldSource.inherited);
    expect(model.words(HandoffField.rounds), '3');
    expect(model.draft.config.maxRounds, 3);
  });

  test('approve is blocked with a reason', () async {
    // A project that names no repository cannot approve: the bridge needs one.
    final created = <FactoryCreate>[];
    final model = _handoff(created: created);
    addTearDown(model.dispose);

    expect(model.blockers, isNotEmpty);
    expect(model.blockers.first, contains('repository'));
    expect(model.canApprove, isFalse);

    final item = await model.approve();

    expect(item, isNull);
    expect(created, isEmpty);
    expect(model.failure, contains('repository'));
  });

  test('approve creates the item and opens its thread', () async {
    final created = <FactoryCreate>[];
    final model = _handoff(created: created, defaults: _approvable());
    addTearDown(model.dispose);

    expect(model.canApprove, isTrue);
    final item = await model.approve();
    expect(model.failure, isNull, reason: 'the create route failed');

    expect(item, isNotNull);
    expect(item!.id, 'item-9');
    expect(model.created?.id, 'item-9');
    // The draft that was posted is exactly what the sheet showed.
    expect(created.single.config.repoID, 'repo-1');
    expect(created.single.config.projectRoot, '/home/u/marshal');
    expect(created.single.plan, model.plan);
    expect(created.single.spec, model.spec);
    expect(created.single.requestID, isNotEmpty);
  });

  test('the consequence says what creating the draft does', () {
    final model = _handoff(defaults: _approvable(maxRounds: 2));
    addTearDown(model.dispose);

    expect(model.consequence, contains('repo-1'));
    expect(model.consequence, contains('2 rounds'));
    // The planner states nothing here, so the consequence promises nothing on
    // its behalf: no authority the bridge does not act on.
    expect(model.consequence, isNot(contains('The planner decides')));
  });

  test('a project\'s settings are what its handoff inherits', () {
    // The live wiring reads the project's settings when a plan is handed off
    // (F6 decision 8), so what the sheet shows as inherited is the document
    // the project page edits rather than the host alone. Without the mapping
    // the repository is unstated and approval is blocked.
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({
        'workspace': 'agent-ws',
        'routing': {'model': 'local/project-profile'},
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {
          'targetBranch': 'main',
          'workspace': 'factory-ws',
          'maxRounds': 5,
          'ciPollSeconds': 45,
          'ciWaitSeconds': 1200,
          'implementerRouting': {'model': 'local/single', 'thinking': 'high'},
          'reviewerRouting': {'model': 'local/reviewer'},
          'expectedChecks': [
            {'appId': 42, 'kind': 'check_run', 'name': 'build'},
            {'appId': 0, 'kind': 'commit_status', 'name': 'unit'},
          ],
        },
      }),
    );

    expect(defaults.repoID, 'repo-1');
    expect(defaults.targetBranch, 'main');
    expect(defaults.expectedChecks, [
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
      const ExpectedCheck(kind: 'commit_status', name: 'unit'),
    ]);
    expect(defaults.maxRounds, 5);
    expect(
      defaults.agentRoute,
      const RouteSpec(model: 'local/project-profile'),
    );
    expect(defaults.factoryWorkspace, 'factory-ws');
    expect(defaults.agentWorkspace, 'agent-ws');
    expect(defaults.ciPollSeconds, 45);
    expect(defaults.ciWaitSeconds, 1200);
    expect(defaults.implementerRouting, {
      'model': 'local/single',
      'thinking': 'high',
    }, reason: 'the project stores a route, overrides included');
    expect(defaults.reviewerRouting, {'model': 'local/reviewer'});

    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);
    expect(model.sourceOf(HandoffField.repository), FieldSource.inherited);
    expect(model.words(HandoffField.repository), 'repo-1');
    expect(model.words(HandoffField.checks), 'build (App 42), unit');
    expect(model.words(HandoffField.rounds), '5');
    expect(
      model.canApprove,
      isTrue,
      reason: 'the repository is inherited, not left for the person to guess',
    );
    final draft = model.draft;
    expect(draft.config.repoID, 'repo-1');
    expect(draft.config.targetBranch, 'main');
    expect(draft.config.maxRounds, 5);
    expect(draft.config.workspace, 'factory-ws');
    expect(draft.config.native, isFalse);
    expect(draft.config.ciPollSeconds, 45);
    expect(draft.config.ciWaitSeconds, 1200);
  });

  test('a project that states no intervals lets the bridge default them', () {
    // 0 is what the bridge reads as "use your own": the sheet never invents a
    // poll or a wait the project did not state.
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {'targetBranch': 'main'},
      }),
    );

    expect(defaults.ciPollSeconds, 0);
    expect(defaults.ciWaitSeconds, 0);
    expect(defaults.maxRounds, 5, reason: 'the bridge\u2019s own default');

    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);
    expect(model.draft.config.ciPollSeconds, 0);
    expect(model.draft.config.ciWaitSeconds, 0);
  });

  test('a project that names a workspace runs its work there', () {
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({
        'workspace': 'agent-ws',
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {'workspace': 'ws-1'},
      }),
    );

    expect(defaults.factoryWorkspace, 'ws-1');
    expect(defaults.agentWorkspace, 'agent-ws');

    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);
    // The factory's own workspace is where its work runs, and it is the only
    // environment there is.
    expect(model.environmentOptions, [HandoffModel.workspaceEnvironment]);
    expect(model.words(HandoffField.environment), 'In a workspace');
    expect(model.draft.config.workspace, 'ws-1');
    expect(model.draft.config.native, isFalse);
  });

  test('a project that states no defaults leaves the sheet saying so', () {
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({'intake': <String, dynamic>{}}),
    );

    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);
    expect(model.words(HandoffField.repository), 'Not stated');
    expect(
      model.canApprove,
      isFalse,
      reason: 'the sheet blocks on what the project does not state',
    );
    expect(model.blockers, contains('Choose the repository the work is on.'));
    // The host is never the screen's name: the bridge is `local` to itself.
    expect(model.draft.config.hostID, 'local');
  });

  test('the checks keep their exact keys through the handoff', () {
    // A check is its kind, its name and its app: the same name on two apps
    // is two checks, a colon can belong to a name or a context, and case is
    // the forge's. None of that survives a list reduced to names.
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        expectedChecks: [
          ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
          ExpectedCheck(kind: 'check_run', name: 'build', appID: 7),
          ExpectedCheck(kind: 'commit_status', name: 'ci:lint'),
          ExpectedCheck(kind: 'check_run', name: 'Windows:Build', appID: 1234),
        ],
        maxRounds: 3,
      ),
    );
    addTearDown(model.dispose);

    expect(
      model.words(HandoffField.checks),
      'build (App 42), build (App 7), ci:lint, Windows:Build (App 1234)',
    );
    final draft = model.draft;
    expect(
      draft.config.expectedChecks.map(
        (check) => (check.kind, check.name, check.appID),
      ),
      [
        ('check_run', 'build', 42),
        ('check_run', 'build', 7),
        ('commit_status', 'ci:lint', 0),
        ('check_run', 'Windows:Build', 1234),
      ],
    );
    // The working draft holds the person's choice, not the value the sheet
    // happened to display: nothing was overridden, so the checks are inherited
    // and the project's own keys apply again at conversion.
    final content = model.draftContent;
    expect(content.checksMode, 'inherit');
    expect(content.noRequiredCIAcknowledged, isFalse);
    expect(
      content.expectedChecksText,
      '',
      reason: 'an inherited field stores no text, so the project is followed',
    );
  });

  test('no required checks is acknowledged, not derived', () {
    // A project that states no checks is followed until the person says the
    // work needs none: the draft inherits rather than silently requiring
    // nothing.
    final model = _handoff(defaults: _approvable(expectedChecks: const []));
    addTearDown(model.dispose);

    expect(model.noRequiredCIAcknowledged, isFalse);
    expect(model.words(HandoffField.checks), 'None required');
    expect(model.draftContent.checksMode, 'inherit');
    expect(model.draft.config.noRequiredCIAcknowledged, isFalse);

    // The acknowledgement reaches both drafts, and it is never read back out
    // of the list.
    model.setNoRequiredCIAcknowledged(true);
    expect(model.noRequiredCIAcknowledged, isTrue);
    expect(model.draftContent.checksMode, 'none');
    expect(model.draftContent.noRequiredCIAcknowledged, isTrue);
    expect(model.draft.config.noRequiredCIAcknowledged, isTrue);

    // Taking it back follows the project again.
    model.setNoRequiredCIAcknowledged(false);
    expect(model.draftContent.checksMode, 'inherit');

    // Stating a check takes the acknowledgement back, and acknowledging
    // clears the stated checks: the two are never both live, so the working
    // draft and the item's config never encode different work.
    model.set(HandoffField.checks, const [
      ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
    expect(model.draftContent.checksMode, 'custom');
    expect(model.draftContent.expectedChecksText, 'check_run:build:42');
    expect(model.draft.config.noRequiredCIAcknowledged, isFalse);

    model.setNoRequiredCIAcknowledged(true);
    expect(model.draftContent.checksMode, 'none');
    expect(model.draft.config.noRequiredCIAcknowledged, isTrue);
    expect(
      model.draft.config.expectedChecks,
      isEmpty,
      reason: 'the acknowledgement means no check is required',
    );
    expect(model.draftContent.expectedChecksText, '');
    expect(model.words(HandoffField.checks), 'None required');
  });

  test('a cleared checks field follows the project again', () {
    // Backspacing the field empty states no checks at all: it is not an
    // override to nothing. The row reads as inherited, and the draft says the
    // same — `inherit`, the project's checks still applying — rather than two
    // surfaces disagreeing about which work is being handed over.
    final model = _handoff(defaults: _approvable(expectedChecks: const []));
    addTearDown(model.dispose);

    model.setChecksText('check_run:build:42');
    expect(model.isOverridden(HandoffField.checks), isTrue);
    expect(model.draftContent.checksMode, 'custom');

    model.setChecksText('');
    expect(model.checksText, '', reason: 'the field stays as empty as typed');
    expect(model.isOverridden(HandoffField.checks), isFalse);
    expect(model.sourceOf(HandoffField.checks), FieldSource.inherited);
    expect(model.draftContent.checksMode, 'inherit');
    expect(model.draft.config.expectedChecks, isEmpty);
  });

  test('withdrawing the acknowledgement follows the project again', () {
    // The acknowledgement clears the stated checks; taking it back leaves no
    // emptied override behind, so the row reads inherited — no Reset button
    // for a choice nobody made — and the project's own checks are back.
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);

    model.setNoRequiredCIAcknowledged(true);
    expect(model.words(HandoffField.checks), 'None required');

    model.setNoRequiredCIAcknowledged(false);
    expect(model.isOverridden(HandoffField.checks), isFalse);
    expect(model.sourceOf(HandoffField.checks), FieldSource.inherited);
    expect(model.words(HandoffField.checks), 'build (App 42)');
    expect(
      model.draftContent.expectedChecksText,
      '',
      reason: 'inherited checks store no text; the project supplies them',
    );
    expect(model.draftContent.checksMode, 'inherit');
  });

  test('checks text that does not parse is kept as typed', () {
    // A typo the parser refuses is neither shown away nor rewritten: the
    // text stays exactly as typed, the parser says what is wrong in its own
    // words, and nothing is approvable until it is fixed.
    final model = _handoff(defaults: _approvable(expectedChecks: const []));
    addTearDown(model.dispose);
    const typed = 'check_run:build:42\nbuild without a kind';

    model.setChecksText(typed);

    expect(model.checksText, typed);
    expect(model.checksError, contains('"build without a kind" is neither'));
    // What did parse is kept beside the text, never dropped from it.
    expect(model.draft.config.expectedChecks.map((check) => check.name), [
      'build',
    ]);
    expect(model.canApprove, isFalse);
    expect(
      model.blockers.where((blocker) => blocker.contains('is neither')),
      isNotEmpty,
    );
    // The draft stores what the person typed, verbatim: reopening it shows
    // the typo they still have to fix rather than a silently repaired line.
    // Approving is what refuses it; storing it is not approving it.
    expect(model.draftContent.expectedChecksText, typed);

    // Fixing the text clears the refusal and the draft follows it again.
    model.setChecksText('check_run:build:42');
    expect(model.checksError, isNull);
    expect(model.canApprove, isTrue);
    expect(
      model.draft.config.expectedChecks.map(
        (check) => (check.kind, check.name, check.appID),
      ),
      [('check_run', 'build', 42)],
    );

    // Putting the field back to the project's value forgets the typed text.
    model.reset(HandoffField.checks);
    expect(model.checksText, '');
    expect(model.draftContent.checksMode, 'inherit');
  });

  test('a check the bridge sent is never dropped for having no name', () {
    // The old mapping dropped empty names as if they were noise; a check the
    // project states is the bridge's to refuse, not this mapping's to lose.
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {
          'expectedChecks': [
            {'appId': 0, 'kind': 'commit_status', 'name': ''},
            {'appId': 42, 'kind': 'check_run', 'name': 'build'},
          ],
        },
      }),
    );

    expect(defaults.expectedChecks, [
      const ExpectedCheck(kind: 'commit_status', name: ''),
      const ExpectedCheck(kind: 'check_run', name: 'build', appID: 42),
    ]);
  });

  test('the branch follows the repository until the person types one', () {
    // The repository is where the pull request lands while nobody has said
    // otherwise; a typed branch is the person's own and stops following.
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1', expectedChecks: _build),
      choices: const HandoffChoices(
        repositories: [
          HandoffRepository(
            id: 'repo-1',
            url: 'https://github.com/acme/one',
            branch: 'main',
            forge: 'github',
            credential: RepositoryCredential.ready,
          ),
          HandoffRepository(
            id: 'repo-2',
            url: 'https://github.com/acme/two',
            branch: 'release',
            forge: 'github',
            credential: RepositoryCredential.ready,
          ),
        ],
        models: [
          ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
        ],
        defaultModel: 'local/single',
        reviewerModel: 'local/single',
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);

    expect(model.words(HandoffField.branch), 'main');
    expect(model.draft.config.targetBranch, 'main');
    expect(model.sourceOf(HandoffField.branch), FieldSource.inherited);

    // Choosing another repository moves the branch with it.
    model.set(HandoffField.repository, 'repo-2');
    expect(model.words(HandoffField.branch), 'release');

    model.set(HandoffField.branch, 'trunk');
    expect(model.sourceOf(HandoffField.branch), FieldSource.overridden);
    expect(model.draft.config.targetBranch, 'trunk');

    // And it stays typed while the repository moves under it.
    model.set(HandoffField.repository, 'repo-1');
    expect(model.draft.config.targetBranch, 'trunk');
  });

  test(
    'a project\u2019s stated target branch is what the branch starts on',
    () {
      final model = _handoff(defaults: _approvable(targetBranch: 'develop'));
      addTearDown(model.dispose);

      expect(model.words(HandoffField.branch), 'develop');
      expect(model.draft.config.targetBranch, 'develop');
    },
  );

  test('the branch is kept in a workspace', () {
    // Where the work runs says nothing about where it lands: a workspace
    // handoff states its target branch exactly as a native one does.
    final model = _handoff(
      defaults: ProjectDefaults(
        repoID: 'repo-1',
        factoryWorkspace: 'ws-1',
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    expect(model.words(HandoffField.environment), 'In a workspace');
    expect(model.draft.config.workspace, 'ws-1');
    expect(model.draft.config.targetBranch, 'main');
  });

  test('the host a handoff names is local, whatever the screen calls it', () {
    // A project may store any host id, and the Studio may call its host
    // anything; the factory's own bridge is `local` to itself.
    final defaults = ProjectDefaults.fromSettings(
      ProjectSettings.fromJson({
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {'hostId': 'builder', 'targetBranch': 'main'},
      }),
    );
    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);

    expect(model.draft.config.hostID, 'local');
  });

  test('a handoff authors at normal unless the person picks a tier', () {
    final model = _handoff();
    addTearDown(model.dispose);

    // Normal sends no priority at all: the canonical shape a draft authored at
    // normal stores, so an unprioritized handoff keeps the bytes it always had.
    expect(model.priority, FactoryPriority.normal);
    expect(model.draft.priority, isNull);
    expect(model.draft.toJson().containsKey('priority'), isFalse);

    model.setPriority(FactoryPriority.high);
    expect(model.priority, FactoryPriority.high);
    expect(model.draft.priority, 'high');
    expect(model.draft.toJson()['priority'], 'high');

    // Choosing normal again returns to the omitted shape.
    model.setPriority(FactoryPriority.normal);
    expect(model.draft.priority, isNull);
  });

  test('a reopened draft sets the handoff\u2019s priority', () {
    final base = _handoff();
    addTearDown(base.dispose);
    final stored = WorkingDraftContent.fromJson({
      ...base.draftContent.toJson(),
      'priority': 'high',
    });

    // The picker defaults to the draft's priority, and the draft keeps it.
    final model = _handoff(restoring: stored);
    addTearDown(model.dispose);
    expect(model.priority, FactoryPriority.high);
    expect(model.draft.priority, 'high');
    expect(model.draftContent.priority, 'high');

    // A person can change it before handing off, and the change is saved.
    model.setPriority(FactoryPriority.low);
    expect(model.draft.priority, 'low');
    expect(model.draftContent.priority, 'low');

    // A draft written before priorities existed reopens at normal and stores no
    // priority field at all.
    final legacy = _handoff(restoring: base.draftContent);
    addTearDown(legacy.dispose);
    expect(legacy.priority, FactoryPriority.normal);
    expect(legacy.draftContent.toJson().containsKey('priority'), isFalse);
  });

  test('a stored route travels as stored until the profile is overridden', () {
    // Decision 2: the sheet sends the profile it shows. An inherited route is
    // the project's own object, overrides included; once the person picks
    // another profile the route is that profile and nothing else.
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: {'model': 'local/single', 'thinking': 'high'},
        reviewerRouting: {'model': 'local/reviewer', 'temperature': 0.2},
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    expect(model.draft.config.implementerRouting, {
      'model': 'local/single',
      'thinking': 'high',
    });
    expect(model.draft.config.reviewerRouting, {
      'model': 'local/reviewer',
      'temperature': 0.2,
    });

    model.set(HandoffField.implementer, 'local/reviewer');
    // The model is the person's now; the thinking it had is still inherited,
    // so the route the sheet shows keeps both.
    expect(model.draft.config.implementerRouting, {
      'model': 'local/reviewer',
      'thinking': 'high',
    });
    // The reviewer was not touched, so its route is still the stored one.
    expect(model.draft.config.reviewerRouting, {
      'model': 'local/reviewer',
      'temperature': 0.2,
    });
  });

  test('a role with no stored route is sent as the profile it shows', () {
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);

    expect(model.words(HandoffField.implementer), 'local/single');
    expect(model.draft.config.implementerRouting, {'model': 'local/single'});
    expect(model.draft.config.reviewerRouting, {'model': 'local/single'});
  });

  test(
    'the project\u2019s own profile comes before the host\u2019s default',
    () {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          agentRoute: RouteSpec(model: 'local/reviewer'),
          expectedChecks: _build,
        ),
      );
      addTearDown(model.dispose);

      expect(model.words(HandoffField.implementer), 'local/reviewer');
      expect(model.draft.config.implementerRouting, {
        'model': 'local/reviewer',
      });
    },
  );

  test('an inherited agent route starts on your account', () {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: {'agent': 'claude'},
        expectedChecks: _build,
      ),
      agents: const {
        'claude': ExternalAgent(
          command: 'claude',
          title: 'Claude Agent',
          plans: true,
        ),
        'claude@sam': ExternalAgent(
          command: 'claude',
          title: 'Claude Agent (Sam)',
          plans: true,
          accountOf: 'claude',
          person: 'sam@example.com',
        ),
      },
      person: 'sam@example.com',
    );
    addTearDown(model.dispose);

    expect(model.draft.config.implementerRouting, {'agent': 'claude@sam'});
  });

  test('an inherited agent route does not start on a broken account', () {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: {'agent': 'claude'},
        reviewerRouting: {'agent': 'claude'},
        expectedChecks: _build,
      ),
      agents: const {
        'claude': ExternalAgent(
          command: 'claude',
          title: 'Claude Agent',
          plans: true,
        ),
        'claude@sam': ExternalAgent(
          command: 'claude',
          title: 'Claude Agent (Sam)',
          plans: true,
          accountOf: 'claude',
          person: 'sam@example.com',
          problem: 'its folder is gone',
        ),
      },
      person: 'sam@example.com',
    );
    addTearDown(model.dispose);

    expect(model.draft.config.implementerRouting, {'agent': 'claude'});
    expect(model.draft.config.reviewerRouting, {'agent': 'claude'});
  });

  test('the environment is the host when the project has no workspace', () {
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);

    expect(model.environmentOptions, [HandoffModel.nativeEnvironment]);
    expect(model.words(HandoffField.environment), 'On this host');
    expect(model.draft.config.native, isTrue);
    expect(model.draft.config.workspace, '');
  });

  test('an agent workspace offers both environments', () {
    // The project's own agents run in a workspace, but the factory may still
    // run this work on the host; and the workspace it sends is that one, never
    // a literal.
    final model = _handoff(
      defaults: ProjectDefaults(
        repoID: 'repo-1',
        agentWorkspace: 'agent-ws',
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    expect(model.environmentOptions, [
      HandoffModel.nativeEnvironment,
      HandoffModel.workspaceEnvironment,
    ]);
    expect(model.words(HandoffField.environment), 'On this host');
    expect(model.draft.config.native, isTrue);
    expect(model.draft.config.workspace, '');

    model.set(HandoffField.environment, HandoffModel.workspaceEnvironment);
    expect(model.draft.config.native, isFalse);
    expect(model.draft.config.workspace, 'agent-ws');
  });

  test('a factory workspace is the only environment there is', () {
    final model = _handoff(
      defaults: ProjectDefaults(
        repoID: 'repo-1',
        factoryWorkspace: 'factory-ws',
        agentWorkspace: 'agent-ws',
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    expect(model.environmentOptions, [HandoffModel.workspaceEnvironment]);
    expect(model.words(HandoffField.environment), 'In a workspace');
    expect(model.draft.config.workspace, 'factory-ws');
    expect(model.draft.config.native, isFalse);
  });

  test('a host whose choices could not be read blocks the handoff', () {
    final model = _handoff(
      defaults: _approvable(),
      choices: const HandoffChoices(failure: 'the bridge is unreachable'),
    );
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(
      model.blockers,
      contains(
        'The host\'s repositories and models could not be read: '
        'the bridge is unreachable',
      ),
    );
  });

  test('a repository the host does not register blocks the handoff', () {
    final model = _handoff(defaults: _approvable(repoID: 'repo-9'));
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(model.blockers, contains('repo-9 is not a connected repository.'));
  });

  test('a repository the factory cannot use blocks with its reason', () {
    final model = _handoff(
      defaults: _approvable(),
      choices: const HandoffChoices(
        repositories: [
          HandoffRepository(
            id: 'repo-1',
            url: 'https://github.com/acme/one',
            branch: 'main',
            forge: 'github',
            credential: RepositoryCredential.pushOnly,
          ),
        ],
        models: [
          ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
        ],
        defaultModel: 'local/single',
        reviewerModel: 'local/single',
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(
      model.blockers,
      contains(
        "repo-1's credential can push but cannot open pull requests. "
        'Use a token.',
      ),
    );
  });

  test('an empty target branch blocks the handoff', () {
    // A project and a repository that both state no branch: the bridge needs
    // one, so the sheet asks for it rather than posting what is refused.
    final model = _handoff(
      defaults: _approvable(),
      choices: const HandoffChoices(
        repositories: [
          HandoffRepository(
            id: 'repo-1',
            url: 'https://github.com/acme/one',
            branch: '',
            forge: 'github',
            credential: RepositoryCredential.ready,
          ),
        ],
        models: [
          ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
        ],
        defaultModel: 'local/single',
        reviewerModel: 'local/single',
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(
      model.blockers,
      contains('Name the branch the pull request lands on.'),
    );

    model.set(HandoffField.branch, 'main');
    expect(model.canApprove, isTrue);
    expect(model.draft.config.targetBranch, 'main');
  });

  test('a profile is required for each role', () {
    final model = _handoff(
      defaults: _approvable(),
      choices: const HandoffChoices(
        repositories: [
          HandoffRepository(
            id: 'repo-1',
            url: 'https://github.com/acme/one',
            branch: 'main',
            forge: 'github',
            credential: RepositoryCredential.ready,
          ),
        ],
        models: [],
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(
      model.blockers,
      containsAll([
        'Choose a model for the implementer.',
        'Choose a model for the reviewer.',
      ]),
    );
  });

  test('a profile the host does not have blocks the handoff', () {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: {'model': 'remote/gone'},
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(
      model.blockers,
      contains('The host configures no provider for remote/gone.'),
    );

    model.set(HandoffField.implementer, 'local/single');
    expect(model.canApprove, isTrue);
  });

  test('checks or the acknowledgement are required', () {
    // The bridge refuses an item that states no checks and does not
    // acknowledge that none are required, so the sheet says it first.
    final model = _handoff(defaults: _approvable(expectedChecks: const []));
    addTearDown(model.dispose);

    expect(
      model.blockers,
      contains(
        'State the checks that must pass, or acknowledge that none is '
        'required.',
      ),
    );

    model.setNoRequiredCIAcknowledged(true);
    expect(model.canApprove, isTrue);

    model.setNoRequiredCIAcknowledged(false);
    expect(model.canApprove, isFalse);
  });

  test('a bound capture is what the snapshot route posts', () async {
    final created = <FactoryCreate>[];
    final handed = <(String, String, FactoryCreate)>[];
    final model = _handoff(
      created: created,
      defaults: _approvable(),
      // The sheet's own copy differs from the capture's, so the assertion
      // proves which one is sent.
      plan: '## Task 1\nThe editable copy.\n',
      spec: 'The editable specification.',
      snapshot: _snapshot,
      agentID: 'planner-7',
      handoffSnapshot: (agentID, snapshotID, request) async {
        handed.add((agentID, snapshotID, request));
        return _item('item-frozen', request);
      },
    );
    addTearDown(model.dispose);

    expect(model.boundToSnapshot, isTrue);
    final item = await model.approve();

    expect(created, isEmpty, reason: 'the create route is not the bound one');
    expect(handed, hasLength(1));
    expect(handed.single.$1, 'planner-7');
    expect(handed.single.$2, 'snap-1');
    final request = handed.single.$3;
    // The capture's frozen bytes, not the sheet's editable copies.
    expect(request.plan, '## Task 1\nFrozen plan.\n');
    expect(request.spec, 'Frozen specification.');
    // The evidence the draft is bound to.
    final edit = request.editSnapshot;
    expect(edit, isNotNull);
    expect(edit!.baseCommit, 'c0ffee1');
    expect(edit.sha256, 'a1b2c3d4e5f6');
    expect(edit.files.map((file) => file.path), ['lib/a.dart', 'lib/new.dart']);
    expect(edit.files.map((file) => file.operation), ['modify', 'create']);
    expect(edit.files.first.baseSHA256, 'b1');
    expect(edit.files.first.contentSHA256, 'c1');
    expect(edit.files.first.executable, isFalse);
    expect(edit.files[1].contentSHA256, 'c2');
    // The item the bridge answered is the one the review reports.
    expect(item?.id, 'item-frozen');
    expect(model.created?.id, 'item-frozen');
    expect(model.failure, isNull);
  });

  test('a review with no capture keeps the create route', () async {
    final created = <FactoryCreate>[];
    final handed = <FactoryCreate>[];
    final model = _handoff(
      created: created,
      defaults: _approvable(),
      handoffSnapshot: (agentID, snapshotID, request) async {
        handed.add(request);
        return _item('item-frozen', request);
      },
    );
    addTearDown(model.dispose);

    expect(model.boundToSnapshot, isFalse);
    final item = await model.approve();

    expect(handed, isEmpty);
    expect(created, hasLength(1));
    expect(created.single.editSnapshot, isNull);
    expect(created.single.plan, model.plan);
    expect(created.single.spec, model.spec);
    expect(item?.id, 'item-9');
    expect(model.created?.id, 'item-9');
  });

  test('two approvals in one review name the same request', () async {
    final posts = <FactoryCreate>[];
    final model = _handoff(
      defaults: _approvable(),
      create: (draft) async {
        posts.add(draft);
        return _item('item-9', draft);
      },
    );
    addTearDown(model.dispose);
    await model.approve();
    await model.approve();

    expect(posts, hasLength(2));
    expect(posts[0].requestID, posts[1].requestID);
    expect(posts[0].requestID, model.requestID());
    expect(model.created?.id, 'item-9');
  });

  test('a new review names a different request', () async {
    final first = <FactoryCreate>[];
    final one = _handoff(
      defaults: _approvable(),
      create: (draft) async {
        first.add(draft);
        return _item('item-9', draft);
      },
    );
    addTearDown(one.dispose);
    await one.approve();

    final second = <FactoryCreate>[];
    final two = _handoff(
      defaults: _approvable(),
      create: (draft) async {
        second.add(draft);
        return _item('item-9', draft);
      },
    );
    addTearDown(two.dispose);
    await two.approve();

    expect(first.single.requestID, isNot(second.single.requestID));
  });

  test(
    'a failed create leaves the review failed and posts nothing more',
    () async {
      final posts = <FactoryCreate>[];
      final model = _handoff(
        defaults: _approvable(),
        create: (draft) async {
          posts.add(draft);
          throw StateError('the bridge refused the create');
        },
      );
      addTearDown(model.dispose);

      final item = await model.approve();

      expect(item, isNull);
      expect(model.created, isNull);
      expect(model.failure, contains('the bridge refused the create'));
      // Nothing retries by itself: one press is one post, and the person
      // decides whether to press again.
      expect(posts, hasLength(1));
    },
  );

  // Closing the review is the last chance to write what the autosave window
  // still holds. The sheet calls `flush()` as it closes, so this is the test
  // that an edit made inside the window is not lost to a timer.
  test('closing the review writes the edit the window still holds', () async {
    final creates = <WorkingDraftCreateRequest>[];
    final drafts = DraftsModel(
      projectRoot: '/home/u/marshal',
      // Long enough never to fire on its own: the flush is what writes.
      autosave: const Duration(seconds: 30),
      create: (request) async {
        creates.add(request);
        return WorkingDraft(
          id: 'd-1',
          projectRoot: '/home/u/marshal',
          version: 1,
          state: 'editing',
          content: request.content,
          updatedAt: '2026-11-17T04:00:00Z',
        );
      },
      save: (id, request) async => throw UnimplementedError(),
      read: (id) async => throw UnimplementedError(),
      list: (root) async => const [],
      remove: (id, request) async {},
      convert: (id, request) async => throw UnimplementedError(),
    );
    addTearDown(drafts.dispose);
    final model = HandoffModel(
      defaults: _approvable(),
      projectRoot: '/home/u/marshal',
      title: 'Work item thread',
      plan: '## Task 1\nRead the item.\n',
      spec: 'Ship the work item thread.',
      choices: _choices,
      drafts: drafts,
      create: (draft) async => _item('item-9', draft),
    );
    addTearDown(model.dispose);

    model.set(HandoffField.rounds, 5);
    expect(creates, isEmpty, reason: 'the autosave window has not passed');

    await model.flush();

    expect(creates, hasLength(1));
    expect(creates.single.content.maxRoundsOverride, '5');
  });

  // A draft stores the person's choice, not the value the sheet happened to
  // display: a blank override follows the project at conversion, and a value
  // the sheet had to choose because the project states none is stored, because
  // a blank there would inherit nothing.
  group('draftContent stores choices', () {
    test('a repository the project names is stored blank', () {
      final model = _handoff(defaults: _approvable());
      addTearDown(model.dispose);

      // The project's intake is what the sheet displays, and reopening the
      // draft must not read that as the person's own choice: storing it would
      // keep converting into it after the project's intake moved.
      expect(model.valueOf(HandoffField.repository), 'repo-1', reason: 'shown');
      expect(model.draftContent.repoID, '');
      expect(model.isOverridden(HandoffField.repository), isFalse);
    });

    test('a chosen repository is stored', () {
      final model = _handoff(defaults: _approvable());
      addTearDown(model.dispose);

      model.set(HandoffField.repository, 'repo-1');

      expect(model.draftContent.repoID, 'repo-1');
      expect(model.isOverridden(HandoffField.repository), isTrue);
    });

    test('a branch the project states is stored blank', () {
      final model = _handoff(defaults: _approvable(targetBranch: 'main'));
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.branch), 'main', reason: 'shown');
      expect(model.draftContent.targetBranchOverride, '');
      expect(model.isOverridden(HandoffField.branch), isFalse);
    });

    test('a repository branch the project states none of is stored', () {
      final model = _handoff(defaults: _approvable());
      addTearDown(model.dispose);

      // The sheet had to choose: nothing else states where work lands.
      expect(model.valueOf(HandoffField.branch), 'main');
      expect(model.draftContent.targetBranchOverride, 'main');
    });

    test('a chosen branch is stored', () {
      final model = _handoff(defaults: _approvable(targetBranch: 'main'));
      addTearDown(model.dispose);

      model.set(HandoffField.branch, 'release');

      expect(model.draftContent.targetBranchOverride, 'release');
    });

    test('a profile the project routes is stored blank', () {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          implementerRouting: {'model': 'local/single'},
          expectedChecks: _build,
        ),
      );
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.implementer), 'local/single');
      expect(model.draftContent.implementerOverride, '');
    });

    test("a profile the project's own setting supplies is stored blank", () {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          agentRoute: RouteSpec(model: 'local/reviewer'),
          expectedChecks: _build,
        ),
      );
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.implementer), 'local/reviewer');
      expect(model.draftContent.implementerOverride, '');
    });

    test(
      "the host's default profile is stored when the project states none",
      () {
        final model = _handoff(defaults: _approvable());
        addTearDown(model.dispose);

        expect(model.valueOf(HandoffField.implementer), 'local/single');
        expect(model.draftContent.implementerOverride, 'local/single');
        expect(model.draftContent.reviewerOverride, 'local/single');
      },
    );

    test('a chosen profile is stored', () {
      final model = _handoff(defaults: _approvable());
      addTearDown(model.dispose);

      model.set(HandoffField.reviewer, 'reviewer');

      expect(model.draftContent.reviewerOverride, 'reviewer');
    });

    test('an inherited round allowance is stored blank', () {
      final model = _handoff(defaults: _approvable(maxRounds: 3));
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.rounds), 3);
      expect(model.draftContent.maxRoundsOverride, '');
    });

    test('a chosen round allowance is stored', () {
      final model = _handoff(defaults: _approvable(maxRounds: 3));
      addTearDown(model.dispose);

      model.set(HandoffField.rounds, 7);

      expect(model.draftContent.maxRoundsOverride, '7');
    });

    test('the checks state which of the three shapes the review holds', () {
      final model = _handoff(defaults: _approvable());
      addTearDown(model.dispose);

      // The project states them and nobody has said otherwise.
      expect(model.draftContent.checksMode, 'inherit');
      expect(model.draftContent.expectedChecksText, '');

      // Typed by the person: stored verbatim, as their own.
      model.setChecksText('commit_status:ci:lint');
      expect(model.draftContent.checksMode, 'custom');
      expect(model.draftContent.expectedChecksText, 'commit_status:ci:lint');

      // Acknowledged as requiring none.
      model.setNoRequiredCIAcknowledged(true);
      expect(model.draftContent.checksMode, 'none');
      expect(model.draftContent.noRequiredCIAcknowledged, isTrue);
    });
  });

  test('a draft read back shows the same review', () {
    // What the review saves is what reopening it shows: a round trip through
    // draftContent and restoring must not move a single choice.
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);
    model.set(HandoffField.branch, 'release');
    model.set(HandoffField.implementer, 'reviewer');
    model.set(HandoffField.rounds, 7);
    model.setChecksText('check_run:build:42\ncommit_status:ci:lint');

    final content = model.draftContent;
    final reopened = _handoff(defaults: _approvable(), restoring: content);
    addTearDown(reopened.dispose);

    expect(reopened.draftContent.toJson(), content.toJson());
    expect(reopened.draft.config.toJson(), model.draft.config.toJson());
  });

  test('an inherited stored route stays the project’s after a round trip', () {
    // A project that stores its own routing object keeps it: the draft stores
    // a blank override while the field is inherited, so converting it sends
    // the stored object again rather than a profile name with the overrides
    // stripped off it.
    const routing = {'model': 'local/single', 'thinking': 'high'};
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: routing,
        expectedChecks: _build,
      ),
    );
    addTearDown(model.dispose);

    final content = model.draftContent;
    expect(content.implementerOverride, '', reason: 'inherited');

    final reopened = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: routing,
        expectedChecks: _build,
      ),
      restoring: content,
    );
    addTearDown(reopened.dispose);

    expect(reopened.draft.config.implementerRouting, routing);
    expect(reopened.isOverridden(HandoffField.implementer), isFalse);
  });

  test('taking theirs puts back the project’s value the bridge inherits', () {
    // A conflict resolved by taking the bridge's version must clear what this
    // form overrode and the bridge leaves blank. Otherwise the review keeps
    // showing the person's value, and the next autosave writes it back over
    // the version they just chose.
    final model = _handoff(defaults: _approvable(targetBranch: 'main'));
    addTearDown(model.dispose);
    model.set(HandoffField.branch, 'release');
    model.set(HandoffField.rounds, 9);
    model.setChecksText('commit_status:ci:lint');
    expect(model.isOverridden(HandoffField.branch), isTrue);
    expect(model.isOverridden(HandoffField.rounds), isTrue);

    // The bridge's version inherits all three: no branch override, no round
    // allowance of its own, and the project's own checks.
    final theirs = _handoff(defaults: _approvable(targetBranch: 'main'));
    addTearDown(theirs.dispose);
    expect(theirs.draftContent.targetBranchOverride, '');
    expect(theirs.draftContent.maxRoundsOverride, '');
    expect(theirs.draftContent.checksMode, 'inherit');

    model.restore(theirs.draftContent);

    expect(model.isOverridden(HandoffField.branch), isFalse);
    expect(model.valueOf(HandoffField.branch), 'main');
    expect(model.isOverridden(HandoffField.rounds), isFalse);
    expect(model.valueOf(HandoffField.rounds), 3);
    expect(model.isOverridden(HandoffField.checks), isFalse);
    expect(model.noRequiredCIAcknowledged, isFalse);
    // The typed text is gone, so the field follows the project's own checks
    // again — which is what the draft stores as a blank override.
    expect(model.valueOf(HandoffField.checks), _build);
    expect(model.draftContent.expectedChecksText, '');
    expect(model.draftContent.checksMode, 'inherit');
  });

  test('taking theirs puts back the bridge’s title, plan and spec', () {
    // The text is part of the draft's editor state, not a heading above it. A
    // version that won a conflict brings its own words, and leaving this
    // review's in place would write them back over it on the next autosave —
    // silently dropping the plan text the person chose.
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);
    expect(model.title, 'Work item thread');

    final theirs = _handoff(
      defaults: _approvable(),
      title: 'Their title',
      plan: '## Theirs\nThe plan that won.\n',
      spec: 'The spec that won.',
    );
    addTearDown(theirs.dispose);

    model.restore(theirs.draftContent);

    expect(model.title, 'Their title');
    expect(model.plan, '## Theirs\nThe plan that won.\n');
    expect(model.spec, 'The spec that won.');
    // And what the next autosave writes is those words, not the old ones.
    expect(model.draftContent.title, 'Their title');
    expect(model.draftContent.plan, '## Theirs\nThe plan that won.\n');
    expect(model.draftContent.spec, 'The spec that won.');
  });

  test('a draft that changed elsewhere stops approval and says why', () async {
    // A save the bridge refused leaves the text on screen different from the
    // version it holds, and a conversion freezes the stored one. So approving
    // is refused with the reason, rather than staying enabled and sending
    // nothing when it is pressed.
    final review = _handoff(defaults: _approvable());
    addTearDown(review.dispose);
    final held = WorkingDraft(
      id: 'd-1',
      projectRoot: '/home/u/marshal',
      version: 3,
      state: 'editing',
      content: review.draftContent,
      updatedAt: '2026-11-17T04:00:00Z',
    );
    final winning = WorkingDraft(
      id: 'd-1',
      projectRoot: held.projectRoot,
      version: 5,
      state: 'editing',
      content: held.content,
      updatedAt: held.updatedAt,
    );
    final drafts = DraftsModel(
      projectRoot: held.projectRoot,
      autosave: const Duration(seconds: 30),
      create: (request) async => held,
      save: (id, request) async => throw BridgeFailure(409, 'conflict'),
      read: (id) async => winning,
      list: (root) async => [winning],
      remove: (id, request) async {},
      convert: (id, request) async => throw StateError('not converted'),
    );
    addTearDown(drafts.dispose);
    drafts.adopt(held);
    drafts.scheduleSave(held.content);
    await drafts.saveNow();
    expect(drafts.conflict, DraftConflict.changedElsewhere);

    final model = _handoff(drafts: drafts, defaults: _approvable());
    addTearDown(model.dispose);

    expect(model.canApprove, isFalse);
    expect(model.draftConflictBlocker, contains('changed elsewhere'));
    expect(model.blockers, contains(model.draftConflictBlocker));

    // Approving is refused before anything is sent, and the sheet has words to
    // draw rather than an action that answers nothing.
    expect(await model.approve(), isNull);
    expect(model.failure, contains('changed elsewhere'));
    expect(drafts.conversion, DraftConversion.none);
  });

  test('a draft identical to the review notifies nothing', () {
    // `restore` states what the review is, so a version saying what the form
    // already shows is not a change. The checks override is a list, which
    // compares by identity, so without a value comparison every reopening of a
    // draft with stated checks would notify — and "take theirs" on an identical
    // version would redraw the form for nothing.
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);
    model.setChecksText('commit_status:ci:lint');
    expect(model.draftContent.checksMode, 'custom');

    final content = model.draftContent;
    // The first restore states the draft's choices; the second applies the same
    // version again, so nothing about the review moves.
    model.restore(content);
    var notified = 0;
    model.addListener(() => notified++);

    model.restore(content);

    expect(notified, 0);
  });

  test('a draft saved in a workspace reopens in it', () {
    // A project with an agent workspace offers both environments. A draft the
    // person saved "In a workspace" stores that choice, and reopening it must
    // restore it: reading native:false as nothing at all would show the host
    // and convert the next save with native:true.
    const defaults = ProjectDefaults(
      repoID: 'repo-1',
      agentWorkspace: 'agent-ws',
      expectedChecks: _build,
      maxRounds: 3,
    );
    final model = _handoff(defaults: defaults);
    addTearDown(model.dispose);
    model.set(HandoffField.environment, HandoffModel.workspaceEnvironment);

    final content = model.draftContent;
    expect(content.native, isFalse);
    expect(content.workspaceOverride, 'agent-ws');

    final reopened = _handoff(defaults: defaults, restoring: content);
    addTearDown(reopened.dispose);

    expect(reopened.words(HandoffField.environment), 'In a workspace');
    expect(reopened.draft.config.workspace, 'agent-ws');
    expect(reopened.draft.config.native, isFalse);
    expect(reopened.draftContent.toJson(), content.toJson());
  });

  test('a draft saved mid-edit restores to an acknowledgement', () {
    // Text typed that parses to nothing is a real draft shape: the checks field
    // is overridden by an empty list while the box is unticked. Restoring the
    // bridge's acknowledged version must leave the review acknowledged, with no
    // typed text left behind and the empty override that encodes 'none'.
    //
    // This is the reachable half of the acknowledgement's bookkeeping. A box
    // that moved on its own cannot be produced through this API: an empty
    // checks override survives only while the box is ticked, so any restore
    // that ticks it also clears the text, which is already a visible change.
    final model = _handoff(defaults: _approvable());
    addTearDown(model.dispose);
    final midEdit = WorkingDraftContent.fromJson({
      ...model.draftContent.toJson(),
      'checksMode': 'custom',
      'expectedChecksText': 'hello',
    });
    model.restore(midEdit);
    expect(model.valueOf(HandoffField.checks), isEmpty);
    expect(model.noRequiredCIAcknowledged, isFalse);
    expect(model.checksText, 'hello');

    final theirs = _handoff(defaults: _approvable());
    addTearDown(theirs.dispose);
    theirs.setNoRequiredCIAcknowledged(true);
    final content = theirs.draftContent;
    expect(content.checksMode, 'none');

    var notified = 0;
    model.addListener(() => notified++);
    model.restore(content);

    expect(notified, 1);
    expect(model.noRequiredCIAcknowledged, isTrue);
    // The typed text is gone and the empty override stays: that pair is what
    // encodes `checksMode: 'none'` on the wire.
    expect(model.checksText, '');
    expect(model.isOverridden(HandoffField.checks), isTrue);
    expect(model.draftContent.checksMode, 'none');
  });

  test('a workspace an older draft stored survives the round trip', () {
    // A draft written by an older Studio stored the workspace it ran in. This
    // project names a different one now, and a stored value is the person's
    // choice, so reopening keeps it rather than quietly moving the work to
    // today's workspace and autosaving the move.
    final older = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        factoryWorkspace: 'ws-then',
        expectedChecks: _build,
        maxRounds: 3,
      ),
    );
    addTearDown(older.dispose);
    older.set(HandoffField.environment, HandoffModel.workspaceEnvironment);
    final content = older.draftContent;
    expect(content.workspaceOverride, 'ws-then');

    final reopened = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        factoryWorkspace: 'ws-now',
        expectedChecks: _build,
        maxRounds: 3,
      ),
      restoring: content,
    );
    addTearDown(reopened.dispose);

    expect(reopened.draft.config.workspace, 'ws-then');
    expect(reopened.draft.config.native, isFalse);
    expect(reopened.draftContent.workspaceOverride, 'ws-then');
    // The menu can still mark what is in force, so the value is not invisible
    // in the one place a person would look to change it.
    expect(reopened.environmentOptions, contains('ws-then'));
  });

  group('approving a kept draft', () {
    /// A drafts model holding one editing draft whose conversion answers
    /// [conversion], so approving can be driven without a bridge.
    DraftsModel keptDraft({
      List<WorkingDraftConvertRequest>? sent,
      DraftConversion outcome = DraftConversion.converted,
      String? failure,
    }) {
      final held = WorkingDraft(
        id: 'd-1',
        projectRoot: '/home/u/marshal',
        version: 2,
        state: 'editing',
        content: WorkingDraftContent.fromJson(
          _handoff(defaults: _approvable()).draftContent.toJson(),
        ),
        updatedAt: '2026-11-17T04:00:00Z',
      );
      final model = DraftsModel(
        projectRoot: '/home/u/marshal',
        autosave: const Duration(seconds: 30),
        create: (request) async => held,
        save: (id, request) async => held,
        read: (id) async => WorkingDraft(
          id: id,
          projectRoot: held.projectRoot,
          version: held.version + 2,
          state: switch (outcome) {
            DraftConversion.converted => 'converted',
            DraftConversion.uncertain => 'converting',
            _ => 'editing',
          },
          content: held.content,
          updatedAt: held.updatedAt,
          factoryItemID: outcome == DraftConversion.converted ? 'item-9' : '',
          error: outcome == DraftConversion.refused
              ? 'the factory refused it'
              : '',
        ),
        list: (root) async => [held],
        remove: (id, request) async {},
        convert: (id, request) async {
          sent?.add(request);
          if (outcome == DraftConversion.converted) {
            final done = WorkingDraft(
              id: id,
              projectRoot: held.projectRoot,
              version: held.version + 2,
              state: 'converted',
              content: held.content,
              updatedAt: held.updatedAt,
              factoryItemID: 'item-9',
            );
            return WorkingDraftConversion(draft: done, item: null);
          }
          throw BridgeFailure(409, 'conflict');
        },
      );
      model.adopt(held);
      return model;
    }

    test('approving an untouched review converts the draft it creates', () async {
      // Nothing was edited, so the autosave window never started: the approval
      // itself has to create the draft, because the bridge builds the item
      // from the content it stored. Without that, approving answers nothing
      // and the sheet says nothing.
      final creates = <WorkingDraftCreateRequest>[];
      final conversions = <WorkingDraftConvertRequest>[];
      final drafts = DraftsModel(
        projectRoot: '/home/u/marshal',
        autosave: const Duration(seconds: 30),
        create: (request) async {
          creates.add(request);
          return WorkingDraft(
            id: 'd-9',
            projectRoot: request.projectRoot,
            version: 1,
            state: 'editing',
            content: request.content,
            updatedAt: '2026-11-17T04:00:00Z',
          );
        },
        save: (id, request) async => throw UnimplementedError(),
        read: (id) async => throw UnimplementedError(),
        list: (root) async => const [],
        remove: (id, request) async {},
        convert: (id, request) async {
          conversions.add(request);
          return WorkingDraftConversion(
            draft: WorkingDraft(
              id: id,
              projectRoot: '/home/u/marshal',
              version: 2,
              state: 'converted',
              content: creates.single.content,
              updatedAt: '2026-11-17T04:00:00Z',
              factoryItemID: 'item-9',
            ),
          );
        },
      );
      addTearDown(drafts.dispose);
      final model = _handoff(drafts: drafts, defaults: _approvable());
      addTearDown(model.dispose);

      final item = await model.approve();

      expect(creates, hasLength(1), reason: 'the review became a draft');
      expect(conversions, hasLength(1), reason: 'and that draft converted');
      expect(conversions.single.expectedVersion, 1);
      expect(model.approvedItemID, 'item-9');
      expect(model.failure, isNull);
      expect(item, isNull, reason: 'the bridge answered an id, not an item');
    });

    test('approving a kept draft converts it', () async {
      final sent = <WorkingDraftConvertRequest>[];
      final drafts = keptDraft(sent: sent);
      addTearDown(drafts.dispose);
      final posts = <FactoryCreate>[];
      final model = _handoff(
        created: posts,
        drafts: drafts,
        defaults: _approvable(),
      );
      addTearDown(model.dispose);
      expect(model.keepsDraft, isTrue);

      final item = await model.approve();

      // The draft is converted, not posted: one handoff, not an item beside a
      // draft that stays editing for ever.
      expect(posts, isEmpty);
      expect(sent, hasLength(1));
      expect(sent.single.expectedVersion, 2);
      expect(sent.single.factoryRequest, isNull);
      expect(model.conversionOutcome, DraftConversion.converted);
      expect(drafts.conversion, DraftConversion.converted);
      // The bridge answered an id, not an item, so approving answers no item —
      // and approvedItemID is the one question that names what was made.
      expect(item, isNull);
      expect(model.approvedItemID, 'item-9');
      expect(model.created, isNull, reason: 'a conversion answers an id');
    });

    test(
      'a refused conversion leaves the review failed and editable',
      () async {
        final drafts = keptDraft(outcome: DraftConversion.refused);
        addTearDown(drafts.dispose);
        final model = _handoff(drafts: drafts, defaults: _approvable());
        addTearDown(model.dispose);

        expect(await model.approve(), isNull);

        expect(model.conversionOutcome, DraftConversion.refused);
        expect(model.failure, 'the factory refused it');
        expect(model.approvedItemID, isNull);
        expect(model.canApprove, isTrue, reason: 'the review can be fixed');
      },
    );

    test(
      'an uncertain conversion keeps approving available to replay',
      () async {
        final drafts = keptDraft(outcome: DraftConversion.uncertain);
        addTearDown(drafts.dispose);
        final model = _handoff(drafts: drafts, defaults: _approvable());
        addTearDown(model.dispose);

        expect(await model.approve(), isNull);

        expect(model.conversionOutcome, DraftConversion.uncertain);
        expect(model.failure, contains('has not said whether'));
        expect(model.canApprove, isTrue, reason: 'pressing again replays it');
      },
    );

    test('check again is not refused by settings that moved', () async {
      // A draft the bridge is already converting was reserved against the
      // settings its review read, and settling that reservation does not read
      // them again. Re-reading would turn the one control offered for an
      // unknown outcome into a complaint about settings it does not depend on.
      final sent = <WorkingDraftConvertRequest>[];
      final drafts = keptDraft(sent: sent, outcome: DraftConversion.uncertain);
      addTearDown(drafts.dispose);
      var reads = 0;
      final model = _handoff(
        drafts: drafts,
        defaults: _approvable(),
        readSettingsVersion: (root) async => '"v${++reads}"',
      );
      addTearDown(model.dispose);

      expect(await model.approve(), isNull);
      expect(model.conversionOutcome, DraftConversion.uncertain);
      expect(reads, 1, reason: 'the first approval read the settings');

      expect(await model.approve(), isNull);

      expect(sent, hasLength(2), reason: 'the replay reached the bridge');
      expect(reads, 1, reason: 'settling a reservation does not re-read them');
      expect(model.failure, isNot(contains('settings moved')));
    });

    test('approving a capture-bound review still posts the handoff', () async {
      // A review opened from a planning thread keeps its capture route and
      // saves nothing: the capture is already durable, and the bridge rewrites
      // the plan and spec from it.
      final handoffs = <(String, String, FactoryCreate)>[];
      final drafts = keptDraft();
      addTearDown(drafts.dispose);
      final model = _handoff(
        drafts: drafts,
        defaults: _approvable(),
        snapshot: _snapshot,
        agentID: 'planner-1',
        handoffSnapshot: (planner, snapshot, request) async {
          handoffs.add((planner, snapshot, request));
          return _item('item-9', request);
        },
      );
      addTearDown(model.dispose);

      expect(model.keepsDraft, isFalse);
      final item = await model.approve();

      expect(handoffs, hasLength(1));
      expect(handoffs.single.$1, 'planner-1');
      expect(handoffs.single.$2, 'snap-1');
      expect(item?.id, 'item-9');
      expect(drafts.conversion, DraftConversion.none);
    });
  });

  // The implementer pool (factory provider pools design): a chosen pool is
  // what the draft sends in place of the implementer's model, stored with the
  // draft so a kept draft converts with it, and never beside a pinned route
  // the bridge would refuse.
  group('an implementer pool', () {
    test('a chosen pool is the implementer route the draft sends', () {
      final model = _handoff(
        defaults: _approvable(),
        choices: _pooledChoices(),
      );
      addTearDown(model.dispose);

      expect(model.canApprove, isTrue);
      expect(model.draft.config.implementerPool, isNull);
      expect(model.draft.config.implementerRouting, {'model': 'local/single'});

      model.set(HandoffField.implementerPool, 'pilot');

      final config = model.draft.config;
      expect(config.implementerPool, 'pilot');
      expect(
        config.implementerRouting,
        isNull,
        reason: 'the bridge refuses a pool and a pinned route together',
      );
      expect(config.reviewerRouting, {
        'model': 'local/single',
      }, reason: 'a pool covers the implementer alone');
      expect(model.words(HandoffField.implementerPool), 'pilot');
      expect(model.canApprove, isTrue);
    });

    test('a pool the host no longer defines stops approval', () {
      final model = _handoff(
        defaults: _approvable(),
        choices: _pooledChoices(),
      );
      addTearDown(model.dispose);

      model.set(HandoffField.implementerPool, 'ghost');

      expect(model.canApprove, isFalse);
      expect(
        model.blockers,
        contains('The host defines no implementer pool named ghost.'),
      );

      // Putting the field back to the project's follows the model again.
      model.reset(HandoffField.implementerPool);
      expect(model.isOverridden(HandoffField.implementerPool), isFalse);
      expect(model.draft.config.implementerPool, isNull);
      expect(model.draft.config.implementerRouting, {'model': 'local/single'});
      expect(model.canApprove, isTrue);
    });

    // A host that defines no pool offers none, so the model is required
    // exactly as it always was: a bridge that omits pool support changes
    // nothing.
    test('a host that defines no pool still requires the model', () {
      final model = _handoff(
        defaults: _approvable(),
        choices: HandoffChoices(
          repositories: _choices.repositories,
          models: const [],
          defaultModel: '',
          reviewerModel: '',
          configuredProviders: const {},
        ),
      );
      addTearDown(model.dispose);

      expect(model.choices.providerPools, isEmpty);
      expect(
        model.words(HandoffField.implementerPool),
        'No pool — choose a model',
      );
      expect(model.canApprove, isFalse);
      expect(model.blockers, contains('Choose a model for the implementer.'));
    });

    // A kept draft converts from what the bridge stored, so the pool is kept
    // with the draft content and beside it no implementer model override: the
    // bridge drops the route with a pool and refuses the two together.
    test('a pool is kept in the draft content and no model beside it', () {
      final model = _handoff(
        defaults: _approvable(),
        choices: _pooledChoices(),
      );
      addTearDown(model.dispose);

      model.set(HandoffField.implementer, 'local/reviewer');
      model.set(HandoffField.implementerThinking, 'high');
      model.set(HandoffField.implementerPool, 'pilot');

      final content = model.draftContent;
      expect(content.implementerPoolOverride, 'pilot');
      expect(content.implementerOverride, '');
      expect(content.implementerThinkingOverride, isNull);
      expect(content.reviewerOverride, 'local/single');
    });

    test('no pool is stored blank, so a draft keeps the bytes it had', () {
      final model = _handoff(
        defaults: _approvable(),
        choices: _pooledChoices(),
      );
      addTearDown(model.dispose);

      expect(model.draftContent.implementerPoolOverride, isNull);
      expect(
        model.draftContent.toJson().containsKey('implementerPoolOverride'),
        isFalse,
      );
    });

    // Reopening a draft that selected a pool shows the pool and the model
    // alone: the draft that stored both reopens without the pinned route.
    test('a stored pool reopens as the pool, without the model', () {
      final defaults = _approvable();
      final stored = HandoffModel(
        defaults: defaults,
        projectRoot: '/home/u/marshal',
        title: 'Work item thread',
        plan: '## Task 1\nRead the item.\n',
        spec: 'Ship it.',
        choices: _pooledChoices(),
        create: (_) async => throw UnimplementedError('never posted'),
      );
      addTearDown(stored.dispose);
      stored.set(HandoffField.implementerPool, 'pilot');
      final content = stored.draftContent;

      // A draft written before the pool choice held a model override beside
      // the pool; nothing the sheet writes does today, and the sheet must
      // still reopen on the pool with no pinned route.
      final model = _handoff(
        defaults: defaults,
        choices: _pooledChoices(),
        restoring: WorkingDraftContent(
          title: 'Work item thread',
          plan: content.plan,
          spec: content.spec,
          repoID: content.repoID,
          targetBranchOverride: content.targetBranchOverride,
          workspaceOverride: content.workspaceOverride,
          implementerOverride: 'local/reviewer',
          reviewerOverride: content.reviewerOverride,
          reviewerInstructions: content.reviewerInstructions,
          maxRoundsOverride: content.maxRoundsOverride,
          ciPollOverride: content.ciPollOverride,
          ciWaitOverride: content.ciWaitOverride,
          checksMode: content.checksMode,
          expectedChecksText: content.expectedChecksText,
          native: content.native,
          nativeChosen: content.nativeChosen,
          implementerAuto: content.implementerAuto,
          noRequiredCIAcknowledged: content.noRequiredCIAcknowledged,
          implementerPoolOverride: content.implementerPoolOverride,
        ),
      );
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.implementerPool), 'pilot');
      expect(model.implementerPool, 'pilot');
      expect(model.isOverridden(HandoffField.implementer), isFalse);
      expect(model.draft.config.implementerPool, 'pilot');
      expect(model.draft.config.implementerRouting, isNull);
    });
  });
}
