import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'local_time.dart';
import 'thread_ref.dart';
import 'work_item_model.dart';

/// Whether a node in [FloorDag] represents a lifecycle stage or a PR.
enum FloorNodeKind { stage, pullRequest }

/// One node in a work item's [FloorDag].
@immutable
class FloorDagNode {
  const FloorDagNode({
    required this.id,
    required this.kind,
    required this.badge,
    required this.title,
    required this.status,
    required this.layer,
    required this.index,
    required this.workerLabel,
    required this.metricLabel,
    required this.detail,
    this.agentId,
    this.sessionId,
    this.pullNumber,
    this.pullUrl,
    this.hasPendingDecision = false,
  });

  final String id;
  final FloorNodeKind kind;
  final String badge;
  final String title;
  final ThreadStatus status;
  final int layer;
  final int index;
  final String workerLabel;
  final String metricLabel;
  final String detail;
  final String? agentId;
  final String? sessionId;
  final int? pullNumber;
  final String? pullUrl;
  final bool hasPendingDecision;
}

/// One directed dependency conduit between two [FloorDagNode]s.
@immutable
class FloorDagEdge {
  const FloorDagEdge({
    required this.from,
    required this.to,
    required this.status,
  });

  final String from;
  final String to;
  final ThreadStatus status;
}

/// A truthful dependency graph projected from a single [FactoryItem].
@immutable
class FloorDag {
  const FloorDag({
    required this.nodes,
    required this.edges,
    required this.defaultSelectedId,
  });

  final List<FloorDagNode> nodes;
  final List<FloorDagEdge> edges;
  final String? defaultSelectedId;
}

/// Projects [item] into a truthful [FloorDag]: a stacked PR DAG when two or
/// more PRs are linked, or the 4-stage lifecycle pipeline otherwise.
///
/// [held] says a daemon update holds the item's next step, and [waiting] is the
/// queue's reason it waits: either way its current node is idle, never running,
/// when nothing runs for it (statusOfItem).
FloorDag buildItemDag(FactoryItem item, {bool held = false, String? waiting}) {
  if (item.pRs.length >= 2) {
    return _buildMultiPrDag(item, held, waiting);
  }
  return _buildStageDag(item, held, waiting);
}

