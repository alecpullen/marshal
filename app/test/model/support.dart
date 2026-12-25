import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// One agent as a test writes one: every field it does not name is the
/// quietest value there is.
AgentStatus agent({
  String id = 'a-1',
  String project = '/home/u/alpha',
  String? name,
  AgentState status = AgentState.agentIdle,
  int? changedFiles,
  String? prUrl,
  PendingRequest? pending,
  String? activity,
  String? externalAgent,
  bool? planning,
  DateTime? lastActive,
  int? todosDone,
  int? todosTotal,
  String? todoCurrent,
  String? model,
  String? provider,
  String? preset,
  List<WorkerSubagent>? subagents,
  bool? held,
}) => AgentStatus(
  id: id,
  project: project,
  name: name,
  status: status,
  changedFiles: changedFiles,
  prUrl: prUrl,
  pending: pending,
  activity: activity,
  externalAgent: externalAgent,
  planning: planning,
  todosDone: todosDone,
  todosTotal: todosTotal,
  todoCurrent: todoCurrent,
  model: model,
  provider: provider,
  preset: preset,
  subagents: subagents,
  held: held,
  updatedAt: (lastActive ?? DateTime.utc(2026, 11, 17, 4)).toIso8601String(),
);

/// One project as a test writes one.
ProjectStatus project(
  String root, {
  String? id,
  String? mcpProjectID,
  String? repoID,
}) => ProjectStatus(
  id: id,
  root: root,
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
  mcpProjectID: mcpProjectID,
  repoID: repoID,
);

/// One host the fixture serves, and what its bridge answers with.
class FixtureHost {
  const FixtureHost({
    required this.name,
    this.kind = HostKind.local,
    this.agents = const [],
    this.projects = const [],
    this.queue = const [],
    this.budget,
    this.models,
    this.factoryItems = const [],
    this.factoryStatuses = const {},
    this.factoryHealth,
  });

  final String name;
  final HostKind kind;
  final List<AgentStatus> agents;
  final List<ProjectStatus> projects;
  final List<InboxItem> queue;
  final BudgetReport? budget;

  /// GET /api/models as the host answers it: the providers and model slots a
  /// start's readiness is read from. Null is a bridge that does not serve the
  /// route, which answers 404.
  final ModelsConfig? models;

  /// The work items its bridge reports (F6).
  final List<FactoryItem> factoryItems;

  /// What its bridge derives about those items (legibility plan 1): the status
  /// route's answer, keyed by item id.
  final Map<String, FactoryItemStatus> factoryStatuses;

  /// How that bridge's factory itself is doing (legibility plan 4), or null
  /// when it does not serve health — an older bridge, which answers 404.
  final FactoryHealth? factoryHealth;
}

