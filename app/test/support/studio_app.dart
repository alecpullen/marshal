import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/access_model.dart';
import 'package:marshal_app/src/model/agent_registry_model.dart';
import 'package:marshal_app/src/model/agents_model.dart';
import 'package:marshal_app/src/model/audit_log_model.dart';
import 'package:marshal_app/src/model/bots_model.dart';
import 'package:marshal_app/src/model/clients_model.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/environments_model.dart';
import 'package:marshal_app/src/model/factory_review_stats_model.dart';
import 'package:marshal_app/src/model/factory_settings_model.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/general_model.dart';
import 'package:marshal_app/src/model/host_grants_model.dart';
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/thread_inspector_models.dart';
import 'package:marshal_app/src/model/library_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/models_model.dart';
import 'package:marshal_app/src/model/network_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/notifications_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/recipes_model.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/model/schedules_model.dart';
import 'package:marshal_app/src/model/secrets_model.dart';
import 'package:marshal_app/src/model/session_access_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/suggestions_model.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/usage_model.dart';
import 'package:marshal_app/src/model/watches_model.dart';
import 'package:marshal_app/src/ui/automations/automations_place.dart';
import 'package:marshal_app/src/ui/automations/bots_tab.dart';
import 'package:marshal_app/src/ui/automations/recipes_tab.dart';
import 'package:marshal_app/src/ui/automations/schedules_tab.dart';
import 'package:marshal_app/src/ui/automations/watches_tab.dart';
import 'package:marshal_app/src/ui/inspector/host.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/library_place.dart';
import 'package:marshal_app/src/ui/library/mcp_tab.dart';
import 'package:marshal_app/src/ui/library/memory_tab.dart';
import 'package:marshal_app/src/ui/library/plugins_tab.dart';
import 'package:marshal_app/src/ui/library/sessions_tab.dart';
import 'package:marshal_app/src/ui/library/skills_tab.dart';
import 'package:marshal_app/src/ui/routing/router.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';
import 'package:marshal_app/src/ui/settings/access_section.dart';
import 'package:marshal_app/src/ui/settings/agents_section.dart';
import 'package:marshal_app/src/ui/settings/audit_section.dart';
import 'package:marshal_app/src/ui/settings/connections_section.dart';
import 'package:marshal_app/src/ui/settings/environments_section.dart';
import 'package:marshal_app/src/ui/settings/factory_section.dart';
import 'package:marshal_app/src/ui/settings/general_section.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';
import 'package:marshal_app/src/ui/settings/models_section.dart';
import 'package:marshal_app/src/ui/settings/network_section.dart';
import 'package:marshal_app/src/ui/settings/notifications_section.dart';
import 'package:marshal_app/src/ui/settings/secrets_section.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';
import 'package:marshal_app/src/ui/settings/inference_section.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../model/support.dart';
import 'fake_bridge.dart';
import 'fake_services.dart';
import 'inference.dart';
import 'pulls.dart';

/// The Studio under the router the app runs it on, as `main.dart` builds it
/// (architecture.md §3): a screen pumped directly has no address to write and
/// no history the router keeps.
Widget studioRouted({
  required StudioServices services,
  required Place initialPlace,
  StartPlace? startPage,
  Brightness? brightness,
}) => EmberApp.router(
  brightness: brightness ?? Brightness.light,
  routerConfig: studioRouter(
    initial: startPage?.place ?? initialPlace,
    buildPlace: (context, place) => Studio(
      services: services,
      initialPlace: place,
      startPage: startPage,
      routed: true,
    ),
  ),
);

/// The real Studio running over the fake bridge: one local host with a
/// project, an agent, a work item and a session, and the models the shell's
/// places read, so a test can open any place and press what it draws.
///
/// It records what a press does to the outside world — the address the router
/// wrote, the clipboard writes the platform channel saw and how many requests
/// the fake bridge has had — which [PressWitness] reads beside the widget tree.
class StudioFixture {
  StudioFixture._(this.model, this.services, this._dispose);