FloorDag _buildMultiPrDag(FactoryItem item, bool held, String? waiting) {
  final prs = item.pRs;
  final n = prs.length;

  // Build directed dependency edges: prA -> prB when prA.headRef == prB.baseRef.
  final edgePairs = <(int, int)>[];
  for (var j = 0; j < n; j++) {
    final prB = prs[j];
    if (prB.baseRef.isEmpty) continue;
    for (var i = 0; i < n; i++) {
      if (i == j) continue;
      final prA = prs[i];
      if (prA.number == prB.number) continue;
      if (prA.headRef.isNotEmpty && prA.headRef == prB.baseRef) {
        edgePairs.add((i, j));
      }
    }
  }
  if (edgePairs.isEmpty) {
    for (var i = 0; i < n - 1; i++) {
      edgePairs.add((i, i + 1));
    }
  }

  final parents = List.generate(n, (_) => <int>[]);
  for (final (from, to) in edgePairs) {
    parents[to].add(from);
  }

  // Compute longest-path topological depth from roots, guarding against cycles.
  final memo = <int, int>{};
  int depthOf(int node, Set<int> visiting) {
    final cached = memo[node];
    if (cached != null) return cached;
    visiting.add(node);
    var maxDepth = 0;
    for (final parent in parents[node]) {
      if (visiting.contains(parent)) continue;
      final d = depthOf(parent, visiting) + 1;
      if (d > maxDepth) maxDepth = d;
    }
    visiting.remove(node);
    memo[node] = maxDepth;
    return maxDepth;
  }

  final layers = [for (var i = 0; i < n; i++) depthOf(i, <int>{})];
  final layerCounts = <int, int>{};
  final indices = List<int>.filled(n, 0);
  for (var i = 0; i < n; i++) {
    final layer = layers[i];
    final idx = layerCounts[layer] ?? 0;
    indices[i] = idx;
    layerCounts[layer] = idx + 1;
  }

  final activeHeadIndex = _activeHeadPrIndex(item);
  final activeWorker = _lastActiveWorker(item);
  final nodes = <FloorDagNode>[];
  for (var i = 0; i < n; i++) {
    final pr = prs[i];
    final isHead = i == activeHeadIndex;
    final hasDecision = isHead && item.decision != null;
    final checks = _matchingChecks(item, pr);
    final status = _prNodeStatus(
      held: held,
      waiting: waiting,
      item: item,
      pr: pr,
      checks: checks,
      hasDecision: hasDecision,
      isHead: isHead,
    );
    final isMergedOrClosed = pr.state == 'merged' || pr.state == 'closed';
    final worker = !isMergedOrClosed && activeWorker != null
        ? activeWorker
        : null;

    nodes.add(
      FloorDagNode(
        id: 'pr-${pr.number}',
        kind: FloorNodeKind.pullRequest,
        badge: '#${pr.number}',
        title: pr.headRef.trim().isEmpty ? '#${pr.number}' : pr.headRef.trim(),
        status: status,
        layer: layers[i],
        index: indices[i],
        workerLabel: worker != null
            ? roleWords(worker.role)
            : (pr.state == 'merged'
                  ? 'Merged'
                  : (pr.state == 'closed'
                        ? 'Closed'
                        : (pr.draft ? 'Draft' : 'Open'))),
        metricLabel: _prChecksMetric(pr, checks),
        detail: hasDecision
            ? _decisionDetail(item.decision!)
            : '${pr.headRef} -> ${pr.baseRef}',
        agentId: worker?.agentID,
        sessionId: worker?.sessionID,
        pullNumber: pr.number,
        pullUrl: pr.url.trim().isEmpty ? null : pr.url.trim(),
        hasPendingDecision: hasDecision,
      ),
    );
  }

  final edges = [
    for (final (fromIdx, toIdx) in edgePairs)
      FloorDagEdge(
        from: nodes[fromIdx].id,
        to: nodes[toIdx].id,
        status: _edgeStatus(nodes[fromIdx].status, nodes[toIdx].status),
      ),
  ];

  return FloorDag(
    nodes: List.unmodifiable(nodes),
    edges: List.unmodifiable(edges),
    defaultSelectedId: _selectDefaultNodeId(nodes),
  );
}