/// One work item as a test writes one: every field it does not name is the
/// quietest value there is.
FactoryItem factoryItem({
  String id = 'item-1',
  String title = 'Work item thread',
  String state = 'implementing',
  String stage = '',
  String project = '/home/u/alpha',
  String repo = 'repo-1',
  int version = 1,
  String plan = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  Map<String, Object?>? planFrom,
  Map<String, Object?>? specFrom,
  List<FactoryWorker> workers = const [],
  List<FactoryRound> rounds = const [],
  List<FactoryPR> prs = const [],
  List<FactoryEffect> effects = const [],
  List<FactoryEvent> history = const [],
  List<String> needs = const [],
  List<String> notAlongside = const [],
  List<FactoryApproval> approvals = const [],
  FactoryDecision? decision,
  FactoryCompletion? completion,
  Map<String, dynamic>? prePushCheck,
  DateTime? updatedAt,
  String? rank,
  FactorySubmissionRef? submission,
  FactoryStack? stack,
  List<String> leftForPerson = const [],
  List<FactoryRevisionProposal> proposals = const [],
  List<Map<String, dynamic>> verification = const [],
  String? priority,
}) => FactoryItem.fromJson({
  'id': id,
  'title': title,
  'state': state,
  'stage': stage,
  'repoId': repo,
  'projectRoot': project,
  'hostId': 'local',
  'branch': 'factory/$id',
  'baseSha': 'base-1',
  'version': version,
  'draft': {
    'requestId': 'req-1',
    'title': title,
    'plan': plan,
    'spec': 'Ship the work item thread.',
    'config': {
      'repoId': repo,
      'projectRoot': project,
      'hostId': 'local',
      'targetBranch': 'main',
      'workspace': '',
      'native': true,
      'implementerRouting': null,
      'reviewerRouting': null,
      'reviewerInstructions': '',
      'implementerAuto': true,
      'expectedChecks': [],
      'noRequiredCiAcknowledged': true,
      'maxRounds': 3,
      'ciPollSeconds': 30,
      'ciWaitSeconds': 900,
      'prePushCheck': ?prePushCheck,
    },
    // Where the text was read from, when the request named a file instead of
    // sending it (factory-authoring 4 D2).
    'planFrom': ?planFrom,
    'specFrom': ?specFrom,
  },
  'approvals': [for (final approval in approvals) approval.toJson()],
  'grants': [],
  'rounds': [for (final round in rounds) round.toJson()],
  'workers': [for (final worker in workers) worker.toJson()],
  'prs': [for (final pr in prs) pr.toJson()],
  'effects': [for (final effect in effects) effect.toJson()],
  'decision': decision?.toJson(),
  'history': [for (final event in history) event.toJson()],
  if (needs.isNotEmpty) 'needs': needs,
  if (notAlongside.isNotEmpty) 'notAlongside': notAlongside,
  if (completion != null) 'completion': completion.toJson(),
  'rank': ?rank,
  'submission': ?submission?.toJson(),
  'stack': ?stack?.toJson(),
  if (leftForPerson.isNotEmpty) 'leftForPerson': leftForPerson,
  if (proposals.isNotEmpty)
    'proposals': [for (final proposal in proposals) proposal.toJson()],
  if (verification.isNotEmpty) 'verification': verification,
  'priority': ?priority,
  'createdAt': '2026-11-17T09:00:00Z',
  'approvedAt': '2026-11-17T09:05:00Z',
  'updatedAt': (updatedAt ?? DateTime.utc(2026, 11, 17, 10)).toIso8601String(),
});

/// The items the summary list names: closed work is left out, except a closed
/// item a listed item needs, as the bridge does.
List<FactoryItem> factorySummaryItems(List<FactoryItem> items) {
  final needed = {
    for (final item in items)
      if (item.state != 'closed') ...?item.needs,
  };
  return [
    for (final item in items)
      if (item.state != 'closed' || needed.contains(item.id)) item,
  ];
}

/// One item as the bridge's summary list sends it (contract.FactoryItemSummary,
/// web/bridge/factory_item_summary.go): the latest round and approval alone,
/// the plan reduced to its head and task numbers, the effects and the journal
/// a list reads, and nothing of the proposals. A deliberate copy of the Go
/// rules, so a screen test fails when a list reads what a summary leaves out.
Map<String, dynamic> factorySummaryJson(FactoryItem item) {
  final json = item.toJson();
  final rounds = (json['rounds'] as List).cast<Map<String, dynamic>>();
  json['roundCount'] = rounds.length;
  json['rounds'] = rounds.isEmpty ? [] : [rounds.last];

  final approvals = (json['approvals'] as List).cast<Map<String, dynamic>>();
  final plan = approvals.isEmpty
      ? (json['draft'] as Map<String, dynamic>)['plan'] as String
      : approvals.last['plan'] as String;
  json['draft'] = {
    ...(json['draft'] as Map<String, dynamic>),
    'plan': '',
    'spec': '',
  };
  json['approvals'] = approvals.isEmpty
      ? []
      : [
          {...approvals.last, 'plan': '', 'spec': ''},
        ];
  json['planHead'] =
      plan
          .split('\n')
          .map((line) => line.trim())
          .where((line) => line.isNotEmpty && !line.startsWith('#'))
          .firstOrNull ??
      '';
  final tasks = <int>[];
  for (final match in RegExp(
    r'^ {0,3}##\s+Task\s+(\d+)\b',
    multiLine: true,
  ).allMatches(plan)) {
    final n = int.parse(match.group(1)!);
    if (!tasks.contains(n)) tasks.add(n);
  }
  json['planTasks'] = tasks;
  json.remove('proposals');

  final effects = (json['effects'] as List).cast<Map<String, dynamic>>();
  final workers = (json['workers'] as List).cast<Map<String, dynamic>>();
  final spawns = {for (final worker in workers) worker['spawnEffectId']};
  final delegated = <Object?, int>{};
  for (var i = 0; i < effects.length; i++) {
    final turn = effects[i]['delegated'];
    if (turn is Map<String, dynamic>) delegated[turn['workerId']] = i;
  }
  final keep = {
    if (effects.isNotEmpty) effects.length - 1,
    ...delegated.values,
    for (var i = 0; i < effects.length; i++)
      if (effects[i]['status'] == 'prepared' ||
          effects[i]['status'] == 'dispatched' ||
          spawns.contains(effects[i]['id']))
        i,
  };
  json['effects'] = [
    for (var i = 0; i < effects.length; i++)
      if (keep.contains(i)) effects[i],
  ];

  const markers = {
    'ci_wait',
    'pr_conflicting',
    'restack_conflict',
    'ready_conflicting',
    'completion_merge_conflict',
  };
  final history = (json['history'] as List).cast<Map<String, dynamic>>();
  var start = history.length - 20;
  final last = <String, int>{};
  for (var i = 0; i < history.length; i++) {
    if (markers.contains(history[i]['kind'])) last[history[i]['kind']] = i;
  }
  for (final at in last.values) {
    if (at < start) start = at;
  }
  if (start < history.length - 200) start = history.length - 200;
  if (start < 0) start = 0;
  json['history'] = history.sublist(start);
  return json;
}

