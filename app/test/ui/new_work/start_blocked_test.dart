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

NewWorkModel _model({
  HostSetup? setup,
  Map<String, HostSetup> setups = const {},
  Map<String, List<String>> options = const {},
  Future<ExternalAgents> Function(String project)? agents,
  Future<String?> Function(String project)? projectAgent,
}) => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(_project),
  recentPrompts: () async => const RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const SpawnResult(agentID: 'a-9'),
  options: options,
  agents: agents,
  projectAgent: projectAgent,
  setup: setup,
  setups: setups,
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
    expect(model.promptError, isNull);
  });

  testWidgets('the tooltip names the step', (tester) async {
    final model = _model(
      setup: const HostSetup(host: 'local', reachable: true, hasProject: true),
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    // The disabled Start says the same thing its tooltip does, so a person who
    // hovers it learns what pressing it would have needed.
    expect(find.byTooltip('Connect a model provider.'), findsOneWidget);
  });

  testWidgets('a blocked start does not claim the prompt is missing', (
    tester,
  ) async {
    final model = _model(
      setup: const HostSetup(host: 'local', reachable: true, hasProject: true),
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    model.prefill('Fix the failing test');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    expect(model.started, isNull);
    // The prompt is there; the host is what is missing, and the words beside
    // Start are the ones that say so.
    expect(model.promptError, isNull);
    expect(find.text('Write what it should do first'), findsNothing);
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

  testWidgets('a start that runs on an external agent is not blocked', (
    tester,
  ) async {
    final model = _model(
      setup: const HostSetup(host: 'local', reachable: true, hasProject: true),
      agents: (project) async => const ExternalAgents(
        agents: {'goose': ExternalAgent(command: 'goose', title: 'Goose')},
        detected: [],
        projects: [],
        keyStore: '',
      ),
      projectAgent: (project) async => 'goose',
      // The project can isolate its work, so the dialog opens on an isolated
      // worktree and offers the project's own workspace too.
      options: {
        'Workspace': const [NewWorkDefaults.projectWorkspace],
      },
    );
    addTearDown(model.dispose);
    await _pump(tester, model);
    await model.load();
    await tester.pumpAndSettle();

    // The project can isolate its work, and the dialog opens on an isolated
    // worktree — which an external agent may not join (it runs on this
    // machine). On the project's own workspace it can, and then nothing about
    // the host blocks it: Goose brings its own model.
    expect(model.startBlocked, isTrue);
    model.setChoice('Workspace', NewWorkDefaults.projectWorkspace);
    await tester.pumpAndSettle();

    expect(model.startBlocked, isFalse);
    expect(find.text('Connect a model provider.'), findsNothing);

    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(model.started, isNotNull);
  });

  testWidgets('the blocked words follow the host that is named', (
    tester,
  ) async {
    NewWorkRoutes routes() => NewWorkRoutes(
      project: _project.root,
      recentPrompts: () async => const RecentPrompts(prompts: []),
      issues: (project) async => const [],
      recipes: () async => const [],
      spawn: (request) async => const SpawnResult(agentID: 'a-9'),
    );
    final model = NewWorkModel.forHosts(
      host: 'local',
      routes: {'local': routes(), 'studio': routes()},
      project: _project,
      setups: const {
        'local': HostSetup(
          host: 'local',
          reachable: true,
          providers: {'local'},
          defaultModel: 'local/qwen3-8b',
          hasProject: true,
        ),
        'studio': HostSetup(host: 'studio', reachable: true, hasProject: true),
      },
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    // The dialog opens on the host that can start, so Start is live.
    expect(model.startBlocked, isFalse);

    // The other host's setup is the one its chip reads: a single setup read
    // at construction would keep naming the first host.
    model.setChoice('Host', 'studio');
    await tester.pumpAndSettle();
    expect(model.startBlocked, isTrue);
    expect(model.startBlocker, 'Connect a model provider.');
  });

  testWidgets("a host's agent does not unblock a start on Marshal's own", (
    tester,
  ) async {
    // The store answers the host's rule for the start it would default to —
    // the project's own agent. A person who pointed the chip at Marshal needs
    // a provider and a slot whatever that default is, so the answer is not
    // credited to this start: it is how the composer stays exact while the
    // Overview's card reads the same setup.
    final model = _model(
      setup: const HostSetup(
        host: 'local',
        reachable: true,
        hasProject: true,
        externalAgent: true,
      ),
      // The chip's default is Marshal's own: no agent route names one.
      options: {
        'Workspace': const [NewWorkDefaults.projectWorkspace],
      },
    );
    addTearDown(model.dispose);
    await _pump(tester, model);

    expect(model.startBlocked, isTrue);
    expect(model.startBlocker, 'Connect a model provider.');
  });
}
