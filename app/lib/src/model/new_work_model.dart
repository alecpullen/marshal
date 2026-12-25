// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'agent_accounts.dart';
import 'agent_options_model.dart';
import 'fleet_store.dart' show describeFailure;
import 'model_choices.dart';
import 'request_id.dart';
import 'setup_model.dart';

/// What a new work item may start (spec decision 11). Only an agent is built
/// in this phase; a "Plan first" run and a work item are drawn in the planned
/// state, naming F6, so nothing pretends to work.
enum NewWorkKind {
  agent('Agent'),
  planFirst('Plan first'),
  workItem('Work item');

  const NewWorkKind(this.word);

  final String word;

  /// Whether this phase can start it. All three do: an agent spawns, "Plan
  /// first" starts a planning thread, and "Work item" opens the handoff
  /// review (F6 decisions 8 and 9).
  bool get planned => false;
}

/// The choices the dialog opens with: the project's root and the workspace it
/// allows come from the project, and the rest say what this phase does.
@immutable
class NewWorkDefaults {
  const NewWorkDefaults({
    required this.project,
    required this.baseBranch,
    required this.environment,
    required this.permissionMode,
    required this.workspace,
    required this.host,
    this.model,
  });

  /// What a project offers before anything is chosen.
  ///
  /// Only two of these come from the project: its root, and the workspace its
  /// isolation answer allows. [baseBranch] is null because no route lists a
  /// project's branches, and the request then carries no `baseRef` — the
  /// bridge picks the project's own default, rather than the dialog naming a
  /// branch it made up. [environment] and [permissionMode] are what this
  /// phase does (a host process, mode `act`), not fields the project reports;
  /// the record says so.
  factory NewWorkDefaults.fromProject(
    ProjectStatus project, {
    String host = 'local',
  }) => NewWorkDefaults(
    project: project.root,
    baseBranch: null,
    environment: 'Local',
    permissionMode: 'Act',
    workspace: project.isolation == 'available'
        ? isolatedWorktree
        : projectWorkspace,
    host: host,
  );

  /// The chip's value when the branch is the project's own: the spawn request
  /// then omits `baseRef` and the bridge decides.
  static const projectDefaultBranch = 'The project default';

  /// The workspace chip's two values: run in the project, or in an isolated
  /// worktree of it.
  static const isolatedWorktree = 'Isolated worktree';
  static const projectWorkspace = 'Project';

  final String project;

  /// The base branch the dialog opens with, or null for the project's default
  /// (the request carries no `baseRef`).
  final String? baseBranch;

  final String environment;
  final String? model;
  final String permissionMode;
  final String workspace;
  final String host;
}

/// One chip the dialog draws: what it is set to, and the values a menu offers
/// for it (spec decision 11).
///
/// A chip with fewer than two [options] has nothing to choose this phase, and
/// the dialog draws it as a plain pill carrying [note] — never a menu whose
/// only entry is the value already set.
@immutable
class NewWorkChip {
  const NewWorkChip(
    this.name,
    this.value, {
    this.options = const [],
    this.details = const {},
    this.note,
  });

  /// The chip's name, as the dialog writes it: `Base branch`.
  final String name;

  /// The value it holds now.
  final String value;

  /// Every value a menu offers, the current one included.
  final List<String> options;

  /// What a menu says about a value, in the agent's own words where it has
  /// them: the option's description, by its label.
  final Map<String, String> details;

  /// What a pill's tooltip says when there is nothing to choose: either why
  /// the value is what it is, or the phase that brings the choice.
  final String? note;

  /// Whether a menu is worth drawing: a menu that offers one value — the one
  /// already set — changes nothing.
  bool get chooseable => options.length > 1;
}

/// One host's routes for the new-work dialog (P8 plan 2, decision 6).
///
/// A route set is what the dialog has asked of one bridge since F6: the three
/// lists that fill the prompt, the spawn, the repository an issue belongs to,
/// the agents a start may run on, and the project menu. A dialog that may start
/// on several hosts holds one set per host, so the whole dialog switches host
/// at once rather than needing a second model.
@immutable
class NewWorkRoutes {
  const NewWorkRoutes({
    required this.project,
    required this.recentPrompts,
    required this.issues,
    required this.recipes,
    required this.spawn,
    this.repoID,
    this.projects,
    this.agents,
    this.allowAgents,
    this.projectAgent,
    this.models,
    this.person,
    this.usage,
  });

  /// The routes one project's own bridge backs, as the dialog has built them
  /// since F6.
  ///
  /// The Issues list comes from the project's own repo id: `ProjectStatus`
  /// reports `repoId` — the registered repo its settings' intake names — and
  /// `GET /api/repos/{id}/issues` is keyed by exactly that id. A project that
  /// names none (a local checkout with no remote) asks for nothing, and the
  /// list is then empty for a stated reason rather than an invented one.
  factory NewWorkRoutes.forProject(
    ProjectStatus project,
    BridgeClient client, {
    Future<String?> Function()? person,
  }) {
    final repoId = project.repoID;
    final fromRepo = repoId != null && repoId.isNotEmpty;
    return NewWorkRoutes(
      project: project.root,
      recentPrompts: () => client.recentPrompts(),
      issues: (root) async {
        if (!fromRepo) return const [];
        try {
          return await client.issues(repoId);
        } on BridgeFailure {
          // A repo whose registration names no forge, or whose forge refused
          // the credentials, serves no issues: the dialog says so and its other
          // lists still load.
          return const [];
        }
      },
      recipes: () async {
        try {
          return await client.recipes();
        } on BridgeFailure {
          return const [];
        }
      },
      spawn: (request) => client.spawn(request),
      repoID: repoId,
      projects: () async => [for (final p in await client.projects()) p.root],
      // A person's own start may run on an external agent this host has
      // configured (docs/external-agents, D5 and EA-2 task 11), and the first
      // one in a project asks for the permission. A host whose bridge cannot
      // answer for agents leaves these unset, and the dialog draws no Agent
      // chip rather than offering what it cannot start.
      agents: (root) => client.externalAgents(root: root),
      allowAgents: (root) => client.allowExternalAgents(
        ExternalAgentsAllow(root: root, allowed: true),
      ),
      // The agent a project's own settings name as its default, read from the
      // document the project page writes. A project that names none, or whose
      // settings cannot be read, opens the chip on Marshal's own.
      projectAgent: (root) async {
        try {
          final read = await client.projectSettings(root);
          final agent = (read.settings.agent ?? '').trim();
          return agent.isEmpty || agent == NewWorkModel.marshalWire
              ? null
              : agent;
        } catch (_) {
          return null;
        }
      },
      // The host's models, for a start on Marshal's own agent: its slots, its
      // override keys and what its providers last reported. A host too old to
      // answer leaves the Model chip as it was.
      models: () => client.models(),
      person: person,
      usage: client.planUsage,
    );
  }

  /// The root this host's dialog opens with: its first project.
  final String project;

  final Future<RecentPrompts> Function() recentPrompts;
  final Future<List<RepoIssue>> Function(String project) issues;
  final Future<List<Recipe>> Function() recipes;
  final Future<SpawnResult> Function(SpawnRequest request) spawn;

  /// The repository this host's project is registered as, when it names one.
  final String? repoID;

  /// The route that names this host's projects, when the dialog can ask it.
  final Future<List<String>> Function()? projects;

  /// This host's configured external agents, asked for a project: the entries a
  /// turn could run on, and whether that project may still run on one (D5).
  /// Null means the host cannot answer for agents, and the dialog offers none.
  final Future<ExternalAgents> Function(String project)? agents;

  /// Permits [project] to run on an external agent (D5). Null withholds the
  /// question, so a host that cannot grant the permission never asks it.
  final Future<void> Function(String project)? allowAgents;

  /// The external agent a project's own settings name as its default, by entry
  /// name; null is Marshal's own. The chip opens on it, and the request leaves
  /// it out so the bridge resolves the same default itself.
  final Future<String?> Function(String project)? projectAgent;

