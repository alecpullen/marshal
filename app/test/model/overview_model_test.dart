import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/source_state.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import '../support/fake_bridge.dart';
import '../support/pulls.dart';
import 'support.dart';

/// The Overview is a projection (F2 decision 8): every section is a count of
/// real items, and an unreachable host contributes what it last said.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  BudgetReport report({double spent = 2, bool blocked = false}) => BudgetReport(
    budgets: const Budgets(
      dailyUSD: 10,
      perAgentUSD: 2,
      onDailyCap: 'pause',
      onAgentCap: 'pause',
    ),
    daily: BudgetDaily(day: '2026-11-17', spentUSD: spent, blocked: blocked),
    agents: const [],
    loaded: true,
  );

  InboxItem ask(String agentID, Duration age) => InboxItem(
    kind: InboxItemKind.inboxItemAgent,
    agentID: agentID,
    at: now.subtract(age).toIso8601String(),
  );

  Map<String, dynamic> daemonInfo(String identity) => DaemonInfo(
    version: 'dev',
    profile: '',
    pid: 42,
    startedAt: 0,
    socket: '',
    instanceID: identity,
    projects: const [],
    pinned: const [],
    children: const [],
    hosts: const [],
  ).toJson();

  test('audit and usage share one daemon identity read per host', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ]);
    fixture.serve('local', '/api/daemon', daemonInfo('instance-1'));
    fixture.serve('local', '/api/audit/events', <Object>[]);
    fixture.serve('local', '/api/usage', {
      'range': '7d',
      'totals': {
        'costUsd': 0,
        'promptTokens': 0,
        'completionTokens': 0,
        'agentHours': 0,
        'prsShipped': 0,
      },
      'series': <Object>[],
    });
    const selected = {'local'};
    final (audit, project) = await (
      readFleetAudit(fixture.registry, selected),
      readFleetUsage(fixture.registry, selected, by: 'project'),
    ).wait;
    final day = await readFleetUsage(fixture.registry, selected, by: 'day');
    final role = await readFleetUsage(fixture.registry, selected, by: 'role');

    expect(audit.readings.single.answered, isTrue);
    expect(audit.readings.single.instanceId, 'instance-1');
    expect(project.readings.single.answered, isTrue);
    expect(day.readings.single.answered, isTrue);
    expect(role.readings.single.answered, isTrue);
    expect([
      for (final report in [project, day, role])
        report.readings.single.instanceId,
    ], everyElement('instance-1'));
    expect(
      fixture
          .requests('local')
          .where((request) => request.uri == '/api/daemon'),
      hasLength(1),
    );
  });

  test('spend by day is asked for with the reader\'s offset', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ]);
    fixture.serve('local', '/api/daemon', daemonInfo('instance-1'));
    fixture.serve('local', '/api/usage', {
      'range': '7d',
      'totals': {
        'costUsd': 0,
        'promptTokens': 0,
        'completionTokens': 0,
        'agentHours': 0,
        'prsShipped': 0,
      },
      'series': <Object>[],
    });
    final at = DateTime(2026, 12, 14, 12);
    const selected = {'local'};
    await readFleetUsage(fixture.registry, selected, by: 'day', now: () => at);
    await readFleetUsage(
      fixture.registry,
      selected,
      by: 'project',
      now: () => at,
    );

    final requests = [
      for (final request in fixture.requests('local'))
        if (Uri.parse(request.uri).path == '/api/usage')
          Uri.parse(request.uri).queryParameters,
    ];
    final day = requests.singleWhere((query) => query['by'] == 'day');
    final project = requests.singleWhere((query) => query['by'] == 'project');
    expect(day['offset'], '${at.timeZoneOffset.inMinutes}');
    expect(
      project.containsKey('offset'),
      isFalse,
      reason: 'a split is not grouped by day',
    );
  });

  test('an identity read in flight across a reconnect is read again', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ]);
    fixture.frames['local']!.write(': connected\n\n');
    final host = fixture.registry.hosts.single;
    await eventually(() => host.reach == HostReach.live);

    fixture.serve(
      'local',
      '/api/daemon',
      daemonInfo('old-instance'),
      delay: const Duration(milliseconds: 300),
    );
    final identity = host.daemonIdentity();
    await eventually(
      () => fixture
          .requests('local')
          .any((request) => request.uri == '/api/daemon'),
    );
    await fixture.frames['local']!.end();
    await eventually(() => host.reach == HostReach.unreachable);

    fixture.serve('local', '/api/daemon', daemonInfo('new-instance'));
    fixture.frames['local']!
      ..reopen()
      ..write(': connected\n\n');
    fixture.clock.advance(const Duration(seconds: 2));
    await eventually(() => host.reach == HostReach.live);
    expect(await identity, 'new-instance');
    expect(await host.daemonIdentity(), 'new-instance');
    expect(
      fixture
          .requests('local')
          .where((request) => request.uri == '/api/daemon'),
      hasLength(2),
    );
  });

  test('overview counts equal the store\'s', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha'), project('/home/u/beta')],
        agents: [
          agent(
            id: 'a-run',
            status: AgentState.agentRunning,
            lastActive: now.subtract(const Duration(minutes: 3)),
          ),
          agent(
            id: 'a-ask',
            status: AgentState.agentAwaitingApproval,
            pending: const PendingRequest(
              kind: PendingKind.pendingApproval,
              id: 'tc-1',
            ),
            lastActive: now.subtract(const Duration(minutes: 8)),
          ),
          agent(
            id: 'a-ready',
            status: AgentState.agentIdle,
            changedFiles: 2,
            lastActive: now.subtract(const Duration(minutes: 30)),
          ),
          agent(
            id: 'a-failed',
            project: '/home/u/beta',
            status: AgentState.agentError,
            lastActive: now.subtract(const Duration(hours: 2)),
          ),
          agent(id: 'a-idle', project: '/home/u/beta'),
        ],
        queue: [ask('a-ask', const Duration(minutes: 8))],
        budget: report(spent: 2),
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/srv/alpha')],
        agents: [
          agent(
            id: 's-run',
            project: '/srv/alpha',
            status: AgentState.agentRunning,
            lastActive: now.subtract(const Duration(minutes: 1)),
          ),
        ],
        budget: report(spent: 4, blocked: true),
      ),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);

    // Running now: every thread with a turn in flight, most recent first.
    expect(
      [for (final thread in overview.running) thread.id],
      ['s-run', 'a-run'],
    );
    expect(
      overview.running.every((thread) => thread.status == ThreadStatus.running),
      isTrue,
    );

    // Projects: one row per project, in name order, counts that add up to the
    // fleet's own.
    expect(
      [for (final row in overview.projects) row.name],
      ['alpha', 'alpha', 'beta'],
    );
    expect(
      overview.projects.fold<int>(0, (sum, row) => sum + row.threads),
      fixture.store.agents().length,
    );
    final beta = overview.projects.firstWhere(
      (row) => row.id == '/home/u/beta',
    );
    expect([beta.failed, beta.idle, beta.threads], [1, 1, 2]);
    final alpha = overview.projects.firstWhere(
      (row) => row.id == '/home/u/alpha',
    );
    expect([alpha.running, alpha.needsYou, alpha.ready], [1, 1, 1]);

    // Capacity: one row per host, and its threads add up too.
    expect(
      [for (final row in overview.capacity) row.host],
      ['local', 'studio'],
    );
    expect(
      overview.capacity.fold<int>(0, (sum, row) => sum + row.threads),
      fixture.store.agents().length,
    );
    expect(overview.capacity.first.needsYou, 1);

    // Spend: the hosts' reports together, and the cap nobody guessed at.
    expect(overview.spend?.spentUSD, 6);
    expect(overview.spend?.capUSD, 20);
    expect(overview.spend?.blocked, isTrue);

    // Needs you: the oldest asks, and no more than the design's three.
    expect([for (final waiting in overview.needsYou) waiting.id], ['tc-1']);
  });

  test('open sessions and threadless projects are counted', () async {
    // The case the sidebar showed and the Overview did not: three registered
    // projects, one fleet agent, and the rest of the work in sessions — one a
    // terminal is running a turn in. The Overview must agree with the tree.
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [
          project('/home/u/alpha'),
          project('/home/u/beta'),
          project('/home/u/gamma'),
        ],
        agents: [agent(id: 'a-idle', project: '/home/u/alpha', name: 'Fix')],
      ),
    ], now: now);
    SessionRow row(String id, {bool open = true, bool busy = false}) =>
        SessionRow(
          sessionID: id,
          title: 'Session $id',
          updatedAt: now
              .subtract(const Duration(minutes: 2))
              .millisecondsSinceEpoch,
          open: open,
          viewers: open ? 1 : 0,
          busy: busy,
        );
    fixture.serve('local', '/api/sessions/all', {
      'projects': [
        ProjectSessions(
          root: '/home/u/alpha',
          sessions: [
            row('sess_run', busy: true),
            row('sess_open'),
            // Closed: earlier work the sidebar folds away, not a thread the
            // host runs now.
            row('sess_old', open: false),
          ],
        ).toJson(),
        ProjectSessions(
          root: '/home/u/beta',
          sessions: [row('sess_beta_old', open: false)],
        ).toJson(),
      ],
    });
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);

    expect([for (final thread in overview.running) thread.id], ['sess_run']);
    expect(
      [for (final row in overview.projects) row.name],
      ['alpha', 'beta', 'gamma'],
      reason: 'every registered project has a row, threads or not',
    );
    final alpha = overview.projects.first;
    expect([alpha.threads, alpha.running, alpha.idle], [3, 1, 2]);
    expect(overview.projects[1].threads, 0);
    expect(overview.projects[2].threads, 0);
    expect(overview.capacity.single.threads, 3);
    expect(overview.agentNames, {'a-idle': 'Fix'});
  });

  test('needs you is at most three asks', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          for (var i = 0; i < 5; i++)
            agent(
              id: 'a-$i',
              status: AgentState.agentAwaitingApproval,
              pending: PendingRequest(
                kind: PendingKind.pendingApproval,
                id: 'tc-$i',
              ),
              lastActive: now.subtract(Duration(minutes: 10 + i)),
            ),
        ],
        queue: [
          for (var i = 0; i < 5; i++) ask('a-$i', Duration(minutes: 10 + i)),
        ],
      ),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);
    expect(inbox.asks, hasLength(5));
    expect(
      [for (final waiting in overview.needsYou) waiting.id],
      ['tc-4', 'tc-3', 'tc-2'],
    );
    expect(overviewAsks, 3);
  });

  test('an empty fleet has no spend and no rows', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);
    expect(overview.needsYou, isEmpty);
    expect(overview.running, isEmpty);
    expect(overview.projects, isEmpty);
    expect(overview.spend, isNull);
    // The host is still listed: a host with nothing on it is not nothing.
    expect(overview.capacity.single.threads, 0);
  });

  test('the waiting total counts every ask while the drawn list stays capped', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [
          for (var i = 0; i < 5; i++)
            agent(
              id: 'a-$i',
              status: AgentState.agentAwaitingApproval,
              pending: PendingRequest(
                kind: PendingKind.pendingApproval,
                id: 'tc-$i',
              ),
              lastActive: now.subtract(Duration(minutes: 10 + i)),
            ),
        ],
        queue: [
          for (var i = 0; i < 5; i++) ask('a-$i', Duration(minutes: 10 + i)),
        ],
      ),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);

    // The design draws three cards, and the count is what exists: a label that
    // says 3 for a queue of 5 under-reports the queue.
    expect(overview.needsYou, hasLength(3));
    expect(overview.needsYouTotal, 5);
    expect(inbox.asks, hasLength(5));
  });

  test('the model carries one freshness row per host and source', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        agents: [agent(id: 'a-1')],
        factoryItems: [factoryItem(id: 'item-1')],
      ),
      FixtureHost(
        name: 'studio',
        kind: HostKind.server,
        projects: [project('/srv/alpha')],
      ),
    ], now: now);
    await fixture.refresh();
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh();
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);

    final overview = buildOverview(fixture.store, inbox);

    expect(
      [
        for (final source in overview.sources)
          '${source.host}/${source.kind.name}',
      ],
      ['local/fleet', 'local/factory', 'studio/fleet', 'studio/factory'],
    );
    expect(
      {for (final source in overview.sources) source.kind},
      {SourceKind.fleet, SourceKind.factory},
    );
    expect(overview.sources.first.kind, SourceKind.fleet);
    // The factory answered, so its rows are loaded, not merely present.
    expect(
      overview.sources
          .where((source) => source.kind == SourceKind.factory)
          .every((source) => source.loaded),
      isTrue,
    );
  });

  test(
    'a factory read failure leaves the fleet\'s project counts intact',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [
            agent(
              id: 'a-1',
              status: AgentState.agentRunning,
              lastActive: now.subtract(const Duration(minutes: 3)),
            ),
          ],
        ),
      ], now: now);
      await fixture.refresh();
      final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
      addTearDown(factory.dispose);
      fixture.bridges['local']!.reply(
        'GET',
        '/api/factory/items',
        const FakeReply(
          500,
          headers: {'content-type': 'application/json'},
          body: '{"error":"offline"}',
        ),
      );
      await factory.refresh('local');
      expect(factory.loaded('local'), isFalse);
      final inbox = InboxModel(
        fixture.store,
        client: fixture.clientFor,
        factory: factory,
      );
      addTearDown(inbox.dispose);

      final overview = buildOverview(fixture.store, inbox);

      // One dead feed is named as itself: it does not empty the fleet's rows.
      expect([for (final row in overview.projects) row.id], ['/home/u/alpha']);
      expect(overview.projects.single.running, 1);
      expect(overview.capacity.single.host, 'local');
      expect(overview.capacity.single.threads, 1);

      final factorySource = overview.sources.singleWhere(
        (source) => source.kind == SourceKind.factory,
      );
      expect(factorySource.failureWords, 'offline');
      expect(factorySource.healthy, isFalse);
      // The factory never answered at all, so it holds no snapshot to be
      // stale: it is unavailable, and says so.
      expect(factorySource.unavailable, isTrue);
      expect(factorySource.stale, isFalse);
    },
  );

  test('activity is the newest first, capped', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    // The bridge answers oldest first (/api/audit/events is the audit tail,
    // which reads oldest first), so event 0 is the oldest and the last event
    // the newest.
    // The card is the newest [overviewActivity] of them, drawn newest first:
    // the last event the bridge sent leads, and the oldest are dropped.
    final audit = [
      for (var i = 0; i < overviewActivity + 5; i++)
        AuditEvent(
          ts: now
              .subtract(Duration(minutes: overviewActivity + 4 - i))
              .toIso8601String(),
          event: 'agent.spawn',
          detail: 'event $i',
        ),
    ];
    final overview = buildOverview(
      fixture.store,
      inbox,
      audit: FleetAudit(
        readings: [HostReading(host: 'local', at: now, value: audit)],
      ),
    );

    expect(overview.activity, hasLength(overviewActivity));
    expect(
      overview.activity.first.detail,
      audit.last.detail,
      reason: 'the newest event sent is the first row',
    );
    expect(
      [for (final event in overview.activity) event.detail],
      [
        for (
          var i = audit.length - 1;
          i >= audit.length - overviewActivity;
          i--
        )
          'event $i',
      ],
    );
    // Pinned as order, not just length: the last event sent is the first row,
    // and the rows run newest to oldest.
    expect(
      overview.activity.last.detail,
      audit[audit.length - overviewActivity].detail,
    );
  });

  test('a merged activity feed keeps the host behind each line', () async {
    final fixture = await ModelFixture.start([
      const FixtureHost(name: 'local'),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(
      fixture.store,
      inbox,
      audit: FleetAudit(
        readings: [
          HostReading(
            host: 'local',
            at: now,
            value: [
              AuditEvent(
                ts: now.subtract(const Duration(minutes: 5)).toIso8601String(),
                event: 'agent.spawn',
              ),
            ],
          ),
          HostReading(
            host: 'studio',
            at: now,
            value: [
              AuditEvent(
                ts: now.subtract(const Duration(minutes: 1)).toIso8601String(),
                event: 'agent.stop',
              ),
            ],
          ),
        ],
      ),
    );

    // Newest first across the sources, and every line still knows its host:
    // a merged feed drawn without one would read as a single history.
    expect(
      [for (final sourced in overview.sourcedActivity) sourced.host],
      ['studio', 'local'],
    );
    expect(
      [for (final sourced in overview.sourcedActivity) sourced.event.event],
      ['agent.stop', 'agent.spawn'],
    );
  });

  test(
    'a host that did not answer the spend is named, the rest still add',
    () async {
      final fixture = await ModelFixture.start([
        const FixtureHost(name: 'local'),
      ], now: now);
      await fixture.refresh();
      final inbox = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(inbox.dispose);

      const totals = UsageTotals(
        costUSD: 2,
        promptTokens: 10,
        completionTokens: 5,
        agentHours: 0.1,
        pRsShipped: 0,
      );
      final mixed = FleetUsage(
        by: 'project',
        readings: [
          HostReading(
            host: 'local',
            at: now,
            value: const UsageReport(
              range: fleetUsageWindow,
              totals: totals,
              series: [UsagePoint(key: '/srv/alpha', costUSD: 2, tokens: 15)],
            ),
          ),
          HostReading(
            host: 'build-box',
            at: now,
            failure: 'connection refused',
          ),
        ],
      );

      expect(
        [for (final failure in mixed.failures) failure.host],
        ['build-box'],
      );
      expect(mixed.failures.single.failure, 'connection refused');
      expect(
        mixed.totals?.costUSD,
        2,
        reason: 'the host that answered still adds',
      );

      // The Overview draws the same list beneath its spend card.
      final overview = buildOverview(
        fixture.store,
        inbox,
        usageByProject: mixed,
      );
      expect(
        [for (final failure in overview.spendFailures) failure.host],
        ['build-box'],
      );
    },
  );

  test('a project\'s pulls are counted by state', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal')],
        agents: [agent(id: 'a-1', project: '/home/u/marshal')],
      ),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(
      fixture.store,
      inbox,
      pulls: [
        pullView(number: 131, group: PullGroup.ready),
        pullView(number: 132, group: PullGroup.ready),
        pullView(number: 133, group: PullGroup.failing),
        pullView(number: 134, group: PullGroup.inProgress),
        pullView(number: 135, group: PullGroup.beingFixed),
      ],
    );

    // The row counts the two states its value names, joined on the project the
    // pull request came from.
    final row = overview.projects.single;
    expect([row.ciReady, row.ciFailing], [2, 1]);
    // Everything neither ready nor failing is in progress, and is one line
    // rather than a third column.
    expect(overview.moreInProgress, 2);
  });

  test(
    'two hosts at one root keep their spend, and an offline one is partial',
    () async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/srv/alpha')],
          agents: [agent(id: 'a-1', project: '/srv/alpha')],
          budget: report(spent: 2),
        ),
        FixtureHost(
          name: 'studio',
          projects: [project('/srv/alpha')],
          agents: [agent(id: 's-1', project: '/srv/alpha')],
          budget: report(spent: 4),
        ),
        // A host the fleet lists that answered none of the reads.
        const FixtureHost(name: 'build-box'),
      ], now: now);
      await fixture.refresh();
      final inbox = InboxModel(fixture.store, client: fixture.clientFor);
      addTearDown(inbox.dispose);

      UsageReport usage(String host, double cost) => UsageReport(
        range: fleetUsageWindow,
        totals: UsageTotals(
          costUSD: cost,
          promptTokens: 100,
          completionTokens: 50,
          agentHours: 0.1,
          pRsShipped: 0,
        ),
        series: [UsagePoint(key: '/srv/alpha', costUSD: cost, tokens: 150)],
      );

      // Two daemons list one root and spent different amounts; a third alias
      // of the studio daemon answered too, so it must not be counted twice;
      // and build-box could not answer at all.
      final byProject = FleetUsage(
        by: 'project',
        readings: [
          HostReading(
            host: 'local',
            instanceId: 'i-local',
            at: now,
            value: usage('local', 1.50),
          ),
          HostReading(
            host: 'studio',
            instanceId: 'i-studio',
            at: now,
            value: usage('studio', 4.25),
          ),
          HostReading(
            host: 'studio-alias',
            instanceId: 'i-studio',
            at: now,
            value: usage('studio-alias', 4.25),
          ),
          HostReading(
            host: 'build-box',
            at: now,
            failure: 'connection refused',
          ),
        ],
      );
      final byDay = FleetUsage(
        by: 'day',
        readings: [
          HostReading(
            host: 'local',
            at: now,
            value: const UsageReport(
              range: fleetUsageWindow,
              totals: UsageTotals(
                costUSD: 1.5,
                promptTokens: 0,
                completionTokens: 0,
                agentHours: 0,
                pRsShipped: 0,
              ),
              series: [UsagePoint(key: '2026-11-17', costUSD: 1.5, tokens: 0)],
            ),
          ),
          HostReading(host: 'studio', at: now, failure: 'timed out'),
        ],
      );

      final overview = buildOverview(
        fixture.store,
        inbox,
        usageByProject: byProject,
        usageByDay: byDay,
      );

      // The rows stay the daemon's: one root, two hosts, two spends.
      final rows = overview.projects
          .where((row) => row.id == '/srv/alpha')
          .toList();
      expect([for (final row in rows) row.host], ['local', 'studio']);
      expect([for (final row in rows) row.spendUSD], [1.50, 4.25]);

      // Each host keeps its own project key: `<host> · <project>` when several
      // hosts answered, so one daemon's spend never lands under another's.
      expect(
        {for (final point in byProject.series) point.key: point.costUSD},
        {'local · /srv/alpha': 1.50, 'studio · /srv/alpha': 4.25},
      );
      // Two aliases of one daemon count once in the series.
      expect(byProject.sources, hasLength(3));

      // One host could not answer, so the fleet total is partial and names it
      // — a total never reads as complete when a source is missing (F06).
      expect(overview.partial, isTrue);
      expect(overview.missing, ['build-box', 'studio']);
      expect(overview.spend?.partial, isTrue);
      expect(overview.spend?.missing, ['build-box']);
      // Every figure keeps the time it was read.
      expect(overview.readAt, now);
      expect(byProject.readAt, now);
    },
  );

  test('the project\'s spend comes from its usage point', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/marshal'), project('/home/u/other')],
        agents: [
          agent(id: 'a-1', project: '/home/u/marshal'),
          agent(id: 'a-2', project: '/home/u/other'),
        ],
      ),
    ], now: now);
    await fixture.refresh();
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    final overview = buildOverview(
      fixture.store,
      inbox,
      usageByProject: FleetUsage(
        by: 'project',
        readings: [
          HostReading(
            host: 'local',
            at: now,
            value: const UsageReport(
              range: '7d',
              totals: UsageTotals(
                costUSD: 5.92,
                promptTokens: 1200,
                completionTokens: 800,
                agentHours: 0.4,
                pRsShipped: 0,
              ),
              series: [
                UsagePoint(key: '/home/u/marshal', costUSD: 5.92, tokens: 2000),
              ],
            ),
          ),
        ],
      ),
    );

    // `key` is the project root when the report was read by=project, so the
    // series is joined the way the pulls are. A project the ledger does not
    // name spent nothing it can vouch for.
    expect(
      overview.projects
          .firstWhere((row) => row.id == '/home/u/marshal')
          .spendUSD,
      5.92,
    );
    expect(
      overview.projects.firstWhere((row) => row.id == '/home/u/other').spendUSD,
      0,
    );
  });
}