/// One CI check as a test writes one: a check run names the app that runs it,
/// a commit status its own context.
FactoryCheck factoryCheck({
  String kind = 'check_run',
  String name = 'build',
  int appID = 42,
  String observedAt = '2026-11-17T09:10:00Z',
  String status = 'completed',
  String conclusion = 'success',
}) => FactoryCheck.fromJson({
  'key': {'kind': kind, 'name': name, 'appId': appID},
  'id': 'check-$name-$appID',
  'sha': 'head-1',
  'status': status,
  'conclusion': conclusion,
  'url': '',
  'logTail': '',
  'observedAt': observedAt,
});

/// One round's CI as a test writes one.
FactoryCI factoryCI({
  List<FactoryCheck> checks = const [],
  String observedAt = '2026-11-17T09:10:00Z',
  String headSHA = 'head-1',
}) => FactoryCI.fromJson({
  'headSha': headSHA,
  'checks': [for (final check in checks) check.toJson()],
  'complete': true,
  'observedAt': observedAt,
});

/// One round as a test writes one; a null [ci] is a round that recorded none.
/// [causes] names what the round was for, omitted for a round journalled
/// before causes existed.
FactoryRound factoryRound({
  int number = 1,
  FactoryCI? ci,
  FactoryReport? review,
  int approvalRevision = 1,
  String? carriedReviewFrom,
  List<String>? causes,
  FactoryOCRRun? ocrRun,
}) => FactoryRound.fromJson({
  'number': number,
  'approvalRevision': approvalRevision,
  'implementEffectId': 'effect-$number',
  'baseSha': 'base-1',
  'headSha': 'head-$number',
  'treeSha': 'tree-$number',
  'ci': ci?.toJson(),
  'review': review?.toJson(),
  'carriedReviewFrom': ?carriedReviewFrom,
  'ocrRun': ?ocrRun?.toJson(),
  'startedAt': '2026-11-17T09:00:00Z',
  'finishedAt': '2026-11-17T09:20:00Z',
  'causes': ?causes,
});

