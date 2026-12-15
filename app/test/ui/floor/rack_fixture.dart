import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/plan_progress.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import '../../model/support.dart';

/// The Floor a person with several lanes and workers sees: three lanes held
/// by orders with long titles and one empty, six workers on hosts and
/// projects with long names, one of them waiting on the person, and one
/// parked.
FloorModel busyRackFloor({DateTime? now}) {
  final at = now ?? DateTime.utc(2026, 11, 17, 12);
  const hostA = 'studio-box-under-the-stairs';
  const hostB = 'build-arm-mac-mini-two';
  const projectA = '/home/u/marshal-with-a-very-long-project-name';
  const projectB = '/home/u/widgets';

  final implementing = factoryItem(
    id: 'wo-12',
    title:
        'Make the Factory Floor lanes and workers section read well on a phone',
    state: 'implementing',
    project: projectA,
    repo: 'acme/marshal',
    workers: [
      factoryWorker(
        agentId: 'ag-impl-1',
        role: 'implementer',
        spawnEffectId: 'effect-1',
      ),
    ],
  );
  final asking = factoryItem(
    id: 'wo-13',
    title: 'Telemetry host reachability chips and a long name beside them',
    state: 'implementing',
    project: projectB,
    repo: 'acme/widgets',
    workers: [
      factoryWorker(
        agentId: 'ag-impl-2',
        role: 'implementer',
        spawnEffectId: 'effect-2',
      ),
    ],
    decision: contract.FactoryDecision.fromJson({
      'id': 'dec-1',
      'kind': 'question',
      'question': 'Keep the inspector docked at 1080px?',
      'reason': 'Medium opens it inside a sheet.',
      'effectId': 'effect-2',
      'createdAt': '2026-11-17T04:02:00Z',
    }),
  );
  final reviewing = factoryItem(
    id: 'wo-14',
    title: 'Reviewer parked beside a title that goes on and on past the edge',
    state: 'reviewing',
    project: projectB,
    repo: 'acme/widgets',
    workers: [
      factoryWorker(agentId: 'ag-rev-1', role: 'reviewer'),
      factoryWorker(agentId: 'ag-impl-3', role: 'implementer', parked: true),
    ],
  );
  final queuedOne = factoryItem(
    id: 'wo-15',
    title: 'Prioritize intake queue labels',
    state: 'queued',
    project: projectA,
    repo: 'acme/marshal',
  );

  QueueRow row(contract.FactoryItem item, {required bool lane}) => QueueRow(
    entry: contract.FactoryQueueEntry.fromJson({
      'itemId': item.id,
      'rank': 'a${item.id}',
      'lane': lane,
      if (!lane) 'waiting': 'lane',
    }),
    item: item,
    on: const [],
  );

  ThreadRef worker(
    String hostName,
    String id,
    String project, {
    String? activity,
    int? todosDone,
    int? todosTotal,
    String? model,
    String? provider,
  }) => threadFor(
    hostName,
    agent(
      id: id,
      project: project,
      status: contract.AgentState.agentRunning,
      activity: activity,
      lastActive: at.subtract(const Duration(minutes: 2)),
      todosDone: todosDone,
      todosTotal: todosTotal,
      model: model,
      provider: provider,
    ),
  );

  return buildFloorModel(
    items: [
      (host: hostA, item: implementing),
      (host: hostA, item: asking),
      (host: hostB, item: reviewing),
      (host: hostA, item: queuedOne),
    ],
    queueRows: [
      row(implementing, lane: true),
      row(asking, lane: true),
      row(reviewing, lane: true),
      row(queuedOne, lane: false),
    ],
    lanes: 4,
    held: 3,
    queueHost: hostA,
    workerAgents: [
      worker(
        hostA,
        'ag-impl-1',
        projectA,
        activity: 'file.edit app/lib/src/ui/kit/worker_rack.dart',
        todosDone: 3,
        todosTotal: 7,
        model: 'deepseek-v4.1-flash:1017',
        provider: 'ollama-cloud',
      ),
      worker(
        hostA,
        'ag-impl-2',
        projectB,
        activity: 'Waiting on you: keep the inspector docked at 1080px?',
      ),
      worker(
        hostB,
        'ag-rev-1',
        projectB,
        activity: 'shell.run go test ./... -run TestSomethingVeryLongIndeed',
        model: 'gpt-x',
        provider: 'openai',
      ),
    ],
    planProgress: const {(hostA, 'wo-12'): PlanTaskProgress(total: 5, done: 2)},
    independentAgents: [
      worker(
        hostB,
        'ag-coord-1',
        projectA,
        activity: 'Balancing host queues across every reachable machine',
      ),
    ],
    hosts: [
      HostCapacity(
        host: hostA,
        reach: HostReach.live,
        lastContact: at,
        threads: 3,
        needsYou: 1,
      ),
      HostCapacity(
        host: hostB,
        reach: HostReach.live,
        lastContact: at,
        threads: 2,
        needsYou: 0,
      ),
    ],
    needsYouCount: 1,
    readyPullCount: 0,
    selectedItemId: implementing.id,
  );
}

