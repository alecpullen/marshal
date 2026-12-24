import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/setup_model.dart';

/// A transport that answers scripted routes and records what was asked, so a
/// test pins the routes the model calls without a socket.
class _RecordingTransport implements Transport {
  _RecordingTransport(this.answers);

  /// One scripted answer per path; an unscripted path is a 404.
  final Map<String, Response> answers;
  final paths = <String>[];

  @override
  Future<Response> send(Request request) async {
    paths.add(request.path);
    return answers[request.path] ??
        const Response(status: 404, body: '{"error":"no such route"}');
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the new-work model opens no stream');
}

const _project = ProjectStatus(
  root: '/home/u/marshal',
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
);

const _recent = '/api/prompts/recent';
const _recipes = '/api/recipes';
const _issues = '/api/repos/owner%2Fname/issues';
const _projects = '/api/projects';

/// The host's models for a start on Marshal's own agent: two chat models,
/// one with two effort levels and one with a single level.
const _defaultModels = ModelsConfig(
  providers: {},
  models: ModelSlots(default_: 'local/qwen3'),
  overrides: {},
  discovered: {
    'local': [
      DiscoveredModel(id: 'qwen3', thinkingLevels: ['low', 'high']),
      DiscoveredModel(id: 'other', thinkingLevels: ['low']),
    ],
  },
  customAgents: [],
  budgets: Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'warn',
    onAgentCap: 'warn',
  ),
);

/// One configured agent, titled as the host names it.
ExternalAgent _agent(String title, {String? problem, String? label}) =>
    ExternalAgent(
      command: title.toLowerCase().replaceAll(' ', '-'),
      title: title,
      label: label,
      problem: problem,
      plans: false,
    );

/// One account of an agent, as the host lists it.
ExternalAgent _account(String title, String agent, String person) =>
    ExternalAgent(
      command: 'claude',
      title: title,
      plans: false,
      accountOf: agent,
      person: person,
    );

/// One configured agent that last offered a model and an effort.
ExternalAgent _agentWithOptions(String title) => ExternalAgent(
  command: title.toLowerCase().replaceAll(' ', '-'),
  title: title,
  plans: false,
  options: const [
    AgentOption(
      id: 'model',
      category: 'model',
      name: 'Model',
      values: [
        AgentOptionValue(value: 'sonnet', name: 'Sonnet 5'),
        AgentOptionValue(value: 'opus', name: 'Opus 5.6'),
      ],
    ),
    AgentOption(
      id: 'effort',
      category: 'thought_level',
      name: 'Effort',
      values: [
        AgentOptionValue(value: 'low', name: 'Low'),
        AgentOptionValue(value: 'high', name: 'High'),
      ],
    ),
  ],
);

/// An answer from `GET /api/external-agents`, with the entries a test declared.
ExternalAgents _answer(Map<String, ExternalAgent> agents, {bool? allowed}) =>
    ExternalAgents(
      agents: agents,
      detected: const [],
      projects: const [],
      keyStore: 'keychain',
      allowed: allowed,
    );

/// A refusal for D5's permission, as the bridge writes one.
final _notAllowed = bridgeFailure(
  409,
  '{"error":"Claude Agent may not run in /home/u/marshal yet.",'
  '"code":"agent_not_allowed"}',
);

/// A refusal of a container workspace, as the bridge writes one (D2).
final _agentWorkspace = bridgeFailure(
  409,
  '{"error":"Claude Agent runs on this machine only. This project\'s agents '
  'run in a workspace.","code":"agent_workspace"}',
);

/// What that refusal says, as the composer shows it.
const _agentWorkspaceWords =
    "Claude Agent runs on this machine only. This project's agents run in a "
    'workspace.';

/// A model whose four routes are recorded, so a test sees what was asked.
class _Routes {
  final spawns = <SpawnRequest>[];
  List<RepoIssue> issues = const [
    RepoIssue(
      number: 42,
      title: 'Fix the login redirect',
      body: 'The return path is lost.',
      url: 'https://github.com/owner/name/issues/42',
    ),
  ];
  List<String> recent = const ['Clean up the fixtures'];
  List<Recipe> recipes = const [
    Recipe(
      name: 'fix-a-bug',
      title: 'Fix a bug',
      kind: 'prompt',
      prompt: 'Find the bug, fix it, and add a test.',
    ),
  ];
  bool fail = false;

  /// A refusal the bridge answers a spawn with, when the test wants its own
  /// code and words rather than a generic failure.
  BridgeFailure? refusal;

  /// This host's configured agents, by the name an entry is stored under.
  Map<String, ExternalAgent> agents = const {};

  /// The agent the project's settings name as its default.
  String? defaultAgent;

  /// Who is asking on this host, for the preferred account.
  String? person;

  /// Whether reading the agents fails, which leaves the chip on Marshal.
  bool agentsFail = false;

  /// The projects whose permission was granted, and whether granting fails.
  final allowances = <String>[];
  bool allowFails = false;

  /// How many times the agents were asked for, and for which projects.
  var agentReads = 0;
  final agentReadFor = <String>[];

  /// What a caller says each chip may be set to.
  Map<String, List<String>> options = const {};

  /// The host's models for a start on Marshal's own agent, whether reading
  /// them fails, and how many times they were read.
  ModelsConfig models = _defaultModels;
  bool modelsFail = false;
  var modelReads = 0;

  Future<ModelsConfig> modelsList() async {
    modelReads++;
    if (modelsFail) throw BridgeFailure(500, 'no models');
    return models;
  }

  Future<RecentPrompts> recentPrompts() async => RecentPrompts(prompts: recent);

  Future<List<RepoIssue>> issueList(String project) async => issues;

  Future<List<Recipe>> recipeList() async => recipes;

  Future<SpawnResult> spawn(SpawnRequest request) async {
    if (fail) throw Exception('refused');
    if (refusal != null) throw refusal!;
    spawns.add(request);
    return const SpawnResult(agentID: 'a-9');
  }

  Future<ExternalAgents> agentList(String project) async {
    agentReads++;
    agentReadFor.add(project);
    if (agentsFail) throw BridgeFailure(500, 'no agents');
    return _answer(agents);
  }

  Future<void> allowAgents(String project) async {
    allowances.add(project);
    if (allowFails) throw bridgeFailure(500, '{"error":"not granted"}');
  }

  Future<String?> projectAgent(String project) async => defaultAgent;

  /// Whether the project isolates its work in a workspace, which an external
  /// agent may not join (D4).
  bool isolated = true;

  NewWorkModel model({HostSetup? setup}) {
    final model = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(
        const ProjectStatus(
          root: '/home/u/marshal',
          available: true,
          trust: TrustState.trustTrusted,
          isolation: 'available',
        ),
      ),
      recentPrompts: recentPrompts,
      issues: issueList,
      recipes: recipeList,
      spawn: spawn,
      setup: setup,
      // The other workspace a project offers, so a test can move the dialog
      // out of a workspace and start on an external agent.
      options: {
        ...options,
        'Workspace': const ['Project'],
      },
      agents: agentList,
      allowAgents: allowAgents,
      projectAgent: projectAgent,
      models: modelsList,
      person: () async => person,
    );
    if (!isolated) model.setChoice('Workspace', 'Project');
    return model;
  }
}

/// One host's routes, recording what they were asked, so a test can say which
/// host the dialog read and posted through (P8 plan 2, decision 6).
class _Host {
  _Host({required this.label, required this.project, required this.roots});

  /// What this host's lists say, so a test can tell whose list it reads.
  final String label;

  /// The root its routes open with: its first project.
  final String project;

  /// The roots its project menu lists.
  final List<String> roots;

  /// How many times its lists were read, and the projects its issues route was
  /// asked about.
  var reads = 0;
  final issuesFor = <String>[];

