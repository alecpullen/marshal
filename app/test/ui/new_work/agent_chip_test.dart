import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';

/// The composer's Agent chip, and the permission question a start on an
/// external agent asks the first time (external agents, EA-2 task 11).

const _project = ProjectStatus(
  root: '/home/u/marshal',
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
);

/// The bridge's refusal for D5's permission, as it writes one: the words, and
/// the code a client reads instead of the prose. It goes through
/// `bridgeFailure`, the one lane that reads a body, so the typed `code` is what
/// the model matches on (factory-authoring 2 D2).
final _notAllowed = bridgeFailure(
  409,
  '{"error":"Claude Agent may not run in /home/u/marshal yet.",'
  '"code":"agent_not_allowed"}',
);

ExternalAgent _claude() => ExternalAgent(
  command: 'claude-agent-acp',
  title: 'Claude Agent',
  plans: true,
);

/// A composer on one configured agent — the project's default — whose first
/// start the bridge refuses for D5's permission.
///
/// [withAgents] false is a bridge too old to answer for agents at all: no
/// route, so no Agent chip.
({NewWorkModel model, List<SpawnRequest> attempts}) _composer({
  bool withAgents = true,
}) {
  final attempts = <SpawnRequest>[];
  var permitted = false;
  final model = NewWorkModel(
    defaults: NewWorkDefaults.fromProject(_project),
    recentPrompts: () async => const RecentPrompts(prompts: []),
    issues: (project) async => const [],
    recipes: () async => const [],
    spawn: (request) async {
      attempts.add(request);
      if (!permitted) throw _notAllowed;
      return const SpawnResult(agentID: 'a-9');
    },
    options: const {
      'Workspace': ['Project'],
    },
    agents: withAgents
        ? (project) async => ExternalAgents(
            agents: {'claude': _claude()},
            detected: const [],
            projects: const [],
            keyStore: 'keychain',
          )
        : null,
    allowAgents: (project) async => permitted = true,
    projectAgent: (project) async => withAgents ? 'claude' : null,
  );
  // The project itself, not an isolated worktree: an external agent runs on
  // this machine only.
  model.setChoice('Workspace', 'Project');
  return (model: model, attempts: attempts);
}

/// Pumps the composer for [_project] on `local`.
Future<void> _pump(WidgetTester tester, NewWorkModel model) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ProjectComposer(
        model: model,
        project: _project.root,
        host: 'local',
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('the question names the project and the agent', (tester) async {
    final (:model, attempts: _) = _composer();
    addTearDown(model.dispose);
    await _pump(tester, model);

    await tester.tap(find.byTooltip('Send'));
    await tester.pumpAndSettle();

    expect(find.text('Allow external agents in marshal?'), findsOneWidget);
    expect(
      find.textContaining(
        'Claude Agent reads this project\'s own agent settings and hooks',
      ),
      findsOneWidget,
    );
    expect(
      find.textContaining('Allow it only in a project you trust.'),
      findsOneWidget,
    );
    expect(find.text('Allow and start'), findsOneWidget);
    expect(find.text('Not now'), findsOneWidget);
    // D5's permission is a question, not a failure: nothing is drawn in red.
    expect(model.failure, isNull);
  });

  testWidgets('allowing starts the refused request', (tester) async {
    final (:model, :attempts) = _composer();
    addTearDown(model.dispose);
    await _pump(tester, model);

    await tester.tap(find.byTooltip('Send'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Allow and start'));
    await tester.pumpAndSettle();

    expect(find.text('Allow external agents in marshal?'), findsNothing);
    expect(attempts, hasLength(2));
    expect(attempts[1].requestID, attempts[0].requestID);
    expect(model.started, isNotNull);
  });

  testWidgets('Not now keeps the draft', (tester) async {
    final (:model, :attempts) = _composer();
    addTearDown(model.dispose);
    await _pump(tester, model);
    await tester.enterText(find.byType(EditableText), 'Fix the login redirect');
    await tester.pump();

    await tester.tap(find.byTooltip('Send'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Not now'));
    await tester.pumpAndSettle();

    expect(find.text('Allow external agents in marshal?'), findsNothing);
    expect(model.prompt, 'Fix the login redirect');
    expect(attempts, hasLength(1), reason: 'nothing started');
    expect(model.started, isNull);
  });

  testWidgets('the Agent chip names the agent a start would use', (
    tester,
  ) async {
    final (:model, attempts: _) = _composer();
    addTearDown(model.dispose);
    await _pump(tester, model);

    await tester.tap(find.text(ProjectComposer.optionsLabel));
    await tester.pumpAndSettle();

    expect(find.text('Claude Agent'), findsOneWidget);
  });

  testWidgets('the chip is absent on a host with no route', (tester) async {
    final (:model, attempts: _) = _composer(withAgents: false);
    addTearDown(model.dispose);
    await _pump(tester, model);

    await tester.tap(find.text(ProjectComposer.optionsLabel));
    await tester.pumpAndSettle();

    expect(find.textContaining('Agent:'), findsNothing);
  });
}