/// The Floor of the strix incident of 13 December: an order whose review has
/// finished waits for the lane its not-alongside partner holds. Its reviewer
/// has reported and gone idle, its last tool still on record, and the queue
/// names the partner. Nothing of the waiting order is running.
FloorModel partnerWaitFloor({DateTime? now}) {
  final at = now ?? DateTime.utc(2026, 11, 17, 12);
  const host = 'strix';
  const project = '/home/u/marshal';

  final partner = factoryItem(
    id: '3985f4c1',
    title: 'Journal size 3: compaction',
    state: 'implementing',
    project: project,
    repo: 'acme/marshal',
    workers: [
      factoryWorker(
        agentId: 'ag-impl-p',
        role: 'implementer',
        spawnEffectId: 'effect-p',
      ),
    ],
  );
  final waiting = factoryItem(
    id: '05f6edb2',
    title: 'Fast restart 1: agents survive re-exec',
    state: 'reviewing',
    project: project,
    repo: 'acme/marshal',
    notAlongside: [partner.id],
    workers: [
      factoryWorker(agentId: 'ag-impl-w', role: 'implementer', parked: true),
      factoryWorker(agentId: 'ag-rev-w', role: 'reviewer'),
    ],
  );

  QueueRow row(
    contract.FactoryItem item, {
    bool lane = false,
    String? waiting,
  }) {
    final on = waiting == null ? const <String>[] : [partner.id];
    return QueueRow(
      entry: contract.FactoryQueueEntry.fromJson({
        'itemId': item.id,
        'rank': lane ? 'a0' : 'a1',
        'lane': lane,
        'waiting': waiting,
        'on': on,
      }),
      item: item,
      on: on,
    );
  }

  return buildFloorModel(
    items: [(host: host, item: partner), (host: host, item: waiting)],
    queueRows: [
      row(partner, lane: true),
      row(waiting, waiting: 'not_alongside'),
    ],
    lanes: 1,
    held: 1,
    queueHost: host,
    workerAgents: [
      threadFor(
        host,
        agent(
          id: 'ag-impl-p',
          project: project,
          status: contract.AgentState.agentRunning,
          activity: 'file.edit web/bridge/factory_journal.go',
          lastActive: at.subtract(const Duration(seconds: 30)),
        ),
      ),
      threadFor(
        host,
        agent(
          id: 'ag-rev-w',
          project: project,
          status: contract.AgentState.agentIdle,
          activity: 'file.read go.mod',
          lastActive: at.subtract(const Duration(hours: 3)),
        ),
      ),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: host,
        reach: HostReach.live,
        lastContact: at,
        threads: 2,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    selectedItemId: waiting.id,
  );
}

/// A busy factory with a long tail of parked sessions: [lanes] lanes all held,
/// five workers running, and [parked] parked reviewers, a few of them of items
/// that wait on the person. The rack that crowded out the workers.
FloorModel manyParkedRackFloor({
  DateTime? now,
  int lanes = 8,
  int parked = 31,
}) {
  final at = now ?? DateTime.utc(2026, 11, 17, 12);
  const host = 'strix';
  const project = '/home/u/marshal';

  final laneItems = [
    for (var i = 0; i < lanes; i++)
      factoryItem(
        id: 'wo-lane-$i',
        title: 'Lane order ${i + 1}: keep the rack short',
        state: 'implementing',
        project: project,
        repo: 'acme/marshal',
        workers: [
          // Five of the lanes' orders have a worker running.
          if (i < 5)
            factoryWorker(
              agentId: 'ag-lane-$i',
              role: 'implementer',
              spawnEffectId: 'effect-lane-$i',
            ),
        ],
      ),
  ];
  final parkedItems = [
    for (var i = 0; i < parked; i++)
      factoryItem(
        id: 'wo-parked-$i',
        title: 'Parked order ${i + 1}',
        // Three of them wait on the person; the rest are in review.
        state: i % 11 == 5 ? 'needs_input' : 'reviewing',
        project: project,
        repo: 'acme/marshal',
        updatedAt: at.subtract(Duration(hours: i + 1)),
        workers: [
          factoryWorker(
            agentId: 'ag-parked-$i',
            role: i.isEven ? 'reviewer' : 'implementer',
            parked: true,
          ),
        ],
      ),
  ];

  return buildFloorModel(
    items: [
      for (final item in [...laneItems, ...parkedItems])
        (host: host, item: item),
    ],
    queueRows: [
      for (final item in laneItems)
        QueueRow(
          entry: contract.FactoryQueueEntry.fromJson({
            'itemId': item.id,
            'rank': 'a${item.id}',
            'lane': true,
          }),
          item: item,
          on: const [],
        ),
    ],
    lanes: lanes,
    held: lanes,
    queueHost: host,
    workerAgents: [
      for (var i = 0; i < 5; i++)
        threadFor(
          host,
          agent(
            id: 'ag-lane-$i',
            project: project,
            status: contract.AgentState.agentRunning,
            activity: 'file.edit app/lib/src/ui/kit/worker_rack.dart',
            lastActive: at.subtract(Duration(minutes: i + 1)),
          ),
        ),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: host,
        reach: HostReach.live,
        lastContact: at,
        threads: 5,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
  );
}
