import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
import 'package:marshal_app/src/model/expected_checks.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/factory/handoff_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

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

/// The capture a planning thread froze: two files, one refused path.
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

/// A capture that froze the documents only: nothing was selected.
const _documentsOnly = PlanSnapshot(
  id: 'snap-2',
  sha256: 'ffee0099',
  baseCommit: 'd00d1e',
  plan: '## Task 1\nFrozen plan.\n',
  spec: 'Frozen specification.',
);

/// The host's choices: two repositories the factory can use, registered with
/// `main`, and one profile that is also the default.
const _choices = HandoffChoices(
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
      branch: 'main',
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
);

/// The host's choices with the pilot's implementer pool (factory provider
/// pools design): OpenScale's eight slots as the primary and Ollama Cloud as
/// the overflow, which is what a host that defines pools sends the sheet.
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

/// The one check the sheet's approvable reviews state: the bridge needs a
/// check or the acknowledgement before it stores an item.
const _checks = [ExpectedCheck(kind: 'check_run', name: 'build', appID: 42)];

/// A handoff for a project whose defaults name no repository: the sheet opens
/// blocked, which is what a person fixes first.
HandoffModel _handoff({
  List<FactoryCreate>? posts,
  ProjectDefaults defaults = const ProjectDefaults(maxRounds: 3),
  HandoffChoices choices = _choices,
  String plan = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  Future<FactoryItem> Function(FactoryCreate draft)? create,
  DraftsModel? drafts,
  WorkingDraftContent? restoring,
  PlanSnapshot? snapshot,
  String? agentID,
  String? failure,
  String? failureField,
  Future<FactoryItem> Function(
    String agentID,
    String snapshotID,
    FactoryCreate request,
  )?
  handoffSnapshot,
}) => HandoffModel(
  defaults: defaults,
  projectRoot: '/home/u/marshal',
  title: 'Work item thread',
  plan: plan,
  spec: 'Ship the work item thread.',
  choices: choices,
  drafts: drafts,
  restoring: restoring,
  reviewedSnapshot: snapshot,
  agentID: agentID,
  handoffSnapshot: handoffSnapshot,
  failure: failure,
  failureField: failureField,
  create: (draft) async {
    posts?.add(draft);
    return create == null ? _item('item-9', draft) : create(draft);
  },
);

Widget _sheet(HandoffModel model) =>
    EmberApp(brightness: Brightness.light, home: handoffSheet(model));

/// The sheet's one primary action.
Finder get _action => find.widgetWithText(Btn, 'Create the factory draft');

/// The row the sheet draws [field] in: its name, its source and its control.
Finder _row(String field) => find
    .ancestor(of: find.text(field).first, matching: find.byType(Column))
    .first;

/// The menu the sheet draws for [field], or null when it draws none.
Menu? _menuOf(WidgetTester tester, String field) {
  final menus = find.descendant(of: _row(field), matching: find.byType(Menu));
  if (menus.evaluate().isEmpty) return null;
  return tester.widget<Menu>(menus);
}

/// Opens the menu the sheet draws for [field] and picks [choice], as a hand
/// does: the control is what the test presses, not the model behind it.
///
/// A row whose field is overridden draws a Reset button beside the control,
/// so the control tapped is the one inside the menu rather than the row's
/// only button.
Future<void> _choose(WidgetTester tester, String field, String choice) async {
  final menus = find.descendant(of: _row(field), matching: find.byType(Menu));
  final anchor = menus.evaluate().isEmpty
      ? find.descendant(of: _row(field), matching: find.byType(Btn))
      : find.descendant(of: menus, matching: find.byType(Btn));
  await tester.ensureVisible(anchor);
  await tester.pump();
  await tester.tap(anchor);
  await tester.pumpAndSettle();
  await tester.tap(find.text(choice).last);
  await tester.pumpAndSettle();
}

/// The typed field the row named [field] draws: the row names it, so the
/// field itself draws no label to find it by.
Finder _fieldOf(String field) =>
    find.descendant(of: _row(field), matching: find.byType(Field));

/// Types [value] into the field named [field].
Future<void> _enter(WidgetTester tester, String field, String value) async {
  final target = _fieldOf(field);
  await tester.ensureVisible(target);
  await tester.pump();
  await tester.enterText(
    find.descendant(of: target, matching: find.byType(EditableText)),
    value,
  );
  await tester.pump();
}

