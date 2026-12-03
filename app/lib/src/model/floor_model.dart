import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'dag_model.dart';
import 'nav_model.dart' show projectName;
import 'overview_model.dart' show HostCapacity, SpendSummary;
import 'rack_model.dart';
import 'thread_ref.dart';
import 'work_item_model.dart';

/// One work order card projected for the Factory Floor assembly line.
@immutable
class FloorOrderSummary {
  const FloorOrderSummary({
    required this.host,
    required this.item,
    required this.code,
    required this.projectName,
    required this.stage,
    required this.status,
    required this.doneSteps,
    required this.totalSteps,
    required this.progressLabel,
    required this.summaryLabel,
    required this.dag,
  });

  final String host;
  final FactoryItem item;
  final String code;
  final String projectName;
  final Stage stage;
  final ThreadStatus status;
  final int doneSteps;
  final int totalSteps;
  final String progressLabel;
  final String summaryLabel;
  final FloorDag dag;
}

/// Complete immutable projection for the Factory Floor screen.
@immutable
class FloorModel {
  const FloorModel({
    required this.byStage,
    required this.allOrders,
    required this.selectedOrder,
    required this.selectedNode,
    required this.rack,
    required this.hosts,
    required this.projects,
    required this.projectFilter,
    required this.needsYouCount,
    required this.readyPullCount,
    this.spend,
  });

  final Map<Stage, List<FloorOrderSummary>> byStage;
  final List<FloorOrderSummary> allOrders;
  final FloorOrderSummary? selectedOrder;
  final FloorDagNode? selectedNode;
  final List<RackSlot> rack;
  final List<HostCapacity> hosts;
  final List<String> projects;
  final String? projectFilter;
  final int needsYouCount;
  final int readyPullCount;
  final SpendSummary? spend;
}

/// Projects active factory items, independent agents, host capacities, and
/// selection state into a [FloorModel].
FloorModel buildFloorModel({
  required List<({String host, FactoryItem item})> items,
  required List<ThreadRef> independentAgents,
  required List<HostCapacity> hosts,
  required int needsYouCount,
  required int readyPullCount,
  SpendSummary? spend,
  String? projectFilter,
  String? selectedItemId,
  String? selectedNodeId,
}) {
  final activeItems = [
    for (final entry in items)
      if (!isHistoricalItem(entry.item)) entry,
  ];

  final projectSet = <String>{
    for (final entry in activeItems) projectName(entry.item.projectRoot),
  };
  final projects = projectSet.toList()
    ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));

  final trimmedFilter = projectFilter?.trim();
  final activeFilter = (trimmedFilter == null || trimmedFilter.isEmpty)
      ? null
      : trimmedFilter;

  final filteredItems = activeFilter == null
      ? activeItems
      : [
          for (final entry in activeItems)
            if (projectName(entry.item.projectRoot) == activeFilter ||
                entry.item.projectRoot == activeFilter)
              entry,
        ];

  final allOrders = [
    for (final entry in filteredItems) _summarize(entry.host, entry.item),
  ]..sort(_compareOrders);

  final grouped = <Stage, List<FloorOrderSummary>>{
    for (final stage in Stage.values) stage: <FloorOrderSummary>[],
  };
  for (final order in allOrders) {
    grouped[order.stage]!.add(order);
  }
  final byStage = Map<Stage, List<FloorOrderSummary>>.unmodifiable({
    for (final stage in Stage.values)
      stage: List<FloorOrderSummary>.unmodifiable(grouped[stage]!),
  });

  final selectedOrder = _resolveSelectedOrder(allOrders, selectedItemId);
  final selectedNode = _resolveSelectedNode(selectedOrder, selectedNodeId);

  return FloorModel(
    byStage: byStage,
    allOrders: List.unmodifiable(allOrders),
    selectedOrder: selectedOrder,
    selectedNode: selectedNode,
    rack: buildWorkerRack(
      items: activeItems,
      independentAgents: independentAgents,
    ),
    hosts: List<HostCapacity>.unmodifiable(hosts),
    projects: List<String>.unmodifiable(projects),
    projectFilter: activeFilter,
    needsYouCount: needsYouCount,
    readyPullCount: readyPullCount,
    spend: spend,
  );
}