  /// The host's models for a start on Marshal's own agent, read once when the
  /// composer loads. Null means the host cannot answer, and the Model chip
  /// stays the fixed pill it was.
  final Future<ModelsConfig> Function()? models;

  /// Who is asking on this host, for suggesting their account when the chip
  /// starts on an agent they have not chosen here before. Null starts as
  /// before, on the agent's own sign-in.
  /// What each sign-in has used of its week, so the agent picker can say.
  /// Null, or a read that fails, says nothing.
  final Future<ProviderUsageAnswer> Function()? usage;

  final Future<String?> Function()? person;
}

/// One new-work dialog's state: the prompt, the kind, the chips, and the
/// three lists that fill the prompt (spec decision 11).
///
/// The lists hold the bridge's own declarations — [RepoIssue] and [Recipe] —
/// rather than a second shape per list, so the dialog and the route cannot
/// disagree about a field.
///
/// The routes are functions so a test drives every list and the spawn with no
/// socket, the way the other models do (model/README.md).
class NewWorkModel extends ChangeNotifier {
  NewWorkModel({
    required this.defaults,
    required Future<RecentPrompts> Function() recentPrompts,
    required Future<List<RepoIssue>> Function(String project) issues,
    required Future<List<Recipe>> Function() recipes,
    required Future<SpawnResult> Function(SpawnRequest request) spawn,
    String? repoId,
    bool issuesFromRepo = false,
    Map<String, List<String>> options = const {},
    Map<String, String> notes = const {},
    Future<List<String>> Function()? projects,
    Future<ExternalAgents> Function(String project)? agents,
    Future<void> Function(String project)? allowAgents,
    Future<String?> Function(String project)? projectAgent,
    Future<ModelsConfig> Function()? models,
    Future<String?> Function()? person,
    Future<ProviderUsageAnswer> Function()? usage,
    HostSetup? setup,
    Map<String, HostSetup> setups = const {},
    HostSetup? Function(String host)? setupOf,
  }) : _host = defaults.host,
       _setups = {...setups, defaults.host: ?setup},
       _setupOf = setupOf,
       _routes = {
         defaults.host: NewWorkRoutes(
           project: defaults.project,
           recentPrompts: recentPrompts,
           issues: issues,
           recipes: recipes,
           spawn: spawn,
           repoID: repoId,
           projects: projects,
           agents: agents,
           allowAgents: allowAgents,
           projectAgent: projectAgent,
           models: models,
           person: person,
           usage: usage,
         ),
       },
       _issuesFromRepo = issuesFromRepo,
       _options = options,
       _notes = notes,
       _choices = {
         // The Agent chip is first (EA-2 task 11): what a start runs on decides
         // the rest of the dialog, so it is checked before the overrides.
         agentChip: marshalAgent,
         'Project': defaults.project,
         'Base branch':
             defaults.baseBranch ?? NewWorkDefaults.projectDefaultBranch,
         'Environment': defaults.environment,
         'Model': defaults.model ?? 'The project default',
         'Permission mode': defaults.permissionMode,
         'Workspace': defaults.workspace,
         'Host': defaults.host,
       };

  /// The dialog a project's own routes back, on the one host that answers for
  /// it (F6).
  factory NewWorkModel.forProject(
    ProjectStatus project,
    BridgeClient client, {
    String host = 'local',
    HostSetup? setup,
    HostSetup? Function(String host)? setupOf,
    Future<String?> Function()? person,
  }) => NewWorkModel.forHosts(
    host: host,
    routes: {host: NewWorkRoutes.forProject(project, client, person: person)},
    project: project,
    setups: {host: ?setup},
    setupOf: setupOf,
  );

  /// The dialog over every host it may start on (spec D10, P8 plan 2 decision
  /// 6): it opens on [host] and [project], and its Host chip switches the
  /// routes the whole dialog reads.
  ///
  /// [routes] is in the order the chip lists the hosts in — discovery order.
  factory NewWorkModel.forHosts({
    required String host,
    required Map<String, NewWorkRoutes> routes,
    required ProjectStatus project,
    Map<String, HostSetup> setups = const {},
    HostSetup? Function(String host)? setupOf,
  }) {
    // A host the routes do not name opens the first that they do: the dialog
    // never starts on a bridge it holds no routes for.
    final opens = routes.containsKey(host) ? host : routes.keys.first;
    final model = NewWorkModel(
      defaults: NewWorkDefaults.fromProject(project, host: opens),
      recentPrompts: routes[opens]!.recentPrompts,
      issues: routes[opens]!.issues,
      recipes: routes[opens]!.recipes,
      spawn: routes[opens]!.spawn,
      repoId: routes[opens]!.repoID,
      issuesFromRepo: _asksRepo(routes[opens]!),
      agents: routes[opens]!.agents,
      allowAgents: routes[opens]!.allowAgents,
      projectAgent: routes[opens]!.projectAgent,
      models: routes[opens]!.models,
      person: routes[opens]!.person,
      usage: routes[opens]!.usage,
      // What each host still needs before its first agent can run, as the
      // caller read it: the Host chip reads the new host's steps from here.
      setups: setups,
      setupOf: setupOf,
      // What a menu can offer this phase, from data that exists: the two
      // permission modes the session's mode route takes, the two workspaces
      // the project's isolation answer allows, and every host that answers
      // with a project.
      options: {
        'Permission mode': const ['Ask'],
        'Workspace': project.isolation == 'available'
            ? const [NewWorkDefaults.projectWorkspace]
            : const [],
        'Host': [for (final name in routes.keys) name],
      },
      // The rest have one value this phase, and a pill says why rather than
      // opening a menu that changes nothing.
      notes: {
        'Base branch': 'The project default branch; F6 brings the choice',
        'Environment': 'A local spawn; F6 brings the choice',
        'Model':
            "This host's models could not be read; using the project default",
        if (routes.length < 2)
          'Host': 'The only host that answers with a project',
        if (project.isolation != 'available' && project.isolation.isNotEmpty)
          'Workspace': project.isolation,
      },
    );
    model._routes = Map.unmodifiable(routes);
    return model;
  }

  /// Whether [routes] name a registered repo the Issues list can be asked of.
  static bool _asksRepo(NewWorkRoutes routes) =>
      routes.repoID != null && routes.repoID!.isNotEmpty;

  /// The Agent chip's name, as the dialog writes it.
  static const agentChip = 'Agent';

  /// The chip's value for Marshal's own agent: what a start uses when the
  /// project names no default.
  static const marshalAgent = 'Marshal';

  /// The name the wire uses for Marshal's own agent, when a start has to say
  /// so because the project's default is another one.
  static const marshalWire = 'marshal';

  /// What follows a default this host cannot run: an entry that is gone, or
  /// one with a problem.
  static const agentUnavailable = ' (unavailable)';

  /// What the Agent chip's pill says when this host's agents could not be
  /// read. It is not a failure of the composer: Marshal still starts.
  static const agentsUnreadable = "This host's agents could not be read";

  /// Why a planning thread's permission mode cannot be chosen here: it starts
  /// in Ask whatever the project's defaults are, and the thread is where the
  /// person changes it.
  static const planModeNote =
      'A plan starts in Ask. You can change it in the transcript.';

  /// The code a spawn refused for D5's permission carries (contract/spawn.go).
  static const agentNotAllowed = 'agent_not_allowed';

  /// The values the dialog opened with.
  final NewWorkDefaults defaults;

  /// Every host's routes, in the order the Host chip lists them, and the host
  /// the dialog starts on now (decision 6).
  Map<String, NewWorkRoutes> _routes;
  String _host;

  /// What each host a start could run on still needs, when the caller knows:
  /// with it, an agent start is blocked while that host cannot run one, and
  /// the dialog names the step instead of offering a start that would sit
  /// idle. Keyed by host, so the Host chip reads the new host's steps rather
  /// than the ones the dialog opened on. Absent is "not read", as a fixture
  /// and the planner hold it.
  final Map<String, HostSetup> _setups;

