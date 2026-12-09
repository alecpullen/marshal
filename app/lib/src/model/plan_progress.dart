import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// How far an implementer is through its plan's tasks.
///
/// The total is the number of `## Task N` headings in the plan the item was
/// approved with, counted here because the Studio already holds the text. The
/// done count is the bridge's read of the implementer's own commits, one per
/// task; when it could not read them [done] is null and the row says so rather
/// than showing zero.
@immutable
class PlanTaskProgress {
  const PlanTaskProgress({required this.total, this.done});

  /// How many tasks the plan has. Never zero: a plan with no `## Task N`
  /// heading has no task progress at all.
  final int total;

  /// How many have a commit, or null when that is not known.
  final int? done;

  @override
  bool operator ==(Object other) =>
      other is PlanTaskProgress && other.total == total && other.done == done;

  @override
  int get hashCode => Object.hash(total, done);

  @override
  String toString() => 'PlanTaskProgress($done of $total)';
}

final _taskHeading = RegExp(r'^ {0,3}##\s+Task\s+(\d+)\b', multiLine: true);

/// The task numbers [plan]'s `## Task N` headings name, in the order they
/// appear and each once.
List<int> planTaskNumbers(String plan) {
  final seen = <int>{};
  final numbers = <int>[];
  for (final match in _taskHeading.allMatches(plan)) {
    final n = int.tryParse(match.group(1)!);
    if (n != null && seen.add(n)) numbers.add(n);
  }
  return numbers;
}

/// The plan the item is being implemented from: the one it was last approved
/// with, else the draft's.
String planOf(FactoryItem item) =>
    item.approvals.isNotEmpty ? item.approvals.last.plan : item.draft.plan;

/// [item]'s plan-task progress given the bridge's [read] of its implementer's
/// commits, or null when the plan has no tasks to count.
///
/// A task counts as done when its number is one a commit names; a commit that
/// names a task the plan does not have is not counted, so the done count never
/// exceeds the total. An absent or unreadable [read] leaves [done] null.
PlanTaskProgress? planTaskProgressOf(
  FactoryItem item,
  FactoryWorkerProgress? read,
) {
  final tasks = planTaskNumbers(planOf(item));
  if (tasks.isEmpty) return null;
  if (read == null || !read.known) return PlanTaskProgress(total: tasks.length);
  final named = (read.tasksDone ?? const <int>[]).toSet();
  return PlanTaskProgress(
    total: tasks.length,
    done: tasks.where(named.contains).length,
  );
}