  /// The fake bridge and the fleet built over it.
  final ModelFixture model;

  /// What the real Studio is built with.
  final StudioServices services;

  final void Function() _dispose;

  String _address = '';
  int _clipboard = 0;

  /// The address the router last wrote to the platform, or "" before one.
  String get address => _address;

  /// How many clipboard writes the platform channel has carried.
  int get clipboardWrites => _clipboard;

  /// How many requests the fake bridge has answered, across every host.
  int get requests =>
      model.bridges.values.fold<int>(0, (n, b) => n + b.requests.length);

  /// The client that reaches the local host.
  BridgeClient get client => model.clientFor('local');

  /// Starts the fixture and its models. [hosts] overrides the default host.
  static Future<StudioFixture> start(
    WidgetTester tester, {
    List<FixtureHost>? hosts,
    List<contract.Thread>? threads,
    ProjectModel Function(String host, String root)? projectFor,
  }) async {
    final fixture = (await tester.runAsync(
      () => ModelFixture.start(hosts ?? studioHosts()),
    ))!;

    await tester.runAsync(() async {
      if (threads != null) {
        fixture.bridges['local']!.reply(
          'GET',
          '/api/threads',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({
              'threads': [for (final thread in threads) thread.toJson()],
            }),
          ),
        );
      }
      fixture.serve(
        'local',
        '/api/sessions/all',
        contract.SessionIndex(
          projects: [
            contract.ProjectSessions(
              root: '/home/u/marshal',
              sessions: [
                contract.SessionRow(
                  sessionID: 'sess_1',
                  title: 'Fix the login bug',
                  updatedAt: 1763300000000,
                  messageCount: 3,
                  open: true,
                  viewers: 0,
                  busy: false,
                ),
              ],
            ),
          ],
        ).toJson(),
      );
      fixture.serve('local', '/api/pulls', {
        'pulls': [
          pullView(number: 131, host: 'local', agentID: 'a-1').record.toJson(),
        ],
      });
      await fixture.refresh();
    });

    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    final pullsStore = PullsStore(fixture.registry, fixture.store);

    final pulls = PullsModel(pullsStore, client: fixture.clientFor);
    await tester.runAsync(() async {
      await factory.refresh('local');
      await pullsStore.refresh('local');
    });

    final places = _HostPlaces(fixture);
    final talks = threads == null
        ? null
        : TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    final services = fakeServices(
      store: fixture.store,
      inbox: inbox,
      factory: factory,
      pulls: pulls,
      talks: talks,
      // The shell owns (and disposes) one queue model per host per window.
      queueFor: (host) => QueueModel(
        fixture.registry,
        factory,
        host: host,
        now: fixture.clock.now,
      ),
      threadStore: (thread) => StackStore.seeded(
        contract.StackSnapshot(
          sessionID: thread.id,
          rev: 0,
          roots: const [],
          nodes: const [],
        ),
      ),
      // As main.dart wires it: a thread's inspector panel, so its review head
      // can open Changes.
      inspectorFor: (host, thread, subagentId) {
        final models = ThreadInspectorModels(
          fixture.clientFor(host),
          agentId: thread.id,
          sessionId: thread.id,
          root: thread.project,
          subagentId: subagentId,
        );
        return ThreadInspector(
          state: InspectorState(kind: thread.kind),
          body: (tab) => inspectorBody(models, tab),
          start: models.start,
          files: () => models.files.knownFiles,
          dispose: models.dispose,
        );
      },
      newWorkFor: (host, root) => NewWorkModel.forProject(
        project(root),
        fixture.clientFor(host),
        host: host,
      ),
      marshalFor: (host) => places.marshalFor(host),
      automationsFor: places.automations,
      libraryFor: places.library,
      settingsFor: places.settings,
      projectFor: projectFor,
      readPreference: (key) => null,
      writePreference: (key, value) {},
    );

    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    late final StudioFixture studio;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      if (call.method == 'routeInformationUpdated') {
        final args = call.arguments;
        if (args is Map && args['uri'] is String) {
          studio._address = args['uri'] as String;
        }
      }
      return null;
    });
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') studio._clipboard++;
      return null;
    });

    studio = StudioFixture._(fixture, services, () {
      messenger.setMockMethodCallHandler(SystemChannels.navigation, null);
      messenger.setMockMethodCallHandler(SystemChannels.platform, null);
      talks?.dispose();
      places.dispose();
      factory.dispose();
      inbox.dispose();
      pulls.dispose();
      pullsStore.dispose();
    });
    return studio;
  }

  /// Stops the platform handlers and disposes the models.
  void dispose() => _dispose();
}

