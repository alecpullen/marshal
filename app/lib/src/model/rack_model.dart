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

/// The tint a child's row takes (design-system.md §6): running is `active`,
/// done `ok`, a failure `err`, and everything else — a cancelled or a status
/// this build has never seen — is `muted`, never a colour that claims success.
enum RackChildTint { running, done, error, muted }

/// One child of a worker, as its card's disclosed list draws it.
///
/// The words are the agent's: a status this build does not know is carried
/// through rather than mapped onto one of its own, and the model is left out
/// when the agent reported none.
@immutable
class RackChildRow {
  const RackChildRow({
    required this.id,
    required this.label,
    required this.statusWord,
    required this.tint,
    this.route = '',
    this.headline = '',
    this.drillable = false,
    this.integration = '',
  });

  /// The child's own session id: what a client drills into for its transcript.
  final int id;

  /// What the session called it, or "Subagent {id}" when it named none.
  final String label;

  /// What it is doing, in the agent's words: "running", "done", "failed",
  /// "cancelled", or whatever status it reported that this build does not know.
  final String statusWord;

  final RackChildTint tint;

  /// The route it runs on — "model · provider", a preset id, or the bare model
  /// — or empty when the agent reported none. Never a guess.
  final String route;

  /// The first sentence of the running child's latest narration, or empty for
  /// one that has not narrated or is no longer running.
  final String headline;

  /// Whether the agent keeps the child's state, and so whether its transcript
  /// can be opened. False is a status-only row, not a dead button.
  final bool drillable;

  /// What became of an isolated child's work: "merged", "no changes",
  /// "discarded" or "merge conflict", or empty when there is nothing to say.
  final String integration;

  @override
  bool operator ==(Object other) =>
      other is RackChildRow &&
      other.id == id &&
      other.label == label &&
      other.statusWord == statusWord &&
      other.tint == tint &&
      other.route == route &&
      other.headline == headline &&
      other.drillable == drillable &&
      other.integration == integration;

  @override
  int get hashCode => Object.hash(
    id,
    label,
    statusWord,
    tint,
    route,
    headline,
    drillable,
    integration,
  );

  @override
  String toString() => 'RackChildRow($id $label, $statusWord)';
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
    this.children = const [],
    this.childrenLine,
    this.itemNeedsYou = false,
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

  /// The worker's children, one row each, in child-id order: what its card
  /// discloses. Empty when it has none, and when the agent reported no list at
  /// all — the two are the same to a list, and a card that draws it says
  /// nothing about children either way.
  final List<RackChildRow> children;

  /// The card's one children line: "3 subagents: 2 running · 1 done", or the
  /// bridge's own reason the report is held back, "Waiting for 2 subagents to
  /// finish". Null when there is nothing to say about children.
  final String? childrenLine;

