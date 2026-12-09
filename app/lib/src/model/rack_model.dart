import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'thread_ref.dart';
import 'work_item_model.dart';

/// One worker slot shown in the Factory Floor's bottom worker rack: a live
/// worker, or a parked one of an item still in flight.
@immutable
class RackSlot {
  const RackSlot({
    required this.slotCode,
    required this.host,
    required this.role,
    required this.detail,
    required this.status,
    required this.agentId,
    this.itemId,
    this.projectRoot,
    this.parked = false,
  });

  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;

  /// Whether the worker is parked: its runtime is stopped and its session
  /// saved, and its item resumes it when it needs it. A parked worker is shown
  /// so its work stays reachable — a reviewer's summary is on screen after the
  /// reviewer is parked — but it is not running.
  final bool parked;
}

/// Projects active factory workers and running/needs-you independent agents
/// into deterministically sorted [RackSlot]s.
///
/// A parked worker of an item that has not ended follows the live slots, so
/// the rack lists what is running first and what is only resting after it.
List<RackSlot> buildWorkerRack({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
}) {
  final seenAgentIds = <String>{};
  final raw = <_PendingSlot>[];
  final parkedSlots = <_PendingSlot>[];

  for (final entry in items) {
    final item = entry.item;
    for (final worker in item.workers) {
      seenAgentIds.add(worker.agentID);
    }
    if (isHistoricalItem(item)) continue;
    for (final worker in item.workers) {
      if (worker.parked) {
        if (worker.agentID.isEmpty ||
            parkedSlots.any((s) => s.agentId == worker.agentID)) {
          continue;
        }
        parkedSlots.add(
          _PendingSlot(
            host: entry.host,
            role: _roleLabel(worker.role),
            detail: item.title.trim().isNotEmpty ? item.title.trim() : item.id,
            status: ThreadStatus.idle,
            agentId: worker.agentID,
            itemId: item.id,
            projectRoot: item.projectRoot.isEmpty ? null : item.projectRoot,
            parked: true,
          ),
        );
        continue;
      }
      if (raw.any((s) => s.agentId == worker.agentID)) continue;
      raw.add(
        _PendingSlot(
          host: entry.host,
          role: _roleLabel(worker.role),
          detail: item.title.trim().isNotEmpty ? item.title.trim() : item.id,
          status: _workerSlotStatus(item, worker),
          agentId: worker.agentID,
          itemId: item.id,
          projectRoot: item.projectRoot.isEmpty ? null : item.projectRoot,
        ),
      );
    }
  }

  for (final agent in independentAgents) {
    if (seenAgentIds.contains(agent.id)) continue;
    if (agent.status != ThreadStatus.running &&
        agent.status != ThreadStatus.needsYou) {
      continue;
    }
    seenAgentIds.add(agent.id);
    raw.add(
      _PendingSlot(
        host: agent.host,
        role: agent.planning ? 'Planner' : 'Agent',
        detail: agent.headline.trim().isNotEmpty
            ? agent.headline.trim()
            : agent.title,
        status: agent.status,
        agentId: agent.id,
        itemId: null,
        projectRoot: agent.project.isEmpty ? null : agent.project,
      ),
    );
  }

  raw.sort((a, b) {
    final byStatus = _statusRank(a.status).compareTo(_statusRank(b.status));
    if (byStatus != 0) return byStatus;
    final byHost = a.host.compareTo(b.host);
    if (byHost != 0) return byHost;
    return a.agentId.compareTo(b.agentId);
  });

  // A worker is parked on one item at a time; one that is live elsewhere is
  // not listed again as resting.
  parkedSlots
    ..removeWhere((p) => raw.any((s) => s.agentId == p.agentId))
    ..sort((a, b) {
      final byHost = a.host.compareTo(b.host);
      if (byHost != 0) return byHost;
      final byItem = (a.itemId ?? '').compareTo(b.itemId ?? '');
      if (byItem != 0) return byItem;
      return a.agentId.compareTo(b.agentId);
    });
  final all = [...raw, ...parkedSlots];

  return List.unmodifiable([
    for (var i = 0; i < all.length; i++)
      RackSlot(
        slotCode: 'S${(i + 1).toString().padLeft(2, '0')}',
        host: all[i].host,
        role: all[i].role,
        detail: all[i].detail,
        status: all[i].status,
        agentId: all[i].agentId,
        itemId: all[i].itemId,
        projectRoot: all[i].projectRoot,
        parked: all[i].parked,
      ),
  ]);
}

class _PendingSlot {
  const _PendingSlot({
    required this.host,
    required this.role,
    required this.detail,
    required this.status,
    required this.agentId,
    required this.itemId,
    required this.projectRoot,
    this.parked = false,
  });

  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;
  final bool parked;
}

ThreadStatus _workerSlotStatus(FactoryItem item, FactoryWorker worker) {
  final decision = item.decision;
  if (decision != null &&
      (decision.effectID == worker.spawnEffectID ||
          worker.agentID == workerIDOf(item))) {
    return ThreadStatus.needsYou;
  }
  return switch (workerStateOf(item, worker)) {
    WorkerState.working => ThreadStatus.running,
    WorkerState.failed => ThreadStatus.failed,
    WorkerState.finished => ThreadStatus.ready,
    WorkerState.parked => ThreadStatus.idle,
    WorkerState.unknown => statusOfItem(item),
  };
}

String _roleLabel(String role) {
  final trimmed = role.trim();
  if (trimmed.isEmpty) return 'Worker';
  return '${trimmed[0].toUpperCase()}${trimmed.substring(1).toLowerCase()}';
}

int _statusRank(ThreadStatus status) => switch (status) {
  ThreadStatus.needsYou => 0,
  ThreadStatus.failed => 1,
  ThreadStatus.running => 2,
  ThreadStatus.ready => 3,
  ThreadStatus.idle => 4,
};