void main() {
  testWidgets('every field is drawn in order, marked inherited', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        implementerRouting: {'profile': 'single'},
        maxRounds: 4,
      ),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The fields appear in the order the plan states them, and a host that
    // defines no implementer pool draws no pool row (factory provider pools
    // design: the pool row is offered only by a host that has pools).
    final names = [
      for (final field in HandoffField.all)
        if (field != HandoffField.scope &&
            field != HandoffField.implementerPool)
          field,
    ];
    // No pools are defined, so no pool row is drawn at all.
    expect(find.text(HandoffField.implementerPool), findsNothing);
    var last = -1.0;
    for (final name in names) {
      final found = tester.getTopLeft(find.text(name).first).dy;
      expect(
        found,
        greaterThanOrEqualTo(last),
        reason: '$name is drawn out of order',
      );
      last = found;
    }
    // Nothing has been overridden, so no Reset is offered.
    expect(find.text('Inherited'), findsWidgets);
    expect(find.text('Reset'), findsNothing);
    // The consequence states what the action does, and the repository it
    // lands in.
    expect(find.textContaining('repo-1'), findsWidgets);
  });

  // The implementer picker (factory provider pools design): a host that
  // defines a pool offers it, and a chosen pool is what the draft sends in
  // place of the implementer's model, with the ordered routes it will try.
  testWidgets('the disabled Create the factory draft says what would enable '
      'it', (tester) async {
    String tip() => tester
        .widget<Tip>(
          find.ancestor(
            of: find.text('Create the factory draft'),
            matching: find.byType(Tip),
          ),
        )
        .message;

    final noRepo = _handoff();
    addTearDown(noRepo.dispose);
    await tester.pumpWidget(_sheet(noRepo));
    await tester.pump();
    expect(tip(), 'Choose the repository the work is on.');

    final noPlan = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      plan: '',
    );
    addTearDown(noPlan.dispose);
    await tester.pumpWidget(_sheet(noPlan));
    await tester.pump();
    expect(tip(), 'There is no plan text to hand over.');
  });

  testWidgets('a pool chosen is the implementer the draft sends', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      choices: _pooledChoices(),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The pool row is drawn before the model row, and "no pool" is in force
    // until the person chooses one.
    final poolRow = _row(HandoffField.implementerPool);
    final modelRow = _row(HandoffField.implementer);
    expect(
      tester.getTopLeft(poolRow).dy,
      lessThan(tester.getTopLeft(modelRow).dy),
    );
    expect(find.text('No pool — choose a model'), findsOneWidget);

    // Choosing the pilot pool sends it, and no pinned implementer route.
    await _choose(tester, HandoffField.implementerPool, 'pilot');
    expect(model.draft.config.implementerPool, 'pilot');
    expect(model.draft.config.implementerRouting, isNull);
    expect(
      model.draft.config.reviewerRouting,
      isNotNull,
      reason:
          'a pool covers the implementer alone: the reviewer keeps its '
          'own route',
    );

    // The pool's routes replace the model controls, in order: the primary
    // first, the Ollama Cloud overflow after it.
    final primary = tester.getTopLeft(
      find.textContaining('openscale/deepseek/deepseek-v4.1-flash'),
    );
    final overflow = tester.getTopLeft(
      find.textContaining('ollama-cloud/deepseek-v4.1-flash:1214'),
    );
    expect(primary.dy, lessThan(overflow.dy));
    expect(find.text(HandoffField.implementer), findsOneWidget);
    expect(
      find.text(HandoffField.implementerThinking),
      findsNothing,
      reason: 'the pool chooses the effort with its route',
    );
    expect(
      find.descendant(of: modelRow, matching: find.byType(Menu)),
      findsNothing,
      reason: 'a pool ignores a model menu, so none is offered',
    );

    // Choosing "no pool" puts the implementer back on the model, and the
    // draft sends that model alone.
    await _choose(
      tester,
      HandoffField.implementerPool,
      'No pool — choose a model',
    );
    expect(model.draft.config.implementerPool, isNull);
    expect(model.draft.config.implementerRouting, isNotNull);
    expect(
      find.descendant(
        of: _row(HandoffField.implementer),
        matching: find.byType(Menu),
      ),
      findsOneWidget,
    );
  });

  // A host that defines no pool (a bridge that omits pool support) draws the
  // model picker alone, and a single model chosen sends no pool with it.
  testWidgets('a bridge that omits pool support draws the model alone', (
    tester,
  ) async {
    final model = _handoff(defaults: const ProjectDefaults(repoID: 'repo-1'));
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    expect(find.text(HandoffField.implementerPool), findsNothing);
    expect(
      find.descendant(
        of: _row(HandoffField.implementer),
        matching: find.byType(Menu),
      ),
      findsOneWidget,
    );
    expect(model.draft.config.implementerPool, isNull);
    expect(model.draft.config.implementerRouting, {'model': 'local/single'});
  });

  testWidgets('a typed field is named once, by its row', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 4),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The row names the field, and the field inside it does not say the name
    // again: two labels in one row read as a heading and a repeated heading.
    for (final field in [
      HandoffField.branch,
      HandoffField.checks,
      HandoffField.rounds,
    ]) {
      expect(find.text(field), findsOneWidget, reason: '$field is drawn twice');
    }
  });

  testWidgets('the action names the create and says work has not started', (
    tester,
  ) async {
    final model = _handoff(defaults: const ProjectDefaults(repoID: 'repo-1'));
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // Creating a factory draft is not starting work, and the label says so.
    expect(_action, findsOneWidget);
    expect(find.text('Approve and start'), findsNothing);
    // "Label" is the kit's uppercase section label (§3).
    expect(find.text('What creating the draft does'), findsOneWidget);
    expect(find.textContaining('This creates a factory draft'), findsOneWidget);
    expect(
      find.textContaining(
        'Work starts when the item is approved in the factory',
      ),
      findsOneWidget,
    );
  });

  testWidgets('approve is blocked with a reason', (tester) async {
    final model = _handoff();
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    final approve = tester.widget<Btn>(_action);
    expect(approve.onTap, isNull);
    expect(find.textContaining('repository'), findsWidgets);
    // The tooltip is the same blocker, so the reason is on the control too.
    final tip = tester.widget<Tip>(
      find.ancestor(
        of: find.text('Create the factory draft'),
        matching: find.byType(Tip),
      ),
    );
    expect(tip.message, 'Choose the repository the work is on.');
  });

  testWidgets('an override is marked and a reset returns to inherited', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The round allowance is typed into, which marks it overridden.
    await _enter(tester, HandoffField.rounds, '7');

    expect(model.sourceOf(HandoffField.rounds), FieldSource.overridden);
    expect(find.text('Overridden'), findsOneWidget);

    // Reset is the sheet's own control; it puts the project's value back, and
    // the field follows it.
    expect(find.text('Reset'), findsOneWidget);
    model.reset(HandoffField.rounds);
    await tester.pump();

    expect(model.sourceOf(HandoffField.rounds), FieldSource.inherited);
    expect(model.draft.config.maxRounds, 3);
    expect(find.text('Reset'), findsNothing);
  });

  testWidgets('approve creates the item once the blocker is gone', (
    tester,
  ) async {
    final posts = <FactoryCreate>[];
    final model = _handoff(
      // The project states a check; the repository is what it does not state.
      defaults: const ProjectDefaults(maxRounds: 3, expectedChecks: _checks),
      posts: posts,
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The repository is the one thing the project did not state, and the
    // sheet's own menu is how it is chosen.
    await _choose(tester, HandoffField.repository, 'repo-1');

    final approve = tester.widget<Btn>(_action);
    expect(approve.onTap, isNotNull);

    // The action the person presses, not the model behind it: the button's own
    // wiring is what posts the draft.
    await tester.tap(_action);
    await tester.pump();
    await tester.pump();

    expect(posts, hasLength(1));
    expect(model.created?.id, 'item-9');
  });

  testWidgets('the priority picker sets the tier the draft is authored at', (
    tester,
  ) async {
    final posts = <FactoryCreate>[];
    final model = _handoff(
      defaults: const ProjectDefaults(maxRounds: 3, expectedChecks: _checks),
      posts: posts,
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The row names the Priority field and its picker starts at Normal.
    expect(find.text('Priority'), findsOneWidget);
    expect(find.text('Normal'), findsOneWidget);

    await _choose(tester, 'Priority', 'High');
    expect(model.priority, FactoryPriority.high);
    expect(model.draft.priority, 'high');

    // Approving posts the tier on the create.
    await _choose(tester, HandoffField.repository, 'repo-1');
    await tester.tap(_action);
    await tester.pump();
    await tester.pump();
    expect(posts.single.priority, 'high');
  });

  testWidgets('the repositories offered are the host\u2019s', (tester) async {
    final model = _handoff(defaults: const ProjectDefaults(repoID: 'repo-1'));
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The menu is the host's list, not something this build invents, and a
    // repository the factory can use explains itself with its URL.
    final menu = _menuOf(tester, HandoffField.repository);
    expect(menu, isNotNull);
    expect(
      [for (final choice in menu!.choices) choice.name],
      ['repo-1', 'repo-2'],
    );
    expect(
      [for (final choice in menu.choices) choice.explanation],
      ['https://github.com/acme/one', 'https://github.com/acme/two'],
    );

    // Choosing one is a live control: what it picks is what the draft sends.
    await _choose(tester, HandoffField.repository, 'repo-2');
    expect(model.valueOf(HandoffField.repository), 'repo-2');
    expect(model.draft.config.repoID, 'repo-2');
  });

  testWidgets('a repository the factory cannot use says why', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      choices: const HandoffChoices(
        repositories: [
          HandoffRepository(
            id: 'repo-1',
            url: 'https://github.com/acme/one',
            branch: 'main',
            forge: 'github',
            credential: RepositoryCredential.none,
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
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    const why =
        'repo-1 has no credential. Add one in Settings, under Connections.';
    // The menu says why, in place of the URL a usable repository shows.
    final menu = _menuOf(tester, HandoffField.repository);
    expect(menu, isNotNull);
    expect(menu!.choices.single.explanation, why);
    // The same words are what stops approval.
    expect(model.blockers, contains(why));
    expect(find.text(why), findsOneWidget);
  });

  testWidgets('a host with no repository says where to connect one', (
    tester,
  ) async {
    final model = _handoff(
      choices: const HandoffChoices(
        models: [
          ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
        ],
        defaultModel: 'local/single',
        reviewerModel: 'local/single',
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The row names where a repository is connected, and offers no menu.
    expect(
      find.text(
        'No repository is connected. Connect one in Settings, under '
        'Connections.',
      ),
      findsOneWidget,
    );
    expect(_menuOf(tester, HandoffField.repository), isNull);
  });

  testWidgets('the profile chosen is the profile sent', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        maxRounds: 3,
        expectedChecks: _checks,
      ),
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
        models: [
          ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
          ModelChoice(ref: 'local/strict', provider: 'local', model: 'strict'),
        ],
        defaultModel: 'local/single',
        reviewerModel: 'local/single',
        configuredProviders: {'local'},
      ),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The host's own profiles are what each role may name.
    final menu = _menuOf(tester, HandoffField.implementer);
    expect(menu, isNotNull);
    expect(
      [for (final choice in menu!.choices) choice.name],
      ['local/single', 'local/strict'],
    );
    expect(model.draft.config.implementerRouting, {'model': 'local/single'});

    await _choose(tester, HandoffField.implementer, 'local/strict');

    // The profile the sheet shows is the profile the draft sends, and the
    // reviewer is still the one the host's default names.
    expect(model.valueOf(HandoffField.implementer), 'local/strict');
    expect(model.draft.config.implementerRouting, {'model': 'local/strict'});
    expect(model.draft.config.reviewerRouting, {'model': 'local/single'});
  });

  testWidgets('an unreadable host opens the sheet and blocks it', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        maxRounds: 3,
        expectedChecks: _checks,
      ),
      choices: const HandoffChoices(failure: 'the bridge is unreachable'),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The sheet opens rather than refusing, saying what could not be read and
    // offering nothing it cannot vouch for.
    expect(_action, findsOneWidget);
    expect(tester.widget<Btn>(_action).onTap, isNull);
    expect(
      find.text(
        "The host's repositories and models could not be read: the bridge is "
        'unreachable',
      ),
      findsOneWidget,
    );
    // The row says the read failed; it does not claim the host has none and
    // send the person to Settings for something they cannot fix there
    // (design-system.md §7: unavailable is not empty).
    expect(
      find.text('Unavailable until the host can be read.'),
      findsOneWidget,
    );
    expect(
      find.text(
        'No repository is connected. Connect one in Settings, under '
        'Connections.',
      ),
      findsNothing,
    );
  });

  testWidgets('a refusal naming a field shows under that field', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        maxRounds: 3,
        expectedChecks: _checks,
      ),
      failure: 'the repository cannot run the factory',
      failureField: 'config.repoId',
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The reason sits under the control the bridge named, where the person is
    // already looking (factory-authoring 2 D2)...
    expect(
      find.descendant(
        of: _row(HandoffField.repository),
        matching: find.text('the repository cannot run the factory'),
      ),
      findsOneWidget,
    );
    // ...and not also in the sheet's notice, which would say it twice.
    expect(find.text('the repository cannot run the factory'), findsOneWidget);
  });

  testWidgets('a refusal naming no field stays in the notice', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        maxRounds: 3,
        expectedChecks: _checks,
      ),
      failure: 'the plan has no numbered tasks',
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // No control is at fault, so the sheet says it once, as its own line.
    expect(find.text('the plan has no numbered tasks'), findsOneWidget);
  });

  testWidgets('the frozen capture is the evidence the sheet shows', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      snapshot: _snapshot,
      agentID: 'planner-7',
      handoffSnapshot: (agentID, snapshotID, request) async =>
          _item('item-frozen', request),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    // The capture's own identity.
    expect(find.text('The frozen capture'), findsOneWidget);
    expect(find.textContaining('Snapshot snap-1'), findsOneWidget);
    expect(find.textContaining('digest a1b2c3d4'), findsOneWidget);
    expect(find.textContaining('Base commit c0ffee1'), findsOneWidget);
    // Every captured file with its operation, and its diff in the kit's own
    // block rather than a hand-drawn one. A path is set in mono, so it is its
    // own text rather than a combined sentence.
    expect(find.text('lib/a.dart'), findsOneWidget);
    expect(find.text('Modified'), findsOneWidget);
    expect(find.text('lib/new.dart'), findsOneWidget);
    expect(find.text('Created'), findsOneWidget);
    // The plan and the specification the capture froze are drawn, alongside the
    // two file diffs: the text that travels is shown, not only described.
    expect(find.byType(OutputBlock), findsNWidgets(4));
    expect(find.textContaining('Frozen plan.'), findsOneWidget);
    expect(find.textContaining('Frozen specification.'), findsOneWidget);
    expect(find.textContaining('+++ b/lib/a.dart'), findsOneWidget);
    // Every path the capture refused, with the reason.
    expect(find.text('Not captured'), findsOneWidget);
    expect(find.text('../etc/passwd'), findsOneWidget);
    expect(find.textContaining('outside the project'), findsOneWidget);
    // The consequence names the capture and what a change would need.
    expect(find.textContaining('frozen capture snap-1'), findsOneWidget);
    expect(find.textContaining('fresh capture'), findsWidgets);
  });

  testWidgets('a documents-only capture selects no file', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      snapshot: _documentsOnly,
      agentID: 'planner-7',
      handoffSnapshot: (agentID, snapshotID, request) async =>
          _item('item-frozen', request),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    expect(find.textContaining('No files selected'), findsOneWidget);
    // Nothing is selected on the person's behalf: the draft binds an empty
    // selection, because the capture froze the documents only.
    expect(model.draft.editSnapshot, isNotNull);
    expect(model.draft.editSnapshot!.files, isEmpty);
    // The documents are drawn, and no file diff is.
    expect(find.textContaining('Frozen plan.'), findsOneWidget);
    expect(find.textContaining('+++ b/'), findsNothing);
  });

  testWidgets('an unbound review says the plan text is what is sent', (
    tester,
  ) async {
    final model = _handoff(defaults: const ProjectDefaults(repoID: 'repo-1'));
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    expect(find.text('What will be sent'), findsOneWidget);
    expect(
      find.textContaining('No capture is bound to this review'),
      findsOneWidget,
    );
    expect(find.text('The frozen capture'), findsNothing);
  });

  testWidgets('a failed create leaves the sheet open with the failure', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(
        repoID: 'repo-1',
        expectedChecks: _checks,
      ),
      create: (draft) async =>
          throw StateError('the bridge refused the create'),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    await tester.tap(_action);
    await tester.pump();
    await tester.pump();

    // The sheet is still there, saying what failed: nothing retries by itself.
    expect(_action, findsOneWidget);
    expect(
      find.textContaining('the bridge refused the create'),
      findsOneWidget,
    );
    expect(model.created, isNull);
  });

  // The sheet grew a tall evidence block. It is not a registered screen, so
  // overflow_test.dart never pumps it: these two sizes are its only proof that
  // the capture review fits a phone and a desktop.
  testWidgets('the capture review fits a phone and a desktop', (tester) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1'),
      snapshot: _snapshot,
      agentID: 'planner-7',
      handoffSnapshot: (agentID, snapshotID, request) async =>
          _item('item-frozen', request),
    );
    addTearDown(model.dispose);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    tester.view.physicalSize = const Size(390, 780);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();
    expect(tester.takeException(), isNull, reason: 'a phone overflows');

    tester.view.physicalSize = const Size(1440, 900);
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull, reason: 'a desktop overflows');
  });

  testWidgets('a checks line the parser refuses is kept as typed', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    const typed = 'check_run:build:42\nbuild without a kind';
    final checks = _fieldOf(HandoffField.checks);
    await tester.enterText(
      find.descendant(of: checks, matching: find.byType(EditableText)),
      typed,
    );
    await tester.pump();

    // The parser's own words sit under the field, as the project editor's do.
    expect(
      find.textContaining('"build without a kind" is neither'),
      findsWidgets,
    );

    // Anything else in the sheet notifying — a rebuild — must not rewrite
    // what was typed with the checks that happened to parse.
    model.set(HandoffField.rounds, 5);
    await tester.pump();

    expect(
      tester
          .widget<EditableText>(
            find.descendant(of: checks, matching: find.byType(EditableText)),
          )
          .controller
          .text,
      typed,
    );
    expect(model.checksText, typed);
  });

  testWidgets('checks text that parses is written exactly as before', (
    tester,
  ) async {
    final model = _handoff(
      defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(_sheet(model));
    await tester.pump();

    final checks = _fieldOf(HandoffField.checks);
    await tester.enterText(
      find.descendant(of: checks, matching: find.byType(EditableText)),
      'check_run:build:42',
    );
    await tester.pump();

    expect(find.textContaining('is neither'), findsNothing);
    expect(model.draftContent.checksMode, 'custom');
    expect(model.draftContent.expectedChecksText, 'check_run:build:42');
    expect(
      model.draft.config.expectedChecks.map(
        (check) => (check.kind, check.name, check.appID),
      ),
      [('check_run', 'build', 42)],
    );
    expect(model.canApprove, isTrue);
  });

  testWidgets(
    'the acknowledgement is the sheet\u2019s, and clears stated checks',
    (tester) async {
      final model = _handoff(
        defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
      );
      addTearDown(model.dispose);
      // Tall enough that the checks row's controls are where a hand can reach
      // them, as they are in a real sheet.
      tester.view.physicalSize = const Size(1000, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // The one control that can state the acknowledgement, in plain words.
      await tester.tap(find.text('Acknowledge no check is required'));
      await tester.pump();

      expect(model.noRequiredCIAcknowledged, isTrue);
      expect(model.draftContent.checksMode, 'none');
      expect(model.draft.config.noRequiredCIAcknowledged, isTrue);
      expect(model.draft.config.expectedChecks, isEmpty);
      expect(model.draftContent.expectedChecksText, '');
      // The sheet says what the acknowledgement means, and the stated-checks
      // field is out of play while it stands: no control claims both.
      expect(
        find.text(
          'This work needs no CI check to pass; acknowledging clears the '
          'stated checks.',
        ),
        findsOneWidget,
      );
      expect(
        tester.widget<Field>(_fieldOf(HandoffField.checks)).enabled,
        isFalse,
      );

      await tester.tap(find.text('Withdraw the acknowledgement'));
      await tester.pump();

      expect(model.noRequiredCIAcknowledged, isFalse);
      expect(model.draftContent.checksMode, 'inherit');
      expect(
        tester.widget<Field>(_fieldOf(HandoffField.checks)).enabled,
        isTrue,
      );
    },
  );

  group('the review is a working draft', () {
    testWidgets('a work item is saved after the first edit', (tester) async {
      final store = _DraftStore();
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.model(autosave: const Duration(milliseconds: 10)),
      );
      addTearDown(model.dispose);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // Nothing was written while the review was only open.
      expect(store.creates, isEmpty);
      expect(find.text('Only in this editor'), findsOneWidget);

      model.set(HandoffField.rounds, 6);
      await tester.pump(const Duration(milliseconds: 40));
      await tester.pumpAndSettle();

      // The first edit is what makes a draft: the bridge holds the choice the
      // sheet shows, and the line says so.
      expect(store.creates, hasLength(1));
      expect(store.creates.single.content.maxRoundsOverride, '6');
      expect(find.text('Saved to the bridge'), findsOneWidget);
      expect(find.text('Keep as a draft'), findsOneWidget);
    });

    testWidgets('cancelling an untouched review leaves no draft', (
      tester,
    ) async {
      final store = _DraftStore();
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();

      // Opening the sheet and changing one's mind writes nothing: there is no
      // draft to leave behind.
      expect(store.creates, isEmpty);
      expect(popped, [null]);
    });

    testWidgets('a draft reopens with its fields', (tester) async {
      // What the review saved is what it shows: the branch and the round
      // allowance the person chose, and the checks they typed.
      final content = WorkingDraftContent.fromJson({
        'title': 'Work item thread',
        'plan': '## Task 1\nRead the item.\n',
        'spec': '',
        'repoId': 'repo-1',
        'targetBranchOverride': 'release',
        'workspaceOverride': '',
        'implementerOverride': 'single',
        'reviewerOverride': 'single',
        'reviewerInstructions': '',
        'maxRoundsOverride': '6',
        'ciPollOverride': '',
        'ciWaitOverride': '',
        'checksMode': 'none',
        'expectedChecksText': '',
        'native': true,
        'nativeChosen': true,
        'implementerAuto': false,
        'noRequiredCiAcknowledged': true,
      });
      final model = _handoff(
        defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
        restoring: content,
      );
      addTearDown(model.dispose);

      expect(model.valueOf(HandoffField.branch), 'release');
      expect(model.valueOf(HandoffField.rounds), 6);
      expect(model.noRequiredCIAcknowledged, isTrue);

      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // The field shows the branch the draft stored, in the row the sheet
      // draws it in.
      expect(
        find.descendant(
          of: _row(HandoffField.branch),
          matching: find.text('release'),
        ),
        findsOneWidget,
      );
      // An acknowledged draft reopens acknowledged: the checks field says the
      // work needs none, and offers to take that back.
      expect(find.text('Withdraw the acknowledgement'), findsOneWidget);
    });

    testWidgets('discarding confirms, then deletes', (tester) async {
      final store = _DraftStore(held: true);
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      final discard = find.text('Discard draft');
      await tester.ensureVisible(discard);
      await tester.pumpAndSettle();
      await tester.tap(discard);
      await tester.pumpAndSettle();

      // The confirmation names what will be lost before anything is deleted.
      expect(find.text('Discard this draft?'), findsOneWidget);
      expect(
        find.text('The plan and its settings are deleted from the bridge.'),
        findsOneWidget,
      );
      expect(store.deletes, isEmpty);

      final confirm = find.widgetWithText(Btn, 'Discard draft').last;
      await tester.ensureVisible(confirm);
      await tester.pumpAndSettle();
      await tester.tap(confirm);
      await tester.pumpAndSettle();

      expect(store.deletes, ['d-1']);
      expect(popped, [null]);
    });

    testWidgets('a refused discard keeps the sheet open and says why', (
      tester,
    ) async {
      final store = _DraftStore(held: true, deleteFails: true);
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      final discard = find.text('Discard draft');
      await tester.ensureVisible(discard);
      await tester.pumpAndSettle();
      await tester.tap(discard);
      await tester.pumpAndSettle();

      final confirm = find.widgetWithText(Btn, 'Discard draft').last;
      await tester.ensureVisible(confirm);
      await tester.pumpAndSettle();
      await tester.tap(confirm);
      await tester.pumpAndSettle();

      // The delete reached the bridge and was refused, so nothing was deleted
      // and the sheet stays open with the bridge's reason beside the control.
      // Closing here would report a destructive action as done that was not.
      expect(store.deletes, ['d-1']);
      expect(
        model.drafts!.draft,
        isNotNull,
        reason: 'the draft is still there',
      );
      expect(popped, isEmpty);
      expect(find.text('the bridge refused to delete it'), findsOneWidget);
    });

    testWidgets('approving a draft opens its item', (tester) async {
      final store = _DraftStore(held: true);
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      await tester.tap(_action);
      await tester.pumpAndSettle();

      // The draft is converted, not posted beside: the sheet closes on the
      // item the conversion named.
      expect(store.converts, hasLength(1));
      expect(store.posts, isEmpty);
      expect(popped, ['item-9']);
    });

    testWidgets('an uncertain conversion offers check again', (tester) async {
      final store = _DraftStore(held: true, outcome: DraftConversion.uncertain);
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      await tester.tap(_action);
      await tester.pumpAndSettle();

      // The outcome is unknown, so the sheet stays, says so, and offers to ask
      // again — which replays the same conversion rather than starting another.
      expect(popped, isEmpty);
      expect(find.textContaining('has not said whether'), findsOneWidget);
      expect(find.text('Check again'), findsOneWidget);
      // One enabled action replays the conversion: a second live control would
      // send the same request under a second label, and two of them invite a
      // double press of what the model treats as a deliberate retry. The
      // primary keeps its place — a sheet whose primary vanished reads as
      // "nothing left to do" — and is disabled instead.
      expect(find.text('Create the factory draft'), findsOneWidget);
      expect(tester.widget<Btn>(_action).onTap, isNull);

      await tester.tap(find.text('Check again'));
      await tester.pumpAndSettle();
      expect(store.converts, hasLength(2));
      expect(
        store.converts.last.requestID,
        store.converts.first.requestID,
        reason: 'the same draft version replays its request',
      );
    });

    testWidgets('an unknown outcome leaves the fields read only', (
      tester,
    ) async {
      final store = _DraftStore(held: true, outcome: DraftConversion.uncertain);
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      await tester.tap(_action);
      await tester.pumpAndSettle();

      // The draft is converting, so it takes no write. A field that still
      // accepted text would hold an edit nothing can store — and a conversion
      // would then freeze the version from before it — so the controls are
      // locked, and the line above them names the state that locked them.
      final branch = tester.widget<Field>(
        find
            .descendant(
              of: _row(HandoffField.branch),
              matching: find.byType(Field),
            )
            .first,
      );
      expect(branch.enabled, isFalse);
      expect(find.text('Converting, read only'), findsOneWidget);
    });

    testWidgets('taking theirs replaces the form with the bridge version', (
      tester,
    ) async {
      final store = _DraftStore(
        held: true,
        conflict: DraftConflict.changedElsewhere,
      );
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      // The person moved the branch; the bridge's version leaves it to the
      // project, and the save that carried the override was refused.
      model.set(HandoffField.branch, 'release');
      await model.flush();
      await tester.pumpAndSettle();
      expect(model.drafts!.conflict, DraftConflict.changedElsewhere);

      final theirs = find.text('Take theirs');
      await tester.ensureVisible(theirs);
      await tester.pumpAndSettle();
      await tester.tap(theirs);
      await tester.pumpAndSettle();

      // Taking theirs is the one choice that replaces the form: the override
      // the bridge's version does not carry is gone, so the review shows the
      // version that was chosen rather than the one it was saved over.
      expect(model.isOverridden(HandoffField.branch), isFalse);
      expect(model.drafts!.conflict, DraftConflict.none);
    });

    testWidgets('a draft changed elsewhere stops the primary and says why', (
      tester,
    ) async {
      final store = _DraftStore(
        held: true,
        conflict: DraftConflict.changedElsewhere,
      );
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      model.set(HandoffField.branch, 'release');
      await model.flush();
      await tester.pumpAndSettle();
      expect(model.drafts!.conflict, DraftConflict.changedElsewhere);

      // The conflict is what stops approval — the conversion would freeze the
      // version the bridge holds, not the one on screen. The sheet says so and
      // the action sends nothing, rather than looking pressable and answering
      // nothing when it is pressed.
      expect(model.canApprove, isFalse);
      expect(find.textContaining('changed elsewhere'), findsWidgets);
      await tester.tap(
        find.text('Create the factory draft'),
        warnIfMissed: false,
      );
      await tester.pumpAndSettle();
      expect(store.converts, isEmpty, reason: 'nothing was converted');
      expect(popped, isEmpty, reason: 'the review stays open on the conflict');
    });

    testWidgets('discarding the local work closes the review', (tester) async {
      final store = _DraftStore(
        held: true,
        conflict: DraftConflict.deletedElsewhere,
      );
      final popped = <String?>[];
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          expectedChecks: _checks,
        ),
        drafts: store.adopted(),
      );
      addTearDown(model.dispose);
      await _pumpWithRoute(tester, model, popped);

      model.set(HandoffField.branch, 'release');
      await model.flush();
      await tester.pumpAndSettle();
      expect(model.drafts!.conflict, DraftConflict.deletedElsewhere);

      final discard = find.text('Discard this work');
      await tester.ensureVisible(discard);
      await tester.pumpAndSettle();
      await tester.tap(discard);
      await tester.pumpAndSettle();

      // The work is dropped and the draft behind it was deleted elsewhere, so
      // there is nothing left to review: the sheet closes rather than leaving
      // a form that looks editable while every write to it is refused.
      expect(popped, [null]);
      expect(find.text('Discard this work'), findsNothing);
    });
  });

  group('Open Code Review', () {
    // The one offered profile: the destination a shadow run would send the
    // change to, as the host describes it on a settings read.
    const offered = OcrProfile(
      alias: 'local',
      digest: 'a1',
      origin: 'http://127.0.0.1:11434',
      model: 'qwen3-coder',
      version: '0.1.0',
      available: true,
    );

    testWidgets('off is drawn and sends nothing', (tester) async {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          maxRounds: 3,
          expectedChecks: _checks,
        ),
      );
      addTearDown(model.dispose);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      expect(find.text(HandoffField.ocr), findsOneWidget);
      expect(model.words(HandoffField.ocr), 'Off');
      expect(model.ocrDisclosure, isEmpty);
      expect(model.ocrBlocker, isNull);
      // A project that keeps OCR off is not blocked by it.
      expect(model.canApprove, isTrue);
      expect(model.draft.config.ocr, isNull);
    });

    testWidgets('shadow shows the destination and what leaves the machine', (
      tester,
    ) async {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          maxRounds: 3,
          expectedChecks: _checks,
          ocrMode: 'shadow',
          ocrProfile: 'local',
          ocrProfiles: [offered],
        ),
      );
      addTearDown(model.dispose);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // The destination is shown before the person approves: the origin, the
      // model, and what leaves the machine.
      expect(model.words(HandoffField.ocr), 'Shadow \u00b7 local');
      expect(find.textContaining('http://127.0.0.1:11434'), findsWidgets);
      expect(find.textContaining('qwen3-coder'), findsWidgets);
      expect(find.textContaining('nothing leaves this machine'), findsNothing);
      expect(model.ocrDisclosure, contains('http://127.0.0.1:11434'));
      expect(model.ocrBlocker, isNull);
      expect(model.canApprove, isTrue);
      // The draft carries the alias alone: the host resolves the descriptor.
      expect(model.draft.config.ocr?.toJson(), {
        'mode': 'shadow',
        'profile': 'local',
      });
    });

    testWidgets('a profile the host no longer offers stops approval', (
      tester,
    ) async {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          maxRounds: 3,
          expectedChecks: _checks,
          ocrMode: 'shadow',
          ocrProfile: 'gone',
          ocrProfiles: [offered],
        ),
      );
      addTearDown(model.dispose);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // The saved name stays shown and is never silently switched to the
      // profile the host still offers (factory OCR D2).
      expect(model.words(HandoffField.ocr), 'Shadow \u00b7 gone');
      expect(model.ocrProfile, isNull);
      expect(model.ocrBlocker, contains('gon'));
      expect(model.blockers.join(' '), contains('gone'));
      expect(tester.widget<Btn>(_action).onTap, isNull);
    });

    testWidgets('a host offering no profile keeps the handoff approvable', (
      tester,
    ) async {
      final model = _handoff(
        defaults: const ProjectDefaults(
          repoID: 'repo-1',
          maxRounds: 3,
          expectedChecks: _checks,
        ),
      );
      addTearDown(model.dispose);
      await tester.pumpWidget(_sheet(model));
      await tester.pump();

      // An older host offers no profile at all: OCR stays off and nothing is
      // blocked by it.
      expect(model.ocrBlocker, isNull);
      expect(model.canApprove, isTrue);
      expect(find.text(HandoffField.ocr), findsOneWidget);
    });
  });
}