  /// This host's configured agents, the default its project names, and how
  /// many times the agents were asked for — so a test can say which host the
  /// chip's list came from.
  Map<String, ExternalAgent> agents = const {};
  String? defaultAgent;
  var agentReads = 0;

  /// The host's models for a start on Marshal's own agent.
  ModelsConfig models = _defaultModels;

  /// Holds this host's models answer open until a test lets it through, so a
  /// slower earlier read can be shown to lose to a faster later one.
  Completer<void>? modelsGate;

  /// Holds this host's agents answer open until a test lets it through, so a
  /// slower earlier read can be shown to lose to a faster later one.
  Completer<void>? agentGate;

  /// The spawns it was asked to make.
  final spawns = <SpawnRequest>[];

  NewWorkRoutes routes() => NewWorkRoutes(
    project: project,
    recentPrompts: () async {
      reads++;
      return RecentPrompts(prompts: ['Recent on $label']);
    },
    issues: (root) async {
      issuesFor.add(root);
      return [
        RepoIssue(
          number: 42,
          title: 'Issue on $label',
          body: 'The return path is lost.',
          url: 'https://github.com/owner/name/issues/42',
        ),
      ];
    },
    recipes: () async => [
      Recipe(
        name: 'recipe-on-$label',
        title: 'Recipe on $label',
        kind: 'prompt',
        prompt: 'Find the bug, fix it, and add a test.',
      ),
    ],
    spawn: (request) async {
      spawns.add(request);
      return SpawnResult(agentID: 'a-$label');
    },
    projects: () async => roots,
    agents: (root) async {
      agentReads++;
      final gate = agentGate;
      if (gate != null) await gate.future;
      return _answer(agents);
    },
    allowAgents: (root) async {},
    projectAgent: (root) async => defaultAgent,
    models: () async {
      final gate = modelsGate;
      if (gate != null) await gate.future;
      return models;
    },
  );
}

/// The dialog over two hosts: `local`, which the thread starts on, and
/// `studio`, whose project menu is [studioRoots].
({NewWorkModel model, _Host local, _Host studio}) _twoHosts({
  List<String> studioRoots = const ['/home/u/studio'],
}) {
  final local = _Host(
    label: 'local',
    project: '/home/u/marshal',
    roots: const ['/home/u/marshal'],
  );
  final studio = _Host(
    label: 'studio',
    project: '/home/u/studio',
    roots: studioRoots,
  );
  final model = NewWorkModel.forHosts(
    host: 'local',
    routes: {'local': local.routes(), 'studio': studio.routes()},
    project: _project,
  );
  return (model: model, local: local, studio: studio);
}

/// A dialog on one configured agent — the project's default — whose start the
/// bridge refuses for D5's permission until it is given, as it does before it
/// claims anything (external agents, EA-2 tasks 7 and 11).
///
/// Every attempt is recorded, refused ones included, so a test can say that
/// allowing started the same request rather than a second one.
({
  NewWorkModel model,
  List<SpawnRequest> attempts,
  List<SpawnRequest> spawns,
  List<String> allowed,
})
_asking({bool allowFails = false, bool isolated = false}) {
  final attempts = <SpawnRequest>[];
  final spawns = <SpawnRequest>[];
  final allowed = <String>[];
  var permitted = false;
  final model = NewWorkModel(
    defaults: NewWorkDefaults.fromProject(_project),
    recentPrompts: () async => const RecentPrompts(prompts: []),
    issues: (project) async => const [],
    recipes: () async => const [],
    spawn: (request) async {
      attempts.add(request);
      if (!permitted) throw _notAllowed;
      spawns.add(request);
      return const SpawnResult(agentID: 'a-9');
    },
    options: const {
      'Workspace': ['Project'],
    },
    agents: (project) async => _answer({'claude': _agent('Claude Agent')}),
    allowAgents: (project) async {
      if (allowFails) {
        throw bridgeFailure(403, '{"error":"the permission was not granted"}');
      }
      permitted = true;
      allowed.add(project);
    },
    projectAgent: (project) async => 'claude',
  );
  if (!isolated) model.setChoice('Workspace', 'Project');
  return (model: model, attempts: attempts, spawns: spawns, allowed: allowed);
}

