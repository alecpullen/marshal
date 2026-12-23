import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';

import '../../support/kit.dart';

/// The start composer's Model and Effort chips once an external agent is
/// chosen (external-agent options, O9).

const _project = ProjectStatus(
  root: '/home/u/marshal',
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
);

ExternalAgent _claude({bool withOptions = true}) => ExternalAgent(
  command: 'claude-agent-acp',
  title: 'Claude Agent',
  plans: true,
  options: withOptions
      ? const [
          AgentOption(
            id: 'model',
            category: 'model',
            name: 'Model',
            values: [
              AgentOptionValue(
                value: 'sonnet',
                name: 'Sonnet 5',
                description: 'Balanced',
              ),
              AgentOptionValue(
                value: 'opus',
                name: 'Opus 5.6',
                description: 'Most capable',
              ),
            ],
          ),
          AgentOption(
            id: 'effort',
            category: 'thought_level',
            name: 'Effort',
            values: [
              AgentOptionValue(
                value: 'low',
                name: 'Low',
                description: 'Answers quickly',
              ),
              AgentOptionValue(
                value: 'high',
                name: 'High',
                description: 'Thinks more',
              ),
            ],
          ),
        ]
      : null,
);

NewWorkModel _model({bool withOptions = true}) => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(_project),
  recentPrompts: () async => const RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const SpawnResult(agentID: 'a-9'),
  agents: (project) async => ExternalAgents(
    agents: {'claude': _claude(withOptions: withOptions)},
    detected: const [],
    projects: const [],
    keyStore: 'keychain',
  ),
  projectAgent: (project) async => 'claude',
);

Future<void> _pump(WidgetTester tester, NewWorkModel model) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ProjectComposer(
        model: model,
        project: _project.root,
        host: 'local',
        initialOptionsOpen: true,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('an agent with options opens Model and Effort menus', (
    tester,
  ) async {
    final model = _model();
    addTearDown(model.dispose);
    await _pump(tester, model);

    expect(find.text("Model: The agent's own"), findsOneWidget);
    expect(find.text("Effort: The agent's own"), findsOneWidget);

    await tester.tap(find.text("Model: The agent's own"));
    await tester.pumpAndSettle();

    expect(find.text('Sonnet 5'), findsOneWidget);
    expect(find.text('Balanced'), findsOneWidget);
    expect(find.text('Opus 5.6'), findsOneWidget);
    expect(find.text('Most capable'), findsOneWidget);
    // The value in use is marked: the agent's own, until the person chooses.
    expect(find.byIcon(Glyphs.checkmark), findsOneWidget);

    await tester.tap(find.text('Opus 5.6'));
    await tester.pumpAndSettle();
    expect(find.text('Model: Opus 5.6'), findsOneWidget);
    expect(model.agentOptions.first.currentName, 'Opus 5.6');
  });

  testWidgets('an agent with no options yet names where models appear', (
    tester,
  ) async {
    final model = _model(withOptions: false);
    addTearDown(model.dispose);
    await _pump(tester, model);

    expect(find.text("Model: The agent's own"), findsOneWidget);
    expect(
      hasTip(
        tester,
        find.text("Model: The agent's own"),
        'Its models appear here after it has run an agent once, or after a '
        'test in Settings › External agents',
      ),
      isTrue,
    );
    expect(find.textContaining('Effort:'), findsNothing);
  });
}