/// A drafts store that records every write and holds one editing draft, so the
/// sheet can be driven without a bridge.
class _DraftStore {
  _DraftStore({
    bool held = false,
    this.outcome = DraftConversion.converted,
    this.deleteFails = false,
    this.conflict = DraftConflict.none,
  }) : _held = held
           ? WorkingDraft(
               id: 'd-1',
               projectRoot: '/home/u/marshal',
               version: 2,
               state: 'editing',
               content: WorkingDraftContent.fromJson(const {
                 'title': 'Work item thread',
                 'plan': '## Task 1\nRead the item.\n',
                 'spec': '',
                 'repoId': 'repo-1',
                 'targetBranchOverride': '',
                 'workspaceOverride': '',
                 'implementerOverride': '',
                 'reviewerOverride': '',
                 'reviewerInstructions': '',
                 'maxRoundsOverride': '',
                 'ciPollOverride': '',
                 'ciWaitOverride': '',
                 'checksMode': 'inherit',
                 'expectedChecksText': '',
                 'native': true,
                 'nativeChosen': true,
                 'implementerAuto': true,
                 'noRequiredCiAcknowledged': false,
               }),
               updatedAt: '2026-11-17T04:00:00Z',
             )
           : null;

  final DraftConversion outcome;

  /// Whether the bridge refuses a delete, which leaves the draft where it was.
  final bool deleteFails;

