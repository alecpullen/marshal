import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'plan_progress.dart';
import 'thread_ref.dart';
import 'work_item_model.dart';

/// How far along one thing a worker is, for its slot: a label, how many there
/// are and — when it can be read — how many are done.
@immutable
class RackProgress {
  const RackProgress({required this.label, required this.total, this.done});

  /// What is counted: "Todos" or "Plan tasks".
  final String label;

  /// How many there are. Always above zero: nothing to count is no row.
  final int total;

  /// How many are done, or null when that is not known.
  final int? done;

  @override
  bool operator ==(Object other) =>
      other is RackProgress &&
      other.label == label &&
      other.total == total &&
      other.done == done;

  @override
  int get hashCode => Object.hash(label, total, done);

  @override
  String toString() => 'RackProgress($label $done of $total)';
}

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
    this.summary = '',
    this.activityAt,
    this.todoCurrent = '',
    this.progress = const [],
    this.route = '',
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

  /// One line about what the worker is doing now: its live activity, what it
  /// waits on, or that it is parked. Empty when the agent has not been heard
  /// from.
  final String summary;

  /// When the agent last changed, or null when that is not known.
  final DateTime? activityAt;

  /// The todo in progress, in one line, or empty.
  final String todoCurrent;

  /// How far along the worker is: its todos, and for an implementer its plan's
  /// tasks. A thing with nothing to count has no row.
  final List<RackProgress> progress;

  /// The model route the worker answers on, in one line — its preset id when it
  /// has one, else "model · provider" — or empty when the agent has not
  /// reported a model. Never a guess.
  final String route;
}

/// Projects active factory workers and running/needs-you independent agents
/// into deterministically sorted [RackSlot]s.
///
/// A parked worker of an item that has not ended follows the live slots, so
/// the rack lists what is running first and what is only resting after it.
///
/// [workerAgents] are the agents that are factory workers, which is where a
/// worker's live activity and todos come from; [planProgress] is each item's
/// plan-task progress, by host and item id.
List<RackSlot> buildWorkerRack({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
  List<ThreadRef> workerAgents = const [],
  Map<(String, String), PlanTaskProgress> planProgress = const {},
}) {
  final agentOf = {
    for (final agent in [...workerAgents, ...independentAgents])
      (agent.host, agent.id): agent,
  };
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
            extra: (
              summary: _parkedWords,
              at: null,
              todoCurrent: '',
              progress: const <RackProgress>[],
              route: routeLineOf(agentOf[(entry.host, worker.agentID)]),
            ),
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
          extra: _extraOf(
            agentOf[(entry.host, worker.agentID)],
            plan: worker.role == 'implementer'
                ? planProgress[(entry.host, item.id)]
                : null,
          ),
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
        extra: _extraOf(agent),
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
        // A slot whose detail already is the headline (an agent that is not
        // an order's worker) does not say it twice.
        summary: all[i].extra.summary == all[i].detail
            ? ''
            : all[i].extra.summary,
        activityAt: all[i].extra.at,
        todoCurrent: all[i].extra.todoCurrent,
        progress: all[i].extra.progress,
        route: all[i].extra.route,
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
    this.extra = _noExtra,
  });

  final String host;
  final String role;
  final String detail;
  final ThreadStatus status;
  final String agentId;
  final String? itemId;
  final String? projectRoot;
  final bool parked;
  final _Extra extra;
}

/// What a slot says beyond its role and item: the worker's summary line, when
/// it last changed, its in-progress todo and its progress rows.
typedef _Extra = ({
  String summary,
  DateTime? at,
  String todoCurrent,
  List<RackProgress> progress,
  String route,
});

const _Extra _noExtra = (
  summary: '',
  at: null,
  todoCurrent: '',
  progress: <RackProgress>[],
  route: '',
);

/// The route line for [agent]: its preset id when it reported one — a preset
/// such as "ollama-cloud/deepseek-v4.1-flash:1017" names more than the bare
/// model does — else the model and, when known, its provider. Empty when no
/// model was reported.
String routeLineOf(ThreadRef? agent) {
  final model = agent?.model ?? '';
  if (model.isEmpty) return '';
  final preset = agent?.preset ?? '';
  if (preset.isNotEmpty) return preset;
  final provider = agent?.provider ?? '';
  return provider.isEmpty ? model : '$model · $provider';
}

/// A parked worker is resting: its runtime is stopped and its session saved.
const _parkedWords = 'Parked · session saved';

/// The summary, age and progress for a worker's slot, read from the agent the
/// fleet reports for it ([agent], null when it has not been heard from) and
/// the item's plan-task [plan] progress for an implementer.
///
/// The summary is the agent's headline — what it waits on, else its live
/// activity — falling back to its status in a word; an agent that has not been
/// heard from has none, rather than a guess. A todo row appears only for a
/// non-zero total, and a plan row only for a plan that has tasks: "0 of 0" is
/// never progress.
_Extra _extraOf(ThreadRef? agent, {PlanTaskProgress? plan}) {
  final progress = <RackProgress>[
    if (agent != null && (agent.todosTotal ?? 0) > 0)
      RackProgress(
        label: 'Todos',
        total: agent.todosTotal!,
        done: (agent.todosDone ?? 0).clamp(0, agent.todosTotal!),
      ),
    if (plan != null)
      RackProgress(label: 'Plan tasks', total: plan.total, done: plan.done),
  ];
  if (agent == null) {
    return (
      summary: '',
      at: null,
      todoCurrent: '',
      progress: progress,
      route: '',
    );
  }
  final headline = agent.headline.trim();
  final summary = headline.isNotEmpty
      ? headline
      : switch (agent.status) {
          ThreadStatus.running => 'Working',
          ThreadStatus.needsYou => 'Waiting for you',
          ThreadStatus.failed => 'Failed',
          ThreadStatus.ready => 'Finished',
          ThreadStatus.idle => 'Idle',
        };
  // An update time the agent never reported is the epoch (or year 1): it says
  // nothing about when it last changed.
  final at = agent.lastActive.year > 2000 ? agent.lastActive : null;
  return (
    summary: summary,
    at: at,
    todoCurrent: agent.todoCurrent ?? '',
    progress: progress,
    route: routeLineOf(agent),
  );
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