/// The places the shell builds per host — Automations, Library, Settings and
/// Marshal — wired to real models over the fixture's client, as `main.dart`
/// wires them, so the screens they draw are the app's screens.
class _HostPlaces {
  _HostPlaces(this.fixture);

  final ModelFixture fixture;
  final _automations = <String, _Automations>{};
  final _library = <String, _Library>{};
  final _settings = <String, _Settings>{};

  List<String> _rootsOf(String host) => [
    for (final project in fixture.store.projects(host: host)) project.root,
  ];

  List<GrantProject> _grantsOf(String host) => [
    for (final project in fixture.store.projects(host: host))
      if (project.mcpProjectID case final id? when id.isNotEmpty)
        (root: project.root, id: id),
  ];

  /// The Marshal place owns (and disposes) the model its host builds, so a
  /// fresh one is the fixture's to hand each time, never one it keeps.
  MarshalModel marshalFor(String host) => MarshalModel.forClient(
    host,
    fixture.clientFor(host),
    read: (_) => null,
    save: (_, _) {},
    targets: () async => const [],
    now: fixture.clock.now,
  );

  Widget? automations(String host, int section, StateKind? state) {
    final models = _automations.putIfAbsent(
      host,
      () => _Automations(
        fixture.clientFor(host),
        host,
        fixture.clock.now(),
        _rootsOf(host),
      ),
    );
    models.ensureLoaded();
    return AutomationsPlace(
      bots: (tabs, state) =>
          BotsTab(model: models.bots, tabs: tabs, state: state),
      schedules: (tabs, state) => SchedulesTab(
        model: models.schedules,
        tabs: tabs,
        state: state,
        projects: _rootsOf(host),
        recipes: models.recipes,
      ),
      watches: (tabs, state) =>
          WatchesTab(model: models.watches, tabs: tabs, state: state),
      recipes: (tabs, state) =>
          RecipesTab(model: models.recipes, tabs: tabs, state: state),
      tab: section,
      state: state,
    );
  }

  Widget? library(String host, int section, StateKind? state) {
    final models = _library.putIfAbsent(
      host,
      () => _Library(fixture.clientFor(host), _grantsOf(host)),
    );
    models.ensureLoaded();
    final project = _rootsOf(host).firstOrNull ?? '';
    return LibraryPlace(
      skills: (tabs, state) =>
          SkillsTab(model: models.skills, tabs: tabs, state: state),
      plugins: (tabs, state) =>
          PluginsTab(model: models.plugins, tabs: tabs, state: state),
      mcp: (tabs, state) =>
          McpTab(model: models.clients, tabs: tabs, state: state),
      memory: (tabs, state) => MemoryTab(
        model: models.memoryOf(project, fixture.clock.now()),
        tabs: tabs,
        state: state,
        projects: _rootsOf(host),
        project: project,
        modelFor: (root) => models.memoryOf(root, fixture.clock.now()),
        suggestions: models.suggestionsOf(project, fixture.clock.now()),
        suggestionsFor: (root) =>
            models.suggestionsOf(root, fixture.clock.now()),
      ),
      sessions: (tabs, state) =>
          SessionsTab(model: models.sessions, tabs: tabs, state: state),
      tab: section,
      state: state,
    );
  }