/// One round's Open Code Review shadow evidence as a test writes one: keyed to
/// the round (base-1, head-1, approval revision 1) unless told otherwise, so a
/// test that wants stale evidence gives a different head.
FactoryOCRRun factoryOcrRun({
  String state = 'complete',
  String effectId = 'effect-review',
  int approvalRevision = 1,
  String baseSha = 'base-1',
  String headSha = 'head-1',
  String? ocrBaseSha,
  String? ocrHeadSha,
  String? sessionId = 'ocr-session-1',
  Map<String, Object?>? comparison,
  String? reasonCode,
  String? engineVersion = '0.1.0',
  String? provider = 'local',
  String? model = 'qwen3-coder',
  int? selected,
  int? completed,
  int? reused,
  int? failed,
  int? waived,
  int? excluded,
  List<String>? excludedPaths,
  List<Map<String, Object?>>? failedItems,
  int? elapsedMs,
  Map<String, Object?>? usage,
  List<Map<String, Object?>>? findings,
  bool? truncated,
}) => FactoryOCRRun.fromJson({
  'effectId': effectId,
  'approvalRevision': approvalRevision,
  'baseSha': baseSha,
  'headSha': headSha,
  'ocrBaseSha': ?ocrBaseSha,
  'ocrHeadSha': ?ocrHeadSha,
  'ocrSessionId': ?sessionId,
  'profile': 'local',
  'digest': 'a1' * 32,
  'state': state,
  'reasonCode': ?reasonCode,
  'engineVersion': ?engineVersion,
  'provider': ?provider,
  'model': ?model,
  if (selected != null)
    'coverage': {
      'selected': selected,
      'completed': ?completed,
      'reused': ?reused,
      'failed': ?failed,
      'waived': ?waived,
      'excluded': ?excluded,
      'excludedPaths': ?excludedPaths,
      'failedItems': ?failedItems,
    },
  'elapsedMs': ?elapsedMs,
  'usage': ?usage,
  'findings': ?findings,
  'truncated': ?truncated,
  'comparison': ?comparison,
});

/// One review finding as a test writes one: a [reportedSeverity] is the
/// severity the reviewer stated when the bridge recorded [severity] instead.
ReviewFinding factoryFinding({
  String severity = 'should-fix',
  String title = 'a finding',
  String? path = 'lib/a.dart',
  int? line,
  String? reportedSeverity,
}) => ReviewFinding.fromJson({
  'severity': severity,
  'title': title,
  'path': ?path,
  'line': ?line,
  'reportedSeverity': ?reportedSeverity,
});

/// One reviewer OCR adjudication as a test writes one (factory OCR D5): the
/// evidence id it names, the decision, the reviewer's reason, and for a
/// confirmed or duplicate decision the 1-based retained finding it maps to.
FactoryOCRDisposition factoryOcrDisposition({
  String runID = 'run-1',
  required String evidenceID,
  String status = 'confirmed',
  String reason = '',
  int? finding,
}) => FactoryOCRDisposition.fromJson({
  'runId': runID,
  'evidenceId': evidenceID,
  'status': status,
  if (reason.isNotEmpty) 'reason': reason,
  'finding': ?finding,
});

/// One completed review as a test writes one: its head is round [number]'s by
/// default, which is what makes it a review of that round.
FactoryReport factoryReview({
  int number = 1,
  String outcome = 'complete',
  bool inputsAccessible = true,
  String? headSHA,
  String? baseSHA,
  List<ReviewFinding> findings = const [],
  List<FactoryOCRDisposition> ocrDispositions = const [],
}) => FactoryReport.fromJson({
  'operationId': 'review-$number',
  'outcome': outcome,
  'summary': '',
  'question': '',
  'reason': '',
  'baseSha': baseSHA ?? 'base-1',
  'headSha': headSHA ?? 'head-$number',
  'inputsAccessible': inputsAccessible,
  'findings': [for (final finding in findings) finding.toJson()],
  if (ocrDispositions.isNotEmpty)
    'ocrDispositions': [
      for (final disposition in ocrDispositions) disposition.toJson(),
    ],
});

