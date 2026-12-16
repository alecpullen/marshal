import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/revision_model.dart';
import 'package:marshal_app/src/ui/factory/handoff_sheet.dart';
import 'package:marshal_app/src/ui/factory/revision_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

HandoffChoices _choices({bool available = true}) => HandoffChoices(
  repositories: const [
    HandoffRepository(
      id: 'repo-1',
      url: 'https://github.com/acme/one',
      branch: 'main',
      forge: 'github',
      credential: RepositoryCredential.ready,
    ),
  ],
  models: const [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
  ],
  defaultModel: 'local/single',
  reviewerModel: 'local/single',
  configuredProviders: const {'local'},
  verificationProfiles: [
    FactoryVerificationProfileView(
      name: 'marshal-prepush',
      cases: const ['prepublish-case', 'second-case'],
      workspaceCapability: 'isolated-checkout',
      timeoutSeconds: 120,
      digest: 'sha256:profile-one',
      available: available,
    ),
  ],
);

HandoffModel _handoff({bool available = true}) => HandoffModel(
  defaults: const ProjectDefaults(
    repoID: 'repo-1',
    targetBranch: 'main',
    maxRounds: 3,
    implementerRouting: {'model': 'local/single'},
    reviewerRouting: {'model': 'local/single'},
  ),
  projectRoot: '/home/u/marshal',
  title: 'Work item',
  plan: '## Task 1\nDo the work.\n',
  spec: 'Ship it.',
  choices: _choices(available: available),
  create: (draft) async => throw UnimplementedError(),
);

RevisionModel _revision({bool available = true}) => RevisionModel(
  approved: '## Task 1\nDo the work.\n',
  spec: 'Ship it.',
  baseRevision: 1,
  baseHash: 'hash-1',
  submit: (plan) async {},
  activeCriteria: const [
    FactoryResolvedAcceptanceCriterion(
      id: 'build',
      assertion: 'The build passes',
      profile: 'marshal-prepush',
      profileDigest: 'sha256:profile-one',
      caseID: 'prepublish-case',
      mode: 'observe',
    ),
  ],
  profiles: [
    FactoryVerificationProfileView(
      name: 'marshal-prepush',
      cases: const ['prepublish-case', 'second-case'],
      available: available,
    ),
  ],
);

void main() {
  testWidgets('a draft selects a criterion from host profiles', (tester) async {
    final model = _handoff();
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: handoffSheet(model)),
    );
    await tester.pump();

    expect(
      find.text(
        'No structured criteria: this plan stays prose-only. A '
        'profile the host advertises can add one.',
      ),
      findsOneWidget,
    );
    final add = find.text('Add criterion');
    await tester.ensureVisible(add);
    await tester.pump();
    await tester.tap(add);
    await tester.pumpAndSettle();

    expect(find.text('Profile: marshal-prepush'), findsOneWidget);
    expect(find.text('Case: prepublish-case'), findsOneWidget);
    expect(find.text('Mode: Observe'), findsOneWidget);

    // Choose a required mode, then another case, from the host's profiles.
    final mode = find.text('Mode: Observe');
    await tester.ensureVisible(mode);
    await tester.pump();
    await tester.tap(mode);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Required').last);
    await tester.pumpAndSettle();
    expect(find.text('Mode: Required'), findsOneWidget);
    expect(model.acceptanceCriteria.first.mode, 'required');

    final selectedCase = find.text('Case: prepublish-case');
    await tester.ensureVisible(selectedCase);
    await tester.pump();
    await tester.tap(selectedCase);
    await tester.pumpAndSettle();
    await tester.tap(find.text('second-case').last);
    await tester.pumpAndSettle();
    expect(find.text('Case: second-case'), findsOneWidget);
    expect(model.acceptanceCriteria.first.caseID, 'second-case');
  });

  testWidgets('an unavailable profile offers observation only', (tester) async {
    final model = _handoff(available: false);
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: handoffSheet(model)),
    );
    await tester.pump();
    final add = find.text('Add criterion');
    await tester.ensureVisible(add);
    await tester.pump();
    await tester.tap(add);
    await tester.pumpAndSettle();

    expect(find.text('Mode: Observe'), findsOneWidget);
    expect(
      find.textContaining('only observe is accepted in a draft'),
      findsOneWidget,
    );
    // The mode menu is not offered a required choice.
    final mode = find.text('Mode: Observe');
    await tester.ensureVisible(mode);
    await tester.pump();
    await tester.tap(mode, warnIfMissed: false);
    await tester.pumpAndSettle();
    expect(find.text('Required'), findsNothing);
  });

  testWidgets('a revision shows mode and selected case and their change', (
    tester,
  ) async {
    final model = _revision();
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: RevisionSheet(model: model),
      ),
    );
    await tester.pump();

    expect(
      find.text(
        'Mode: Observe · Case: prepublish-case · Profile: marshal-prepush',
      ),
      findsOneWidget,
    );
    final mode = find.text('Mode: Observe');
    await tester.ensureVisible(mode);
    await tester.pump();
    await tester.tap(mode);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Required').last);
    await tester.pumpAndSettle();

    expect(
      find.text(
        'Mode: Required · Case: prepublish-case · Profile: marshal-prepush',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Changed from Mode: Observe · Case: prepublish-case'),
      findsOneWidget,
    );
    expect(model.criteriaChanged, isTrue);
  });
}
