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

/// Where one step of a plan's checklist stands: done, stopped or pending.
enum PlanTaskState { done, stopped, pending }

/// One plan task as the Overview checklist draws it: its title, where it stands
/// and, when the bridge reports one, its duration.
@immutable
class PlanTaskStep {
  const PlanTaskStep({
    required this.number,
    required this.title,
    required this.state,
    this.duration,
  });

  final int number;
  final String title;
  final PlanTaskState state;

  /// How long the step took, already in words: "8m". Null draws none.
  ///
  /// The bridge's `FactoryWorkerProgress` reports only the task numbers the
  /// commits name (`tasksDone`), with no per-task duration, so this build
  /// leaves it null and the checklist draws no duration. A contract field is
  /// outside this round's scope.
  final String? duration;
}

final _taskTitle = RegExp(r'^ {0,3}##\s+Task\s+(\d+)\b(.*)$', multiLine: true);

/// The plan's `## Task N` headings as checklist steps, with the task numbers
/// [done] names marked done and, when [stopped], the first undone step marked
/// stopped. A heading's title is the words after its number, or its first prose
/// line, or "Task N" when it has neither.
List<PlanTaskStep> planTaskStepsOf(
  String plan, {
  List<int>? done,
  bool stopped = false,
}) {
  final lines = plan.split('\n');
  final doneSet = (done ?? const <int>[]).toSet();
  final steps = <PlanTaskStep>[];
  var madeStopped = false;
  for (var i = 0; i < lines.length; i++) {
    final match = _taskTitle.firstMatch(lines[i]);
    if (match == null) continue;
    final number = int.tryParse(match.group(1)!);
    if (number == null) continue;
    var title = match.group(2)!.trim();
    title = title.replaceFirst(RegExp(r'^[:\-—–]\s*'), '').trim();
    if (title.isEmpty) {
      for (var j = i + 1; j < lines.length; j++) {
        final line = lines[j].trim();
        if (line.startsWith('#')) break;
        if (line.isNotEmpty) {
          title = line;
          break;
        }
      }
    }
    if (title.isEmpty) title = 'Task $number';
    final isDone = doneSet.contains(number);
    final state = isDone
        ? PlanTaskState.done
        : (stopped && !madeStopped)
        ? PlanTaskState.stopped
        : PlanTaskState.pending;
    if (!isDone && stopped && !madeStopped) madeStopped = true;
    steps.add(PlanTaskStep(number: number, title: title, state: state));
  }
  return steps;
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