  /// Whether the work item this worker belongs to waits on the person: a
  /// decision to answer, a draft to approve, input to give. It is what puts a
  /// parked worker ahead of the others in the parked group, and it is false for
  /// an agent that is not an order's worker.
  final bool itemNeedsYou;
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
            itemNeedsYou: statusOfItem(item) == ThreadStatus.needsYou,
            // A parked worker is not changing, so it shows no age; this is
            // only what it is ordered by.
            lastActive: _parkedActivityOf(
              agentOf[(entry.host, worker.agentID)],
              item,
            ),
            extra: (
              summary: _parkedWords,
              at: null,
              todoCurrent: '',
              progress: const <RackProgress>[],
              route: routeLineOf(agentOf[(entry.host, worker.agentID)]),
              children: childRowsOf(agentOf[(entry.host, worker.agentID)]),
              childrenLine: childrenSummaryOf(
                agentOf[(entry.host, worker.agentID)],
              ),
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
          status: _workerSlotStatus(
            item,
            worker,
            agentOf[(entry.host, worker.agentID)],
          ),
          agentId: worker.agentID,
          itemId: item.id,
          projectRoot: item.projectRoot.isEmpty ? null : item.projectRoot,
          extra: _extraOf(
            agentOf[(entry.host, worker.agentID)],
            plan: worker.role == 'implementer'
                ? planProgress[(entry.host, item.id)]
                : null,
            waiting: waitingLineOf(item, worker),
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
  // not listed again as resting. The most relevant come first: the ones whose
  // item waits on the person, then the most recently active, with the host,
  // item and agent as the tie-break so the order never shuffles.
  parkedSlots
    ..removeWhere((p) => raw.any((s) => s.agentId == p.agentId))
    ..sort((a, b) {
      if (a.itemNeedsYou != b.itemNeedsYou) return a.itemNeedsYou ? -1 : 1;
      final at = a.lastActive;
      final bt = b.lastActive;
      if (at != null && bt != null) {
        final byRecent = bt.compareTo(at);
        if (byRecent != 0) return byRecent;
      } else if (at != null || bt != null) {
        // A worker whose last activity is known is more relevant than one whose
        // is not.
        return at != null ? -1 : 1;
      }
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
        children: all[i].extra.children,
        childrenLine: all[i].extra.childrenLine,
        itemNeedsYou: all[i].itemNeedsYou,
      ),
  ]);
}

/// When a parked worker was last active: what its agent last reported, else
/// when its item last changed. Null when neither says, rather than a guess.
DateTime? _parkedActivityOf(ThreadRef? agent, FactoryItem item) {
  if (agent != null && agent.lastActive.year > 2000) return agent.lastActive;
  final updated = DateTime.tryParse(item.updatedAt);
  return updated != null && updated.year > 2000 ? updated : null;
}

/// The key the Floor keeps whether the worker rack is open under, in the same
/// folding choices its attention list's groups use. Folded is the default: a
/// rack is opened by a person, and the choice survives a reload.
const workerRackKey = 'rack';

/// The key for the rack's parked group, folded by default for the same reason.
const parkedGroupKey = 'rack:parked';

/// Whether the rack part named [key] is folded, given the person's own
/// [overrides]: closed until they say otherwise.
bool rackFolded(Map<String, bool> overrides, String key) =>
    overrides[key] ?? true;

/// What the rack's one summary line says: the facts a person wants without
/// opening it.
@immutable
class RackSummary {
  const RackSummary({
    this.lanes = 0,
    this.lanesBusy = 0,
    this.needsYou = 0,
    this.failed = 0,
    this.running = 0,
    this.idle = 0,
    this.parked = 0,
  });

  /// How many lanes the host has, and how many hold an order.
  final int lanes;
  final int lanesBusy;

  /// Live workers waiting on the person, failed ones and running ones. A parked
  /// worker is none of these: it is resting.
  final int needsYou;
  final int failed;
  final int running;

  /// Live workers that are neither running nor waiting: finished or idle.
  final int idle;

  /// Parked workers, which the rack folds away.
  final int parked;

  /// The facts, most urgent first, with a count of zero left out: "8 of 8 lanes
  /// busy", "1 needs you", "5 running", "31 parked". Empty when the rack holds
  /// nothing.
  List<String> get facts => [
    if (lanes > 0) '$lanesBusy of $lanes lanes busy',
    if (needsYou > 0) '$needsYou ${needsYou == 1 ? 'needs' : 'need'} you',
    if (failed > 0) '$failed failed',
    if (running > 0) '$running running',
    if (idle > 0) '$idle idle',
    if (parked > 0) '$parked parked',
  ];

  /// The summary, as the line after the rack's label: the [facts] joined, or
  /// "none running" when there are none to give.
  String get line {
    final all = facts;
    return all.isEmpty ? 'none running' : all.join(' · ');
  }

  @override
  bool operator ==(Object other) =>
      other is RackSummary &&
      other.lanes == lanes &&
      other.lanesBusy == lanesBusy &&
      other.needsYou == needsYou &&
      other.failed == failed &&
      other.running == running &&
      other.idle == idle &&
      other.parked == parked;