  Widget? settings(String host, int section, StateKind? state) {
    final models = _settings.putIfAbsent(
      host,
      () => _Settings(
        fixture.clientFor(host),
        host,
        fixture.store,
        fixture.clock.now,
      ),
    );
    models.ensureLoaded();
    return SettingsPlace(
      preferences: models.preferences,
      index: section,
      state: state,
      sections: {
        SettingsSectionKind.hosts: (state) => HostsSection(
          model: models.hosts,
          state: state,
          now: fixture.clock.now(),
        ),
        SettingsSectionKind.environments: (state) =>
            EnvironmentsSection(model: models.environments, state: state),
        SettingsSectionKind.connections: (state) =>
            ConnectionsSection(model: models.connections, state: state),
        SettingsSectionKind.models: (state) =>
            ModelsSection(model: models.models, state: state, host: host),
        SettingsSectionKind.agents: (state) => AgentsSection(
          model: models.agents,
          registry: models.registry,
          state: state,
        ),
        SettingsSectionKind.secrets: (state) =>
            SecretsSection(model: models.secrets, state: state),
        SettingsSectionKind.network: (state) =>
            NetworkSection(model: models.network, state: state),
        SettingsSectionKind.inference: (state) => InferenceSection(
          model: inferenceFixture(fixture.clock.now()),
          usage: models.usage,
          order: orderFixture(),
          host: host,
          state: state,
        ),
        SettingsSectionKind.notifications: (state) =>
            NotificationsSection(model: models.notifications, state: state),
        SettingsSectionKind.access: (state) =>
            AccessSection(model: models.access, state: state),
        SettingsSectionKind.factory: (state) => FactorySection(
          model: models.factory,
          reviewStats: models.reviewStats,
          grants: models.grants,
          state: state,
        ),
        SettingsSectionKind.audit: (state) =>
            AuditSection(model: models.audit, state: state),
        SettingsSectionKind.general: (state) =>
            GeneralSection(model: models.general, state: state),
      },
    );
  }

  void dispose() {
    for (final set in _automations.values) {
      set.dispose();
    }
    for (final set in _library.values) {
      set.dispose();
    }
    for (final set in _settings.values) {
      set.dispose();
    }
  }
}

class _Automations {
  _Automations(
    BridgeClient client,
    String host,
    DateTime now,
    List<String> projects,
  ) : bots = BotsModel(client, projects: projects, now: now),
      schedules = SchedulesModel(client),
      watches = WatchesModel(client, host: host, now: now),
      recipes = RecipesModel(client, projects: projects);

  final BotsModel bots;
  final SchedulesModel schedules;
  final WatchesModel watches;
  final RecipesModel recipes;
  var _loaded = false;

  void ensureLoaded() {
    if (_loaded) return;
    _loaded = true;
    unawaited(bots.load());
    unawaited(schedules.load());
    unawaited(watches.load());
    unawaited(recipes.load());
  }

  void dispose() {
    bots.dispose();
    schedules.dispose();
    watches.dispose();
    recipes.dispose();
  }
}

class _Library {
  _Library(BridgeClient client, List<GrantProject> projects)
    : skills = SkillsModel(client, scope: 'global'),
      plugins = PluginsModel(client, scope: 'global'),
      clients = ClientsModel(client, projects: projects),
      sessions = SessionAccessModel(client) {
    _client = client;
  }

  late final BridgeClient _client;
  final SkillsModel skills;
  final PluginsModel plugins;
  final ClientsModel clients;
  final SessionAccessModel sessions;
  final _memory = <String, MemoryModel>{};
  final _suggestions = <String, SuggestionsModel>{};
  var _loaded = false;