  /// What a host still needs now, asked each time a start is judged. It is used
  /// ahead of the setups the model was built with; null, or a null answer, falls
  /// back to those.
  final HostSetup? Function(String host)? _setupOf;

  /// What still stops an agent start on this host, or null when it can run.
  /// A work item and a planned run are not blocked: the factory and the
  /// planner check their own routes.
  String? get startBlocker {
    if (_kind != NewWorkKind.agent) return null;
    // An external agent brings its own model, so a host whose start runs on
    // one needs neither a provider nor a default slot (first-run Decision 1's
    // second rule). What the chip holds is the live answer to that, not a
    // guess read once at construction.
    if (_startsOnExternalAgent) return null;
    final setup = _setupOf?.call(_host) ?? _setups[_host];
    if (setup == null) return null;
    // The store answers the host's rule for the start it would default to,
    // which is the project's own agent. A person who pointed the chip at
    // Marshal's own needs a provider and a slot whatever the host defaults to,
    // so that answer is not credited to this start.
    final judge = setup.externalAgent
        ? HostSetup(
            host: setup.host,
            reachable: setup.reachable,
            providers: setup.providers,
            defaultModel: setup.defaultModel,
            hasProject: setup.hasProject,
          )
        : setup;
    if (judge.canStart) return null;
    return judge.startBlocker;
  }

  /// Whether a press of Start would run on an external agent this host offers
  /// and can run: the chip's own entry, or the project's default while the
  /// person has not chosen one.
  bool get _startsOnExternalAgent {
    final name = _agentChoice;
    if (name == null) return false;
    final entry = _agentList[name];
    if (entry == null) return false;
    // A start on an entry with a problem is not a start this host is set up
    // for. The *Workspace* chip does not decide it: an external agent starts
    // in an isolated worktree as Marshal's own does (D1).
    return _problemOf(entry) == null;
  }

  /// Whether an agent start is refused because the host is not set up yet.
  bool get startBlocked => startBlocker != null;

  /// The routes of the host the dialog starts on.
  NewWorkRoutes get _current => _routes[_host]!;

  /// The host the dialog will start on.
  String get host => _host;

  final Map<String, String> _choices;

  /// What a caller says each chip may be set to, apart from the value it
  /// opens with.
  final Map<String, List<String>> _options;

  /// What a pill's tooltip says when there is nothing to choose.
  final Map<String, String> _notes;

  /// Values a route supplied after the model was built: the project menu's
  /// alternatives come from `GET /api/projects`, which is read in [load].
  final Map<String, List<String>> _loaded = {};

  /// Whether the issues list came from a registered repo's own route, on the
  /// host the dialog starts on.
  bool _issuesFromRepo;

  /// This host's configured agents as the last read gave them, by the name an
  /// entry is stored under. Empty until a read answers, and left empty when it
  /// fails: a start on Marshal needs none of them.
  Map<String, ExternalAgent> _agentList = const {};

  /// Whether the last agents read failed, which leaves the chip on Marshal
  /// with a note saying so.
  bool _agentsUnreadable = false;

  /// The host's models for a start on Marshal's own agent, read when the
  /// composer loads. [_modelsRead] is false until a read answers: a failed read
  /// leaves the Model chip the fixed pill it was.
  List<ModelChoice> _hostModels = const [];
  bool _modelsRead = false;

  /// The project's default model reference, as the host's models named it: the
  /// model an effort is offered for while "The project default" is chosen.
  String _defaultModelRef = '';

  /// Counts models reads, so a slower earlier host's answer cannot land on a
  /// later host's list the way [_agentRead] guards agents.
  int _modelRead = 0;

  /// The model and effort a start on Marshal's own agent carries; empty means
  /// the project default and the model's own effort, and sends no routing.
  RouteSpec _route = const RouteSpec();

  /// The Model chip's value for no model chosen: the request carries none, so
  /// the bridge resolves the project's default itself.
  static const _projectDefault = 'The project default';

  /// The Effort chip's value for no effort chosen: the model's own default.
  static const _modelDefaultEffort = 'The model default';

  /// The agent the project's own settings name as its default, by entry name;
  /// null is Marshal's own.
  String? _projectAgent;

  /// Who is asking on this host, read beside the agents, for suggesting their
  /// account when the chip starts on an agent they have not chosen here.
  String? _person;

  /// The week each sign-in has used, as the last agents read found it.
  ProviderUsageAnswer? _usage;

  /// The person's chosen value per option id of the external agent the Agent
  /// chip holds. An option with no entry is the agent's own setting, which
  /// sends nothing.
  final Map<String, String> _optionChoices = {};

  /// Whether the person picked the Agent chip themselves. Until they do, it
  /// follows the project's default, and the request leaves the agent out so
  /// the bridge resolves that same default.
  bool _agentChosen = false;

  /// Counts agents reads, so a slower earlier one cannot land on top of a
  /// faster later one — a host change does exactly that.
  int _agentRead = 0;

  /// The project a start was refused permission for, and the agent's title, or
  /// null (D5). It is a question, not a failure: the composer draws it in
  /// place, and the same request starts once it is answered.
  ({String project, String agent})? _needsPermission;

  /// The request a refusal held, and the routes it belongs to, so allowing
  /// starts exactly that: the same content, and so the same request ID.
  SpawnRequest? _refusedRequest;
  NewWorkRoutes? _refusedRoutes;

  NewWorkKind _kind = NewWorkKind.agent;
  String _prompt = '';

  /// Whether the person picked a permission mode themselves, which a prompt
  /// that reads as a request to plan must not override.
  bool _modeChosen = false;

  /// Whether the person picked the Workspace chip themselves. A planning
  /// thread sends the chip's isolation only then: the bridge starts a plan in
  /// the project's own worktree when it can, and in place when it cannot
  /// (external agents plan 5).
  bool _workspaceChosen = false;

  List<RepoIssue> _issueList = const [];
  List<String> _recentList = const [];
  List<Recipe> _recipeList = const [];
  bool _loading = false;
  String? _failure;

  /// Whether the last Start was refused because this kind needs a prompt.
  /// Kept apart from [_failure] so editing the prompt or switching kinds
  /// clears the instruction without discarding a route's own error.
  bool _promptMissing = false;
  SpawnResult? _started;

  /// Whether a spawn request is in flight. A second Send while it is would be
  /// a second request, so the composer refuses it rather than racing.
  bool _starting = false;

  /// The request ID the content it was minted for is sent under (agent-first
  /// Studio, task 3), and the exact content it belongs to.
  ///
  /// The ID is the promise that makes a retry safe: every attempt at the same
  /// content carries it, so the bridge resolves the original request instead
  /// of starting a second agent. A changed draft is different work and mints a
  /// new one, which is why the content is kept beside it.
  String? _requestId;
  String? _requestIdContent;

  /// Whether the last Start ended without a definite answer: the bridge may or
  /// may not have started the agent. The draft is kept, and the next Send of
  /// the same content resolves the original request before dispatching again.
  bool _outcomeUnknown = false;

  /// Text the user's request reads as an explicit request to plan first: no
  /// change to the repository until they decide on the plan.
  ///
  /// It is a conservative phrase list, not a parser: a request that opens with
  /// "plan", "propose" or "outline", one that asks for a plan or an approach,
  /// and one that says not to change anything yet. The first send then carries
  /// Ask, where every change needs approval, so no tool mutation can precede
  /// the decision. An explicit Plan first or Work item still takes its own
  /// route.
  static final _planFirst = RegExp(
    r'^\s*(?:please\s+)?(?:plan|propose|outline|design)\b'
    r'|\bplan\b[\s\S]{0,40}\b(?:first|before|only)\b'
    r'|\b(?:make|write|draft|sketch|propose|outline|give me)\b'
    r'[\s\S]{0,20}\b(?:plan|outline|approach)\b'
    r"|\b(?:don't|do not|before you|without)\b"
    r'[\s\S]{0,24}\b(?:change|edit|implement|touch)\b',
    caseSensitive: false,
  );