FloorDag _buildStageDag(FactoryItem item, bool held, String? waiting) {
  const specs = <(Stage, String, String, String, String?)>[
    (Stage.plan, 'plan', '01', 'Plan & contract', 'planner'),
    (Stage.implement, 'implement', '02', 'Implement', 'implementer'),
    (Stage.checks, 'checks', '03', 'Checks', null),
    (Stage.review, 'review', '04', 'Review', 'reviewer'),
    (Stage.ready, 'ready', '05', 'Ready to ship', null),
  ];

  final currentStage = stageOf(item);
  final currentStatus = statusOfItem(item, held: held, waiting: waiting);
  final conflict = conflictOfItem(item);
  final pr = item.pRs.isEmpty ? null : item.pRs.first;
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  final config = approval?.config ?? item.draft.config;
  final planText = approval?.plan ?? item.draft.plan;
  final latestRound = item.rounds.isEmpty ? null : item.rounds.last;
  final ciChecks = latestRound?.ci?.checks ?? const <FactoryCheck>[];

  final nodes = <FloorDagNode>[];
  for (var layer = 0; layer < specs.length; layer++) {
    final (stage, id, badge, title, role) = specs[layer];
    final ThreadStatus status;
    if (stage.index < currentStage.index) {
      // The reviewer starts when the factory pushes, so the checks of the head
      // it reads may still be running: the strip draws them as running rather
      // than done (design C3, decision 5).
      status = stage == Stage.checks && checksRunBesideReview(item)
          ? ThreadStatus.running
          : ThreadStatus.ready;
    } else if (stage.index == currentStage.index) {
      status = currentStatus;
    } else {
      status = ThreadStatus.idle;
    }

    final worker = role == null ? null : _workerForRole(item, role);
    final hasDecision = stage == currentStage && item.decision != null;
    final bindPr = pr != null && stage != Stage.plan;

    final String metricLabel;
    if (stage == Stage.checks && ciChecks.isNotEmpty) {
      final passed = ciChecks.where(_isCheckPassed).length;
      metricLabel = '$passed/${ciChecks.length} checks';
    } else if (bindPr) {
      metricLabel = _prMetricLabel(pr);
    } else if (stage == Stage.plan) {
      metricLabel = approval != null ? 'Rev ${approval.revision}' : 'Draft';
    } else if (stage == Stage.implement && item.rounds.isNotEmpty) {
      metricLabel = roundLineOf(item) ?? 'Round ${item.rounds.length}';
    } else {
      metricLabel = '';
    }

    final String detail;
    if (hasDecision) {
      detail = _decisionDetail(item.decision!);
    } else if (stage == currentStage &&
        conflict?.state == ConflictState.repairing) {
      // The wait the stage would describe is not what the item is doing: the
      // forge runs no checks on a pull request that conflicts, so the factory
      // is resolving the conflict first.
      detail = conflictRepairingWords;
    } else {
      detail = switch (stage) {
        Stage.plan => planSummary(planText),
        Stage.implement =>
          item.rounds.isNotEmpty
              ? roundLineOf(item) ??
                    'Round ${item.rounds.length} of ${config.maxRounds}'
              : 'Target ${config.targetBranch}',
        Stage.checks =>
          checksWaitIsLong(item)
              ? '${ChecksProgress.of(item).words} · $checksWaitLongWords'
              : ChecksProgress.of(item).words,
        Stage.review =>
          item.rounds.isNotEmpty ? recoveryDetail(item) : 'Awaiting review',
        Stage.ready =>
          completionDetail(item).isNotEmpty
              ? completionDetail(item)
              : 'Target ${config.targetBranch}',
      };
    }

    nodes.add(
      FloorDagNode(
        id: id,
        kind: FloorNodeKind.stage,
        badge: badge,
        title: title,
        status: status,
        layer: layer,
        index: 0,
        workerLabel: worker != null ? roleWords(worker.role) : '',
        metricLabel: metricLabel,
        detail: detail,
        agentId: worker?.agentID,
        sessionId: worker?.sessionID,
        pullNumber: bindPr ? pr.number : null,
        pullUrl: bindPr && pr.url.trim().isNotEmpty ? pr.url.trim() : null,
        hasPendingDecision: hasDecision,
      ),
    );
  }

  final edges = [
    for (var i = 0; i < nodes.length - 1; i++)
      FloorDagEdge(
        from: nodes[i].id,
        to: nodes[i + 1].id,
        status: _edgeStatus(nodes[i].status, nodes[i + 1].status),
      ),
  ];

  return FloorDag(
    nodes: List.unmodifiable(nodes),
    edges: List.unmodifiable(edges),
    defaultSelectedId: _selectDefaultNodeId(nodes),
  );
}

int _activeHeadPrIndex(FactoryItem item) {
  final prs = item.pRs;
  final latestSha = item.rounds.isEmpty ? '' : item.rounds.last.headSHA;
  if (latestSha.isNotEmpty) {
    for (var i = prs.length - 1; i >= 0; i--) {
      if (prs[i].headSHA == latestSha &&
          prs[i].state != 'merged' &&
          prs[i].state != 'closed') {
        return i;
      }
    }
  }
  for (var i = prs.length - 1; i >= 0; i--) {
    if (prs[i].state != 'merged' && prs[i].state != 'closed') {
      return i;
    }
  }
  return prs.length - 1;
}

FactoryWorker? _lastActiveWorker(FactoryItem item) {
  for (final worker in item.workers.reversed) {
    if (!worker.parked) return worker;
  }
  return null;
}