/// One approval as a test writes one, under the draft's own config.
FactoryApproval factoryApproval({
  int revision = 1,
  List<FactoryCheckKey> expectedChecks = const [],
  bool noRequiredCIAcknowledged = true,
  String? ocrMode,
  String ocrProfile = 'local',
  List<Map<String, dynamic>> acceptanceCriteria = const [],
}) => FactoryApproval.fromJson({
  'revision': revision,
  'plan': '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  'spec': 'Ship the work item thread.',
  'planHash': 'hash-$revision',
  if (acceptanceCriteria.isNotEmpty) 'acceptanceCriteria': acceptanceCriteria,
  if (acceptanceCriteria.isNotEmpty)
    'acceptanceCriteriaDigest': 'sha256:criteria-test',
  'config': {
    'repoId': 'repo-1',
    'projectRoot': '/home/u/alpha',
    'hostId': 'local',
    'targetBranch': 'main',
    'workspace': '',
    'native': true,
    'implementerRouting': null,
    'reviewerRouting': null,
    'reviewerInstructions': '',
    'implementerAuto': true,
    'expectedChecks': [for (final check in expectedChecks) check.toJson()],
    'noRequiredCiAcknowledged': noRequiredCIAcknowledged,
    'maxRounds': 3,
    'ciPollSeconds': 30,
    'ciWaitSeconds': 900,
    if (ocrMode != null)
      'ocr': {
        'mode': ocrMode,
        'profile': ocrProfile,
        'digest': 'a1' * 32,
        'origin': 'http://127.0.0.1:11434',
        'model': 'qwen3-coder',
        'version': '0.1.0',
      },
  },
  'implementerSubagents': {'enabled': false, 'concurrency': 0},
  'reviewerSubagents': {'enabled': false, 'concurrency': 0},
  'approvedAt': '2026-11-17T09:05:00Z',
});

/// One factory worker as a test writes one.
FactoryWorker factoryWorker({
  String agentId = 'agent-1',
  String sessionId = 'sess-1',
  String role = 'implementer',
  bool parked = false,
  String? spawnEffectId,
}) => FactoryWorker.fromJson({
  'agentId': agentId,
  'sessionId': sessionId,
  'role': role,
  'spawnEffectId': spawnEffectId ?? 'effect-$role',
  'parked': parked,
  'subagents': {'enabled': false, 'concurrency': 0},
});

/// One factory effect as the bridge journals it: a step of the item's run, in
/// the status it holds, naming the worker it starts when it has one.
FactoryEffect factoryEffect(
  String kind, {
  String status = 'dispatched',
  String? id,
  String workerRole = 'implementer',
  FactoryWorker? worker,
  String? poolModel,
  String? poolReason,
}) => FactoryEffect.fromJson({
  if (poolModel != null) 'poolRoute': {'model': poolModel},
  'poolReason': ?poolReason,
  'id': id ?? 'effect-$kind',
  'kind': kind,
  'status': status,
  'workerRole': workerRole,
  'round': 1,
  'approvalRevision': 1,
  'worker': worker?.toJson(),
  'expectedHead': 'head-1',
  'expectedBase': 'base-1',
  'createdAt': '2026-11-17T09:00:00Z',
});

/// One linked pull request as a test writes one: the item's own record of the
/// reviewed identity a merge names.
FactoryPR factoryPR({
  int number = 412,
  String nodeID = 'node-412',
  String? forgeID,
  String headSHA = 'head-412',
  String baseRef = 'main',
  String state = 'open',
  bool draft = false,
}) => FactoryPR.fromJson({
  'number': number,
  'url': 'https://forge.test/o/r/pull/$number',
  'nodeId': nodeID,
  'forgeId': ?forgeID,
  'headRef': 'factory/item-1',
  'baseRef': baseRef,
  'headSha': headSHA,
  'baseSha': 'base-1',
  'state': state,
  'draft': draft,
});

/// One history entry as a test writes one.
FactoryEvent factoryEvent(
  int sequence,
  String kind,
  String message, {
  String effectId = '',
  String at = '2026-11-17T09:30:00Z',
  bool? auto,
}) => FactoryEvent.fromJson({
  'sequence': sequence,
  'at': at,
  'kind': kind,
  'message': message,
  'effectId': effectId,
  'auto': ?auto,
});

/// A store over in-process fake bridges, one per host: the fixture every
/// model test reads fleet state through, so no test touches the developer's
/// daemon, config or network.
class ModelFixture {
  ModelFixture._({
    required this.bridges,
    required this.frames,
    required this.registry,
    required this.store,
    required this.clock,
    required this.clients,
  });

  /// One fake bridge per host, by host name.
  final Map<String, FakeBridge> bridges;

  /// The fleet stream of each host, which a test writes deltas to.
  final Map<String, FakeStream> frames;

  final HostRegistry registry;
  final FleetStore store;
  final FixtureClock clock;