  @override
  int get hashCode =>
      Object.hash(lanes, lanesBusy, needsYou, failed, running, idle, parked);

  @override
  String toString() => 'RackSummary($line)';
}

/// Counts the rack's [slots] and its lanes into a [RackSummary].
RackSummary summarizeRack({
  required int lanes,
  required int lanesBusy,
  required List<RackSlot> slots,
}) {
  var needsYou = 0, failed = 0, running = 0, idle = 0, parked = 0;
  for (final slot in slots) {
    if (slot.parked) {
      parked++;
      continue;
    }
    switch (slot.status) {
      case ThreadStatus.needsYou:
        needsYou++;
      case ThreadStatus.failed:
        failed++;
      case ThreadStatus.running:
        running++;
      case ThreadStatus.ready || ThreadStatus.idle:
        idle++;
    }
  }
  return RackSummary(
    lanes: lanes,
    lanesBusy: lanesBusy,
    needsYou: needsYou,
    failed: failed,
    running: running,
    idle: idle,
    parked: parked,
  );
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
    this.itemNeedsYou = false,
    this.lastActive,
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
  final bool itemNeedsYou;
  final DateTime? lastActive;
  final _Extra extra;
}

/// What a slot says beyond its role and item: the worker's summary line, when
/// it last changed, its in-progress todo, its progress rows, its children and
/// the one line the card says about them.
typedef _Extra = ({
  String summary,
  DateTime? at,
  String todoCurrent,
  List<RackProgress> progress,
  String route,
  List<RackChildRow> children,
  String? childrenLine,
});

const _Extra _noExtra = (
  summary: '',
  at: null,
  todoCurrent: '',
  progress: <RackProgress>[],
  route: '',
  children: <RackChildRow>[],
  childrenLine: null,
);

/// The order a children line names its counts: a failed child first, because
/// it is the one that needs a person, then what is running, what is done, and
/// what was cancelled.
const _childStatusOrder = ['failed', 'running', 'done', 'cancelled'];

/// The word a status this build does not know is counted and drawn as: the
/// agent's own, never one of ours.
const _unknownChildStatus = 'unknown';

const _delegatedWaiting = 'waiting';

/// The route line for [agent]: its preset id when it reported one — a preset
/// such as "ollama-cloud/deepseek-v4.1-flash:1017" names more than the bare
/// model does — else the model and, when known, its provider. Empty when no
/// model was reported. A session on an external agent names the agent and its
/// own model, never Marshal's provider or preset.
String routeLineOf(ThreadRef? agent) {
  final external = agent?.agent?.trim() ?? '';
  var model = agent?.model ?? '';
  if (external.isNotEmpty) {
    // A provider or a preset is Marshal's route, which an older daemon still
    // reports for a session an external agent answers on: its model is
    // Marshal's too (O7).
    final provider = agent?.provider ?? '';
    final preset = agent?.preset ?? '';
    if (provider.isNotEmpty || preset.isNotEmpty) model = '';
    if (model.isEmpty) return external;
    return '$external · $model';
  }
  if (model.isEmpty) return '';
  final preset = agent?.preset ?? '';
  if (preset.isNotEmpty) return preset;
  final provider = agent?.provider ?? '';
  return provider.isEmpty ? model : '$model · $provider';
}

/// A parked worker is resting: its runtime is stopped and its session saved.
const _parkedWords = 'Parked · transcript saved';

/// The word a child's status is drawn and counted as: what the agent said, or
/// [unknownChildStatus] when it said nothing. A status this build has never
/// seen is carried through, never folded into one of its own — "done" would
/// claim work finished that may not be.
String childStatusWord(String status) {
  final word = status.trim();
  return word.isEmpty ? _unknownChildStatus : word;
}

/// What the agent's [subagents] are, one row each, in id order — the order the
/// list is stable in, so a row does not jump as children report.
List<RackChildRow> childRowsOf(ThreadRef? agent) {
  final children = agent?.subagents;
  if (children == null || children.isEmpty) return const [];
  final ordered = [...children]..sort((a, b) => a.id.compareTo(b.id));
  return List.unmodifiable([for (final child in ordered) _childRow(child)]);
}

RackChildRow _childRow(WorkerSubagent child) {
  final word = childStatusWord(child.status);
  // An isolated child's integration settles when it stops; a shared child is
  // committed by its parent and has none. Empty is unknown, never success.
  final integration = word == 'running'
      ? ''
      : _integrationWord(child.integration);
  return RackChildRow(
    id: child.id,
    label: _childLabel(child),
    statusWord: word,
    tint: _childTint(word, integration),
    route: _childRoute(child),
    // A headline is the child's latest narration, which only a running child
    // has: a finished one keeps the last sentence it said about what it was
    // doing, and that is not what it is doing now.
    headline: word == 'running' ? (child.headline ?? '').trim() : '',
    drillable: child.drillable ?? false,
    integration: integration,
  );
}

String _childLabel(WorkerSubagent child) {
  final label = (child.label ?? '').trim();
  return label.isEmpty ? 'Subagent ${child.id}' : label;
}

/// The row's tint: what its status word says, except that a discarded child is
/// muted — its work was abandoned, and a success colour beside the word
/// "discarded" would claim it landed (design D5).
///
/// A failed child keeps the error tint even if a record of its workspace says
/// discarded: failure is the state that needs a person, and muting it would
/// take the one row the eye must land on down to the colour of a detail.
RackChildTint _childTint(String statusWord, String integration) {
  if (integration == 'discarded' && statusWord != 'failed') {
    return RackChildTint.muted;
  }
  return switch (statusWord) {
    'running' => RackChildTint.running,
    'done' => RackChildTint.done,
    'failed' => RackChildTint.error,
    // A cancelled child, and one whose status this build does not know, is
    // muted: neither a success nor a failure is known.
    _ => RackChildTint.muted,
  };
}

String _childRoute(WorkerSubagent child) {
  final model = (child.model ?? '').trim();
  if (model.isEmpty) return '';
  final provider = (child.provider ?? '').trim();
  return provider.isEmpty ? model : '$model · $provider';
}

/// What became of an isolated child's work, in the design's words, or empty
/// when there is nothing to say — a settled success, a refusal, or a record
/// that predates the field.
String _integrationWord(String? integration) =>
    switch ((integration ?? '').trim()) {
      'integrated' => 'merged',
      'no_changes' => 'no changes',
      'discarded' => 'discarded',
      'conflict' => 'merge conflict',
      _ => '',
    };

/// The one line a card says about a worker's children: "3 subagents: 2 running
/// · 1 done". Null when the agent reported no list, and when the list is
/// empty: a worker with no children says nothing about them.
///
/// A failed child is named first — it is the one that needs a person — a count
/// of zero is left out rather than printed, and one child is a subagent, not
/// "1 subagents". A status this build does not know keeps the agent's own word
/// and is never counted as done.
String? childrenSummaryOf(ThreadRef? agent) {
  final children = agent?.subagents;
  if (children == null || children.isEmpty) return null;
  final counts = <String, int>{};
  for (final child in children) {
    final word = childStatusWord(child.status);
    counts[word] = (counts[word] ?? 0) + 1;
  }
  final named = <String>{};
  final parts = <String>[];
  for (final word in _childStatusOrder) {
    named.add(word);
    final count = counts[word] ?? 0;
    if (count > 0) parts.add('$count $word');
  }
  for (final entry in counts.entries) {
    if (named.contains(entry.key)) continue;
    parts.add('${entry.value} ${entry.key}');
  }
  final total = children.length;
  final noun = total == 1 ? 'subagent' : 'subagents';
  return '$total $noun: ${parts.join(' · ')}';
}

/// The bridge's own reason a worker's report is held back: a delegated turn
/// that has launched children and not proven them settled. The line says how
/// many, or null when no delegated turn of [worker] is waiting.
String? waitingLineOf(FactoryItem item, FactoryWorker worker) {
  FactoryDelegatedTurn? latest;
  for (final effect in item.effects) {
    final delegated = effect.delegated;
    if (delegated == null) continue;
    if (delegated.workerID.isNotEmpty && delegated.workerID != worker.agentID) {
      continue;
    }
    latest = delegated;
  }
  if (latest == null || latest.state != _delegatedWaiting) return null;
  final count = latest.childIDs.length;
  if (count == 0) return null;
  return 'Waiting for $count ${count == 1 ? 'subagent' : 'subagents'} to finish';
}

/// The summary, age, progress and children for a worker's slot, read from the
/// agent the fleet reports for it ([agent], null when it has not been heard
/// from), the item's plan-task [plan] progress for an implementer, and
/// [waiting] — the bridge's own reason a report is held back, when it has one.
///
/// The summary is the agent's headline — what it waits on, else its live
/// activity — falling back to its status in a word; an agent that has not been
/// heard from has none, rather than a guess. A todo row appears only for a
/// non-zero total, and a plan row only for a plan that has tasks: "0 of 0" is
/// never progress.
_Extra _extraOf(ThreadRef? agent, {PlanTaskProgress? plan, String? waiting}) {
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
      children: const <RackChildRow>[],
      childrenLine: null,
    );
  }
  final headline = agent.headline.trim();
  final activity = (agent.activity ?? '').trim();
  // A tool the agent reported is what it did last. While it runs, that is what
  // it is doing; once it is idle, it is only the last thing it did, and the
  // card's age says when.
  final summary = !agentIsBusy(agent) && activity.isNotEmpty
      ? '$lastActivityWords $activity'
      : headline.isNotEmpty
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
    children: childRowsOf(agent),
    // The bridge's own reason the report is held back wins over the counts:
    // "Waiting for 2 subagents to finish" says why nothing has settled yet.
    childrenLine: waiting ?? childrenSummaryOf(agent),
  );
}