FactoryWorker? _workerForRole(FactoryItem item, String role) {
  for (final worker in item.workers.reversed) {
    if (worker.role == role && !worker.parked) return worker;
  }
  for (final worker in item.workers.reversed) {
    if (worker.role == role) return worker;
  }
  return null;
}

(FactoryCI?, List<FactoryCheck>) _matchingChecks(
  FactoryItem item,
  FactoryPR pr,
) {
  for (final round in item.rounds.reversed) {
    final ci = round.ci;
    if (ci == null) continue;
    if (ci.headSHA == pr.headSHA || round.headSHA == pr.headSHA) {
      return (ci, ci.checks);
    }
    final matching = [
      for (final check in ci.checks)
        if (check.sha == pr.headSHA) check,
    ];
    if (matching.isNotEmpty) {
      return (ci, matching);
    }
  }
  return (null, const <FactoryCheck>[]);
}

ThreadStatus _prNodeStatus({
  required bool held,
  required String? waiting,
  required FactoryItem item,
  required FactoryPR pr,
  required (FactoryCI?, List<FactoryCheck>) checks,
  required bool hasDecision,
  required bool isHead,
}) {
  if (hasDecision) return ThreadStatus.needsYou;
  if (pr.state == 'merged') return ThreadStatus.ready;
  if (pr.state == 'closed') return ThreadStatus.idle;

  final (ci, matched) = checks;
  if (matched.isNotEmpty) {
    final anyFailed = matched.any(_isCheckFailed);
    if (anyFailed) return ThreadStatus.failed;
    final anyPending = matched.any((c) => c.conclusion.isEmpty);
    if (anyPending) return ThreadStatus.running;
    if (ci != null && ci.complete) {
      return pr.draft ? ThreadStatus.running : ThreadStatus.ready;
    }
  }

  if (pr.draft) {
    if (item.state == 'stopped' ||
        item.state == 'closed' ||
        item.state == 'discarded') {
      return ThreadStatus.idle;
    }
    return ThreadStatus.running;
  }

  if (isHead) {
    return statusOfItem(item, held: held, waiting: waiting);
  }
  if (item.state == 'ready') return ThreadStatus.ready;
  if (isHistoricalItem(item)) return ThreadStatus.idle;
  return ThreadStatus.running;
}

bool _isCheckPassed(FactoryCheck check) =>
    checkStateOf(check) == WorkItemCheckState.passed;

bool _isCheckFailed(FactoryCheck check) =>
    checkStateOf(check) == WorkItemCheckState.failed;

ThreadStatus _edgeStatus(ThreadStatus from, ThreadStatus to) {
  if (to != ThreadStatus.idle) return to;
  if (from == ThreadStatus.failed) return ThreadStatus.failed;
  return ThreadStatus.idle;
}

String? _selectDefaultNodeId(List<FloorDagNode> nodes) {
  for (final node in nodes) {
    if (node.hasPendingDecision) return node.id;
  }
  for (final node in nodes) {
    if (node.status == ThreadStatus.failed) return node.id;
  }
  for (final node in nodes) {
    if (node.status == ThreadStatus.running) return node.id;
  }
  return nodes.isEmpty ? null : nodes.last.id;
}

String _shortSha(String sha) {
  final trimmed = sha.trim();
  if (trimmed.length <= 7) return trimmed;
  return trimmed.substring(0, 7);
}

String _prMetricLabel(FactoryPR pr) {
  final sha = _shortSha(pr.headSHA);
  return sha.isEmpty ? '#${pr.number}' : '#${pr.number} · $sha';
}

String _prChecksMetric(FactoryPR pr, (FactoryCI?, List<FactoryCheck>) checks) {
  final (_, matched) = checks;
  if (matched.isNotEmpty) {
    final passed = matched.where(_isCheckPassed).length;
    return '$passed/${matched.length} checks';
  }
  final sha = _shortSha(pr.headSHA);
  return sha.isEmpty ? pr.state : sha;
}

String _decisionDetail(FactoryDecision decision) {
  final question = decision.question.trim();
  if (question.isNotEmpty) return question;
  return localTimesIn(decision.reason.trim());
}