  /// The client that reaches each host, by host name: what a model that
  /// writes (an answer, a spawn) posts through.
  final Map<String, BridgeClient> clients;

  /// The client for [host].
  BridgeClient clientFor(String host) => clients[host]!;

  /// Starts the fixture: one bridge per host, the snapshot routes they
  /// answer with, and a store over the hosts discovery finds.
  static Future<ModelFixture> start(
    List<FixtureHost> hosts, {
    DateTime? now,
    SetupMemory? setupMemory,
  }) async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final clock = FixtureClock(now ?? DateTime.utc(2026, 11, 17, 4));
    final bridges = <String, FakeBridge>{};
    final frames = <String, FakeStream>{};
    final transports = <String, Transport>{};
    final clients = <String, BridgeClient>{};
    final streams = <String, EventStream>{};

    for (final host in hosts) {
      final box = await socketBridge('${host.name}.sock');
      final bridge = box.bridge;
      bridges[host.name] = bridge;
      frames[host.name] = bridge.stream('GET', '/api/events');
      bridge
        ..reply(
          'GET',
          '/api/agents',
          _json([for (final a in host.agents) a.toJson()]),
        )
        ..reply(
          'GET',
          '/api/projects',
          _json([for (final p in host.projects) p.toJson()]),
        )
        ..reply(
          'GET',
          '/api/inbox',
          _json(
            Inbox(
              groups: const InboxGroups(
                needsYou: [],
                running: [],
                ready: [],
                earlier: [],
              ),
              queue: host.queue,
            ).toJson(),
          ),
        )
        ..reply(
          'GET',
          '/api/factory/items',
          // The list the Studio reads is the summary list: closed work left
          // out, each item cut down to what a list draws, so every screen
          // test below runs on what the bridge really sends.
          _json({
            'items': [
              for (final item in factorySummaryItems(host.factoryItems))
                factorySummaryJson(item),
            ],
            'closedWorkerIds': [
              for (final item in host.factoryItems)
                if (!factorySummaryItems(host.factoryItems).contains(item))
                  for (final worker in item.workers) worker.agentID,
            ],
          }),
        )
        ..reply(
          'GET',
          '/api/factory/statuses',
          _json(FactoryStatuses(statuses: host.factoryStatuses).toJson()),
        )
        ..reply(
          'GET',
          '/api/factory/health',
          host.factoryHealth == null
              ? const FakeReply(
                  404,
                  body: '{"error":"factory health is not available"}',
                )
              : _json(host.factoryHealth!.toJson()),
        )
        ..reply(
          'GET',
          '/api/models',
          host.models == null
              ? const FakeReply(404, body: '{"error":"no models configured"}')
              : _json(host.models!.toJson()),
        )
        ..reply(
          'GET',
          '/api/budgets',
          host.budget == null
              ? const FakeReply(404, body: '{"error":"no budgets"}')
              : _json(host.budget!.toJson()),
        );
      // An item opened is read whole by its id: the one route that is not a
      // summary. Its status is read on its own (fast statuses spec D1), and an
      // item without one answers the route's own word for that.
      for (final item in host.factoryItems) {
        bridge.reply(
          'GET',
          '/api/factory/items/${item.id}',
          _json({'item': item.toJson()}),
        );
        final status = host.factoryStatuses[item.id];
        bridge.reply(
          'GET',
          '/api/factory/items/${item.id}/status',
          status == null
              ? const FakeReply(404, body: '{"error":"unknown factory item"}')
              : _json(status.toJson()),
        );
      }
      final transport = box.transport;
      transports[host.name] = transport;
      clients[host.name] = BridgeClient(transport);
    }

