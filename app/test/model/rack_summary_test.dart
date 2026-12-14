import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/rack_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import 'support.dart';

RackSlot _slot(
  String id, {
  ThreadStatus status = ThreadStatus.running,
  bool parked = false,
}) => RackSlot(
  slotCode: 'S01',
  host: 'local',
  role: 'Implementer',
  detail: 'Item',
  status: status,
  agentId: id,
  parked: parked,
);

ThreadRef _agent(String id, DateTime lastActive) => ThreadRef(
  host: 'local',
  id: id,
  project: '/home/u/alpha',
  title: 'Agent',
  kind: ThreadKind.agent,
  status: ThreadStatus.idle,
  headline: '',
  lastActive: lastActive,
);

void main() {
  group('the summary line', () {
    test('counts lanes, live workers by status and parked workers', () {
      final summary = summarizeRack(
        lanes: 8,
        lanesBusy: 8,
        slots: [
          _slot('a'),
          _slot('b'),
          _slot('c', status: ThreadStatus.needsYou),
          _slot('d', status: ThreadStatus.failed),
          _slot('e', status: ThreadStatus.ready),
          _slot('f', status: ThreadStatus.idle),
          for (var i = 0; i < 5; i++)
            _slot('p$i', status: ThreadStatus.idle, parked: true),
        ],
      );

      expect(summary.lanes, 8);
      expect(summary.lanesBusy, 8);
      expect(summary.running, 2);
      expect(summary.needsYou, 1);
      expect(summary.failed, 1);
      expect(summary.idle, 2);
      expect(summary.parked, 5);
      expect(
        summary.line,
        '8 of 8 lanes busy · 1 needs you · 1 failed · 2 running · 2 idle · '
        '5 parked',
      );
    });

    test('a parked worker is never counted as running or waiting', () {
      final summary = summarizeRack(
        lanes: 0,
        lanesBusy: 0,
        slots: [_slot('p', status: ThreadStatus.running, parked: true)],
      );

      expect(summary.running, 0);
      expect(summary.parked, 1);
      expect(summary.line, '1 parked');
    });

    test('leaves out what is zero and says so when nothing is there', () {
      expect(
        summarizeRack(lanes: 4, lanesBusy: 1, slots: [_slot('a')]).line,
        '1 of 4 lanes busy · 1 running',
      );
      expect(
        summarizeRack(lanes: 0, lanesBusy: 0, slots: const []).line,
        'none running',
      );
      expect(
        summarizeRack(
          lanes: 0,
          lanesBusy: 0,
          slots: [
            _slot('a', status: ThreadStatus.needsYou),
            _slot('b', status: ThreadStatus.needsYou),
          ],
        ).line,
        '2 need you',
      );
    });
  });

  group('the rack folds by default', () {
    test(
      'the rack and its parked group are folded until a person opens them',
      () {
        expect(rackFolded(const {}, workerRackKey), isTrue);
        expect(rackFolded(const {}, parkedGroupKey), isTrue);
      },
    );

    test('a choice is kept for the part it was made on', () {
      final overrides = {workerRackKey: false};

      expect(rackFolded(overrides, workerRackKey), isFalse);
      expect(rackFolded(overrides, parkedGroupKey), isTrue);
    });
  });

  group('the order of the rack', () {
    test('running workers come before parked ones', () {
      final item = factoryItem(
        id: 'item-1',
        workers: [
          factoryWorker(agentId: 'a-parked', role: 'reviewer', parked: true),
          factoryWorker(agentId: 'a-live', role: 'implementer'),
        ],
      );

      final rack = buildWorkerRack(
        items: [(host: 'local', item: item)],
        independentAgents: const [],
      );

      expect(rack.map((s) => s.agentId), ['a-live', 'a-parked']);
      expect(rack.map((s) => s.parked), [false, true]);
    });

    test('parked workers of an item that needs the person lead the group', () {
      final waiting = factoryItem(
        id: 'item-wait',
        state: 'needs_input',
        updatedAt: DateTime.utc(2026, 11, 1),
        workers: [factoryWorker(agentId: 'a-wait', parked: true)],
      );
      final recent = factoryItem(
        id: 'item-recent',
        state: 'reviewing',
        updatedAt: DateTime.utc(2026, 11, 17),
        workers: [factoryWorker(agentId: 'a-recent', parked: true)],
      );

      final rack = buildWorkerRack(
        items: [(host: 'local', item: recent), (host: 'local', item: waiting)],
        independentAgents: const [],
      );

      expect(rack.map((s) => s.agentId), ['a-wait', 'a-recent']);
      expect(rack.first.itemNeedsYou, isTrue);
      expect(rack.last.itemNeedsYou, isFalse);
    });

    test('then the most recently active, by the agent or else the item', () {
      itemAt(String id, DateTime at) => factoryItem(
        id: id,
        state: 'reviewing',
        updatedAt: at,
        workers: [factoryWorker(agentId: 'a-$id', parked: true)],
      );
      final oldest = itemAt('oldest', DateTime.utc(2026, 11, 1));
      final middle = itemAt('middle', DateTime.utc(2026, 11, 10));
      // The agent was heard from after its item last changed.
      final heard = itemAt('heard', DateTime.utc(2026, 11, 2));

      final rack = buildWorkerRack(
        items: [
          (host: 'local', item: oldest),
          (host: 'local', item: middle),
          (host: 'local', item: heard),
        ],
        independentAgents: const [],
        workerAgents: [_agent('a-heard', DateTime.utc(2026, 11, 20))],
      );

      expect(rack.map((s) => s.agentId), ['a-heard', 'a-middle', 'a-oldest']);
    });

    test('ties fall to host, item and agent so the order never shuffles', () {
      final at = DateTime.utc(2026, 11, 10);
      final a = factoryItem(
        id: 'item-a',
        state: 'reviewing',
        updatedAt: at,
        workers: [factoryWorker(agentId: 'a-2', parked: true)],
      );
      final b = factoryItem(
        id: 'item-b',
        state: 'reviewing',
        updatedAt: at,
        workers: [factoryWorker(agentId: 'a-1', parked: true)],
      );

      final forward = buildWorkerRack(
        items: [(host: 'local', item: a), (host: 'local', item: b)],
        independentAgents: const [],
      );
      final backward = buildWorkerRack(
        items: [(host: 'local', item: b), (host: 'local', item: a)],
        independentAgents: const [],
      );

      expect(forward.map((s) => s.agentId), ['a-2', 'a-1']);
      expect(backward.map((s) => s.agentId), ['a-2', 'a-1']);
    });
  });
}
