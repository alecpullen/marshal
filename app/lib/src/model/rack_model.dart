import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'thread_ref.dart';
import 'work_item_model.dart';

/// One live worker slot shown in the Factory Floor's bottom worker rack.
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
  });

  final String slotCode;
  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;
}

/// Projects active factory workers and running/needs-you independent agents
/// into deterministically sorted [RackSlot]s.
List<RackSlot> buildWorkerRack({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
}) {
  final seenAgentIds = <String>{};
  final raw = <_PendingSlot>[];

  for (final entry in items) {
    final item = entry.item;
    for (final worker in item.workers) {
      seenAgentIds.add(worker.agentID);
    }
    if (isHistoricalItem(item)) continue;
    for (final worker in item.workers) {
      if (worker.parked) continue;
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

  return List.unmodifiable([
    for (var i = 0; i < raw.length; i++)
      RackSlot(
        slotCode: 'S${(i + 1).toString().padLeft(2, '0')}',
        host: raw[i].host,
        role: raw[i].role,
        detail: raw[i].detail,
        status: raw[i].status,
        agentId: raw[i].agentId,
        itemId: raw[i].itemId,
        projectRoot: raw[i].projectRoot,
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
  });

  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;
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