/// The words before the last thing an idle agent did: "Last: file.read go.mod".
const lastActivityWords = 'Last:';

/// Whether the fleet reports [agent] as busy: running a turn, or parked on a
/// request for a person. An idle agent, and one that finished with changes, is
/// not, whatever the item it works for is doing.
bool agentIsBusy(ThreadRef agent) =>
    agent.status == ThreadStatus.running ||
    agent.status == ThreadStatus.needsYou;

/// A worker slot's status: a decision on the worker's step is the person's,
/// else what the item's record says of the worker — corrected by what the fleet
/// says of the agent ([agent], null when it has not been heard from).
///
/// The item's record cannot see a turn end: a reviewing item whose reviewer
/// reported and went idle still reads as reviewing. The agent's own status is
/// the truth about whether it is running, so an agent the fleet reports idle
/// is never drawn as running.
ThreadStatus _workerSlotStatus(
  FactoryItem item,
  FactoryWorker worker,
  ThreadRef? agent,
) {
  final decision = item.decision;
  if (decision != null &&
      (decision.effectID == worker.spawnEffectID ||
          worker.agentID == workerIDOf(item))) {
    return ThreadStatus.needsYou;
  }
  final recorded = switch (workerStateOf(item, worker)) {
    WorkerState.working => ThreadStatus.running,
    WorkerState.failed => ThreadStatus.failed,
    WorkerState.finished => ThreadStatus.ready,
    WorkerState.parked => ThreadStatus.idle,
    WorkerState.unknown => statusOfItem(item),
  };
  if (recorded == ThreadStatus.running &&
      agent != null &&
      !agentIsBusy(agent)) {
    return ThreadStatus.idle;
  }
  return recorded;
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
