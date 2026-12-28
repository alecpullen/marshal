import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/setup_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

/// The store is the one writer of fleet state (F2 decision 6): it holds what
/// each host's snapshot said, applies the stream's deltas to it, and keeps a
/// host's rows when it stops answering.
void main() {
  /// One provider, as GET /api/models reports it.
  const provider = ProviderView(
    type: 'ollama',
    baseURL: 'http://127.0.0.1:11434',
    toolCalling: true,
    hasKey: false,
    keySource: 'none',
  );

  /// A host's models, as GET /api/models answers them.
  ModelsConfig models({
    Map<String, ProviderView> providers = const {'local': provider},
    String defaultSlot = '',
  }) => ModelsConfig(
    providers: providers,
    models: ModelSlots(default_: defaultSlot),
    overrides: const {},
    discovered: const {},
    customAgents: const [],
    budgets: const Budgets(
      dailyUSD: 0,
      perAgentUSD: 0,
      onDailyCap: 'pause',
      onAgentCap: 'pause',
    ),
  );

  BudgetReport report({double spent = 1.5}) => BudgetReport(
    budgets: const Budgets(
      dailyUSD: 10,
      perAgentUSD: 2,
      onDailyCap: 'pause',
      onAgentCap: 'pause',
    ),
    daily: BudgetDaily(day: '2026-11-17', spentUSD: spent, blocked: false),
    agents: const [],
    loaded: true,
  );

  /// One session row as a test writes one.
  SessionRow sessionRow(String id) => SessionRow(
    sessionID: id,
    title: 'Fix the login bug',
    updatedAt: 1763300000000,
    messageCount: 3,
    open: true,
    viewers: 1,
    busy: false,
  );

  /// One project's sessions as the index carries them.
  ProjectSessions group(String root, List<SessionRow> rows, {String? error}) =>
      ProjectSessions(root: root, sessions: rows, error: error);

  Future<ModelFixture> fixtureWith({
    List<AgentStatus>? agents,
    List<ProjectStatus>? projects,
    List<InboxItem>? queue,
    BudgetReport? budget,
  }) => ModelFixture.start([
    FixtureHost(
      name: 'local',
      agents:
          agents ??
          [agent(id: 'a-1', status: AgentState.agentRunning, activity: 'Idle')],
      projects: projects ?? [project('/home/u/alpha')],
      queue:
          queue ??
          [
            InboxItem(
              kind: InboxItemKind.inboxItemAgent,
              agentID: 'a-1',
              at: '2026-11-17T04:00:00Z',
            ),
          ],
      budget: budget ?? report(),
    ),
  ]);

  test('the identity is read once for the whole app', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.bridges['local']!.reply(
      'GET',
      '/api/identity',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body:
            '{"actor":{"kind":"user","name":"sam@example.com"},'
            '"configured":true,"trusted":true}',
      ),
    );

    expect(await fixture.store.person('local'), 'sam@example.com');
    expect(await fixture.store.person('local'), 'sam@example.com');
    final reads = fixture
        .requests('local')
        .where((request) => request.uri == '/api/identity');
    expect(reads, hasLength(1));
  });

  test('a host that changed reach reads its caller identity again', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    fixture.bridges['local']!.reply(
      'GET',
      '/api/identity',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body:
            '{"actor":{"kind":"user","name":"sam@example.com"},'
            '"configured":true,"trusted":true}',
      ),
    );
    expect(await fixture.store.person('local'), 'sam@example.com');

    // The host drops and comes back behind a daemon that answers as someone
    // else: the cached answer was for the host that went away.
    await fixture.frames['local']!.end();
    fixture.clock.advance(const Duration(milliseconds: 500));
    await eventually(
      () => fixture.store.reach('local') == HostReach.unreachable,
    );
    fixture.bridges['local']!.reply(
      'GET',
      '/api/identity',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body:
            '{"actor":{"kind":"user","name":"bob@example.com"},'
            '"configured":true,"trusted":true}',
      ),
    );
    fixture.frames['local']!
      ..reopen()
      ..write(': hb\n\n');
    fixture.clock.advance(const Duration(seconds: 2));
    await eventually(() => fixture.store.reach('local') == HostReach.live);

    expect(await fixture.store.person('local'), 'bob@example.com');
    final reads = fixture
        .requests('local')
        .where((request) => request.uri == '/api/identity');
    expect(reads, hasLength(2));
  });

  test('a forgotten host does not keep its caller identity', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.bridges['local']!.reply(
      'GET',
      '/api/identity',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body:
            '{"actor":{"kind":"user","name":"sam@example.com"},'
            '"configured":true,"trusted":true}',
      ),
    );
    expect(await fixture.store.person('local'), 'sam@example.com');

    // The host is forgotten and later listed again as a fresh one, now
    // answering as someone else.
    await fixture.frames['local']!.end();
    fixture.frames['local']!.reopen();
    fixture.registry.forget('local');
    await settle();
    fixture.bridges['local']!.reply(
      'GET',
      '/api/identity',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body:
            '{"actor":{"kind":"user","name":"bob@example.com"},'
            '"configured":true,"trusted":true}',
      ),
    );
    await fixture.registry.discover();
    await eventually(
      () => fixture.store.agents(host: 'local').isNotEmpty,
      reason: 'a host listed again is read afresh',
    );
    expect(await fixture.store.person('local'), 'bob@example.com');
  });

  test('snapshot populates', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    expect([for (final a in fixture.store.agents()) a.id], ['a-1']);
    expect(
      [for (final p in fixture.store.projects()) p.root],
      ['/home/u/alpha'],
    );
    expect(fixture.store.inbox(), hasLength(1));
    expect(fixture.store.inbox().single.agentID, 'a-1');
    expect(fixture.store.budgets('local')?.daily.spentUSD, 1.5);
    expect(fixture.store.failure('local'), isNull);
    // One read per route: the rows and the queue describe the same moment.
    expect(
      [
        for (final request in fixture.requests('local'))
          if (request.uri.startsWith('/api/')) request.uri,
      ],
      containsAll([
        '/api/agents',
        '/api/projects',
        '/api/inbox',
        '/api/budgets',
      ]),
    );
  });

  test(
    'hasRead is false until a snapshot comes back, answered or failed',
    () async {
      final fixture = await fixtureWith();
      expect(fixture.store.hasRead('local'), isFalse);
      await fixture.refresh();
      expect(fixture.store.hasRead('local'), isTrue);

      final failed = await ModelFixture.start([
        const FixtureHost(name: 'local'),
      ]);
      failed.fail('local', '/api/agents');
      expect(failed.store.hasRead('local'), isFalse);
      await failed.refresh();
      expect(failed.store.failure('local'), isNotNull);
      expect(
        failed.store.hasRead('local'),
        isTrue,
        reason: 'a failed read still came back',
      );
    },
  );

  test('hasRead never goes back to false when the host is forgotten', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.hasRead('local'), isTrue);

    fixture.registry.forget('local');
    expect(
      fixture.store.hasRead('local'),
      isTrue,
      reason: 'the store read the host once and does not forget that',
    );
    expect(fixture.store.awaitsRead('local'), isFalse);
  });

  test('a host the fleet does not list awaits no read', () async {
    final fixture = await fixtureWith();
    expect(
      fixture.store.awaitsRead('local'),
      isTrue,
      reason: 'the host is listed and nothing has come back yet',
    );
    expect(
      fixture.store.awaitsRead('ghost'),
      isFalse,
      reason: 'no owner will ever read a host the fleet does not list',
    );

    await fixture.refresh();
    expect(fixture.store.awaitsRead('local'), isFalse);
  });

  test('a host awaits a read until discovery rules it out', () async {
    final completer = Completer<List<HostSpec>>();
    final registry = HostRegistry(discovery: () => completer.future);
    final store = FleetStore(registry);
    addTearDown(() {
      store.dispose();
      registry.dispose();
    });
    expect(
      store.awaitsRead('local'),
      isTrue,
      reason: 'before discovery answers, the host may still be listed',
    );

    completer.complete(const []);
    await registry.discover();
    expect(
      store.awaitsRead('local'),
      isFalse,
      reason: 'discovery listed no host of that name, so nothing will read it',
    );
  });

  test('a discovery that fails stops the wait and tells listeners', () async {
    final registry = HostRegistry(
      discovery: () async => throw StateError('marshal is not executable'),
    );
    final store = FleetStore(registry);
    addTearDown(() {
      store.dispose();
      registry.dispose();
    });
    var told = 0;
    store.addListener(() => told++);
    expect(
      store.awaitsRead('local'),
      isTrue,
      reason: 'before discovery answers, the host may still be listed',
    );

    await expectLater(registry.discover(), throwsStateError);
    expect(registry.discovered, isTrue);
    expect(
      store.awaitsRead('local'),
      isFalse,
      reason: 'a failed discovery has answered: nothing more will read it',
    );
    expect(told, greaterThan(0), reason: 'the page listening is rebuilt');
  });

  test('a refresh reads the models beside the snapshot', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        models: models(defaultSlot: 'local/qwen3-8b'),
      ),
    ]);
    await fixture.refresh();

    expect(fixture.store.modelsAnswered('local'), isTrue);
    expect(fixture.store.models('local')?.models.default_, 'local/qwen3-8b');
    expect([
      for (final request in fixture.requests('local'))
        if (request.uri == '/api/models') request.uri,
    ], isNotEmpty);
    // Everything a first agent needs is there, so no step is missing.
    final setup = fixture.store.setup('local');
    expect(setup.missing, isEmpty);
    expect(setup.canStart, isTrue);
  });

  test('a failed models read leaves the host unreached', () async {
    // The route answers 404 on a bridge that does not serve it.
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    await fixture.refresh();

    final setup = fixture.store.setup('local');
    // Not "connect a provider": the host did not answer the question, and
    // sending a person to Connections would be sending them to fix nothing.
    expect(setup.missing, [SetupStep.reachable]);
    expect(setup.wordsFor(SetupStep.reachable), 'local did not answer.');
    expect(setup.canStart, isFalse);
  });

  test('a later failed read does not keep a host ready', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        models: models(defaultSlot: 'local/qwen3-8b'),
      ),
    ]);
    await fixture.refresh();
    expect(fixture.store.setup('local').canStart, isTrue);

    // The held document is still the last answer, but it is not an answer
    // now: a start is not promised on it.
    fixture.fail('local', '/api/models');
    await fixture.refresh();
    expect(fixture.store.models('local'), isNotNull);
    expect(fixture.store.setup('local').canStart, isFalse);
    expect(fixture.store.setup('local').missing, [SetupStep.reachable]);
  });

  test('an unfinished host is listed until it is ready', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        models: models(),
      ),
    ]);
    await fixture.refresh();

    expect([for (final setup in fixture.store.setups) setup.host], ['local']);
    expect(fixture.store.setups.single.missing, [SetupStep.model]);
  });

  test('a host that was ready does not bring the card back', () async {
    final written = <String, String>{};
    final fixture = await ModelFixture.start(
      [
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          models: models(defaultSlot: 'local/qwen3-8b'),
        ),
      ],
      setupMemory: SetupMemory(
        read: (key) => written[key],
        write: (key, value) => written[key] = value,
      ),
    );
    await fixture.refresh();

    // Everything was done once, so it is remembered and nothing is listed.
    expect(written[FleetStore.setupDoneKey('local')], '1');
    expect(fixture.store.setupWasDone('local'), isTrue);
    expect(fixture.store.setups, isEmpty);

    // The provider goes away afterwards: the step is said where it occurs
    // (Start, Models and routing), not by a first-run card.
    fixture.serve('local', '/api/models', models(providers: const {}).toJson());
    await fixture.refresh();
    expect(fixture.store.setup('local').missing, contains(SetupStep.provider));
    expect(fixture.store.setups, isEmpty);
  });

  /// The host's external agents, as GET /api/external-agents answers them: one
  /// entry, and the projects permitted to run it.
  ExternalAgents agents({
    String problem = '',
    List<String> projects = const ['/home/u/alpha'],
  }) => ExternalAgents(
    agents: {
      'goose': ExternalAgent(
        command: 'goose',
        title: 'Goose',
        problem: problem.isEmpty ? null : problem,
        plans: false,
      ),
    },
    detected: const [],
    projects: projects,
    keyStore: 'keychain',
  );

  /// The project's settings document, naming the agent a person's own start
  /// uses there.
  Map<String, Object?> settings(String agent) =>
      ProjectSettings(agent: agent, intake: const ProjectIntake()).toJson();

  test('a host whose start runs on an external agent can start', () async {
    final written = <String, String>{};
    final fixture = await ModelFixture.start(
      [
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          // No provider and no default: on Marshal's own nothing could run.
          models: models(providers: const {}),
        ),
      ],
      setupMemory: SetupMemory(
        read: (key) => written[key],
        write: (key, value) => written[key] = value,
      ),
    );
    // But the project may run on a configured agent, and names it as its own
    // start's — so a start there needs neither a provider nor a model slot.
    fixture
      ..serve('local', '/api/external-agents', agents().toJson())
      ..serve('local', '/api/projects/settings', settings('goose'));
    await fixture.refresh();

    final setup = fixture.store.setup('local');
    expect(setup.externalAgent, isTrue);
    expect(setup.canStart, isTrue);
    // The card and Start agree: the steps a working agent makes unnecessary
    // are not listed, and — the host already listing a project — nothing is
    // left, so it is remembered as set up and the card leaves.
    expect(setup.missing, isEmpty);
    expect(fixture.store.setups, isEmpty);
    expect(written[FleetStore.setupDoneKey('local')], '1');
  });

  test('an agent with a problem does not make a host ready', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        models: models(providers: const {}),
      ),
    ]);
    fixture
      ..serve(
        'local',
        '/api/external-agents',
        agents(problem: 'the program is not installed').toJson(),
      )
      ..serve('local', '/api/projects/settings', settings('goose'));
    await fixture.refresh();

    final setup = fixture.store.setup('local');
    expect(setup.externalAgent, isFalse);
    expect(setup.missing, contains(SetupStep.provider));
  });

  test(
    'a project no one permitted is not one a start uses an agent in',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          models: models(providers: const {}),
        ),
      ]);
      // The entry is configured, and the project names it, but the project is
      // not among those permitted to run one (D5).
      fixture
        ..serve(
          'local',
          '/api/external-agents',
          agents(projects: const []).toJson(),
        )
        ..serve('local', '/api/projects/settings', settings('goose'));
      await fixture.refresh();

      expect(fixture.store.setup('local').externalAgent, isFalse);
    },
  );

  test(
    'a host with a provider and a default does not read its agents',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          models: models(defaultSlot: 'local/qwen3-8b'),
        ),
      ]);
      await fixture.refresh();

      expect(fixture.store.setup('local').canStart, isTrue);
      // The rule can only turn a "no" into a "yes", so a host that can already
      // start on Marshal's own pays nothing for it.
      expect([
        for (final request in fixture.requests('local'))
          if (request.uri == '/api/external-agents') request.uri,
      ], isEmpty);
    },
  );

  test('the first stream line starts one concurrent snapshot', () async {
    final fixture = await fixtureWith();
    fixture.serve('local', '/api/agents', [
      agent().toJson(),
    ], delay: const Duration(milliseconds: 400));
    fixture.frames['local']!.write(': connected\n\n');

    const routes = {
      '/api/agents',
      '/api/projects',
      '/api/inbox',
      '/api/budgets',
      '/api/sessions/all',
    };
    List<String> snapshotRoutes() => [
      for (final request in fixture.requests('local'))
        if (routes.contains(request.uri)) request.uri,
    ];
    await eventually(() => snapshotRoutes().toSet().containsAll(routes));
    expect(
      fixture.store.agents(),
      isEmpty,
      reason: 'agents are still in flight',
    );

    await eventually(() => fixture.store.agents().isNotEmpty);
    expect(snapshotRoutes(), unorderedEquals(routes));
  });

  test('a silent stream does not block the HTTP snapshot', () async {
    final fixture = await fixtureWith();
    await eventually(() => fixture.store.agents().isNotEmpty);
    expect(fixture.store.reach('local'), HostReach.connecting);
    expect(
      fixture
          .requests('local')
          .where((request) => request.uri == '/api/agents'),
      hasLength(1),
    );
  });

  test('an activity delta says what the agent is doing', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'activity',
      'sessionId': 'a-1',
      'activity': 'Running the tests',
    });
    await eventually(
      () => fixture.store.agents().single.activity == 'Running the tests',
    );
    expect(fixture.store.agents().single.status, AgentState.agentRunning);
  });

  test('a telemetry delta carries the context and the changed files', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'telemetry',
      'sessionId': 'a-1',
      'contextPct': 42,
      'changedFiles': 3,
    });
    await eventually(() => fixture.store.agents().single.contextPct == 42);

    final agent = fixture.store.agents().single;
    expect(agent.changedFiles, 3);
  });

  test('a todos delta replaces the agent’s todo summary whole', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.agents().single.todosTotal, isNull);

    fixture.delta('local', {
      'kind': 'todos',
      'sessionId': 'a-1',
      'todosDone': 3,
      'todosTotal': 7,
      'todoCurrent': 'Write the failing test',
    });
    await eventually(() => fixture.store.agents().single.todosTotal == 7);
    var agent = fixture.store.agents().single;
    expect(agent.todosDone, 3);
    expect(agent.todoCurrent, 'Write the failing test');

    // A telemetry delta that carries the summary replaces it too; one that
    // does not leaves it alone.
    fixture.delta('local', {
      'kind': 'telemetry',
      'sessionId': 'a-1',
      'contextPct': 50,
    });
    await eventually(() => fixture.store.agents().single.contextPct == 50);
    expect(fixture.store.agents().single.todosTotal, 7);

    // A cleared list reports a zero total and no current todo.
    fixture.delta('local', {
      'kind': 'todos',
      'sessionId': 'a-1',
      'todosDone': 0,
      'todosTotal': 0,
    });
    await eventually(() => fixture.store.agents().single.todosTotal == 0);
    agent = fixture.store.agents().single;
    expect(agent.todosDone, 0);
    expect(agent.todoCurrent, '');
  });

  test('a route delta replaces the agent’s route whole', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.agents().single.model, isNull);

    fixture.delta('local', {
      'kind': 'route',
      'sessionId': 'a-1',
      'model': 'deepseek-v4.1-flash:1017',
      'provider': 'ollama-cloud',
      'preset': 'ollama-cloud/deepseek-v4.1-flash:1017',
    });
    await eventually(() => fixture.store.agents().single.model != null);
    var agent = fixture.store.agents().single;
    expect(agent.provider, 'ollama-cloud');
    expect(agent.preset, 'ollama-cloud/deepseek-v4.1-flash:1017');

    // A resume on another route: the preset the new route lacks is cleared.
    fixture.delta('local', {
      'kind': 'route',
      'sessionId': 'a-1',
      'model': 'gpt-x',
      'provider': 'openai',
    });
    await eventually(() => fixture.store.agents().single.model == 'gpt-x');
    agent = fixture.store.agents().single;
    expect(agent.provider, 'openai');
    expect(agent.preset, '');

    // A delta that names no model changes nothing.
    fixture.delta('local', {
      'kind': 'telemetry',
      'sessionId': 'a-1',
      'contextPct': 61,
    });
    await eventually(() => fixture.store.agents().single.contextPct == 61);
    expect(fixture.store.agents().single.model, 'gpt-x');
  });

  test('a subagents delta replaces the agent’s children whole', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.agents().single.subagents, isNull);

    fixture.delta('local', {
      'kind': 'subagents',
      'sessionId': 'a-1',
      'subagents': [
        {
          'id': 3,
          'label': 'scout',
          'status': 'running',
          'model': 'm',
          'provider': 'ollama-cloud',
          'headline': 'Reading the config.',
          'drillable': true,
          'mode': 'worktree',
          'integration': 'ready',
        },
        {'id': 4, 'label': 'reviewer', 'status': 'done'},
      ],
    });
    await eventually(() => fixture.store.agents().single.subagents != null);

    var agent = fixture.store.agents().single;
    expect([for (final c in agent.subagents!) c.id], [3, 4]);
    expect(agent.subagents!.first.label, 'scout');
    expect(agent.subagents!.first.status, 'running');
    expect(agent.subagents!.first.headline, 'Reading the config.');
    expect(agent.subagents!.first.drillable, isTrue);
    expect(agent.subagents!.first.mode, 'worktree');
    expect(agent.subagents!.first.integration, 'ready');

    // The whole list travels, so a child the new report does not name is gone.
    fixture.delta('local', {
      'kind': 'subagents',
      'sessionId': 'a-1',
      'subagents': [
        {
          'id': 3,
          'label': 'scout',
          'status': 'running',
          'headline': 'Running the tests.',
        },
      ],
    });
    await eventually(
      () =>
          fixture.store.agents().single.subagents?.first.headline ==
          'Running the tests.',
    );
    agent = fixture.store.agents().single;
    expect([for (final c in agent.subagents!) c.id], [3]);

    // A "subagents" delta with no list is the session reporting none: the row
    // drops the children it showed rather than keeping a stale card.
    fixture.delta('local', {'kind': 'subagents', 'sessionId': 'a-1'});
    await eventually(
      () => fixture.store.agents().single.subagents?.isEmpty ?? false,
    );
    expect(fixture.store.agents().single.subagents, isEmpty);
  });

  test('the child counts summarise the list by status', () {
    WorkerSubagent child(String status, int id) =>
        WorkerSubagent(id: id, status: status);

    final counts = WorkerSubagentCounts.of([
      child('running', 1),
      child('running', 2),
      child('done', 3),
      child('failed', 4),
    ]);
    expect(counts.running, 2);
    expect(counts.done, 1);
    expect(counts.failed, 1);
    expect(counts.other, 0);
    expect(counts.total, 4);
    expect(counts.busy, isTrue);

    // A session that reported no children counts zero of everything.
    final none = WorkerSubagentCounts.of(const []);
    expect(none.total, 0);
    expect(none.busy, isFalse);
    expect(WorkerSubagentCounts.of(null).total, 0);
  });

  test('an unknown child status is counted as other, never as done', () {
    final counts = WorkerSubagentCounts.of([
      WorkerSubagent(id: 1, status: 'running'),
      // A newer agent may report a status this build has never seen. Counting
      // it as done would hide work that is still going.
      WorkerSubagent(id: 2, status: 'queued'),
      WorkerSubagent(id: 3, status: 'waiting-for-slot'),
    ]);
    expect(counts.done, 0);
    expect(counts.other, 2);
    expect(counts.running, 1);
    expect(counts.total, 3);
  });

  test('an agent’s child counts come from its own list', () {
    final withChildren = AgentStatus.fromJson({
      'id': 'a-1',
      'project': '/home/u/alpha',
      'status': 'running',
      'updatedAt': '2026-11-17T04:00:00Z',
      'subagents': [
        {'id': 1, 'status': 'running'},
        {'id': 2, 'status': 'done'},
      ],
    });
    expect(withChildren.subagentCounts.running, 1);
    expect(withChildren.subagentCounts.done, 1);

    final without = agent(id: 'a-2', status: AgentState.agentRunning);
    expect(without.subagentCounts.total, 0);
  });

  test('a mode delta carries the committed access tuple', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'mode',
      'sessionId': 'a-1',
      'access': {
        'mode': 'act',
        'auto': true,
        'system_access': false,
        'access_revision': 4,
      },
    });
    await eventually(() => fixture.store.agents().single.access != null);

    final access = fixture.store.agents().single.access!;
    expect(access.mode, 'act');
    expect(access.auto, isTrue);
    expect(access.system, isFalse);
    expect(access.revision, 4);
  });

  test('a hold delta says whether a terminal holds the agent', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'hold',
      'sessionId': 'a-1',
      'held': true,
      'by': 'tui',
    });
    await eventually(() => fixture.store.agents().single.held == true);
  });

  test('a hold that predates the load comes from the listing', () async {
    // A reloaded page has seen no hold delta. The agent listing is why the
    // contract carries `held`: the hold still shows instead of waiting for the
    // next delta (agent control, decision 6).
    final fixture = await fixtureWith(agents: [agent(id: 'a-1', held: true)]);
    await fixture.refresh();

    final hold = fixture.store.holdOf('local', 'a-1');
    expect(hold.held, isTrue);
    // The listing names no holder, so the thread says "Held" without
    // attributing it.
    expect(hold.by, '');

    // A delta is the live answer once one arrives.
    fixture.delta('local', {
      'kind': 'hold',
      'sessionId': 'a-1',
      'held': false,
      'by': 'person',
    });
    await eventually(() => !fixture.store.holdOf('local', 'a-1').held);
    expect(fixture.store.holdOf('local', 'a-1').by, 'person');
  });

  test(
    'a pending delta parks the agent and reads the request itself',
    () async {
      final fixture = await fixtureWith();
      await fixture.refresh();

      // The delta names the kind only; the request behind it is the
      // snapshot's to give, so the bridge's agents route now reports it.
      fixture.serve('local', '/api/agents', [
        agent(
          id: 'a-1',
          status: AgentState.agentAwaitingApproval,
          pending: const PendingRequest(
            kind: PendingKind.pendingApproval,
            id: 'tc-1',
            params: {'command': 'git push'},
          ),
        ).toJson(),
      ]);
      final reads = fixture.requests('local').length;
      fixture.delta('local', {
        'kind': 'pending',
        'sessionId': 'a-1',
        'pendingKind': 'approval',
      });

      await eventually(() => fixture.store.agents().single.pending != null);
      final parked = fixture.store.agents().single;
      expect(parked.status, AgentState.agentAwaitingApproval);
      expect(parked.pending?.id, 'tc-1');
      expect(
        fixture.requests('local').length,
        greaterThan(reads),
        reason: 'the request itself is read from the snapshot',
      );
    },
  );

  test('an agent that parks during a re-read still gets its request', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          agent(id: 'a-1', status: AgentState.agentRunning),
          agent(id: 'a-2', status: AgentState.agentRunning),
        ],
      ),
    ]);
    await fixture.refresh();

    PendingRequest parked(String id) => PendingRequest(
      kind: PendingKind.pendingApproval,
      id: id,
      params: {'command': 'git push'},
    );

    // The first re-read is held at the bridge, so the second agent parks
    // while it is still in flight.
    fixture.serve('local', '/api/agents', [
      agent(
        id: 'a-1',
        status: AgentState.agentAwaitingApproval,
        pending: parked('tc-1'),
      ).toJson(),
      agent(id: 'a-2', status: AgentState.agentRunning).toJson(),
    ], delay: const Duration(milliseconds: 150));

    fixture.delta('local', {
      'kind': 'pending',
      'sessionId': 'a-1',
      'pendingKind': 'approval',
    });
    await Future<void>.delayed(const Duration(milliseconds: 30));

    // The bridge's next answer carries both requests.
    fixture.serve('local', '/api/agents', [
      agent(
        id: 'a-1',
        status: AgentState.agentAwaitingApproval,
        pending: parked('tc-1'),
      ).toJson(),
      agent(
        id: 'a-2',
        status: AgentState.agentAwaitingApproval,
        pending: parked('tc-2'),
      ).toJson(),
    ]);
    fixture.delta('local', {
      'kind': 'pending',
      'sessionId': 'a-2',
      'pendingKind': 'approval',
    });

    await eventually(
      () =>
          fixture.store.agents().any((a) => a.id == 'a-2' && a.pending != null),
      reason: 'the second request is coalesced into a follow-up read, not lost',
    );
    expect(
      fixture.store.agents().firstWhere((a) => a.id == 'a-2').pending?.id,
      'tc-2',
    );
  });

  test('a gate delta is accepted and set aside', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'gate',
      'sessionId': 'a-1',
      'gate': {'at': '2026-11-17T04:10:00Z'},
    });
    await settle();
    // The gate has no place in a row yet; the row is untouched, never
    // guessed at.
    expect(fixture.store.agents().single.status, AgentState.agentRunning);
  });

  test('a run delta is accepted and set aside', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    fixture.delta('local', {
      'kind': 'run',
      'sessionId': 'a-1',
      'at': 1763300000000,
      'run': {'step': 2},
    });
    await settle();
    expect(fixture.store.agents().single.status, AgentState.agentRunning);
  });

  test('a budget delta reads the report again', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.budgets('local')?.daily.spentUSD, 1.5);

    fixture.serve('local', '/api/budgets', report(spent: 4.25).toJson());
    fixture.delta('local', {
      'kind': 'budget',
      'sessionId': 'a-1',
      'scope': 'daily',
      'spentUsd': 4.25,
      'capUsd': 10.0,
      'action': 'warn',
    });

    await eventually(
      () => fixture.store.budgets('local')?.daily.spentUSD == 4.25,
      reason: 'the report is read again, not invented from the delta',
    );
  });

  test('a slow budget read does not put older spend back', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.budgets('local')?.daily.spentUSD, 1.5);

    // The delta's read is held at the bridge, and answers with the report as
    // it was before the spend moved.
    fixture.serve(
      'local',
      '/api/budgets',
      report(spent: 1.5).toJson(),
      delay: const Duration(milliseconds: 120),
    );
    fixture.delta('local', {
      'kind': 'budget',
      'sessionId': 'a-1',
      'scope': 'daily',
      'spentUsd': 7.0,
      'capUsd': 10.0,
      'action': 'warn',
    });
    await Future<void>.delayed(const Duration(milliseconds: 30));

    // A snapshot meanwhile reads the spend as it is now.
    fixture.serve('local', '/api/budgets', report(spent: 7.0).toJson());
    await fixture.store.refresh('local');
    expect(fixture.store.budgets('local')?.daily.spentUSD, 7.0);

    // The held answer lands after it, superseded, and is discarded.
    await Future<void>.delayed(const Duration(milliseconds: 200));
    expect(
      fixture.store.budgets('local')?.daily.spentUSD,
      7.0,
      reason: 'an answer read before a newer snapshot is not the current spend',
    );
  });

  test('a slow snapshot does not replace a newer budget report', () async {
    final fixture = await fixtureWith();
    fixture.frames['local']!.write(': connected\n\n');
    await eventually(() => fixture.store.budgets('local') != null);

    fixture.serve(
      'local',
      '/api/budgets',
      report().toJson(),
      delay: const Duration(milliseconds: 300),
    );
    int budgetReads() => fixture
        .requests('local')
        .where((request) => request.uri == '/api/budgets')
        .length;
    final before = budgetReads();
    final snapshot = fixture.store.refresh('local');
    await eventually(() => budgetReads() > before);

    fixture.serve('local', '/api/budgets', report(spent: 7).toJson());
    fixture.delta('local', {
      'kind': 'budget',
      'sessionId': 'a-1',
      'scope': 'daily',
      'spentUsd': 7.0,
      'capUsd': 10.0,
      'action': 'warn',
    });
    await eventually(() => fixture.store.budgets('local')?.daily.spentUSD == 7);
    await snapshot;
    expect(fixture.store.budgets('local')?.daily.spentUSD, 7);
  });

  test('an inbox delta replaces the queue', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.inbox(), hasLength(1));

    fixture.delta('local', {
      'kind': 'inbox',
      'inbox': {
        'groups': {
          'needsYou': ['a-1'],
          'running': [],
          'ready': [],
          'earlier': [],
        },
        'queue': [
          {'kind': 'agent', 'agentId': 'a-1', 'at': '2026-11-17T04:00:00Z'},
          {'kind': 'agent', 'agentId': 'a-2', 'at': '2026-11-17T04:05:00Z'},
        ],
      },
    });

    await eventually(() => fixture.store.inbox().length == 2);
    expect(
      [for (final item in fixture.store.inbox()) item.agentID],
      ['a-1', 'a-2'],
    );
  });

  test('an inbox delta reads the agent it names', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect([for (final a in fixture.store.agents()) a.id], ['a-1']);

    // The stream is already live, so no live transition will read the rows:
    // this test is about what the inbox delta itself does.
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);

    // The bridge names an agent this snapshot did not have: it spawned one
    // mid-session, so the inbox is newer than the rows are.
    fixture.serve('local', '/api/agents', [
      agent(id: 'a-1', status: AgentState.agentRunning).toJson(),
      agent(
        id: 'z-1',
        status: AgentState.agentAwaitingApproval,
        pending: const PendingRequest(
          kind: PendingKind.pendingApproval,
          id: 'tc-9',
          params: {'command': 'git push'},
        ),
      ).toJson(),
    ]);
    fixture.delta('local', {
      'kind': 'inbox',
      'inbox': {
        'groups': {
          'needsYou': ['z-1'],
          'running': ['a-1'],
          'ready': [],
          'earlier': [],
        },
        'queue': [
          {'kind': 'agent', 'agentId': 'z-1', 'at': '2026-11-17T04:10:00Z'},
        ],
      },
    });

    // No reconnect, no gap, no manual refresh: the delta is what brings the
    // row its ask needs.
    await eventually(
      () => fixture.store.agents().any((agent) => agent.id == 'z-1'),
      reason: 'the agent an inbox delta names is read again',
    );
    expect(
      fixture.store
          .agents()
          .where((agent) => agent.id == 'z-1')
          .single
          .pending
          ?.id,
      'tc-9',
    );
  });

  test('removed project drops its agents', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha'), project('/home/u/beta')],
        agents: [
          agent(id: 'a-1', project: '/home/u/alpha'),
          agent(id: 'b-1', project: '/home/u/beta'),
        ],
      ),
    ]);
    await fixture.refresh();
    expect(fixture.store.agents(), hasLength(2));

    fixture.delta('local', {
      'kind': 'project_removed',
      'project': '/home/u/alpha',
    });

    await eventually(() => fixture.store.projects().length == 1);
    expect(
      [for (final p in fixture.store.projects()) p.root],
      ['/home/u/beta'],
    );
    expect([for (final a in fixture.store.agents()) a.id], ['b-1']);
  });

  test("the store answers a project's id", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [
          project('/home/u/alpha', id: 'p-alpha'),
          // A root whose daemon has minted no id yet: it answers null rather
          // than an empty string, so a caller can tell "not yet" from "an id
          // I do not know".
          project('/home/u/beta'),
        ],
      ),
    ]);
    await fixture.refresh();

    expect(fixture.store.projectId('local', '/home/u/alpha'), 'p-alpha');
    expect(fixture.store.projectId('local', '/home/u/beta'), isNull);
    expect(fixture.store.projectId('local', '/home/u/none'), isNull);
    expect(fixture.store.projectId('nowhere', '/home/u/alpha'), isNull);
  });

  test('an added project is read from the host', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    await fixture.refresh();
    // The stream's first frame makes it live, and a stream that comes live
    // reads the snapshot again: that read lands before the host changes, so
    // the read that finds the new project is the delta's own.
    fixture.delta('local', {'kind': 'a_frame_that_only_opens_the_stream'});
    await settle();
    expect(fixture.store.projects(), hasLength(1));

    // The Studio made a project on this host (new-project decision 7): the
    // delta names its root, and the row is the bridge's own.
    fixture.serve('local', '/api/projects', [
      project('/home/u/alpha').toJson(),
      project('/home/u/projects/fresh').toJson(),
    ]);
    fixture.delta('local', {
      'kind': 'project_added',
      'project': '/home/u/projects/fresh',
    });

    await eventually(
      () => fixture.store.projects().length == 2,
      reason: 'a project_added delta reads the projects again',
    );
    expect(
      [for (final p in fixture.store.projects()) p.root],
      ['/home/u/alpha', '/home/u/projects/fresh'],
    );
  });

  test('unknown delta is ignored', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    final before = fixture.store.agents().single;

    fixture.delta('local', {
      'kind': 'a_delta_from_a_later_bridge',
      'sessionId': 'a-1',
      'something': true,
    });
    // A frame that is not JSON at all is ignored the same way.
    fixture.frames['local']!.write('data: not json\n\n');
    // So is a delta for an agent this host does not have.
    fixture.delta('local', {
      'kind': 'activity',
      'sessionId': 'gone',
      'activity': 'x',
    });
    await settle();

    expect(fixture.store.agents(), hasLength(1));
    expect(fixture.store.agents().single.activity, before.activity);
    expect(fixture.store.failure('local'), isNull);
  });

  test('gap refetches', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    final reads = fixture
        .requests('local')
        .where((request) => request.uri == '/api/agents')
        .length;

    fixture.overflow('local');

    await eventually(
      () =>
          fixture
              .requests('local')
              .where((request) => request.uri == '/api/agents')
              .length >
          reads,
      reason:
          'a replay overflow cannot be resumed, so the snapshot is read again',
    );
  });

  test('a gap moves what only a delta announces', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    final store = fixture.store;
    final threads = store.threadsVersion('local');
    final watch = store.marshalWatchVersion('local');
    final told = <String>[];
    store.addSchedulesListener(told.add);

    fixture.overflow('local');

    await eventually(
      () =>
          store.threadsVersion('local') > threads &&
          store.marshalWatchVersion('local') > watch,
      reason: 'a missed delta may have named either',
    );
    expect(told, ['local']);
  });

  test(
    'a stream that comes back moves the threads, its first does not',
    () async {
      final fixture = await fixtureWith();
      await fixture.refresh();
      final store = fixture.store;
      fixture.frames['local']!.write(': hb\n\n');
      await eventually(() => store.reach('local') == HostReach.live);
      final threads = store.threadsVersion('local');
      expect(threads, 0);

      await fixture.frames['local']!.end();
      await eventually(() => store.reach('local') == HostReach.unreachable);
      fixture.frames['local']!
        ..reopen()
        ..write(': hb\n\n');
      fixture.clock.advance(const Duration(seconds: 2));
      await eventually(
        () => store.threadsVersion('local') > threads,
        reason: 'what was said meanwhile is lost',
      );
    },
  );

  test('stale host keeps its rows', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.agents(), hasLength(1));

    // The host was live, then said nothing for the whole stale window.
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(
      () => fixture.store.reach('local') == HostReach.live,
      reason: 'a heartbeat is contact',
    );
    fixture.clock.advance(const Duration(seconds: 10));
    await eventually(
      () => fixture.store.reach('local') == HostReach.stale,
      reason: 'silence for the stale window',
    );

    expect(
      fixture.store.agents(),
      hasLength(1),
      reason: 'a stale host keeps its rows',
    );
    expect(fixture.store.inbox(), hasLength(1));
    expect(fixture.store.lastContact('local'), isNotNull);
    // A stale host is quiet, not gone: its connection stands, so the status
    // line still reads it as answering.
    expect(
      fixture.store.hostAnswers('local'),
      isTrue,
      reason: 'a stale host still answers for the status line',
    );

    // Then the connection went: unreachable, and still nothing is dropped.
    // The fake bridge ends the body rather than cutting the socket mid-frame
    // (`cut()` never reaches the client), which the stream reads the same
    // way: the connection is gone. Silence has already canceled the old
    // attempt; the stale state survives its backoff, and the next attempt
    // announces the host as unreachable.
    await fixture.frames['local']!.end();
    fixture.clock.advance(const Duration(milliseconds: 500));
    await eventually(
      () => fixture.store.reach('local') == HostReach.unreachable,
      reason: 'the connection died',
    );
    expect(fixture.store.agents(), hasLength(1));
    expect(fixture.store.projects(), hasLength(1));
  });

  test('a host that changes reach tells the pages that read it', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);

    var told = 0;
    fixture.store.addListener(() => told++);
    await fixture.frames['local']!.end();
    fixture.clock.advance(const Duration(milliseconds: 500));
    await eventually(
      () => fixture.store.reach('local') == HostReach.unreachable,
      reason: 'the connection died',
    );

    expect(
      told,
      greaterThan(0),
      reason: 'a reach change wakes the pages that show it',
    );
  });

  test('a host that comes back is live again and reads its rows', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();

    // Live, then gone: the body ends and the connection is not there.
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await fixture.frames['local']!.end();
    await eventually(
      () => fixture.store.reach('local') == HostReach.unreachable,
      reason: 'the connection died',
    );

    // The bridge comes back, and its snapshot carries what changed meanwhile.
    fixture.serve('local', '/api/agents', [
      agent(
        id: 'a-1',
        status: AgentState.agentRunning,
        activity: 'Back again',
      ).toJson(),
    ]);
    fixture.frames['local']!
      ..reopen()
      ..write(': hb\n\n');

    // The client retries with backoff; the fixture's clock moves it on.
    fixture.clock.advance(const Duration(seconds: 2));

    await eventually(
      () => fixture.store.reach('local') == HostReach.live,
      reason: 'the stream reconnected',
    );
    await eventually(
      () => fixture.store.agents().single.activity == 'Back again',
      reason: 'a host that came back has its rows read again',
    );
  });

  test('a failed read keeps the rows and says what failed', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    expect(fixture.store.agents(), hasLength(1));

    fixture.bridges['local']!.reply(
      'GET',
      '/api/agents',
      const FakeReply(500, body: '{"error":"the daemon stopped"}'),
    );
    await fixture.store.refresh('local');

    expect(fixture.store.failure('local'), 'the daemon stopped');
    expect(fixture.store.agents(), hasLength(1));
  });

  test('the snapshot reads the session index', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-1')]),
          group('/home/u/beta', [sessionRow('t-1')]),
        ],
      ).toJson(),
    );
    await fixture.refresh();

    expect(
      [for (final s in fixture.store.sessions()) s.row.sessionID],
      ['s-1', 't-1'],
      reason: 'the index’s groups are flattened with their host and root',
    );
    final hosted = fixture.store.session('local', 's-1');
    expect(hosted?.host, 'local');
    expect(hosted?.root, '/home/u/alpha');
    expect(
      [
        for (final request in fixture.requests('local'))
          if (request.uri.startsWith('/api/')) request.uri,
      ],
      contains('/api/sessions/all'),
      reason: 'the snapshot reads the index beside the budgets',
    );
  });

  test('an older bridge’s 404 leaves no sessions and fails nothing', () async {
    // fixtureWith's bridge serves no index route, which is what a server
    // profile of an older build looks like: the 404 is that build's answer,
    // not a failure of the snapshot beside it.
    final fixture = await fixtureWith();
    await fixture.refresh();

    expect(fixture.store.sessions(), isEmpty);
    expect(fixture.store.failure('local'), isNull);
    expect(fixture.store.agents(), hasLength(1));
    expect(fixture.store.budgets('local')?.daily.spentUSD, 1.5);
  });

  test('a sessions delta re-reads its root only', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-1')]),
          group('/home/u/beta', [sessionRow('t-1')]),
        ],
      ).toJson(),
    );
    await fixture.refresh();
    expect(fixture.store.sessions(), hasLength(2));

    // The stream goes live on its first frame, and going live costs a
    // snapshot: write the heartbeat and let that snapshot's index read land
    // before the delta, so this test is about what the delta itself reads,
    // not about what going live re-reads.
    int indexReads() => fixture
        .requests('local')
        .where((request) => request.uri.startsWith('/api/sessions/all'))
        .length;
    final beforeLive = indexReads();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await eventually(() => indexReads() > beforeLive);
    await settle();

    // The delta names one project and the bridge answers that root only:
    // the read replaces alpha's group and leaves beta's as it was.
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-2')]),
        ],
      ).toJson(),
    );
    fixture.delta('local', {'kind': 'sessions', 'project': '/home/u/alpha'});

    await eventually(() => fixture.store.session('local', 's-2') != null);
    expect(
      [for (final s in fixture.store.sessions()) s.row.sessionID],
      equals(['s-2', 't-1']),
      reason: 'the rooted read answers for its root, not for every group',
    );
    expect(
      fixture.requests('local').last.uri,
      contains('root=%2Fhome%2Fu%2Falpha'),
      reason: 'the re-read names its root',
    );
  });

  test(
    'a slow snapshot read does not put back a newer rooted answer',
    () async {
      final fixture = await fixtureWith();
      fixture.serve(
        'local',
        '/api/sessions/all',
        SessionIndex(
          projects: [
            group('/home/u/alpha', [sessionRow('s-1')]),
            group('/home/u/beta', [sessionRow('t-1')]),
          ],
        ).toJson(),
      );
      await fixture.refresh();
      expect(fixture.store.sessions(), hasLength(2));

      // The stream goes live on its first frame, and going live costs a
      // snapshot: write the heartbeat and let that snapshot's index read land
      // before this test's own reads, so they are what it is about.
      int indexReads() => fixture
          .requests('local')
          .where((request) => request.uri.startsWith('/api/sessions/all'))
          .length;
      final beforeLive = indexReads();
      fixture.frames['local']!.write(': hb\n\n');
      await eventually(() => fixture.store.reach('local') == HostReach.live);
      await eventually(() => indexReads() > beforeLive);
      await settle();

      // The snapshot's index read is held at the bridge, and answers the
      // index as it stood before the delta — alpha's group with s-1.
      fixture.serve(
        'local',
        '/api/sessions/all',
        SessionIndex(
          projects: [
            group('/home/u/alpha', [sessionRow('s-1')]),
            group('/home/u/beta', [sessionRow('t-1')]),
          ],
        ).toJson(),
        delay: const Duration(milliseconds: 300),
      );
      final asking = indexReads();
      final snapshot = fixture.store.refresh('local');
      await eventually(() => indexReads() > asking);
      await settle();

      // A sessions delta for alpha answers at once and applies: alpha's
      // group now holds s-2.
      fixture.serve(
        'local',
        '/api/sessions/all',
        SessionIndex(
          projects: [
            group('/home/u/alpha', [sessionRow('s-2')]),
          ],
        ).toJson(),
      );
      fixture.delta('local', {'kind': 'sessions', 'project': '/home/u/alpha'});
      await eventually(() => fixture.store.session('local', 's-2') != null);

      // The held answer lands after it: asked for first, and older, so it is
      // dropped rather than put back over the rooted read.
      await snapshot;

      expect(
        [for (final s in fixture.store.sessions()) s.row.sessionID],
        ['s-2', 't-1'],
        reason: 'the answer asked for last is the one that stands',
      );
    },
  );

  test('a burst of sessions deltas costs at most two reads', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-1')]),
        ],
      ).toJson(),
    );
    await fixture.refresh();

    // Going live costs one more snapshot: write the heartbeat and let that
    // snapshot's index read land before the burst, so the burst's own reads
    // are what this test counts, not what going live re-read.
    int indexReads() => fixture
        .requests('local')
        .where((request) => request.uri.startsWith('/api/sessions/all'))
        .length;
    final beforeLive = indexReads();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await eventually(() => indexReads() > beforeLive);
    await settle();
    final reads = indexReads();

    // The first delta's read is held at the bridge; the deltas that arrive
    // meanwhile are coalesced into one follow-up read.
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-2')]),
        ],
      ).toJson(),
      delay: const Duration(milliseconds: 150),
    );
    for (var i = 0; i < 5; i++) {
      fixture.delta('local', {'kind': 'sessions', 'project': '/home/u/alpha'});
    }

    await eventually(
      () => indexReads() > reads + 1,
      reason: 'the coalesced follow-up read runs',
    );
    expect(
      indexReads(),
      reads + 2,
      reason: 'one read in flight and one follow-up, not one per delta',
    );
  });

  test('a root missing from the answer is removed', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-1')]),
          group('/home/u/beta', [sessionRow('t-1')]),
        ],
      ).toJson(),
    );
    await fixture.refresh();
    expect(
      [for (final s in fixture.store.sessions()) s.root],
      ['/home/u/alpha', '/home/u/beta'],
    );

    // The rooted read answers with no group for alpha at all: with the
    // project's sessions gone, its group is gone from the store too.
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/beta', [sessionRow('t-1')]),
        ],
      ).toJson(),
    );
    await fixture.store.refreshSessions('local', root: '/home/u/alpha');

    expect(
      [for (final s in fixture.store.sessions()) s.root],
      ['/home/u/beta'],
    );
  });

  test('a failed re-read keeps the rows', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [sessionRow('s-1')]),
          group('/home/u/beta', [sessionRow('t-1')]),
        ],
      ).toJson(),
    );
    await fixture.refresh();
    expect(fixture.store.sessions(), hasLength(2));

    fixture.bridges['local']!.reply(
      'GET',
      '/api/sessions/all',
      const FakeReply(500, body: '{"error":"the child is down"}'),
    );
    await fixture.store.refreshSessions('local', root: '/home/u/alpha');

    expect(
      [for (final s in fixture.store.sessions()) s.row.sessionID],
      ['s-1', 't-1'],
      reason: 'a failed re-read is not a reason to empty the groups',
    );
    expect(fixture.store.failure('local'), isNull);
  });

  test('a root’s error is reported', () async {
    final fixture = await fixtureWith();
    fixture.serve(
      'local',
      '/api/sessions/all',
      SessionIndex(
        projects: [
          group('/home/u/alpha', [
            sessionRow('s-1'),
          ], error: 'the child is down'),
        ],
      ).toJson(),
    );
    await fixture.refresh();

    expect(
      fixture.store.sessionsError('local', '/home/u/alpha'),
      'the child is down',
    );
    expect(fixture.store.sessionsError('local', '/home/u/beta'), isNull);
  });

  test("a forgotten host's agents and projects go", () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [agent(id: 'a-1')],
        queue: [
          InboxItem(
            kind: InboxItemKind.inboxItemAgent,
            agentID: 'a-1',
            at: '2026-11-17T04:00:00Z',
          ),
        ],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/home/u/beta')],
        agents: [agent(id: 'b-1', project: '/home/u/beta')],
      ),
    ]);
    await fixture.refresh();
    expect([for (final a in fixture.store.agents()) a.id], ['a-1', 'b-1']);

    // The bridge ends this host's connection, so it can serve it again below,
    // when the fleet lists it again.
    await fixture.frames['local']!.end();
    fixture.frames['local']!.reopen();

    fixture.registry.forget('local');
    await settle();

    // What the fleet no longer lists is not in the fleet's rows.
    expect([for (final a in fixture.store.agents()) a.id], ['b-1']);
    expect(
      [for (final p in fixture.store.projects()) p.root],
      ['/home/u/beta'],
    );
    expect(fixture.store.inbox(), isEmpty);
    // Nor is any of it held for a name the fleet has forgotten.
    expect(fixture.store.agents(host: 'local'), isEmpty);
    expect(fixture.store.projects(host: 'local'), isEmpty);
    expect(fixture.store.inbox(host: 'local'), isEmpty);

    // A host the fleet lists again — its profile restored — is followed
    // afresh: the name is not still wired to the stream the forgotten host
    // left, which nothing would ever speak on again.
    await fixture.registry.discover();
    await eventually(
      () => fixture.store.agents(host: 'local').isNotEmpty,
      reason: 'a host that is listed again is read afresh',
    );

    // And a delta it sends now is applied, as it was before it was forgotten.
    fixture.delta('local', {
      'kind': 'inbox',
      'inbox': {
        'groups': {
          'needsYou': <String>[],
          'running': <String>[],
          'ready': <String>[],
          'earlier': <String>[],
        },
        'queue': [
          {'kind': 'agent', 'agentId': 'a-1', 'at': '2026-11-17T04:10:00Z'},
        ],
      },
    });
    await eventually(
      () => fixture.store.inbox(host: 'local').length == 1,
      reason: 'a delta for a host the fleet lists again is applied',
    );
  });

  test('a decode failure is worded, not dumped', () {
    // A bridge whose answer is not the shape this Studio read it as: the
    // failure is a TypeError, and its own text names a Dart type, which is
    // nothing a reader can act on (§7: in plain words).
    final failure = _decodeFailure();
    expect(failure, isA<TypeError>());
    expect(describeFailure(failure), _unreadable);

    // The other half of that clause: a decode that fails on the text rather
    // than on the shape raises a FormatException, whose own words ("Invalid
    // radix-10 number") are just as unreadable. Dropping it from
    // describeFailure would dump that on the reader, so it is pinned here.
    final malformed = _formatFailure();
    expect(malformed, isA<FormatException>());
    expect(describeFailure(malformed), _unreadable);
  });

  test('an unknown error keeps its own words', () {
    expect(
      describeFailure(StateError('the gate is not a list')),
      'Bad state: the gate is not a list',
    );
  });

  test('a paused agent is offered, an overridden one is not', () async {
    final fixture = await fixtureWith(
      agents: [
        agent(id: 'a-1'),
        agent(id: 'a-2'),
      ],
      budget: BudgetReport(
        budgets: const Budgets(
          dailyUSD: 10,
          perAgentUSD: 2,
          onDailyCap: 'pause',
          onAgentCap: 'pause',
        ),
        daily: const BudgetDaily(
          day: '2026-11-17',
          spentUSD: 1.5,
          blocked: false,
        ),
        agents: const [
          BudgetAgentSpend(
            agentID: 'a-1',
            spentUSD: 2.4,
            paused: true,
            overridden: false,
          ),
          // A person already let this one through: it is not paused any more,
          // and offering the override again would ask an answered question.
          BudgetAgentSpend(
            agentID: 'a-2',
            spentUSD: 3.1,
            paused: true,
            overridden: true,
          ),
        ],
        loaded: true,
      ),
    );
    await fixture.refresh();

    expect(
      [for (final a in fixture.store.pausedAgents('local')) a.agentID],
      ['a-1'],
    );
    expect(fixture.store.agentCap('local'), 2);
  });

  test('a factory item frame leaves the fleet listeners alone', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    // Let the first stream contact finish before counting notifications: that
    // contact reads the snapshot, which does wake listeners.
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await settle();

    var notices = 0;
    void counted() => notices++;
    fixture.store.addListener(counted);
    addTearDown(() => fixture.store.removeListener(counted));

    fixture.delta('local', {
      'kind': 'factory_item',
      'itemId': 'item-1',
      'version': 9,
      'sessionId': 'a-1',
    });
    await settle();

    expect(notices, 0);
  });

  test('a schedules delta bumps the schedules version', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await settle();

    final before = fixture.store.schedulesVersion('local');
    fixture.delta('local', {'kind': 'schedules', 'scheduleId': 's-1'});
    await settle();

    expect(
      fixture.store.schedulesVersion('local'),
      before + 1,
      reason: 'a schedules delta is what a schedule surface refreshes on',
    );
  });

  test('a schedules delta tells a schedules listener the host', () async {
    final fixture = await fixtureWith();
    await fixture.refresh();
    fixture.frames['local']!.write(': hb\n\n');
    await eventually(() => fixture.store.reach('local') == HostReach.live);
    await settle();

    final told = <String>[];
    void listener(String host) => told.add(host);
    fixture.store.addSchedulesListener(listener);
    addTearDown(() => fixture.store.removeSchedulesListener(listener));

    fixture.delta('local', {'kind': 'schedules', 'scheduleId': 's-1'});
    await settle();

    expect(told, ['local']);
  });
}

/// The sentence both decode failures become: what a reader can act on, since
/// the exception's own text names Dart types and radices.
const _unreadable =
    'The bridge sent an answer this Studio cannot read. The bridge and '
    'the Studio may be different versions.';

/// The failure a decode raises: a value that is not the shape the contract
/// read it as (a null where the contract's `List` was expected).
Object _decodeFailure() {
  try {
    final Object? value = null;
    return value as List<Object?>;
  } on TypeError catch (error) {
    return error;
  }
}

/// The other failure a decode raises: text that is not the shape it is read
/// as (a number that is not one), which is a [FormatException].
Object _formatFailure() {
  try {
    return int.parse('not a number');
  } on FormatException catch (error) {
    return error;
  }
}