  /// Whether [text] asks for a plan before any change is made.
  static bool asksToPlan(String text) {
    final trimmed = text.trim();
    if (trimmed.isEmpty) return false;
    return _planFirst.hasMatch(trimmed);
  }

  /// Whether a start is in flight, which disables repeat submission.
  bool get starting => _starting;

  /// Whether the last Start's outcome is unknown — the request may have
  /// started an agent the Studio never heard about.
  ///
  /// The draft is kept for exactly this: sending it again resolves the original
  /// request before anything else is dispatched, so uncertainty never becomes
  /// a duplicate agent.
  bool get outcomeUnknown => _outcomeUnknown;

  /// Whether this start would ask the bridge to discuss a plan before changing
  /// anything, because the prompt asks for one.
  bool get plansFirst => _kind == NewWorkKind.agent && asksToPlan(_prompt);

  /// What the dialog will start.
  NewWorkKind get kind => _kind;

  /// What it should do.
  String get prompt => _prompt;

  /// Every chip's value by its name, in the order the dialog draws them.
  Map<String, String> get choices => Map.unmodifiable(_choices);

  /// The chips the dialog draws, in order: each with its value, the values a
  /// menu offers, and — where nothing can be chosen — the line its pill's
  /// tooltip gives.
  List<NewWorkChip> get chips {
    final result = <NewWorkChip>[];
    for (final name in _choices.keys) {
      // A host that cannot answer for agents draws no Agent chip at all: it
      // would offer only the value already set.
      if (name == agentChip && _current.agents == null) continue;
      result.add(
        NewWorkChip(
          name,
          _chipValue(name),
          options: _optionsFor(name, _chipValue(name)),
          details: _chipDetails(name),
          note: _chipNote(name),
        ),
      );
      if (name == 'Model' &&
          (_optionForChip('Effort') != null || _marshalModels)) {
        result.add(
          NewWorkChip(
            'Effort',
            _chipValue('Effort'),
            options: _optionsFor('Effort', _chipValue('Effort')),
            details: _chipDetails('Effort'),
            note: _chipNote('Effort'),
          ),
        );
      }
    }
    return result;
  }

  /// Whether Marshal's own agent is chosen and its host's models were read.
  bool get _marshalModels => _agentChoice == null && _modelsRead;

  /// The label the Model chip and its menu use for one host model: its id,
  /// or its canonical reference when two providers share the id.
  String _modelLabel(ModelChoice choice) {
    final shared = _hostModels.where((c) => c.model == choice.model).length > 1;
    return shared ? choice.ref : choice.model;
  }

  /// The host model a Model chip label names, or null when it names none.
  ModelChoice? _modelChoiceForLabel(String label) {
    for (final choice in _hostModels) {
      if (_modelLabel(choice) == label) return choice;
    }
    return null;
  }

  /// The label the Model chip shows for the chosen reference.
  String _modelLabelOf(String ref) {
    for (final choice in _hostModels) {
      if (choice.ref == ref) return _modelLabel(choice);
    }
    return ref;
  }

  /// The model and effort the external agent the Agent chip holds offers, as
  /// the start composer draws them. Empty for Marshal's own agent.
  List<AgentOptionView> get agentOptions {
    final entry = _chosenEntry;
    if (entry == null) return const [];
    return List.unmodifiable([
      for (final option in entry.options ?? const <AgentOption>[])
        _optionView(option),
    ]);
  }

  /// Chooses one value of the Agent chip's external agent options; an empty
  /// [value] returns that option to the agent's own setting.
  void chooseAgentOption(String id, String value) {
    final entry = _chosenEntry;
    if (entry == null) return;
    AgentOption? option;
    for (final candidate in entry.options ?? const <AgentOption>[]) {
      if (candidate.id == id) {
        option = candidate;
        break;
      }
    }
    if (option == null) return;
    if (value.isEmpty) {
      if (_optionChoices.remove(id) == null) return;
    } else {
      if (!option.values.any((v) => v.value == value)) return;
      if (_optionChoices[id] == value) return;
      _optionChoices[id] = value;
    }
    notifyListeners();
  }

  /// The entry the Agent chip holds, or null for Marshal's own.
  ExternalAgent? get _chosenEntry {
    final name = _agentChoice;
    return name == null ? null : _agentList[name];
  }

  /// The option a chip names: the model or the effort of the chosen external
  /// agent, when it offered one.
  AgentOption? _optionForChip(String name) {
    final entry = _chosenEntry;
    if (entry == null) return null;
    final category = switch (name) {
      'Model' => 'model',
      'Effort' => 'thought_level',
      _ => null,
    };
    if (category == null) return null;
    for (final option in entry.options ?? const <AgentOption>[]) {
      if (option.category == category) return option;
    }
    return null;
  }

  AgentOptionView _optionView(AgentOption option) {
    final chosen = _optionChoices[option.id] ?? '';
    String? currentName;
    if (chosen.isNotEmpty) {
      for (final value in option.values) {
        if (value.value == chosen) {
          currentName = value.name;
          break;
        }
      }
    }
    return AgentOptionView(
      id: option.id,
      isModel: option.category == 'model',
      name: option.name,
      currentName: currentName,
      values: List.unmodifiable([
        for (final value in option.values)
          (
            value: value.value,
            name: value.name,
            description: (value.description ?? '').trim().isEmpty
                ? null
                : value.description,
          ),
      ]),
    );
  }

  /// The label an option's chip shows: the value the person chose by its name,
  /// or the agent's own setting.
  static const _agentOwn = "The agent's own";

  /// The label of [value] among [option]'s values, or null when it is not one.
  static String? _valueName(AgentOption option, String value) {
    if (value.isEmpty) return null;
    for (final candidate in option.values) {
      if (candidate.value == value) return candidate.name;
    }
    return null;
  }

  /// The value a chip holds, with the ones the dialog speaks for: the Agent
  /// chip follows the project's default, the Model chip is the agent's own once
  /// an external agent runs, and a planning thread's mode is Ask whatever the
  /// project's defaults are.
  String _chipValue(String name) => switch (name) {
    agentChip => _choices[agentChip]!,
    'Model' when _optionForChip('Model') != null =>
      _valueName(
            _optionForChip('Model')!,
            _optionChoices[_optionForChip('Model')!.id] ?? '',
          ) ??
          _agentOwn,
    'Effort' when _optionForChip('Effort') != null =>
      _valueName(
            _optionForChip('Effort')!,
            _optionChoices[_optionForChip('Effort')!.id] ?? '',
          ) ??
          _agentOwn,
    'Model' when _marshalModels =>
      _route.model.isEmpty ? _projectDefault : _modelLabelOf(_route.model),
    'Effort' when _marshalModels =>
      _route.thinking.isEmpty ? _modelDefaultEffort : _route.thinking,
    'Model' when agentChosen => _agentOwn,
    'Permission mode' when _kind == NewWorkKind.planFirst => 'Ask',
    _ => _choices[name]!,
  };

  /// The effort levels offered for the chosen model, or for the project
  /// default's model while "The project default" is chosen. Only levels the
  /// host named for that model are offered: a model it reported none for gets
  /// only "The model default", which sends no level the daemon could refuse.
  List<String> get _effortLevels =>
      _levelsFor(_route.model.isEmpty ? _defaultModelRef : _route.model);

  List<String> _levelsFor(String ref) {
    if (ref.isEmpty) return const [];
    for (final choice in _hostModels) {
      if (choice.ref == ref && choice.thinkingLevels.isNotEmpty) {
        return choice.thinkingLevels;
      }
    }
    return const [];
  }