FloorOrderSummary _summarize(String host, FactoryItem item) {
  final stage = stageOf(item);
  final status = statusOfItem(item);
  final dag = buildItemDag(item);
  final doneSteps = dag.nodes
      .where((node) => node.status == ThreadStatus.ready)
      .length;
  final totalSteps = dag.nodes.length;

  final progressLabel = item.pRs.isNotEmpty
      ? '${item.pRs.length} ${item.pRs.length == 1 ? 'PR' : 'PRs'}'
      : 'Round ${item.rounds.length}';

  return FloorOrderSummary(
    host: host,
    item: item,
    code: _orderCode(item.id),
    projectName: projectName(item.projectRoot),
    stage: stage,
    status: status,
    doneSteps: doneSteps,
    totalSteps: totalSteps,
    progressLabel: progressLabel,
    summaryLabel: _summaryLabel(item, stage, status),
    dag: dag,
  );
}

String _orderCode(String id) {
  final trimmed = id.trim().toUpperCase();
  if (trimmed.length <= 6) return trimmed;
  return trimmed.substring(0, 6);
}

String _summaryLabel(FactoryItem item, Stage stage, ThreadStatus status) {
  final decision = item.decision;
  if (decision != null) {
    final question = decision.question.trim();
    if (question.isNotEmpty) return question;
    final reason = decision.reason.trim();
    if (reason.isNotEmpty) return reason;
    return 'Decision needed';
  }
  if (item.state == 'repairing' || status == ThreadStatus.failed) {
    final config = item.approvals.isEmpty
        ? item.draft.config
        : item.approvals.last.config;
    return 'Repair ${item.rounds.length}/${config.maxRounds}';
  }
  return switch (stage) {
    Stage.plan => item.state == 'draft' ? 'Draft' : 'Planning',
    Stage.implement => 'Implementing',
    Stage.review => 'Reviewing',
    Stage.ready => 'Ready',
  };
}

int _compareOrders(FloorOrderSummary a, FloorOrderSummary b) {
  final byRank = _statusRank(a.status).compareTo(_statusRank(b.status));
  if (byRank != 0) return byRank;
  final byTime = lastActiveOfItem(b.item).compareTo(lastActiveOfItem(a.item));
  if (byTime != 0) return byTime;
  final byHost = a.host.compareTo(b.host);
  if (byHost != 0) return byHost;
  return a.item.id.compareTo(b.item.id);
}

int _statusRank(ThreadStatus status) => switch (status) {
  ThreadStatus.needsYou => 0,
  ThreadStatus.failed => 1,
  ThreadStatus.running => 2,
  ThreadStatus.ready => 3,
  ThreadStatus.idle => 4,
};

FloorOrderSummary? _resolveSelectedOrder(
  List<FloorOrderSummary> orders,
  String? selectedItemId,
) {
  if (orders.isEmpty) return null;
  if (selectedItemId != null) {
    for (final order in orders) {
      if (order.item.id == selectedItemId) return order;
    }
  }
  for (final order in orders) {
    if (order.status == ThreadStatus.needsYou) return order;
  }
  for (final order in orders) {
    if (order.status == ThreadStatus.failed) return order;
  }
  return orders.first;
}

FloorDagNode? _resolveSelectedNode(
  FloorOrderSummary? order,
  String? selectedNodeId,
) {
  if (order == null) return null;
  final nodes = order.dag.nodes;
  if (nodes.isEmpty) return null;
  if (selectedNodeId != null) {
    for (final node in nodes) {
      if (node.id == selectedNodeId) return node;
    }
  }
  final defaultId = order.dag.defaultSelectedId;
  if (defaultId != null) {
    for (final node in nodes) {
      if (node.id == defaultId) return node;
    }
  }
  return nodes.first;
}