void main() {
  test('the defaults come from the project', () {
    final model = _Routes().model();

    // The two that come from the project: its root, and the workspace its
    // isolation answer allows.
    expect(model.choices['Project'], '/home/u/marshal');
    expect(model.choices['Workspace'], 'Isolated worktree');
    // Nothing lists a project's branches, so the dialog names the project's
    // own default rather than a branch it made up.
    expect(model.choices['Base branch'], 'The project default');
    // These two are what this phase does — a host process, mode act — not
    // fields the project reports (see the F3 record).
    expect(model.choices['Permission mode'], 'Act');
    expect(model.choices['Environment'], 'Local');
    expect(model.kind, NewWorkKind.agent);
    expect(
      model.canStart,
      isTrue,
      reason: 'an agent starts with nothing to do and is told in its thread',
    );
    expect(model.promptOptional, isTrue);
    model.dispose();
  });

  test('an agent starts with no prompt at all', () async {
    final routes = _Routes();
    final model = routes.model();

    await model.start();

    final request = routes.spawns.single;
    expect(request.project, '/home/u/marshal');
    expect(
      request.prompt,
      isNull,
      reason: 'no first turn is sent for an agent that has nothing to do yet',
    );
    expect(
      jsonEncode(request),
      isNot(contains('"prompt"')),
      reason: 'the wire request carries no prompt key at all',
    );
    expect(model.started?.agentID, 'a-9');
    expect(model.failure, isNull);
    expect(model.promptError, isNull);
    model.dispose();
  });

  test('a planning thread and a work item still need the prompt', () async {
    final routes = _Routes();
    final model = routes.model();

    for (final kind in [NewWorkKind.planFirst, NewWorkKind.workItem]) {
      model.selectKind(kind);
      expect(model.promptOptional, isFalse, reason: '${kind.word} needs text');
      expect(model.canStart, isFalse, reason: '${kind.word} has none yet');

      await model.start();

      expect(routes.spawns, isEmpty, reason: '${kind.word} started nothing');
      expect(
        model.promptError,
        contains('Write what it should do'),
        reason: '${kind.word} says why',
      );
      expect(
        model.failure,
        isNull,
        reason: '${kind.word} did not fail at the bridge',
      );
    }
    model.dispose();
  });

  test(
    'a missing-prompt message goes when the prompt or kind changes',
    () async {
      final model = _Routes().model();

      model.selectKind(NewWorkKind.workItem);
      await model.start();
      expect(model.promptError, contains('Write what it should do'));

      model.prefill('Review the handoff');
      expect(
        model.promptError,
        isNull,
        reason: 'the prompt now has what Start needs',
      );

      model.prefill('');
      await model.start();
      expect(model.promptError, contains('Write what it should do'));

      model.selectKind(NewWorkKind.agent);
      expect(
        model.promptError,
        isNull,
        reason: 'an agent needs no prompt at all',
      );
      model.dispose();
    },
  );

  test('the three lists load', () async {
    final model = _Routes().model();
    await model.load();

    expect(model.issues.single.title, 'Fix the login redirect');
    expect(model.recentPrompts.single, 'Clean up the fixtures');
    expect(model.recipes.single.name, 'fix-a-bug');
    expect(model.recipes.single.title, 'Fix a bug');
    model.dispose();
  });

  test('an issue fills the prompt', () async {
    final model = _Routes().model();
    await model.load();

    model.prefill(model.issues.single.title);

    expect(model.prompt, 'Fix the login redirect');
    expect(model.canStart, isTrue);
    model.dispose();
  });

  group('a host that cannot run an agent yet', () {
    const noProvider = HostSetup(
      host: 'local',
      reachable: true,
      hasProject: true,
    );

    test('blocks Start and names the missing step', () async {
      final model = _Routes().model(setup: noProvider);
      await model.load();
      model.prefill('Fix the login redirect');

      expect(model.startBlocked, isTrue);
      expect(model.startBlocker, 'Connect a model provider.');
      expect(model.canStart, isFalse);

      // Nothing was posted: Start refuses before the request.
      await model.start();
      expect(model.started, isNull);
      model.dispose();
    });

    test('does not block a work item, which checks its own route', () async {
      final model = _Routes().model(setup: noProvider);
      await model.load();
      model.selectKind(NewWorkKind.workItem);
      model.prefill('Tidy the docs');

      expect(model.startBlocker, isNull);
      expect(model.startBlocked, isFalse);
      model.dispose();
    });

    test('a ready host starts as before', () async {
      final model = _Routes().model(
        setup: const HostSetup(
          host: 'local',
          reachable: true,
          providers: {'local'},
          defaultModel: 'local/qwen3-8b',
          hasProject: true,
        ),
      );
      await model.load();
      model.prefill('Fix the login redirect');

      expect(model.startBlocked, isFalse);
      expect(model.canStart, isTrue);
      model.dispose();
    });

    test('a live setup unblocks a start the opening setup blocked', () {
      var ready = false;
      final live = NewWorkModel(
        defaults: NewWorkDefaults.fromProject(_project),
        recentPrompts: () async => const RecentPrompts(prompts: []),
        issues: (project) async => const [],
        recipes: () async => const [],
        spawn: (request) async => const SpawnResult(agentID: 'a-9'),
        options: const {
          'Workspace': ['Project'],
        },
        setup: const HostSetup(
          host: 'local',
          reachable: true,
          hasProject: true,
        ),
        setupOf: (host) => HostSetup(
          host: host,
          reachable: true,
          providers: ready ? const {'local'} : const {},
          defaultModel: ready ? 'local/qwen3-8b' : '',
          hasProject: true,
        ),
      );

      expect(live.startBlocker, 'Connect a model provider.');
      ready = true;
      expect(live.startBlocker, isNull);
      expect(live.startBlocked, isFalse);

      live.dispose();
    });
  });

  test('start posts the request and keeps the new thread', () async {
    final routes = _Routes();
    final model = routes.model();
    model.prefill('Fix the login redirect');

    await model.start();

    final request = routes.spawns.single;
    expect(request.project, '/home/u/marshal');
    expect(request.prompt, 'Fix the login redirect');
    expect(request.mode, 'act');
    expect(
      request.baseRef,
      isNull,
      reason: 'the project default is the bridge\'s to resolve',
    );
    expect(
      request.isolated,
      isTrue,
      reason: 'the workspace the project allows',
    );
    expect(model.started?.agentID, 'a-9');
    model.dispose();
  });

  test('a chosen base branch is what the request carries', () async {
    final routes = _Routes()
      ..options = {
        'Base branch': const ['release/2.0'],
      };
    final model = routes.model();
    model.setChoice('Base branch', 'release/2.0');
    model.prefill('Do the work');

    await model.start();

    expect(routes.spawns.single.baseRef, 'release/2.0');
    model.dispose();
  });

  test('a project that cannot isolate sends no worktree', () async {
    final routes = _Routes();
    final model = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(
        const ProjectStatus(
          root: '/home/u/marshal',
          available: true,
          trust: TrustState.trustTrusted,
          isolation: 'the project is not a git repository',
        ),
      ),
      recentPrompts: routes.recentPrompts,
      issues: routes.issueList,
      recipes: routes.recipeList,
      spawn: routes.spawn,
    );
    expect(model.choices['Workspace'], 'Project');

    model.prefill('Do the work');
    await model.start();

    expect(routes.spawns.single.isolated, isFalse);
    expect(
      routes.spawns.single.workspace,
      isNull,
      reason: 'no workspace reference exists in this phase',
    );
    model.dispose();
  });

  test('an unknown permission mode is refused, never coerced', () async {
    final routes = _Routes()
      ..options = {
        'Permission mode': const ['Yolo'],
      };
    final model = routes.model();
    model.setChoice('Permission mode', 'Yolo');
    model.prefill('Do the work');

    await model.start();

    expect(
      routes.spawns,
      isEmpty,
      reason: 'the most permissive mode is never chosen for the user',
    );
    expect(model.failure, contains('Yolo'));
    model.dispose();
  });

  test('every kind is startable, and a work item posts nothing', () async {
    final routes = _Routes();
    final model = routes.model();
    model.prefill('Do the work');

    model.selectKind(NewWorkKind.workItem);

    // F6 decision 9: "Work item" opens the handoff review, so it is a live
    // kind that spawns nothing of its own.
    expect(model.kind, NewWorkKind.workItem);
    expect(model.canStart, isTrue);
    await model.start();
    expect(model.started, isNull);
    model.dispose();
  });

  test('a refused spawn says why and starts nothing', () async {
    final routes = _Routes()..fail = true;
    final model = routes.model();
    model.prefill('Do the work');

    await model.start();

    expect(model.started, isNull);
    expect(model.failure, contains('refused'));
    model.dispose();
  });

  test('forProject asks the routes that serve the lists', () async {
    final transport = _RecordingTransport({
      _recent: const Response(
        status: 200,
        body: '{"prompts":["Clean up the fixtures"]}',
      ),
      _recipes: const Response(
        status: 200,
        body:
            '[{"name":"fix-a-bug","title":"Fix a bug","kind":"prompt",'
            '"prompt":"Find the bug and add a test."}]',
      ),
      _issues: const Response(
        status: 200,
        body:
            '[{"Number":42,"Title":"Fix the login redirect",'
            '"Body":"The return path is lost.",'
            '"URL":"https://github.com/owner/name/issues/42"}]',
      ),
      _projects: const Response(
        status: 200,
        body:
            '[{"root":"/home/u/other","available":true,"trust":"trusted",'
            '"isolation":"available"}]',
      ),
    });
    // A project linked to a registered repo: `GET /api/projects` reports the
    // id as `repoId`, and that is the id the issues route is keyed by.
    final model = NewWorkModel.forProject(
      const ProjectStatus(
        root: '/home/u/marshal',
        available: true,
        trust: TrustState.trustTrusted,
        isolation: 'available',
        repoID: 'owner/name',
      ),
      BridgeClient(transport),
    );

    await model.load();

    expect(
      transport.paths,
      containsAll([_recent, _recipes, _issues, _projects]),
      reason: 'the lists and the project menu come from real routes',
    );
    expect(model.recentPrompts.single, 'Clean up the fixtures');
    expect(model.recipes.single.name, 'fix-a-bug');
    expect(model.recipes.single.prompt, contains('add a test'));
    expect(model.issues.single.number, 42);
    expect(model.issues.single.title, 'Fix the login redirect');
    expect(model.issuesFromRepo, isTrue);
    expect(model.failure, isNull);
    model.dispose();
  });

  test('a project with no registered repo asks for no issues', () async {
    final transport = _RecordingTransport({
      _recent: const Response(status: 200, body: '{"prompts":[]}'),
      _recipes: const Response(status: 200, body: '[]'),
    });
    final model = NewWorkModel.forProject(_project, BridgeClient(transport));

    await model.load();

    expect(
      transport.paths,
      isNot(contains(startsWith('/api/repos/'))),
      reason:
          'an issue belongs to a repo, and this project names none: '
          '`repoId` is omitted rather than guessed',
    );
    expect(model.issues, isEmpty);
    expect(
      model.issuesFromRepo,
      isFalse,
      reason: 'an empty list here is "no repo named", not "no issues"',
    );
    expect(model.failure, isNull, reason: 'the other lists still load');
    model.dispose();
  });

  test(
    'a route that refuses leaves an empty list, not a failed dialog',
    () async {
      final transport = _RecordingTransport({
        _recent: const Response(
          status: 200,
          body: '{"prompts":["Clean up the fixtures"]}',
        ),
        _recipes: const Response(
          status: 500,
          body: '{"error":"the recipe store could not be read"}',
        ),
      });
      final model = NewWorkModel.forProject(_project, BridgeClient(transport));

      await model.load();

      expect(model.recipes, isEmpty, reason: 'the fallback is an empty list');
      expect(model.recentPrompts.single, 'Clean up the fixtures');
      expect(
        model.failure,
        isNull,
        reason: 'one refused list does not fail the dialog',
      );
      model.dispose();
    },
  );

  test(
    'each chip offers the values that exist, and says why when none do',
    () async {
      final transport = _RecordingTransport({
        _recent: const Response(status: 200, body: '{"prompts":[]}'),
        _recipes: const Response(status: 200, body: '[]'),
        _projects: const Response(
          status: 200,
          body:
              '[{"root":"/home/u/marshal","available":true,"trust":"trusted",'
              '"isolation":"available"},'
              '{"root":"/home/u/other","available":true,"trust":"trusted",'
              '"isolation":"available"}]',
        ),
      });
      final model = NewWorkModel.forProject(_project, BridgeClient(transport));
      await model.load();
      final chips = {for (final chip in model.chips) chip.name: chip};

      // The daemon's projects, the modes the mode route takes, and the two
      // workspaces an isolating project allows are real sets: each opens a
      // menu.
      expect(chips['Project']!.options, ['/home/u/marshal', '/home/u/other']);
      expect(chips['Project']!.chooseable, isTrue);
      expect(chips['Permission mode']!.options, ['Act', 'Ask']);
      expect(chips['Permission mode']!.chooseable, isTrue);
      expect(chips['Workspace']!.options, ['Isolated worktree', 'Project']);

      // Nothing lists a project's branches, an environment or the models by
      // role: those are one value this phase, drawn as a pill naming what
      // brings the choice rather than a menu of one entry.
      expect(chips['Base branch']!.chooseable, isFalse);
      expect(chips['Base branch']!.note, contains('F6'));
      expect(chips['Environment']!.chooseable, isFalse);
      expect(chips['Model']!.chooseable, isFalse);
      expect(chips['Model']!.note, contains('project default'));
      expect(chips['Host']!.chooseable, isFalse);
      expect(chips['Host']!.note, 'The only host that answers with a project');
      model.dispose();
    },
  );

  test('a chip refuses a value its menu never offered', () async {
    final routes = _Routes()
      ..options = {
        'Permission mode': const ['Ask'],
      };
    final model = routes.model();

    model.setChoice('Permission mode', 'Yolo');
    expect(
      model.choices['Permission mode'],
      'Act',
      reason: 'a value no menu offered cannot be set',
    );

    model.setChoice('Permission mode', 'Ask');
    expect(model.choices['Permission mode'], 'Ask');
    model.dispose();
  });

  test('a chosen project is the one the spawn names', () async {
    final routes = _Routes()
      ..options = {
        'Project': const ['/home/u/other'],
      };
    final model = routes.model();
    model.setChoice('Project', '/home/u/other');
    model.prefill('Do the work');

    await model.start();

    expect(
      routes.spawns.single.project,
      '/home/u/other',
      reason: 'the menu changes the request, not just the label',
    );
    model.dispose();
  });

  test('the host chip lists every host given', () {
    final (:model, local: _, studio: _) = _twoHosts();
    final chip = model.chips.firstWhere((chip) => chip.name == 'Host');

    expect(model.host, 'local');
    expect(chip.value, 'local');
    expect(chip.options, [
      'local',
      'studio',
    ], reason: 'the routes\' keys, in the order they were given');
    expect(chip.chooseable, isTrue);
    model.dispose();
  });

  test('one host draws the chip as a note', () {
    final model = NewWorkModel.forHosts(
      host: 'local',
      routes: {
        'local': _Host(
          label: 'local',
          project: '/home/u/marshal',
          roots: const ['/home/u/marshal'],
        ).routes(),
      },
      project: _project,
    );
    final chip = model.chips.firstWhere((chip) => chip.name == 'Host');

    expect(
      chip.chooseable,
      isFalse,
      reason:
          'a menu whose only entry is the value already set changes nothing',
    );
    expect(chip.note, 'The only host that answers with a project');
    model.dispose();
  });

  test('choosing a host keeps a root it also lists', () async {
    final (:model, local: _, studio: _) = _twoHosts(
      studioRoots: const ['/home/u/marshal', '/home/u/studio'],
    );
    await model.load();

    model.setChoice('Host', 'studio');
    await pumpEventQueue();

    expect(model.host, 'studio');
    expect(
      model.choices['Project'],
      '/home/u/marshal',
      reason: 'the new host lists the root the dialog already starts on',
    );
    model.dispose();
  });

  test('choosing a host without the root takes its first project', () async {
    final (:model, local: _, studio: _) = _twoHosts();
    await model.load();

    model.setChoice('Host', 'studio');
    await pumpEventQueue();

    expect(
      model.choices['Project'],
      '/home/u/studio',
      reason: 'a root the host does not list is not a project there',
    );
    model.dispose();
  });

  test('choosing a host reloads its lists', () async {
    final (:model, local: _, :studio) = _twoHosts();
    await model.load();
    expect(model.recentPrompts.single, 'Recent on local');

    model.setChoice('Host', 'studio');
    await pumpEventQueue();

    expect(studio.reads, 1, reason: 'the new host\'s lists are read');
    expect(model.recentPrompts.single, 'Recent on studio');
    expect(model.issues.single.title, 'Issue on studio');
    expect(model.recipes.single.name, 'recipe-on-studio');
    expect(
      studio.issuesFor.single,
      '/home/u/studio',
      reason: 'the issues are asked about the project it starts on',
    );
    model.dispose();
  });

  test('start posts on the chosen host', () async {
    final (:model, :local, :studio) = _twoHosts();
    await model.load();

    model.setChoice('Host', 'studio');
    await pumpEventQueue();
    model.prefill('Do the work');
    await model.start();

    expect(local.spawns, isEmpty, reason: 'the host it left posts nothing');
    expect(studio.spawns.single.project, '/home/u/studio');
    expect(studio.spawns.single.prompt, 'Do the work');
    expect(model.started?.agentID, 'a-studio');
    model.dispose();
  });

  test('a retry of the same draft sends the same request ID', () async {
    // A spawn that records what was asked before it refuses, then answers:
    // the shape of a bridge whose first answer was lost.
    var fail = true;
    final sent = <SpawnRequest>[];
    final model = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(
        const ProjectStatus(
          root: '/home/u/marshal',
          available: true,
          trust: TrustState.trustTrusted,
          isolation: 'available',
        ),
      ),
      recentPrompts: () async => RecentPrompts(prompts: const []),
      issues: (project) async => const [],
      recipes: () async => const [],
      spawn: (request) async {
        sent.add(request);
        if (fail) throw Exception('refused');
        return const SpawnResult(agentID: 'a-9');
      },
      options: const {},
    );
    model.prefill('Fix the login redirect');
    await model.start();
    expect(sent, hasLength(1));
    // An exception says nothing about what the bridge did, so the outcome is
    // unknown and the draft is kept for the retry.
    expect(model.outcomeUnknown, isTrue);
    fail = false;
    await model.start();
    expect(sent, hasLength(2));
    // The second attempt carries the id the first sent, so the bridge
    // resolves the original request instead of starting a second agent.
    expect(sent[1].requestID, sent[0].requestID);
    expect(sent[0].requestID, isNotEmpty);
    model.dispose();
  });

  test('an edited draft is different work and gets a new request ID', () async {
    final routes = _Routes();
    final model = routes.model();
    model.prefill('Fix the login redirect');
    await model.start();
    model.prefill('Fix the login redirect, and add a test');
    await model.start();
    expect(routes.spawns, hasLength(2));
    expect(routes.spawns[1].prompt, 'Fix the login redirect, and add a test');
    expect(routes.spawns[1].requestID, isNot(routes.spawns[0].requestID));
    model.dispose();
  });

  test('a second Send while the first is in flight starts nothing', () async {
    var calls = 0;
    final gate = Completer<SpawnResult>();
    final model = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(
        const ProjectStatus(
          root: '/home/u/marshal',
          available: true,
          trust: TrustState.trustTrusted,
          isolation: 'available',
        ),
      ),
      recentPrompts: () async => RecentPrompts(prompts: const []),
      issues: (project) async => const [],
      recipes: () async => const [],
      spawn: (request) {
        calls++;
        return gate.future;
      },
      options: const {},
    );
    model.prefill('Fix the login redirect');
    final first = model.start();
    expect(model.starting, isTrue);
    // The in-flight guard refuses a second send instead of racing it.
    await model.start();
    expect(calls, 1);
    gate.complete(const SpawnResult(agentID: 'a-9'));
    await first;
    expect(calls, 1);
    expect(model.starting, isFalse);
    expect(model.started?.agentID, 'a-9');
    model.dispose();
  });

  test(
    'the Agent chip comes first and offers Marshal and what is configured',
    () async {
      final routes = _Routes()
        ..isolated = false
        ..agents = {
          'claude': _agent('Claude Agent'),
          'gemini': _agent('Gemini CLI'),
        };
      final model = routes.model();
      await model.load();

      expect(model.chips.first.name, 'Agent', reason: 'it decides the rest');
      final chip = model.chips.first;
      expect(chip.value, 'Marshal');
      expect(chip.options, ['Marshal', 'Claude Agent', 'Gemini CLI']);
      expect(chip.chooseable, isTrue);
      model.dispose();
    },
  );

  test('an agent with a problem is not offered', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agent('Claude Agent'),
        'codex': _agent('Codex', problem: 'codex-acp was not found'),
      };
    final model = routes.model();
    await model.load();

    final chip = model.chips.first;
    expect(chip.options, ['Marshal', 'Claude Agent']);
    model.dispose();
  });

  test('two agents with one title are told apart by their names', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'mine': _agent('My Agent'), 'theirs': _agent('My Agent')};
    final model = routes.model();
    await model.load();

    expect(model.chips.first.options, [
      'Marshal',
      'My Agent (mine)',
      'My Agent (theirs)',
    ]);
    model.dispose();
  });

  test("the chip opens on the default the project's settings name", () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'Claude Agent');
    expect(model.agentChosen, isTrue);
    model.dispose();
  });

  test('the account that belongs to you is preferred', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agent('Claude Agent'),
        'claude@sam': _account(
          'Claude Agent (Sam)',
          'claude',
          'sam@example.com',
        ),
      }
      ..defaultAgent = 'claude'
      ..person = 'sam@example.com';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'Claude Agent (Sam)');
    expect(model.chips.first.options, [
      'Claude Agent (Sam)',
      'Marshal',
      'Claude Agent',
    ]);
    await model.start();
    expect(routes.spawns.single.agent, 'claude@sam');
    model.dispose();
  });

  test('a preferred account with a problem is not settled on', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agent('Claude Agent'),
        'claude@sam': ExternalAgent(
          command: 'claude',
          title: 'Claude Agent (Sam)',
          plans: false,
          accountOf: 'claude',
          person: 'sam@example.com',
          problem: 'its folder is gone',
        ),
      }
      ..defaultAgent = 'claude'
      ..person = 'sam@example.com';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'Claude Agent');
    await model.start();
    expect(routes.spawns.single.agent, isNull);
    model.dispose();
  });

  test(
    'an unavailable default keeps its refusal when your account is too',
    () async {
      final routes = _Routes()
        ..isolated = false
        ..agents = {
          'claude': _agent('Claude Agent', problem: 'claude is old'),
          'claude@sam': ExternalAgent(
            command: 'claude',
            title: 'Claude Agent (Sam)',
            plans: false,
            accountOf: 'claude',
            person: 'sam@example.com',
            problem: 'its folder is gone',
          ),
        }
        ..defaultAgent = 'claude'
        ..person = 'sam@example.com';
      final model = routes.model();
      await model.load();

      expect(model.choices['Agent'], 'Claude Agent (unavailable)');
      await model.start();
      expect(routes.spawns, isEmpty);
      expect(
        model.failure,
        'claude is not available on local. Choose another agent.',
      );
      model.dispose();
    },
  );

  test('a choice made before is kept', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agent('Claude Agent'),
        'claude@sam': _account(
          'Claude Agent (Sam)',
          'claude',
          'sam@example.com',
        ),
      }
      ..defaultAgent = 'claude'
      ..person = 'sam@example.com';
    final model = routes.model();
    await model.load();
    model.setChoice('Agent', 'Claude Agent');

    expect(model.choices['Agent'], 'Claude Agent');
    await model.start();
    expect(routes.spawns.single.agent, isNull);
    model.dispose();
  });

  test("an agent default's own account is not replaced", () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agent('Claude Agent'),
        'claude@bob': _account(
          'Claude Agent (Bob)',
          'claude',
          'bob@example.com',
        ),
        'claude@sam': _account(
          'Claude Agent (Sam)',
          'claude',
          'sam@example.com',
        ),
      }
      ..defaultAgent = 'claude@bob'
      ..person = 'sam@example.com';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'Claude Agent (Bob)');
    await model.start();
    expect(routes.spawns.single.agent, isNull);
    model.dispose();
  });

  test(
    "the project's default is not sent, so the bridge resolves it",
    () async {
      final routes = _Routes()
        ..isolated = false
        ..agents = {'claude': _agent('Claude Agent')}
        ..defaultAgent = 'claude';
      final model = routes.model();
      await model.load();

      await model.start();

      expect(routes.spawns.single.agent, isNull);
      expect(
        jsonEncode(routes.spawns.single),
        isNot(contains('"agent"')),
        reason: 'a request that names no agent carries no key at all',
      );
      model.dispose();
    },
  );

  test('a chosen agent is sent by its name', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')};
    final model = routes.model();
    await model.load();

    model.setChoice('Agent', 'Claude Agent');
    await model.start();

    expect(routes.spawns.single.agent, 'claude');
    model.dispose();
  });

  test('choosing Marshal over a default is sent as marshal', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();
    expect(model.choices['Agent'], 'Claude Agent');

    model.setChoice('Agent', NewWorkModel.marshalAgent);
    await model.start();

    expect(routes.spawns.single.agent, 'marshal');
    model.dispose();
  });

  test('a changed agent mints a new request ID', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')};
    final model = routes.model();
    await model.load();

    await model.start();
    model.setChoice('Agent', 'Claude Agent');
    await model.start();

    expect(routes.spawns, hasLength(2));
    expect(routes.spawns[1].agent, 'claude');
    expect(
      routes.spawns[1].requestID,
      isNot(routes.spawns[0].requestID),
      reason: 'another agent is different work, so it is another request',
    );
    model.dispose();
  });

  test("the Model chip says the agent's own", () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    final chip = model.chips.firstWhere((chip) => chip.name == 'Model');
    expect(chip.value, "The agent's own");
    expect(chip.chooseable, isFalse);
    model.dispose();
  });

  test('a refused permission asks, and is not a failure', () async {
    final asking = _asking();
    await asking.model.load();
    await asking.model.start();

    expect(asking.model.needsPermission, (
      project: '/home/u/marshal',
      agent: 'Claude Agent',
    ));
    expect(asking.model.failure, isNull);
    expect(asking.model.outcomeUnknown, isFalse);
    expect(asking.model.started, isNull);
    expect(asking.spawns, isEmpty, reason: 'nothing started yet');
    asking.model.dispose();
  });

  test('allowing starts the same request, with the same request ID', () async {
    final asking = _asking();
    await asking.model.load();
    await asking.model.start();

    await asking.model.allowAndStart();

    expect(asking.allowed, ['/home/u/marshal']);
    expect(asking.model.needsPermission, isNull);
    expect(asking.spawns.single.requestID, asking.attempts[0].requestID);
    expect(asking.model.started?.agentID, 'a-9');
    asking.model.dispose();
  });

  test('a failed permission starts nothing', () async {
    final asking = _asking(allowFails: true);
    await asking.model.load();
    await asking.model.start();

    await asking.model.allowAndStart();

    expect(
      asking.attempts,
      hasLength(1),
      reason: 'only the refused attempt was ever sent',
    );
    expect(asking.model.started, isNull);
    expect(asking.model.failure, 'the permission was not granted');
    asking.model.dispose();
  });

  test('answering Not now keeps the draft and starts nothing', () async {
    final asking = _asking();
    await asking.model.load();
    asking.model.prefill('Fix the login redirect');
    await asking.model.start();

    asking.model.declinePermission();

    expect(asking.model.needsPermission, isNull);
    expect(asking.model.prompt, 'Fix the login redirect');
    expect(asking.spawns, isEmpty);
    expect(asking.attempts, hasLength(1));
    asking.model.dispose();
  });

  test('a host change reads the new host\'s agents, and a slower earlier read '
      'is dropped', () async {
    final (:model, :local, :studio) = _twoHosts();
    local
      ..agents = {'claude': _agent('Claude Agent')}
      ..defaultAgent = 'claude'
      ..agentGate = Completer<void>();
    studio
      ..agents = {'gemini': _agent('Gemini CLI')}
      ..defaultAgent = 'gemini';

    // The dialog opens on local, whose agents are still answering when the
    // host changes to studio.
    final loading = model.load();
    model.setChoice('Host', 'studio');
    await pumpEventQueue();

    expect(studio.agentReads, 1);
    expect(model.choices['Agent'], 'Gemini CLI');

    local.agentGate!.complete();
    await loading;
    await pumpEventQueue();

    expect(
      model.choices['Agent'],
      'Gemini CLI',
      reason: 'the slower earlier read of local must not land on top',
    );
    expect(model.chips.first.options, ['Gemini CLI', 'Marshal']);
    model.dispose();
  });

  test('a default this host does not have refuses by name', () async {
    final routes = _Routes()..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'claude (unavailable)');
    await model.start();

    expect(routes.spawns, isEmpty);
    expect(
      model.failure,
      'claude is not available on local. Choose another agent.',
    );
    model.dispose();
  });

  test('a default with a problem is unavailable too', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent', problem: 'claude is old')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    expect(model.choices['Agent'], 'Claude Agent (unavailable)');
    await model.start();

    expect(routes.spawns, isEmpty);
    expect(
      model.failure,
      'claude is not available on local. Choose another agent.',
    );
    model.dispose();
  });

  test('an external agent starts in an isolated worktree', () async {
    final routes = _Routes()..agents = {'claude': _agent('Claude Agent')};
    final model = routes.model();
    await model.load();
    model.setChoice('Agent', 'Claude Agent');
    // The Workspace chip is left alone: it opens on the isolated worktree.
    expect(model.choices['Workspace'], NewWorkDefaults.isolatedWorktree);

    await model.start();

    final request = routes.spawns.single;
    expect(request.agent, 'claude');
    expect(request.isolated, isTrue);
    expect(model.chips.first.note, isNull);
    expect(model.failure, isNull);
    model.dispose();
  });

  test('a container workspace is refused in the bridge\'s words', () async {
    final routes = _Routes()
      ..agents = {'claude': _agent('Claude Agent')}
      ..refusal = _agentWorkspace;
    final model = routes.model();
    await model.load();
    model.setChoice('Agent', 'Claude Agent');
    model.prefill('Fix the login redirect');

    await model.start();

    expect(routes.spawns, isEmpty);
    expect(model.failure, _agentWorkspaceWords);
    expect(model.prompt, 'Fix the login redirect');
    expect(model.needsPermission, isNull);
    model.dispose();
  });

  test('an external agent starts in the project\'s own checkout', () async {
    final routes = _Routes()..agents = {'claude': _agent('Claude Agent')};
    final model = routes.model();
    await model.load();
    model.setChoice('Agent', 'Claude Agent');
    model.setChoice('Workspace', NewWorkDefaults.projectWorkspace);

    await model.start();

    final request = routes.spawns.single;
    expect(request.agent, 'claude');
    expect(request.isolated, isFalse);
    model.dispose();
  });

  test('plan first sends what was typed', () async {
    final routes = _Routes();
    final model = routes.model();
    model.selectKind(NewWorkKind.planFirst);
    model.prefill('Plan the login redirect');

    await model.start();

    // A planning thread is an agent that plans: it is spawned with the prompt
    // as its own, and the thread the answer names is what Send opened.
    final request = routes.spawns.single;
    expect(request.project, '/home/u/marshal');
    expect(request.prompt, 'Plan the login redirect');
    expect(request.plan, isTrue);
    expect(model.started?.agentID, 'a-9');
    expect(model.failure, isNull);
    model.dispose();
  });

  test('plan first sends no mode', () async {
    final routes = _Routes();
    final model = routes.model();
    model.selectKind(NewWorkKind.planFirst);
    model.prefill('Plan the login redirect');

    await model.start();

    // The bridge starts a plan in Ask itself, and refuses a request that names
    // another mode, so the request names none at all.
    expect(routes.spawns.single.mode, isNull);
    expect(jsonEncode(routes.spawns.single), isNot(contains('"mode"')));
    model.dispose();
  });

  test('plan first sends no isolation until the chip is changed', () async {
    final routes = _Routes();
    final model = routes.model();
    model.selectKind(NewWorkKind.planFirst);
    model.prefill('Plan the login redirect');

    await model.start();

    expect(
      routes.spawns.single.isolated,
      isNull,
      reason: 'a plan starts in its own worktree when the project can have one',
    );

    // A workspace the person picked is theirs, and is sent as it reads.
    model.setChoice('Workspace', 'Project');
    await model.start();

    expect(routes.spawns.last.isolated, isFalse);
    model.dispose();
  });

  test('plan first runs on the chosen agent', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')};
    final model = routes.model();
    await model.load();
    model.selectKind(NewWorkKind.planFirst);
    model.prefill('Plan the login redirect');
    model.setChoice('Agent', 'Claude Agent');

    await model.start();

    final request = routes.spawns.single;
    expect(request.agent, 'claude');
    expect(request.plan, isTrue);
    expect(
      request.mode,
      isNull,
      reason: 'the start is in Ask, which the agent learns from the bridge',
    );
    model.dispose();
  });

  test('plan first asks for a missing permission', () async {
    final asking = _asking();
    await asking.model.load();
    asking.model.selectKind(NewWorkKind.planFirst);
    asking.model.prefill('Plan the login redirect');

    await asking.model.start();

    // D5's permission is asked exactly as an agent's start asks it: a
    // question, not a failure, and nothing started yet.
    expect(asking.model.needsPermission, (
      project: '/home/u/marshal',
      agent: 'Claude Agent',
    ));
    expect(asking.model.failure, isNull);
    expect(asking.spawns, isEmpty);
    expect(asking.attempts.single.plan, isTrue);

    await asking.model.allowAndStart();

    expect(asking.spawns.single.plan, isTrue);
    expect(asking.spawns.single.requestID, asking.attempts.first.requestID);
    asking.model.dispose();
  });

  test('one press starts one thread', () async {
    final routes = _Routes();
    final model = routes.model();
    model.selectKind(NewWorkKind.planFirst);
    model.prefill('Plan the login redirect');

    await model.start();

    // One press is one thread: an agent that plans, not a planner and then an
    // agent, and not two requests.
    expect(routes.spawns, hasLength(1));
    expect(routes.spawns.single.plan, isTrue);
    expect(model.started?.agentID, 'a-9');
    expect(model.starting, isFalse);

    // A second press of the same words is the same thread: the same request
    // ID, so the bridge resolves the agent it already started.
    await model.start();
    expect(routes.spawns, hasLength(2));
    expect(
      routes.spawns[1].requestID,
      routes.spawns[0].requestID,
      reason: 'the same content is the same thread, not a second one',
    );
    model.dispose();
  });

  test(
    'a failed agents read leaves Marshal with a note, not a failure',
    () async {
      final routes = _Routes()..agentsFail = true;
      final model = routes.model();
      await model.load();

      expect(model.choices['Agent'], 'Marshal');
      expect(model.chips.first.note, NewWorkModel.agentsUnreadable);
      expect(model.failure, isNull);

      await model.start();
      expect(model.started, isNotNull, reason: "Marshal's own still starts");
      expect(routes.spawns.single.agent, isNull);
      model.dispose();
    },
  );

  test(
    'an agent with options opens Model and Effort chips on its own',
    () async {
      final routes = _Routes()
        ..isolated = false
        ..agents = {'claude': _agentWithOptions('Claude Agent')}
        ..defaultAgent = 'claude';
      final model = routes.model();
      await model.load();

      final chips = {for (final chip in model.chips) chip.name: chip};
      expect(chips['Model']!.value, "The agent's own");
      expect(chips['Model']!.chooseable, isTrue);
      expect(chips['Model']!.options, [
        "The agent's own",
        'Sonnet 5',
        'Opus 5.6',
      ]);
      expect(chips['Effort']!.value, "The agent's own");
      expect(chips['Effort']!.chooseable, isTrue);
      expect(chips['Effort']!.options, ["The agent's own", 'Low', 'High']);
      expect(model.agentOptions, hasLength(2));
      expect(model.agentOptions.first.isModel, isTrue);
      expect(model.agentOptions.last.isModel, isFalse);
      model.dispose();
    },
  );

  test('an agent with no options yet says where they appear', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agent('Claude Agent')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    final chips = {for (final chip in model.chips) chip.name: chip};
    expect(chips['Model']!.value, "The agent's own");
    expect(chips['Model']!.chooseable, isFalse);
    expect(
      chips['Model']!.note,
      'Its models appear here after it has run an agent once, or after a '
      'test in Settings › External agents',
    );
    expect(chips.containsKey('Effort'), isFalse);
    model.dispose();
  });

  test('a start sends only the options a person chose', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {'claude': _agentWithOptions('Claude Agent')}
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    await model.start();
    expect(routes.spawns.single.agentOptions, isNull);

    model.setChoice('Model', 'Opus 5.6');
    await model.start();
    expect(routes.spawns.last.agentOptions, {'model': 'opus'});
    expect(
      routes.spawns.last.requestID,
      isNot(routes.spawns.first.requestID),
      reason: 'another model is different work',
    );

    model.setChoice('Effort', 'High');
    await model.start();
    expect(routes.spawns.last.agentOptions, {
      'model': 'opus',
      'effort': 'high',
    });
    expect(routes.spawns.last.requestID, isNot(routes.spawns[1].requestID));

    model.setChoice('Model', "The agent's own");
    await model.start();
    expect(routes.spawns.last.agentOptions, {'effort': 'high'});
    model.dispose();
  });

  test('choosing another agent or Marshal drops the options', () async {
    final routes = _Routes()
      ..isolated = false
      ..agents = {
        'claude': _agentWithOptions('Claude Agent'),
        'gemini': _agent('Gemini CLI'),
      }
      ..defaultAgent = 'claude';
    final model = routes.model();
    await model.load();

    model.chooseAgentOption('model', 'opus');
    expect(model.agentOptions.first.currentName, 'Opus 5.6');

    model.setChoice('Agent', 'Gemini CLI');
    expect(model.agentOptions, isEmpty);
    expect(model.chips.any((chip) => chip.name == 'Effort'), isFalse);
    await model.start();
    expect(routes.spawns.last.agent, 'gemini');
    expect(routes.spawns.last.agentOptions, isNull);

    model.setChoice('Agent', 'Claude Agent');
    expect(model.agentOptions.first.currentName, isNull);
    await model.start();
    expect(routes.spawns.last.agentOptions, isNull);

    model.chooseAgentOption('model', 'opus');
    model.setChoice('Agent', NewWorkModel.marshalAgent);
    await model.start();
    expect(routes.spawns.last.agentOptions, isNull);
    model.dispose();
  });

  test('a host that cannot answer for agents draws no Agent chip', () {
    final model = _Routes().model();
    // The default model passes no agents route at all: what a bridge too old
    // for agents answers with.
    final bare = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(_project),
      recentPrompts: () async => const RecentPrompts(prompts: []),
      issues: (project) async => const [],
      recipes: () async => const [],
      spawn: (request) async => const SpawnResult(agentID: 'a-9'),
    );

    expect(model.chips.any((chip) => chip.name == 'Agent'), isTrue);
    expect(bare.chips.any((chip) => chip.name == 'Agent'), isFalse);
    model.dispose();
    bare.dispose();
  });

  test("Marshal's own agent offers the host's models and effort", () async {
    final routes = _Routes();
    final model = routes.model();
    await model.load();

    final modelChip = model.chips.firstWhere((chip) => chip.name == 'Model');
    expect(modelChip.options.first, 'The project default');
    expect(modelChip.options, containsAll(['qwen3', 'other']));
    expect(modelChip.details['qwen3'], 'local');
    expect(modelChip.value, 'The project default');
    expect(model.chips.any((chip) => chip.name == 'Effort'), isTrue);

    model.setChoice('Model', 'qwen3');
    expect(model.choices['Model'], 'qwen3');
    final effort = model.chips.firstWhere((chip) => chip.name == 'Effort');
    expect(effort.options, ['The model default', 'low', 'high']);
    model.setChoice('Effort', 'high');
    expect(model.chips.firstWhere((c) => c.name == 'Effort').value, 'high');
    expect(model.chips.firstWhere((c) => c.name == 'Model').value, 'qwen3');

    await model.start();
    expect(routes.spawns.last.routing, {
      'model': 'local/qwen3',
      'thinking': 'high',
    });
    model.dispose();
  });

  test('a start sends the chosen model and effort as routing', () async {
    final routes = _Routes();
    final model = routes.model();
    await model.load();

    await model.start();
    expect(routes.spawns.single.routing, isNull);
    final plainId = routes.spawns.single.requestID;

    model.setChoice('Model', 'qwen3');
    await model.start();
    expect(routes.spawns.last.routing, {'model': 'local/qwen3'});
    expect(
      routes.spawns.last.requestID,
      isNot(plainId),
      reason: 'the chosen model is part of the request identity',
    );

    model.setChoice('Effort', 'high');
    await model.start();
    expect(routes.spawns.last.routing, {
      'model': 'local/qwen3',
      'thinking': 'high',
    });
    model.dispose();

    // Effort chosen without a model sends thinking alone.
    final effortRoutes = _Routes();
    final effortOnly = effortRoutes.model();
    await effortOnly.load();
    effortOnly.setChoice('Effort', 'low');
    await effortOnly.start();
    expect(effortRoutes.spawns.single.routing, {'thinking': 'low'});
    effortOnly.dispose();
  });

  test('a model that lacks the chosen effort returns it to default', () async {
    final routes = _Routes();
    final model = routes.model();
    await model.load();
    model.setChoice('Model', 'qwen3');
    model.setChoice('Effort', 'high');
    expect(model.chips.firstWhere((c) => c.name == 'Effort').value, 'high');

    // other advertises low only: high is dropped, not sent.
    model.setChoice('Model', 'other');
    expect(model.choices['Model'], 'other');
    expect(
      model.chips.firstWhere((c) => c.name == 'Effort').value,
      'The model default',
    );
    await model.start();
    expect(routes.spawns.last.routing, {'model': 'local/other'});
    model.dispose();
  });

  test('changing the host or the agent drops the model choice', () async {
    final hosts = _twoHosts();
    final model = hosts.model;
    await model.load();
    model.setChoice('Model', 'qwen3');
    model.setChoice('Effort', 'high');

    model.setChoice('Host', 'studio');
    expect(model.choices['Model'], 'The project default');
    expect(
      model.chips.firstWhere((c) => c.name == 'Effort').value,
      'The model default',
    );
    await Future<void>.delayed(Duration.zero);
    model.dispose();

    final routes = _Routes();
    routes.agents = {'claude': _agent('Claude Agent')};
    final byAgent = routes.model();
    await byAgent.load();
    byAgent.setChoice('Model', 'qwen3');
    byAgent.setChoice('Agent', 'Claude Agent');
    byAgent.setChoice('Agent', NewWorkModel.marshalAgent);
    expect(byAgent.choices['Model'], 'The project default');
    await byAgent.start();
    expect(routes.spawns.last.routing, isNull);
    byAgent.dispose();
  });

  test('a failed models read leaves the Model chip as it was', () async {
    final routes = _Routes()..modelsFail = true;
    final model = routes.model();
    await model.load();

    final chip = model.chips.firstWhere((chip) => chip.name == 'Model');
    expect(chip.options, ['The project default']);
    expect(chip.chooseable, isFalse);
    expect(model.chips.any((c) => c.name == 'Effort'), isFalse);
    await model.start();
    expect(routes.spawns.single.routing, isNull);
    model.dispose();
  });

  test('the default model offers its own effort levels only', () async {
    final routes = _Routes();
    final model = routes.model();
    await model.load();

    // The project default local/qwen3 advertises low and high, not the whole
    // ladder the daemon would refuse.
    final effort = model.chips.firstWhere((c) => c.name == 'Effort');
    expect(effort.options, ['The model default', 'low', 'high']);
    model.dispose();

    // A model the host reported no levels for offers only the model default.
    final bareRoutes = _Routes()
      ..models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'local/bare'),
        overrides: {},
        discovered: {
          'local': [DiscoveredModel(id: 'bare')],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
    final bare = bareRoutes.model();
    await bare.load();
    final bareEffort = bare.chips.firstWhere((c) => c.name == 'Effort');
    expect(bareEffort.options, ['The model default']);
    expect(bareEffort.chooseable, isFalse);
    bare.setChoice('Effort', 'max');
    expect(
      bare.chips.firstWhere((c) => c.name == 'Effort').value,
      'The model default',
    );
    await bare.start();
    expect(bareRoutes.spawns.single.routing, isNull);
    bare.dispose();
  });

  test('returning to the project default drops an effort it lacks', () async {
    final routes = _Routes()
      ..models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'local/qwen3'),
        overrides: {},
        discovered: {
          'local': [
            DiscoveredModel(id: 'qwen3', thinkingLevels: ['low']),
            DiscoveredModel(id: 'other', thinkingLevels: ['low', 'high']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
    final model = routes.model();
    await model.load();
    model.setChoice('Model', 'other');
    model.setChoice('Effort', 'high');
    expect(model.chips.firstWhere((c) => c.name == 'Effort').value, 'high');

    model.setChoice('Model', 'The project default');
    expect(model.choices['Model'], 'The project default');
    expect(
      model.chips.firstWhere((c) => c.name == 'Effort').value,
      'The model default',
    );
    await model.start();
    expect(routes.spawns.single.routing, isNull);
    model.dispose();
  });

  test(
    'a slower earlier host\'s models do not overwrite a later host\'s',
    () async {
      final localGate = Completer<void>();
      final studioGate = Completer<void>();
      final hosts = _twoHosts();
      hosts.local.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'local/local-default'),
        overrides: {},
        discovered: {
          'local': [
            DiscoveredModel(id: 'local-default', thinkingLevels: ['low']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      hosts.studio.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'studio/studio-default'),
        overrides: {},
        discovered: {
          'studio': [
            DiscoveredModel(id: 'studio-default', thinkingLevels: ['high']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      // The model opens on local, whose models read is held open, then switches
      // to studio, whose read answers first.
      hosts.local.modelsGate = localGate;
      hosts.studio.modelsGate = studioGate;
      final loading = hosts.model.load();
      await Future<void>.delayed(Duration.zero);
      hosts.model.setChoice('Host', 'studio');
      studioGate.complete();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      localGate.complete();
      await loading;
      await Future<void>.delayed(Duration.zero);

      final chip = hosts.model.chips.firstWhere((c) => c.name == 'Model');
      expect(chip.options, contains('studio-default'));
      expect(chip.options, isNot(contains('local-default')));
      hosts.model.dispose();
    },
  );

  test(
    'an earlier host\'s models read is dropped even before the new one begins',
    () async {
      final localGate = Completer<void>();
      final studioAgentsGate = Completer<void>();
      final studioModelsGate = Completer<void>();
      final hosts = _twoHosts();
      hosts.local.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'local/local-default'),
        overrides: {},
        discovered: {
          'local': [
            DiscoveredModel(id: 'local-default', thinkingLevels: ['low']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      hosts.studio.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'studio/studio-default'),
        overrides: {},
        discovered: {
          'studio': [
            DiscoveredModel(id: 'studio-default', thinkingLevels: ['high']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      // The dialog opens on local, whose models read is held open. Switching
      // to studio stops the new host's chain at its agents read, so the new
      // models read has not begun when the old host's answer lands.
      hosts.local.modelsGate = localGate;
      hosts.studio.agentGate = studioAgentsGate;
      hosts.studio.modelsGate = studioModelsGate;
      final loading = hosts.model.load();
      await Future<void>.delayed(Duration.zero);
      hosts.model.setChoice('Host', 'studio');
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      localGate.complete();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      // The old host's models must not appear on the new host's chip while
      // studio's own read has not answered.
      final waiting = hosts.model.chips.firstWhere((c) => c.name == 'Model');
      expect(waiting.options, isNot(contains('local-default')));

      studioAgentsGate.complete();
      studioModelsGate.complete();
      await loading;
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);

      final chip = hosts.model.chips.firstWhere((c) => c.name == 'Model');
      expect(chip.options, contains('studio-default'));
      expect(chip.options, isNot(contains('local-default')));
      hosts.model.dispose();
    },
  );

  test(
    'a host switch during the initial load stops the old host\'s models read',
    () async {
      final localAgentsGate = Completer<void>();
      final studioModelsGate = Completer<void>();
      final hosts = _twoHosts();
      hosts.local.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'local/local-default'),
        overrides: {},
        discovered: {
          'local': [
            DiscoveredModel(id: 'local-default', thinkingLevels: ['low']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      hosts.studio.models = const ModelsConfig(
        providers: {},
        models: ModelSlots(default_: 'studio/studio-default'),
        overrides: {},
        discovered: {
          'studio': [
            DiscoveredModel(id: 'studio-default', thinkingLevels: ['high']),
          ],
        },
        customAgents: [],
        budgets: Budgets(
          dailyUSD: 0,
          perAgentUSD: 0,
          onDailyCap: 'warn',
          onAgentCap: 'warn',
        ),
      );
      // The dialog opens on local, whose agents read is held open, so the
      // person can pick studio before load() would start local's models read.
      hosts.local.agentGate = localAgentsGate;
      hosts.studio.modelsGate = studioModelsGate;
      final loading = hosts.model.load();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      hosts.model.setChoice('Host', 'studio');
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      localAgentsGate.complete();
      await loading;
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      // The old host's models read never begins, so studio's chip can never
      // show local's models, even after studio's own read lands.
      studioModelsGate.complete();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);

      final chip = hosts.model.chips.firstWhere((c) => c.name == 'Model');
      expect(chip.options, contains('studio-default'));
      expect(chip.options, isNot(contains('local-default')));
      expect(hosts.model.loading, isFalse);
      hosts.model.dispose();
    },
  );
}