    final registry = HostRegistry(
      discovery: () async => [
        for (final host in hosts)
          HostSpec(
            name: host.name,
            kind: host.kind,
            client: clients[host.name]!,
          ),
      ],
      fleetFor: (client) {
        final name = clients.entries
            .firstWhere((entry) => identical(entry.value, client))
            .key;
        return streams[name] = EventStream(
          transports[name]!,
          '/api/events',
          now: clock.now,
          wait: clock.wait,
          jitter: 0,
          // The window the store's own tests advance the clock over, named
          // rather than inherited: the production default outlasts the
          // bridge's 25s heartbeat.
          staleAfter: const Duration(seconds: 10),
        );
      },
    );
    await registry.discover();
    final store = FleetStore(
      registry,
      now: clock.now,
      setupMemory: setupMemory,
    );
    final fixture = ModelFixture._(
      bridges: bridges,
      frames: frames,
      registry: registry,
      store: store,
      clock: clock,
      clients: clients,
    );
    addTearDown(() async {
      store.dispose();
      registry.dispose();
      for (final bridge in bridges.values) {
        await bridge.close();
      }
    });
    return fixture;
  }

  /// Reads every host's snapshot.
  Future<void> refresh() async {
    for (final name in bridges.keys) {
      await store.refresh(name);
    }
  }

  /// Every request [host]'s bridge received, oldest first.
  List<RecordedRequest> requests(String host) =>
      List.unmodifiable(bridges[host]!.requests);

  /// Replaces what [host]'s bridge answers `GET path` with from now on.
  ///
  /// [delay] holds the answer back, so a test can have a read in flight while
  /// it does something else — the reply is chosen when the request arrives,
  /// so re-serving the route afterwards changes the next request only.
  void serve(String host, String path, Object body, {Duration? delay}) =>
      bridges[host]!.reply(
        'GET',
        path,
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode(body),
          delay: delay,
        ),
      );

  /// Replaces what [host]'s bridge answers `POST path` with from now on.
  ///
  /// [serve] is the read side; an action a model takes — an override, a
  /// retry — is a POST, and a test that expects one has to answer it.
  void servePost(String host, String path, Object body) => bridges[host]!.reply(
    'POST',
    path,
    FakeReply(
      200,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode(body),
    ),
  );

  /// Makes [host]'s bridge refuse `GET path` with [status] from now on.
  void fail(
    String host,
    String path, {
    int status = 500,
    String body = '{"error":"not available"}',
  }) => bridges[host]!.reply('GET', path, FakeReply(status, body: body));

  /// Sends one fleet delta, as the bridge's own frame, to [host]'s stream.
  void delta(String host, Map<String, Object?> json) {
    frames[host]!.write('data: ${jsonEncode(json)}\n\n');
  }

  /// Sends the replay-overflow nudge that makes the client fetch again.
  void overflow(String host) {
    frames[host]!.write('data: {"type":"replay_overflow"}\n\n');
  }
}

FakeReply _json(Object body) => FakeReply(
  200,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

/// Lets the event loop and the fake bridges run, so a delta written to a
/// stream has been delivered, applied and notified.
Future<void> settle() async {
  for (var i = 0; i < 5; i++) {
    await pumpEventQueue();
    await Future<void>.delayed(const Duration(milliseconds: 5));
  }
}

/// Waits for [check] to hold, letting the bridges answer meanwhile: a
/// snapshot and a delta both land asynchronously, and a test should say what
/// it waits for rather than how long.
Future<void> eventually(bool Function() check, {String reason = ''}) async {
  for (var i = 0; i < 200; i++) {
    if (check()) return;
    await pumpEventQueue();
    await Future<void>.delayed(const Duration(milliseconds: 5));
  }
  fail('condition never became true${reason.isEmpty ? '' : ': $reason'}');
}

/// A clock a test advances, so a backoff, a stale deadline or an age passes
/// at once (`test/client/event_stream_test.dart`'s FakeClock).
class FixtureClock {
  FixtureClock(this._now);

  DateTime _now;
  final _pending = <_Wait>[];

  DateTime now() => _now;

  Future<void> wait(Duration duration) {
    final wait = _Wait(_now.add(duration), Completer<void>());
    _pending.add(wait);
    return wait.completer.future;
  }

  /// Moves time on, completing every wait that is now due.
  void advance(Duration duration) {
    _now = _now.add(duration);
    final due = [
      for (final wait in _pending)
        if (!wait.deadline.isAfter(_now)) wait,
    ];
    due.sort((a, b) => a.deadline.compareTo(b.deadline));
    for (final wait in due) {
      _pending.remove(wait);
      wait.completer.complete();
    }
  }
}

class _Wait {
  _Wait(this.deadline, this.completer);

  final DateTime deadline;
  final Completer<void> completer;
}