  /// What the menu says about each value of an agent option chip, in the
  /// agent's own words.
  Map<String, String> _chipDetails(String name) {
    if (name == agentChip) {
      // Whose each sign-in is and what it has used, where anything says.
      final words = {
        for (final entry in _agentList.keys)
          _agentValue(entry): ?accountWords(
            _agentList,
            entry,
            person: _person,
            usage: _usage,
          ),
      };
      if (words.isEmpty) return const {};
      return {marshalAgent: 'Its own models', ...words};
    }
    if (name == 'Model' && _marshalModels) {
      return {
        _projectDefault: 'The model the project defaults to',
        for (final choice in _hostModels) _modelLabel(choice): choice.provider,
      };
    }
    if (name == 'Effort' && _marshalModels) {
      return {
        _modelDefaultEffort: 'Send no effort and let the model decide',
        for (final level in _effortLevels) level: 'Ask for $level effort',
      };
    }
    final option = _optionForChip(name);
    if (option == null) return const {};
    return {
      _agentOwn: 'The agent runs its own ${name.toLowerCase()}',
      for (final value in option.values)
        value.name: (value.description ?? '').trim(),
    };
  }

  /// What a pill's tooltip says, where a chip has nothing to choose.
  String? _chipNote(String name) => switch (name) {
    agentChip when _agentsUnreadable => agentsUnreadable,
    agentChip => _notes[name],
    'Model' when _optionForChip('Model') != null => null,
    'Model' when _marshalModels => null,
    'Effort' => null,
    'Model' when agentChosen =>
      'Its models appear here after it has run an agent once, or after a '
          'test in Settings › External agents',
    'Permission mode' when _kind == NewWorkKind.planFirst => planModeNote,
    _ => _notes[name],
  };

  /// Every value the menu for [name] offers: the current one first, then what
  /// the caller declared, then what a route supplied.
  List<String> _optionsFor(String name, String value) {
    // A planning thread starts in Ask and in nothing else: the chip says so
    // and offers no menu, and the mode changes in the thread.
    if (name == 'Permission mode' && _kind == NewWorkKind.planFirst) {
      return [value];
    }
    // Marshal's own model and effort, read from the host's models: the
    // project's default first, then every model the host knows, and the
    // effort levels the chosen model advertises.
    if (name == 'Model' || name == 'Effort') {
      if (_marshalModels) {
        if (name == 'Model') {
          final chosen = _route.model.isEmpty
              ? ''
              : _modelLabelOf(_route.model);
          final seen = <String>{_projectDefault};
          if (chosen.isNotEmpty) seen.add(chosen);
          return [
            _projectDefault,
            if (chosen.isNotEmpty) chosen,
            for (final choice in _hostModels)
              if (seen.add(_modelLabel(choice))) _modelLabel(choice),
          ];
        }
        final seen = <String>{_modelDefaultEffort};
        if (_route.thinking.isNotEmpty) seen.add(_route.thinking);
        return [
          _modelDefaultEffort,
          if (_route.thinking.isNotEmpty) _route.thinking,
          for (final level in _effortLevels)
            if (seen.add(level)) level,
        ];
      }
    }
    // An external agent's own model and effort: what it offers, plus the
    // agent's own setting that sends nothing.
    if (name == 'Model' || name == 'Effort') {
      final option = _optionForChip(name);
      if (option != null) {
        return [
          _agentOwn,
          if (value != _agentOwn) value,
          for (final candidate in option.values)
            if (candidate.name != _agentOwn && candidate.name != value)
              candidate.name,
        ];
      }
      if (name == 'Model' && agentChosen) return [value];
    }
    final seen = <String>{};
    return [
      for (final option in [
        value,
        ...?_options[name],
        ...?_loaded[name],
        if (name == agentChip) ..._agentMenu,
      ])
        if (seen.add(option)) option,
    ];
  }

  /// The values the Agent chip's menu offers: Marshal's own, then every
  /// configured agent a turn could actually run on, by title.
  List<String> get _agentMenu => [
    marshalAgent,
    for (final name in _agentList.keys)
      if (_problemOf(_agentList[name]!) == null) _agentValue(name),
  ];

  /// Whether a start would run on an agent other than Marshal's own.
  bool get agentChosen => _agentChoice != null;

  /// The option choices to send with a start, in the agent's own option order.
  /// Null when the Agent chip is Marshal's own or nothing was chosen.
  Map<String, String>? get _chosenOptions {
    final entry = _chosenEntry;
    if (entry == null) return null;
    final chosen = <String, String>{
      for (final option in entry.options ?? const <AgentOption>[])
        if ((_optionChoices[option.id] ?? '').isNotEmpty)
          option.id: _optionChoices[option.id]!,
    };
    return chosen.isEmpty ? null : chosen;
  }

  /// The entry the Agent chip holds, or null for Marshal's own. It is the
  /// name an entry is stored under, not the title the chip draws.
  String? get _agentChoice {
    final value = _choices[agentChip];
    if (value == null || value == marshalAgent) return null;
    for (final name in _agentList.keys) {
      if (_agentValue(name) == value) return name;
    }
    // A default this host no longer has: the chip still names it so the note
    // and the refusal can, and Start says it is unavailable.
    if (value.endsWith(agentUnavailable)) {
      return value.substring(0, value.length - agentUnavailable.length);
    }
    return null;
  }

  /// The chip's value for the entry [name]: its title, told apart from another
  /// entry with the same title by its own name in brackets, and — for a default
  /// this host cannot run — the words that say so.
  String _agentValue(String name) {
    final entry = _agentList[name];
    if (entry == null || _problemOf(entry) != null) {
      return '${entry?.title ?? name}$agentUnavailable';
    }
    final title = entry.title;
    final shared = _agentList.values.where((o) => o.title == title).length > 1;
    return shared ? '$title ($name)' : title;
  }

  /// Why a turn on [entry] would be refused now, or null when it could run.
  static String? _problemOf(ExternalAgent entry) {
    final problem = (entry.problem ?? '').trim();
    return problem.isEmpty ? null : problem;
  }

  /// Whether the chip still holds a project default this host cannot run: an
  /// entry that is gone, or one with a problem.
  bool get _defaultUnavailable {
    final name = _projectAgent;
    if (name == null || _choices[agentChip] != _agentValue(name)) return false;
    final entry = _agentList[name];
    return entry == null || _problemOf(entry) != null;
  }

  /// The project a refused start needs D5's permission for, with the agent's
  /// title, or null.
  ({String project, String agent})? get needsPermission => _needsPermission;

  /// The agent's title, as the permission question names it.
  String get _chosenTitle {
    final name = _agentChoice;
    return name == null ? marshalAgent : (_agentList[name]?.title ?? name);
  }

  /// The agent the request names: the entry's own name, or `marshal` when
  /// Marshal was chosen over a default. It is absent while the chip still holds
  /// the project's default, so the bridge resolves that same default itself.
  String? get _agentForRequest {
    final name = _agentChoice;
    if (name == null) return _projectAgent == null ? null : marshalWire;
    return name == _projectAgent ? null : name;
  }

  /// Reads this host's configured agents, and the default the project's own
  /// settings name, beside the lists that fill the prompt.
  ///
  /// A failed read is not a failure of the composer: the chip stays on Marshal
  /// and says the agents could not be read, and a start still runs Marshal's
  /// own. Each read counts itself, so a host or project change that answers
  /// faster is the one that stands.
  Future<void> _readAgents(NewWorkRoutes routes, String project) async {
    final token = ++_agentRead;
    final read = routes.agents;
    if (read == null) {
      _agentList = const {};
      _agentsUnreadable = false;
      _projectAgent = null;
      _person = null;
      _agentChosen = false;
      _choices[agentChip] = marshalAgent;
      return;
    }
    var agents = const <String, ExternalAgent>{};
    var failed = false;
    try {
      agents = Map.unmodifiable((await read(project)).agents);
    } catch (_) {
      failed = true;
    }
    String? fallback;
    final defaultOf = routes.projectAgent;
    if (defaultOf != null) {
      try {
        fallback = await defaultOf(project);
      } catch (_) {
        fallback = null;
      }
    }
    String? person;
    try {
      person = await routes.person?.call();
    } catch (_) {
      person = null;
    }
    if (token != _agentRead || _disposed) return;
    _agentList = agents;
    _agentsUnreadable = failed;
    _projectAgent = failed ? null : fallback;
    _person = person;
    _settleAgentChip();
    // A project change starts this read without awaiting it, so the chip and
    // the note must rebuild when the answer lands.
    notifyListeners();
    // After the chips: a slow reading holds nothing back.
    final usage = routes.usage;
    if (usage == null) return;
    try {
      final answer = await usage();
      if (token != _agentRead || _disposed) return;
      _usage = answer;
      notifyListeners();
    } catch (_) {}
  }

