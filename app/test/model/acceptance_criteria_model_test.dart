import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/revision_model.dart';

HandoffChoices _choices({
  bool available = true,
  List<FactoryVerificationProfileView>? profiles,
}) => HandoffChoices(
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
  verificationProfiles:
      profiles ??
      [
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

HandoffModel _handoff({HandoffChoices? choices}) => HandoffModel(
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
  choices: choices ?? _choices(),
  create: (draft) async => throw UnimplementedError(),
);

void main() {
  group('handoff acceptance criteria', () {
    test('a prose-only draft omits criteria until one is added', () {
      final model = _handoff();
      addTearDown(model.dispose);
      expect(model.canAddCriterion, isTrue);
      expect(model.draft.acceptanceCriteria, isNull);

      model.addCriterion();
      final criteria = model.acceptanceCriteria;
      expect(criteria, hasLength(1));
      expect(criteria.first.id, 'criterion-1');
      expect(criteria.first.profile, 'marshal-prepush');
      expect(criteria.first.caseID, 'prepublish-case');
      expect(criteria.first.mode, 'observe');
      expect(model.draft.acceptanceCriteria, hasLength(1));
      expect(model.draft.acceptanceCriteria!.first.caseID, 'prepublish-case');
    });

    test('edits select profile, case and mode from host profiles', () {
      final model = _handoff();
      addTearDown(model.dispose);
      model.addCriterion();
      final id = model.acceptanceCriteria.first.id;

      model.updateCriterion(
        id,
        assertion: 'The build passes',
        caseID: 'second-case',
        mode: 'required',
      );
      final changed = model.acceptanceCriteria.first;
      expect(changed.assertion, 'The build passes');
      expect(changed.caseID, 'second-case');
      expect(changed.mode, 'required');

      // Changing to a profile that does not declare the case picks its first
      // case; a profile that cannot run leaves the mode observe.
      model.updateCriterion(
        id,
        profile: 'marshal-prepush',
        mode: 'observe',
      );
      expect(model.acceptanceCriteria.first.caseID, 'second-case');

      model.removeCriterion(id);
      expect(model.acceptanceCriteria, isEmpty);
      expect(model.draft.acceptanceCriteria, isNull);
    });

    test('an unavailable profile keeps drafts observation-only', () {
      final model = _handoff(choices: _choices(available: false));
      addTearDown(model.dispose);
      model.addCriterion();
      final id = model.acceptanceCriteria.first.id;
      expect(model.canUseRequiredMode('marshal-prepush'), isFalse);
      model.updateCriterion(id, mode: 'required');
      expect(model.acceptanceCriteria.first.mode, 'observe');
    });

    test('a host with no profile declaring a case offers none', () {
      final model = _handoff(
        choices: _choices(
          profiles: const [
            FactoryVerificationProfileView(
              name: 'empty-profile',
              cases: [],
              available: true,
            ),
          ],
        ),
      );
      addTearDown(model.dispose);
      expect(model.canAddCriterion, isFalse);
      model.addCriterion();
      expect(model.acceptanceCriteria, isEmpty);
    });

    test('a kept working draft preserves criteria through conversion', () {
      final model = _handoff();
      addTearDown(model.dispose);
      model.addCriterion();
      final content = model.draftContent;
      expect(content.acceptanceCriteria, hasLength(1));
      expect(content.acceptanceCriteria!.first.caseID, 'prepublish-case');

      final reopened = _handoff();
      addTearDown(reopened.dispose);
      reopened.restore(content);
      expect(reopened.acceptanceCriteria, hasLength(1));
      expect(reopened.acceptanceCriteria.first.caseID, 'prepublish-case');
      expect(reopened.draft.acceptanceCriteria, hasLength(1));
    });
  });

  group('revision acceptance criteria', () {
    RevisionModel revision({
      bool available = true,
      Future<void> Function(String, List<FactoryAcceptanceCriterion>)?
      submitWithCriteria,
    }) => RevisionModel(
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
      submitWithCriteria: submitWithCriteria,
    );

    test('a mode or case change is visible and needs authorization', () async {
      List<FactoryAcceptanceCriterion>? sent;
      final model = revision(
        submitWithCriteria: (plan, criteria) async => sent = criteria,
      );
      addTearDown(model.dispose);
      expect(model.criteriaChanged, isFalse);
      expect(model.changed, isFalse);
      expect(model.canSend, isFalse);

      model.setCriterionMode('build', 'required');
      expect(model.criteriaChanged, isTrue);
      expect(model.changed, isTrue);
      expect(model.proposedCriteria.first.mode, 'required');
      expect(model.proposedCriteria.first.caseID, 'prepublish-case');

      model.setCriterionCase('build', 'second-case');
      expect(model.proposedCriteria.first.caseID, 'second-case');

      await model.send();
      expect(sent, isNotNull);
      expect(sent!.single.mode, 'required');
      expect(sent!.single.caseID, 'second-case');
      expect(model.error, isNull);
    });

    test('a required mode cannot be selected without a runnable profile', () {
      final model = revision(available: false);
      addTearDown(model.dispose);
      model.setCriterionMode('build', 'required');
      expect(model.proposedCriteria.first.mode, 'observe');
      expect(model.criteriaChanged, isFalse);
    });
  });
}