  MemoryModel memoryOf(String project, DateTime now) =>
      _memory.putIfAbsent(project, () {
        final model = MemoryModel(_client, project: project);
        unawaited(model.load());
        return model;
      });

  SuggestionsModel suggestionsOf(String project, DateTime now) =>
      _suggestions.putIfAbsent(project, () {
        final model = SuggestionsModel(client: _client, project: project);
        unawaited(model.load());
        return model;
      });

  void ensureLoaded() {
    if (_loaded) return;
    _loaded = true;
    unawaited(skills.load());
    unawaited(plugins.load());
    unawaited(clients.load());
    unawaited(sessions.load());
  }

  void dispose() {
    skills.dispose();
    plugins.dispose();
    clients.dispose();
    sessions.dispose();
    for (final model in _memory.values) {
      model.dispose();
    }
    for (final model in _suggestions.values) {
      model.dispose();
    }
  }
}

class _Settings {
  _Settings(
    BridgeClient client,
    String host,
    FleetStore store,
    DateTime Function() clock,
  ) : preferences = GeneralPreferences(),
      hosts = HostsModel(() => store.hosts, fleet: store),
      environments = EnvironmentsModel(client),
      connections = ConnectionsModel(client, host: host),
      models = ModelsModel(client),
      secrets = SecretsModel(client),
      network = NetworkModel(client, now: clock),
      usage = UsageModel(client, now: clock),
      notifications = NotificationsModel(client, host: host),
      access = AccessModel(client),
      agents = AgentsModel(client),
      audit = AuditLogModel(client, now: clock),
      factory = FactorySettingsModel(client),
      reviewStats = FactoryReviewStatsModel(client),
      grants = HostGrantsModel(client),
      general = GeneralModel(
        preferences: GeneralPreferences(),
        daemonReader: client.daemon,
      ) {
    registry = AgentRegistryModel(client, agents: agents);
  }

  final GeneralPreferences preferences;
  final HostsModel hosts;
  final EnvironmentsModel environments;
  final ConnectionsModel connections;
  final ModelsModel models;
  final SecretsModel secrets;
  final NetworkModel network;
  final UsageModel usage;
  final NotificationsModel notifications;
  final AccessModel access;
  final AgentsModel agents;
  final AuditLogModel audit;
  final FactorySettingsModel factory;
  final FactoryReviewStatsModel reviewStats;
  final HostGrantsModel grants;
  final GeneralModel general;
  late final AgentRegistryModel registry;
  var _loaded = false;

  void ensureLoaded() {
    if (_loaded) return;
    _loaded = true;
    unawaited(hosts.load());
    unawaited(environments.load());
    unawaited(connections.load());
    unawaited(models.load());
    unawaited(secrets.load());
    unawaited(network.load());
    unawaited(usage.load());
    unawaited(notifications.load());
    unawaited(access.load());
    unawaited(agents.load());
    unawaited(audit.load());
    unawaited(general.load());
  }

  void dispose() {
    hosts.dispose();
    environments.dispose();
    connections.dispose();
    models.dispose();
    secrets.dispose();
    network.dispose();
    usage.dispose();
    notifications.dispose();
    access.dispose();
    agents.dispose();
    audit.dispose();
    factory.dispose();
    reviewStats.dispose();
    grants.dispose();
    general.dispose();
    registry.dispose();
  }
}

/// The one host the Studio fixture serves: a project, an agent, one work item
/// and one session, so every place has something to draw.
List<FixtureHost> studioHosts() => [
  FixtureHost(
    name: 'local',
    projects: [project('/home/u/marshal')],
    agents: [
      agent(
        id: 'a-1',
        project: '/home/u/marshal',
        name: 'Reliable session recovery',
        lastActive: DateTime.utc(2026, 11, 17, 11, 52),
      ),
    ],
    factoryItems: [
      factoryItem(
        id: 'item-1',
        title: 'Quiet capture mode',
        project: '/home/u/marshal',
        state: 'implementing',
      ),
    ],
  ),
];