  /// The conflict a save runs into: none writes, a draft changed elsewhere
  /// answers 409 and a deleted one answers 404, exactly as the bridge does.
  final DraftConflict conflict;
  final creates = <WorkingDraftCreateRequest>[];
  final deletes = <String>[];
  final converts = <WorkingDraftConvertRequest>[];
  final posts = <FactoryCreate>[];
  WorkingDraft? _held;

  DraftsModel model({Duration autosave = const Duration(seconds: 30)}) =>
      DraftsModel(
        projectRoot: '/home/u/marshal',
        autosave: autosave,
        create: (request) async {
          creates.add(request);
          _held = WorkingDraft(
            id: 'd-1',
            projectRoot: request.projectRoot,
            version: 1,
            state: 'editing',
            content: request.content,
            updatedAt: '2026-11-17T04:00:00Z',
          );
          return _held!;
        },
        save: (id, request) async {
          if (conflict == DraftConflict.changedElsewhere) {
            throw BridgeFailure(409, 'conflict');
          }
          if (conflict == DraftConflict.deletedElsewhere) {
            throw BridgeFailure(404, 'not found');
          }
          _held = WorkingDraft(
            id: id,
            projectRoot: _held?.projectRoot ?? '/home/u/marshal',
            version: (_held?.version ?? 1) + 1,
            state: 'editing',
            content: request.content,
            updatedAt: '2026-11-17T04:00:00Z',
          );
          return _held!;
        },
        read: (id) async => _held!,
        list: (root) async => [?_held],
        remove: (id, request) async {
          deletes.add(id);
          if (deleteFails) {
            throw BridgeFailure(409, 'the bridge refused to delete it');
          }
        },
        convert: (id, request) async {
          converts.add(request);
          final held = _held!;
          if (outcome == DraftConversion.uncertain) {
            _held = WorkingDraft(
              id: id,
              projectRoot: held.projectRoot,
              version: held.version + 1,
              state: 'converting',
              content: held.content,
              updatedAt: held.updatedAt,
            );
            throw BridgeFailure(409, 'conflict');
          }
          _held = WorkingDraft(
            id: id,
            projectRoot: held.projectRoot,
            version: held.version + 2,
            state: 'converted',
            content: held.content,
            updatedAt: held.updatedAt,
            factoryItemID: 'item-9',
          );
          return WorkingDraftConversion(draft: _held!, item: null);
        },
      );

  /// The review's drafts model with its draft already adopted, which is what
  /// reopening one from the composer's menu does.
  DraftsModel adopted({Duration autosave = const Duration(seconds: 30)}) {
    final model = this.model(autosave: autosave);
    final held = _held;
    if (held != null) model.adopt(held);
    return model;
  }
}

/// Pumps the sheet on a route of its own, so a test can read what the sheet
/// answered as it closed.
Future<void> _pumpWithRoute(
  WidgetTester tester,
  HandoffModel model,
  List<String?> popped,
) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Builder(
        builder: (context) => Btn(
          'Open the review',
          onTap: () async {
            final answer = await showHandoffSheet(context, model);
            popped.add(answer);
          },
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.text('Open the review'));
  await tester.pumpAndSettle();
}
