import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';

import 'live_bridge.dart';

/// The factory, its working drafts and the runs list, against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// The create request is built by the Studio's own [HandoffModel], never by
/// hand: a hand-written body tests what this file believes the wire is, which
/// is the mistake the factory-ready fix was about (`{"model"}` sent where the
/// bridge reads a profile, and a JSON null where a route was expected).
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  /// The host's choices for the seeded project: its repository, and the model
  /// the fixture's configuration names.
  const choices = HandoffChoices(
    repositories: [
      HandoffRepository(
        id: 'alpha',
        url: 'https://example.invalid/alpha.git',
        branch: 'main',
        forge: 'github',
        credential: RepositoryCredential.ready,
      ),
    ],
    models: [
      ModelChoice(ref: 'test/model', provider: 'test', model: 'test/model'),
    ],
    defaultModel: 'test/model',
    reviewerModel: 'test/model',
    configuredProviders: {'test'},
  );

  /// A review the bridge can accept: the seeded repository, the fixture's
  /// model, and the acknowledgement a work item with no stated checks needs.
  HandoffModel review(String project) {
    final model = HandoffModel(
      defaults: const ProjectDefaults(
        repoID: 'alpha',
        targetBranch: 'main',
        maxRounds: 3,
      ),
      projectRoot: project,
      title: 'Add the alpha endpoint',
      plan: '## Task 1\nAdd the endpoint.\n\n## Task 2\nCover it.\n',
      spec: 'The alpha service answers GET /health.',
      choices: choices,
      create: (draft) async => throw UnsupportedError('posted by the test'),
    );
    addTearDown(model.dispose);
    model.setNoRequiredCIAcknowledged(true);
    // A draft stores the person's choice, and a conversion follows a blank
    // field to the project. Stating the branch sends the shape a reviewed
    // draft sends, and keeps the conversion testing the draft rather than the
    // project.
    model.set(HandoffField.branch, 'main');
    return model;
  }

  group('factory', () {
    test('createFactoryItem posts the review and reads it back', () async {
      final model = review(live!.project);
      final item = await live.client.createFactoryItem(model.draft);
      expect(item.state, 'draft');
      expect(item.projectRoot, live.project);
      expect(
        item.draft.title,
        'Add the alpha endpoint',
        reason: 'the item the bridge stored is not the review that was sent',
      );

      final listed = await live.client.factoryItems();
      expect(
        listed.map((i) => i.id),
        contains(item.id),
        reason: 'a created item is not in the factory list',
      );
      final read = await live.client.factoryItem(item.id);
      expect(read.id, item.id);
      expect(read.draft.config.repoID, 'alpha');
    }, skip: skip);

    test('factoryCommand discards the item it names', () async {
      final model = review(live!.project);
      final item = await live.client.createFactoryItem(model.draft);
      final discarded = await live.client.factoryCommand(
        item.id,
        FactoryCommand(
          requestID: 'live-discard',
          kind: 'discard',
          decisionID: '',
          answer: '',
          reason: 'the live suite discards this draft',
          expectedVersion: item.version,
          additionalRounds: 0,
          implementerRouting: null,
          reviewerRouting: null,
          confirmPreviousWorkerStopped: false,
        ),
      );
      expect(
        discarded.state,
        'discarded',
        reason: 'a discard left the item in ${discarded.state}',
      );
      final read = await live.client.factoryItem(item.id);
      expect(read.state, 'discarded');
      expect(read.version, greaterThan(item.version));
    }, skip: skip);

    test('factoryItem reads the draft the fixture stored', () async {
      final read = await live!.client.factoryItem(live.factoryItem);
      expect(read.id, live.factoryItem);
      expect(
        read.state,
        'draft',
        reason: 'the seeded factory draft is in ${read.state}',
      );
      expect(
        (await live.client.factoryItems()).map((i) => i.id),
        contains(live.factoryItem),
        reason: 'the seeded draft is not in the factory list',
      );
    }, skip: skip);

    test('factoryCommand approves the item, freezing its settings', () async {
      final model = review(live!.project);
      final item = await live.client.createFactoryItem(model.draft);
      final approved = await live.client.factoryCommand(
        item.id,
        FactoryCommand(
          requestID: 'live-approve',
          kind: 'approve',
          decisionID: '',
          answer: '',
          reason: '',
          expectedVersion: item.version,
          additionalRounds: 0,
          implementerRouting: null,
          reviewerRouting: null,
          confirmPreviousWorkerStopped: false,
          // The version the review displayed, which an approval echoes back: a
          // settings change between review and approval is a conflict.
          settingsVersion: await live.client.factorySettingsVersion(
            live.project,
          ),
        ),
      );
      expect(
        approved.state,
        isNot('draft'),
        reason: 'an approved item is still a draft',
      );

      // The approval is what a worker runs under, so the item reads back with
      // the revision it froze — the settings, not only the state.
      final read = await live.client.factoryItem(item.id);
      expect(
        read.approvals,
        hasLength(1),
        reason: 'the bridge stored no approval on an approved item',
      );
      final approval = read.approvals.single;
      expect(approval.config.maxRounds, 3);
      expect(
        approval.implementerSubagents,
        isNotNull,
        reason: 'an approval that froze no implementer settings',
      );
      expect(
        approval.reviewerSubagents,
        isNotNull,
        reason: 'an approval that froze no reviewer settings',
      );
      expect(read.approvedAt, isNotNull);
    }, skip: skip);

    test(
      'working drafts create, list, read, save and refuse a stale save',
      () async {
        final model = review(live!.project);
        final created = await live.client.createWorkingDraft(
          WorkingDraftCreateRequest(
            projectRoot: live.project,
            requestID: 'live-draft-create',
            content: model.draftContent,
          ),
        );
        expect(created.projectRoot, live.project);

        final listed = await live.client.workingDrafts(live.project);
        expect(
          listed.map((d) => d.id),
          contains(created.id),
          reason:
              'a created draft is not in ${live.project}\'s drafts — the '
              'working-drafts list reads projectRoot, and a query key it got '
              'wrong would answer an empty list',
        );

        final read = await live.client.workingDraft(created.id);
        expect(read.version, created.version);
        expect(read.content.title, 'Add the alpha endpoint');

        final saved = await live.client.saveWorkingDraft(
          created.id,
          WorkingDraftSaveRequest(
            requestID: 'live-draft-save',
            expectedVersion: read.version,
            content: read.content,
          ),
        );
        expect(saved.version, greaterThan(read.version));

        // The version the first read named is stale now: a second save against
        // it is refused, and the draft keeps what the accepted save wrote.
        await expectLater(
          live.client.saveWorkingDraft(
            created.id,
            WorkingDraftSaveRequest(
              requestID: 'live-draft-stale',
              expectedVersion: read.version,
              content: read.content,
            ),
          ),
          throwsA(isA<BridgeFailure>().having((f) => f.status, 'status', 409)),
        );

        final converted = await live.client.convertWorkingDraft(
          created.id,
          WorkingDraftConvertRequest(
            requestID: 'live-draft-convert',
            expectedVersion: saved.version,
            settingsVersion: await live.client.factorySettingsVersion(
              live.project,
            ),
          ),
        );
        expect(
          converted.item,
          isNotNull,
          reason: 'a conversion of the draft returned no item',
        );
        expect(converted.item!.projectRoot, live.project);
      },
      skip: skip,
    );

    test('deleteWorkingDraft tombstones a draft out of the list', () async {
      final model = review(live!.project);
      final doomed = await live.client.createWorkingDraft(
        WorkingDraftCreateRequest(
          projectRoot: live.project,
          requestID: 'live-draft-doomed',
          content: model.draftContent,
        ),
      );
      await live.client.deleteWorkingDraft(
        doomed.id,
        WorkingDraftDeleteRequest(
          requestID: 'live-draft-delete',
          expectedVersion: doomed.version,
        ),
      );
      final listed = await live.client.workingDrafts(live.project);
      expect(
        listed.map((d) => d.id),
        isNot(contains(doomed.id)),
        reason: 'a deleted draft is still listed',
      );
    }, skip: skip);

    test('runs answers the runs list', () async {
      final runs = await live!.client.runs();
      expect(runs, isNotNull);
    }, skip: skip);

    test('coordinatorTasks answers the tasks list', () async {
      final tasks = await live!.client.coordinatorTasks();
      expect(tasks.tasks, isNotNull);
    }, skip: skip);
  });
}
