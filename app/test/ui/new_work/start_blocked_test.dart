import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/setup_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';

/// The composer's Start when the host cannot run an agent yet (first run,
/// decision 3): it is refused with the missing step's words, and a link opens
/// the place that fixes it.

const _project = ProjectStatus(
  root: '/home/u/marshal',
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
);

NewWorkModel _model({HostSetup? setup}) => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(_project),
  recentPrompts: () async => const RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const SpawnResult(agentID: 'a-9'),
  setup: setup,
);

Future<void> _pump(
  WidgetTester tester,
  NewWorkModel model, {
  VoidCallback? onSetUpModel,
}) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ProjectComposer(
        model: model,
        project: _project.root,
        host: 'local',
        onSetUpModel: onSetUpModel,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('Start is refused, and says what is missing', (tester) async {
    final model = _model(
      setup: const HostSetup(host: 'local', reachable: true, hasProject: true),
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    expect(find.text('Connect a model provider.'), findsOneWidget);

    // The press does nothing: the model refuses it before any request.
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(model.started, isNull);
  });

  testWidgets('Set up a model opens the fix', (tester) async {
    var opened = 0;
    final model = _model(
      setup: const HostSetup(host: 'local', reachable: true, hasProject: true),
    );
    addTearDown(model.dispose);
    await _pump(tester, model, onSetUpModel: () => opened++);

    await tester.tap(find.text('Set up a model'));
    await tester.pumpAndSettle();

    expect(opened, 1);
  });

  testWidgets('a set-up host sends as before', (tester) async {
    final model = _model(
      setup: const HostSetup(
        host: 'local',
        reachable: true,
        providers: {'local'},
        defaultModel: 'local/qwen3-8b',
        hasProject: true,
      ),
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    expect(find.text('Connect a model provider.'), findsNothing);
    expect(find.text('Set up a model'), findsNothing);

    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(model.started, isNotNull);
  });
}
