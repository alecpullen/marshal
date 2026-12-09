import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/rack_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import 'support.dart';

ThreadRef _agentThread({
  required String id,
  String host = 'local',
  String project = '/home/u/alpha',
  String title = 'Agent',
  String headline = '',
  ThreadStatus status = ThreadStatus.running,
  bool planning = false,
}) => ThreadRef(
  host: host,
  id: id,
  project: project,
  title: title,
  kind: ThreadKind.agent,
  status: status,
  headline: headline,
  lastActive: DateTime.utc(2026, 11, 17, 10),
  planning: planning,
);

void main() {
  test(
    'lists parked workers after the live ones, and skips historical items',
    () {
      final activeItem = factoryItem(
        id: 'item-active',
        state: 'implementing',
        workers: [
          factoryWorker(agentId: 'a-parked', role: 'reviewer', parked: true),
          factoryWorker(agentId: 'a-live', role: 'implementer', parked: false),
        ],
      );
      final closedItem = factoryItem(
        id: 'item-closed',
        state: 'closed',
        workers: [
          factoryWorker(agentId: 'a-closed', role: 'reviewer', parked: false),
          factoryWorker(
            agentId: 'a-closed-parked',
            role: 'planner',
            parked: true,
          ),
        ],
      );

      final rack = buildWorkerRack(
        items: [
          (host: 'local', item: activeItem),
          (host: 'local', item: closedItem),
        ],
        independentAgents: const [],
      );

      // The live worker leads; the parked reviewer follows it, so the rack
      // keeps what is running first. Nothing of a closed item is listed.
      expect(rack.map((s) => s.agentId), ['a-live', 'a-parked']);
      expect(rack.map((s) => s.slotCode), ['S01', 'S02']);
      expect(rack.first.parked, isFalse);
      expect(rack.first.role, 'Implementer');
      final parked = rack.last;
      expect(parked.parked, isTrue);
      expect(parked.role, 'Reviewer');
      expect(parked.itemId, 'item-active');
      expect(parked.status, ThreadStatus.idle);
    },
  );

  test('a parked worker sorts after live ones of every status and host', () {
    final a = factoryItem(
      id: 'item-a',
      state: 'reviewing',
      workers: [
        factoryWorker(agentId: 'a-rev', role: 'reviewer', parked: true),
      ],
    );
    final b = factoryItem(
      id: 'item-b',
      state: 'implementing',
      workers: [
        factoryWorker(agentId: 'z-impl', role: 'implementer', parked: false),
      ],
    );

    final rack = buildWorkerRack(
      items: [(host: 'a-host', item: a), (host: 'z-host', item: b)],
      independentAgents: const [],
    );

    // The parked worker is on the earlier host, but a resting worker never
    // takes a slot ahead of a working one.
    expect(rack.map((s) => s.agentId), ['z-impl', 'a-rev']);
  });

  test(
    'a worker that is parked on an item and live elsewhere is listed once',
    () {
      final first = factoryItem(
        id: 'item-1',
        workers: [
          factoryWorker(agentId: 'a-1', role: 'implementer', parked: true),
        ],
      );
      final second = factoryItem(
        id: 'item-2',
        workers: [factoryWorker(agentId: 'a-1', role: 'implementer')],
      );

      final rack = buildWorkerRack(
        items: [(host: 'local', item: first), (host: 'local', item: second)],
        independentAgents: const [],
      );

      expect(rack, hasLength(1));
      expect(rack.single.parked, isFalse);
    },
  );

  test('does not duplicate factory workers present in independentAgents', () {
    final item = factoryItem(
      id: 'item-1',
      workers: [
        factoryWorker(agentId: 'a-shared', role: 'implementer', parked: false),
      ],
    );

    final rack = buildWorkerRack(
      items: [(host: 'local', item: item)],
      independentAgents: [
        _agentThread(
          id: 'a-shared',
          title: 'Duplicate agent',
          status: ThreadStatus.running,
        ),
        _agentThread(
          id: 'a-solo-run',
          title: 'Solo runner',
          headline: 'Checking logs',
          status: ThreadStatus.running,
        ),
        _agentThread(
          id: 'a-solo-idle',
          title: 'Idle agent',
          status: ThreadStatus.idle,
        ),
      ],
    );

    expect(rack.map((s) => s.agentId), ['a-shared', 'a-solo-run']);
    expect(rack[0].itemId, 'item-1');
    expect(rack[1].itemId, isNull);
    expect(rack[1].detail, 'Checking logs');
  });

  test('orders needsYou and failed before running, then host and agentId, with S01.. codes', () {
    const failedEffect = FactoryEffect(
      id: 'eff-fail',
      kind: 'implement',
      status: 'completed',
      workerRole: 'implementer',
      round: 1,
      approvalRevision: 1,
      expectedHead: 'head-1',
      expectedBase: 'base-1',
      createdAt: '2026-11-17T09:00:00Z',
      outcome: FactoryOutcome(
        effectID: 'eff-fail',
        stopReason: 'failed',
        error: 'boom',
        headSHA: 'head-1',
        treeSHA: 'tree-1',
        baseSHA: 'base-1',
        confirmed: true,
      ),
    );
    final failedItem = factoryItem(
      id: 'item-fail',
      state: 'implementing',
      effects: [failedEffect],
      workers: [
        factoryWorker(
          agentId: 'agent-fail',
          role: 'implementer',
          spawnEffectId: 'eff-fail',
        ),
      ],
    );
    final runningItem = factoryItem(
      id: 'item-run',
      state: 'implementing',
      workers: [factoryWorker(agentId: 'agent-run', role: 'implementer')],
    );

    final rack = buildWorkerRack(
      items: [
        (host: 'studio-box', item: runningItem),
        (host: 'local', item: failedItem),
      ],
      independentAgents: [
        _agentThread(
          id: 'agent-ask',
          host: 'remote-a',
          status: ThreadStatus.needsYou,
          headline: 'Approve deploy',
          planning: true,
        ),
      ],
    );

    expect(rack.map((s) => s.slotCode), ['S01', 'S02', 'S03']);
    expect(rack.map((s) => s.status), [
      ThreadStatus.needsYou,
      ThreadStatus.failed,
      ThreadStatus.running,
    ]);
    expect(rack.map((s) => s.agentId), [
      'agent-ask',
      'agent-fail',
      'agent-run',
    ]);
    expect(rack[0].role, 'Planner');
  });
}