  /// Puts the chip where the answer leaves it: on the person's own choice, or
  /// on the project's default while they have not made one — and, when that
  /// default names an agent rather than one of its accounts, on the account
  /// that belongs to the person asking.
  void _settleAgentChip() {
    String? chosen = _agentChosen ? _agentChoice : _projectAgent;
    if (!_agentChosen && chosen != null) {
      // A preferred account this host cannot run is not worth settling on:
      // keep the project's default (and its unavailable refusal, if that is
      // what is broken) instead.
      chosen = preferredRunnableAccount(_agentList, chosen, _person);
    }
    final next = chosen == null ? marshalAgent : _agentValue(chosen);
    if (_choices[agentChip] != next) _optionChoices.clear();
    _choices[agentChip] = next;
  }

  List<String> get chipNames => List.unmodifiable(_choices.keys);

  /// The issues the project's registered repo offers, once [load] has run.
  List<RepoIssue> get issues => _issueList;

  /// Whether the Issues list can be asked at all: it needs a registered repo,
  /// because an issue belongs to a remote and a project is a checkout. False
  /// means an empty [issues] list is "no repo named", not "the repo has no
  /// open issues".
  bool get issuesFromRepo => _issuesFromRepo;

  /// The prompts worth offering again.
  List<String> get recentPrompts => _recentList;

  /// The recipes that fill the prompt.
  List<Recipe> get recipes => _recipeList;

  bool get loading => _loading;

  /// What is wrong with the prompt, when Start refused it.
  ///
  /// This is the field's own error, kept apart from [failure] so it is drawn
  /// under the prompt and clears when the prompt or the kind changes, without
  /// discarding the bridge's words for a spawn that actually failed.
  String? get promptError => _promptMissing ? _promptRequired : null;

  /// The bridge's words for the last spawn, once it has failed.
  String? get failure => _failure;

  static const _promptRequired =
      'Write what it should do first, or start an Agent and tell it '
      'in its transcript.';

  /// The agent the last [start] made, if it made one.
  SpawnResult? get started => _started;

  /// Whether Start can post: a kind this phase can start, and — unless it is
  /// an agent — the prompt that kind uses as its own text.
  ///
  /// An agent's prompt is optional: it can be started with nothing to do and
  /// told what to do from its own thread, so the dialog posts a spawn with no
  /// first turn rather than asking for words before the thread exists. A work
  /// item's plan is its prompt, and "Plan first" keeps its existing prompt
  /// requirement, so those two still need one.
  bool get canStart =>
      !_kind.planned &&
      (_kind == NewWorkKind.agent || _prompt.trim().isNotEmpty) &&
      // An agent start on a host that cannot run one is refused here rather
      // than accepted and left idle: the bridge would answer 201, the first
      // prompt would be refused with no runner, and the thread would sit
      // silent. A work item and a planned run check their own routes.
      !startBlocked;

  /// Whether the prompt may be left empty, which only an agent allows. The
  /// dialog says so beside the field, and Start stays live with the box blank.
  bool get promptOptional => _kind == NewWorkKind.agent;

  /// Loads the three lists, the project menu's alternatives, and this host's
  /// agents — with the default the project's settings name — from the host the
  /// dialog starts on.
  Future<void> load() async {
    _loading = true;
    _failure = null;
    _promptMissing = false;
    notifyListeners();
    // A host chosen while these reads are in flight takes over the dialog: the
    // switch reads the new host's lists itself, so the old host's answers —
    // started after the switch, with a fresh read token — must not land on it.
    final token = _switch;
    final routes = _current;
    await _read(routes);
    if (token != _switch || _disposed) return _abandonLoad();
    await _readAgents(routes, _choices['Project']!);
    if (token != _switch || _disposed) return _abandonLoad();
    await _readModels(routes);
    if (token != _switch || _disposed) return _abandonLoad();
    final roots = await _readProjects(routes);
    if (token != _switch || _disposed) return _abandonLoad();
    _setProjectMenu(roots);
    _loading = false;
    notifyListeners();
  }

  /// Ends a load the switch's reads replaced, so the dialog is not left
  /// waiting for it.
  void _abandonLoad() {
    if (_disposed) return;
    _loading = false;
    notifyListeners();
  }

  /// Reads the host's models for a start on Marshal's own agent. A failed read
  /// leaves the Model chip the fixed pill it was rather than an empty menu.
  /// Each read counts itself, so an earlier host's slower answer cannot land
  /// on a later host's list.
  Future<void> _readModels(NewWorkRoutes routes) async {
    final token = ++_modelRead;
    final read = routes.models;
    if (read == null) {
      _hostModels = const [];
      _defaultModelRef = '';
      _modelsRead = false;
      return;
    }
    try {
      final config = await read();
      if (token != _modelRead || _disposed) return;
      _hostModels = modelChoicesOf(config);
      _defaultModelRef = config.models.default_ ?? '';
      _modelsRead = true;
    } catch (_) {
      if (token != _modelRead || _disposed) return;
      _hostModels = const [];
      _defaultModelRef = '';
      _modelsRead = false;
    }
  }

  /// Reads the host's three lists for the project the dialog would start.
  ///
  /// A route that refuses leaves an empty list, not a failed dialog: the dialog
  /// says which kind of empty it is and its other lists still load.
  Future<void> _read(NewWorkRoutes routes) async {
    try {
      final recent = await routes.recentPrompts();
      _recentList = List.unmodifiable(recent.prompts);
      _issueList = List.unmodifiable(await routes.issues(_choices['Project']!));
      _recipeList = List.unmodifiable(await routes.recipes());
    } catch (error) {
      _failure = describeFailure(error);
    }
  }

  /// The roots the host's project route lists, or null when it names none.
  ///
  /// A route that refuses is an empty list rather than a failure: the project
  /// set is an extra, not one of the three lists.
  Future<List<String>?> _readProjects(NewWorkRoutes routes) async {
    final projects = routes.projects;
    if (projects == null) return null;
    try {
      return await projects();
    } catch (_) {
      // The current project is still the chip's value.
      return const [];
    }
  }

  /// Records [roots] as the project menu's alternatives, apart from the value
  /// the chip already holds.
  void _setProjectMenu(List<String>? roots) {
    if (roots == null) return;
    _loaded['Project'] = [
      for (final root in roots)
        if (root != _choices['Project']) root,
    ];
  }

  /// Chooses the kind. A planned kind is refused here and drawn disabled:
  /// the dialog never posts something F6 has not built.
  void selectKind(NewWorkKind kind) {
    if (kind.planned || kind == _kind) return;
    _kind = kind;
    _promptMissing = false;
    notifyListeners();
  }

