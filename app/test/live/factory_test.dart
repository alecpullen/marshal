import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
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

    // The drafts editor the composer runs, over the live bridge: every request
    // is the one the app sends — its own request id, and the version the model
    // holds — so an envelope a model got wrong fails here rather than in a
    // person's sheet.
    DraftsModel editor(LiveBridge live) {
      final model = DraftsModel(
        projectRoot: live.project,
        create: live.client.createWorkingDraft,
        save: live.client.saveWorkingDraft,
        read: live.client.workingDraft,
        list: live.client.workingDrafts,
        remove: live.client.deleteWorkingDraft,
        convert: live.client.convertWorkingDraft,
      );
      addTearDown(model.dispose);
      return model;
    }

    // One draft the review's content made, stored by the editor itself.
    Future<DraftsModel> storedDraft(LiveBridge live) async {
      final model = editor(live);
      model.scheduleSave(review(live.project).draftContent);
      await model.saveNow();
      expect(
        model.draftID,
        isNotNull,
        reason: 'the drafts editor stored no draft',
      );
      return model;
    }

    test('working drafts create, list, read and save', () async {
      final stored = await storedDraft(live!);
      final created = stored.draft!;
      expect(created.projectRoot, live.project);

      await stored.load();
      expect(
        stored.drafts.map((d) => d.id),
        contains(created.id),
        reason:
            'a created draft is not in ${live.project}\'s drafts — the '
            'working-drafts list reads projectRoot, and a query key it got '
            'wrong would answer an empty list',
      );

      final read = await stored.read(created.id);
      expect(read.version, created.version);
      expect(read.content.title, 'Add the alpha endpoint');

      // The editor builds this save itself: the version it holds, and a fresh
      // request id.
      stored.scheduleSave(read.content);
      await stored.saveNow();
      expect(
        stored.draft!.version,
        greaterThan(read.version),
        reason: 'the bridge did not store a second version of the draft',
      );
    }, skip: skip);

    test(
      'a stale working-draft save is refused, and the winner is read',
      () async {
        final stored = await storedDraft(live!);
        final first = stored.draft!;

        stored.scheduleSave(first.content);
        await stored.saveNow();
        final second = stored.draft!;
        expect(second.version, greaterThan(first.version));

        // The version the first save left is stale now: the editor sends it,
        // the bridge refuses it with 409, and the model reads the version that
        // won rather than claiming the text was stored.
        stored.adopt(first);
        stored.scheduleSave(first.content);
        await stored.saveNow();

        expect(
          stored.conflict,
          DraftConflict.changedElsewhere,
          reason: 'a stale save was not refused as a conflict',
        );
        expect(
          stored.theirs?.version,
          second.version,
          reason: 'the conflict does not name the version that won',
        );
      },
      skip: skip,
    );

    test('a working draft converts to a work item', () async {
      final stored = await storedDraft(live!);
      final itemID = await stored.convert(
        settingsVersion: await live.client.factorySettingsVersion(live.project),
      );
      expect(itemID, isNotNull, reason: 'a conversion returned no item');
      expect(stored.conversion, DraftConversion.converted);

      final item = await live.client.factoryItem(itemID!);
      expect(item.projectRoot, live.project);
    }, skip: skip);

    test('a deleted working draft leaves the list', () async {
      final stored = await storedDraft(live!);
      final doomed = stored.draftID!;
      await stored.delete();
      expect(stored.draft, isNull);
      await stored.load();
      expect(
        stored.drafts.map((d) => d.id),
        isNot(contains(doomed)),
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