  /// Sets one chip to one of the values its menu offered.
  ///
  /// A value the menu does not offer is refused: the set is the whole promise
  /// of the menu, so a caller cannot set a chip to something the dialog never
  /// drew. Choosing a host switches every route the dialog reads (decision 6):
  /// the project is kept when that host lists it, and the lists are read again
  /// (decision 7) while the prompt and the kind stay as they are.
  void setChoice(String name, String value) {
    // Marshal's own model and effort, chosen from the host's models; the
    // project default and the model's own effort clear the choice.
    if ((name == 'Model' || name == 'Effort') && _marshalModels) {
      if (_chipValue(name) == value) return;
      if (!_optionsFor(name, _chipValue(name)).contains(value)) return;
      if (name == 'Model') {
        final next = value == _projectDefault
            ? ''
            : (_modelChoiceForLabel(value)?.ref ?? '');
        var thinking = _route.thinking;
        if (thinking.isNotEmpty &&
            !_levelsFor(next.isEmpty ? _defaultModelRef : next)
                .contains(thinking)) {
          thinking = '';
        }
        _route = RouteSpec(model: next, thinking: thinking);
      } else {
        _route = _route.copyWith(
          thinking: value == _modelDefaultEffort ? '' : value,
        );
      }
      _choices['Model'] = _chipValue('Model');
      notifyListeners();
      return;
    }
    // An external agent's model and effort are chosen by value, under the
    // option's own id, and "The agent's own" clears the choice.
    if (name == 'Model' || name == 'Effort') {
      final option = _optionForChip(name);
      if (option != null) {
        if (_chipValue(name) == value) return;
        if (!_optionsFor(name, _chipValue(name)).contains(value)) return;
        chooseAgentOption(
          option.id,
          value == _agentOwn
              ? ''
              : option.values.firstWhere((v) => v.name == value).value,
        );
        return;
      }
      // No agent option of this name: Marshal's own Model chip keeps the
      // declared choices below.
    }
    final current = _choices[name];
    if (current == null || current == value) return;
    if (!_optionsFor(name, current).contains(value)) return;
    // A permission mode the person picked is their answer, so a prompt that
    // reads as a request to plan no longer overrides it (task 3). A workspace
    // the person picked is theirs too: a planning thread sends it only then,
    // and the bridge decides otherwise (external agents plan 5).
    if (name == 'Permission mode') _modeChosen = true;
    if (name == 'Workspace') _workspaceChosen = true;
    if (name == agentChip) {
      // The person's own choice stands until they make another one: only a
      // chip nobody touched follows the project's default. The model and
      // effort belong to the agent they were chosen on, so another agent
      // starts on its own.
      _agentChosen = true;
      _route = const RouteSpec();
      _choices['Model'] = _projectDefault;
      if (_choices[name] != value) _optionChoices.clear();
      _choices[name] = value;
      notifyListeners();
      return;
    }
    if (name == 'Host') {
      final routes = _routes[value];
      if (routes == null) return;
      _choices[name] = value;
      _host = value;
      _route = const RouteSpec();
      _choices['Model'] = _projectDefault;
      // The old host's models no longer describe this one: a pick before the
      // new read lands must not resolve a label against them. The chips stay
      // until the answer lands, offering only the project and model defaults.
      // The read counters bump here too, not only when the new read begins:
      // the new host's read waits for its projects, lists and agents first,
      // and an earlier host's slower answer can land in that window.
      _modelRead++;
      _agentRead++;
      _hostModels = const [];
      _defaultModelRef = '';
      _issuesFromRepo = _asksRepo(routes);
      notifyListeners();
      unawaited(_switchTo(routes));
      return;
    }
    _choices[name] = value;
    if (name == 'Project') {
      // Another project has another default — and another permission — so the
      // agents are read for it as they are on a host change.
      unawaited(_readAgents(_current, value));
    }
    notifyListeners();
  }

  /// Moves the dialog to [routes]: the project it starts on, and the lists it
  /// fills the prompt with, are the new host's.
  /// Counts host switches, so a slower earlier one cannot land on top of a
  /// faster later one and leave the chips naming one host and the routes
  /// another.
  int _switch = 0;

  Future<void> _switchTo(NewWorkRoutes routes) async {
    final token = ++_switch;
    // The new host's project list decides whether the root the dialog already
    // starts on is one it can start on at all: a root it does not list is not
    // a project there, whatever the chip said before.
    final roots = await _readProjects(routes);
    if (token != _switch || _disposed) return;
    final root = _choices['Project']!;
    final kept = roots == null ? routes.project == root : roots.contains(root);
    _choices['Project'] = kept ? root : routes.project;
    _failure = null;
    _promptMissing = false;
    await _read(routes);
    if (token != _switch || _disposed) return;
    // The new host's agents and its project's default are read beside its
    // lists: a title, an entry, and a permission all belong to that host.
    await _readAgents(routes, _choices['Project']!);
    if (token != _switch || _disposed) return;
    await _readModels(routes);
    if (token != _switch || _disposed) return;
    _setProjectMenu(roots);
    notifyListeners();
  }

  /// Replaces the prompt, which an issue, a recent prompt or a recipe does.
  void prefill(String text) {
    if (_prompt == text) return;
    _prompt = text;
    if (text.trim().isNotEmpty) _promptMissing = false;
    notifyListeners();
  }

  /// Posts the spawn request and keeps what came back.
  ///
  /// The request carries only what the dialog actually knows: a base branch
  /// when one was chosen (never the placeholder for the project's own
  /// default), and the workspace choice as the `isolated` flag the bridge
  /// reads — not as a made-up workspace name.
  ///
  /// The first send is exactly once (agent-first Studio, task 3): it carries a
  /// client-generated request ID minted for this content, so pressing Send
  /// twice, or retrying after an answer that never arrived, resolves the
  /// original request to its agent rather than starting a second one. A draft
  /// that changed is different work and gets a fresh ID. The prompt is kept
  /// while the request is in flight and after it fails.
  ///
  /// "Plan first" starts a planning thread the same way an agent starts
  /// (external agents plan 5): the request carries `plan`, no mode, the prompt
  /// and the agent, and the bridge starts it in Ask and changes nothing until
  /// the person says so. A planning thread needs words to plan, so its prompt
  /// is required as a work item's is.
  Future<void> start() async {
    if (_starting) {
      // Repeat submission is disabled while a request is in flight: a second
      // one would be a second ask, and the first may yet answer.
      return;
    }
    final refusal = _agentRefusal;
    if (refusal != null) {
      // What this start would need before it can run on that agent. Said
      // before anything is sent, so a press changes nothing but the words,
      // and before the prompt check: the agent is the more fundamental fact.
      _promptMissing = false;
      _failure = refusal;
      _outcomeUnknown = false;
      notifyListeners();
      return;
    }
    if (startBlocked) {
      // The host cannot run an agent yet: nothing is sent, and the words for
      // it are the missing step's — drawn beside Start — not the prompt's,
      // because a filled prompt is not what is missing.
      _promptMissing = false;
      _failure = null;
      _outcomeUnknown = false;
      notifyListeners();
      return;
    }
    if (!canStart) {
      // An agent starts with a blank box, so this is a planning thread's first
      // turn or a work item's plan with nothing in it: say what Start needs
      // rather than returning as though a press had worked.
      _promptMissing = true;
      _failure = null;
      notifyListeners();
      return;
    }
    _promptMissing = false;
    _failure = null;
    _outcomeUnknown = false;
    notifyListeners();
    if (_kind == NewWorkKind.workItem) {
      // A work item opens the handoff review (F6 decision 9): the dialog shows
      // the sheet, and nothing is spawned here.
      return;
    }
    // A planning thread is an agent that plans (external agents plan 5): it is
    // spawned the same way, with `plan` instead of a mode.
    final planning = _kind == NewWorkKind.planFirst;
    final label = _choices['Permission mode']!;
    // A planning thread starts in Ask, which the bridge sets itself whatever
    // the project's defaults are: the request names no mode at all.
    final mode = planning ? null : _modeWire(label);
    if (!planning && mode == null) {
      // An unknown mode is surfaced, never coerced: defaulting to `act` would
      // silently start the most permissive mode there is.
      _failure = 'The bridge takes the modes act and ask, not "$label".';
      notifyListeners();
      return;
    }
    final baseBranch = _choices['Base branch'];
    final prompt = _prompt.trim();
    final project = _choices['Project']!;
    final workspace = _choices['Workspace'] == NewWorkDefaults.isolatedWorktree;
    // A prompt that asks for a plan enters discussion before implementation:
    // unless the person chose a mode themselves, the first send carries Ask,
    // where no change happens without an approval. A planning thread carries
    // no mode for the same reason, and the work item has its own handoff.
    final sendMode = planning
        ? null
        : (!_modeChosen && asksToPlan(prompt) ? 'ask' : mode);
    // A plan is started in its own worktree when the project can have one, so
    // the request settles isolation only when the person changed the chip
    // themselves; the bridge decides otherwise.
    final isolated = planning && !_workspaceChosen ? null : workspace;
    final agent = _agentForRequest;
    final agentOptions = _chosenOptions;
    // A start on Marshal's own agent carries the person's model and effort as
    // routing; an external agent answers its own options, and a start on the
    // project's default carries none.
    final routing = agentChosen ? <String, Object?>{} : _route.toJson();
    final SpawnRequest request;
    try {
      request = SpawnRequest(
        project: project,
        requestID: _requestIdFor(
          _kind,
          project,
          prompt,
          sendMode,
          baseBranch,
          isolated,
          agent,
          agentOptions,
          routing,
        ),
        // An agent started with nothing to do carries no first turn at all:
        // the route spawns it idle and its thread takes the first prompt,
        // rather than the bridge being sent an empty one to run.
        prompt: prompt.isEmpty ? null : prompt,
        // A planning thread plans the prompt and changes nothing until the
        // person says so.
        plan: planning ? true : null,
        mode: sendMode,
        baseRef: baseBranch == NewWorkDefaults.projectDefaultBranch
            ? null
            : baseBranch,
        isolated: isolated,
        // What the person chose, and nothing at all while the chip still holds
        // the project's default: the bridge resolves that same default itself,
        // so one project's setting decides what a start runs on wherever it is
        // started from.
        agent: agent,
        // Only the options a person chose on this agent: an unset option runs
        // on the agent's own setting.
        agentOptions: agentOptions == null || agentOptions.isEmpty
            ? null
            : agentOptions,
        // Marshal's own model and effort: whichever was chosen, and nothing at
        // all when neither was.
        routing: routing.isEmpty ? null : routing,
      );
    } catch (error) {
      // Building the request can fail by itself — a range the platform refuses
      // is enough — and nothing has been sent when it does. Say so: an error
      // that escaped the press instead left the screen unchanged, which reads
      // as a button that does nothing rather than a start that failed.
      _failure = _words(error);
      notifyListeners();
      return;
    }
    await _post(request, _current);
  }

  /// What this start needs before it can run on the chip's agent, or null.
  ///
  /// A default this host cannot run is refused by name, so a person is not
  /// left pressing Start on an entry that is gone. A container workspace is
  /// refused by the bridge, in its own words, and shown as the start's
  /// failure (D2).
  String? get _agentRefusal {
    if (!agentChosen) return null;
    if (_defaultUnavailable) {
      return '$_projectAgent is not available on ${_choices['Host']}. '
          'Choose another agent.';
    }
    return null;
  }

  /// Sends [request] through [routes] and keeps what came back.
  ///
  /// A refusal for D5's permission is a question, not a failure: it is kept
  /// with the request it refused, so allowing starts that same request — its
  /// ID included — rather than a new one.
  Future<void> _post(SpawnRequest request, NewWorkRoutes routes) async {
    _starting = true;
    _started = null;
    _needsPermission = null;
    _refusedRequest = null;
    _refusedRoutes = null;
    notifyListeners();
    try {
      _started = await routes.spawn(request);
    } catch (error) {
      if (_codeOf(error) == agentNotAllowed) {
        _needsPermission = (project: request.project, agent: _chosenTitle);
        _refusedRequest = request;
        _refusedRoutes = routes;
        _failure = null;
        _outcomeUnknown = false;
      } else {
        _failure = _words(error);
        // A definite rejection starts nothing, so the draft can be edited and
        // retried. Anything else — a lost answer, a timeout, a failure with no
        // code — may have started the agent, and the same ID is what resolves
        // that on the next attempt.
        _outcomeUnknown = !_definiteRejection(error);
      }
    } finally {
      _starting = false;
    }
    notifyListeners();
  }

  /// Grants D5's permission for the project the start was refused in, then
  /// sends the same request — the same content, and so the same request ID.
  ///
  /// A permission the bridge does not grant starts nothing: the failure is its
  /// own words, and the draft is kept.
  Future<void> allowAndStart() async {
    final needed = _needsPermission;
    final request = _refusedRequest;
    final routes = _refusedRoutes;
    final allow = routes?.allowAgents;
    if (needed == null || request == null || routes == null || allow == null) {
      return;
    }
    if (_starting) return;
    _failure = null;
    notifyListeners();
    try {
      await allow(needed.project);
    } catch (error) {
      // Nothing starts on a permission that was not given.
      _needsPermission = null;
      _refusedRequest = null;
      _refusedRoutes = null;
      _failure = _words(error);
      notifyListeners();
      return;
    }
    _refusedRequest = null;
    _refusedRoutes = null;
    await _post(request, routes);
  }

  /// Answers the question with no: the composer closes it and the draft stays
  /// exactly as it was.
  void declinePermission() {
    if (_needsPermission == null) return;
    _needsPermission = null;
    _refusedRequest = null;
    _refusedRoutes = null;
    notifyListeners();
  }

  /// The request ID the content it is sent with belongs to.
  ///
  /// One content, one ID: a retry of the same draft resolves the original
  /// request, and an edited draft is new work under a new ID. An ID whose
  /// attempt never reached the bridge is kept, because keeping it is what
  /// makes the retry safe.
  String _requestIdFor(
    NewWorkKind kind,
    String project,
    String prompt,
    String? mode,
    String? baseBranch,
    bool? isolated,
    String? agent,
    Map<String, String>? agentOptions,
    Map<String, Object?>? routing,
  ) {
    final content = [
      // The kind is part of the content: the same draft started as an agent
      // and as a plan is different work, so it is a different request.
      kind.name,
      project,
      prompt,
      mode ?? '',
      baseBranch ?? '',
      switch (isolated) {
        // A start that settles no isolation is neither of the two values the
        // bridge could read, so it is its own content.
        null => '',
        final value => value ? '1' : '0',
      },
      // The agent is part of the content: the same draft started on Marshal
      // and on an entry is different work, so it is a different request.
      agent ?? '',
      // The agent's options are part of the content too: the same draft on
      // the same agent with another model is different work.
      if (agentOptions != null)
        for (final entry in agentOptions.entries) '${entry.key}=${entry.value}',
      // Marshal's own chosen model and effort are part of the content too.
      if (routing != null)
        for (final entry in routing.entries)
          'routing.${entry.key}=${entry.value}',
    ].join('\u0000');
    if (_requestId == null || _requestIdContent != content) {
      _requestIdContent = content;
      _requestId = mintRequestId('studio');
    }
    return _requestId!;
  }

  /// The code a refusal carries beside its words, when the bridge sent one.
  ///
  /// A refusal's body is `{error, code}`, and the transport keeps the code
  /// typed on the failure, which is what tells one refusal from another without
  /// reading prose (factory-authoring 2 §D2).
  static String? _codeOf(Object error) {
    if (error is! BridgeFailure) return null;
    return error.code;
  }

  /// Whether a failed start was definitely refused, so nothing was created.
  ///
  /// The bridge answers a conflict — the same ID naming different work — with
  /// 409 and a code, and every other 4xx is a request it read and refused.
  /// Anything else is an outcome the Studio does not know: the answer was lost
  /// or the bridge failed after the request reached it.
  static bool _definiteRejection(Object error) =>
      error is BridgeFailure && error.status >= 400 && error.status < 500;

  /// The bridge's words for a failed start, with its code left out of the
  /// prose: `describeFailure` already prefers the body's `error`.
  static String _words(Object error) => describeFailure(error);

  /// The permission mode as the wire spells it, or null when the label is not
  /// one the bridge takes.
  static String? _modeWire(String label) => switch (label.toLowerCase()) {
    'act' => 'act',
    'ask' => 'ask',
    _ => null,
  };

  /// A sheet that closes disposes the model while [load] is still waiting on
  /// a route; the answer that lands afterwards must not notify a disposed
  /// notifier.
  bool _disposed = false;

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}
