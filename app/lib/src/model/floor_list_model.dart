// The Floor's attention list (floor-attention spec D1, D3, D4, D9): every work
// item the Floor lists, grouped by who has the next move rather than by stage,
// with the time each has waited and one line about what the factory is doing.
//
// Nothing here reads history prose or guesses a time from a gap between
// timestamps: who an item waits on, and since when, is what the bridge derived
// (legibility principle 2). An item whose party the bridge did not serve falls
// back to the thread's own status and carries no age at all.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_priority.dart';
import 'factory_hold.dart';
import 'inference_model.dart' show providerOfModel;
import 'local_time.dart' show deviceTime, localTimesIn;
import 'floor_model.dart'
    show
        FloorModel,
        FloorOrderSummary,
        FloorQueueWaitOn,
        FloorUnreadableRow,
        awaitedCheckWords,
        optionalCheckWords,
        workerAskReason;
import 'merge_order.dart' show shortItemID;
import 'merge_phase.dart';
import 'stack_merge.dart';
import 'provider_words.dart';
import 'thread_ref.dart';
import 'work_item_model.dart'
    show
        activeMergeOf,
        blockingQueuedWords,
        completeLabel,
        completionReceiptOf,
        isListedReady,
        isNeedDecision,
        isStoppedByCause,
        lastActiveOfItem,
        stoppedMergeOf,
        waitsForChecksItself;

/// How a list of items is cut into groups. Work's list is always [waitingOn];
/// the timeline is grouped by [programme].
enum FloorGrouping { waitingOn, programme }

/// Where a queued row stands in the queue of the host that runs it.
@immutable
class FloorQueuePlace {
  const FloorQueuePlace({
    this.number,
    required this.tier,
    this.waitsOn = const [],
  });

  /// Its place among the items that can start, from 1, in the daemon's own
  /// order. Null for one that waits for something else, and for every row when
  /// the daemon reports no order.
  final int? number;

  /// The tier *Move to top* and *Move to bottom* stay in.
  final FactoryPriority tier;

  /// The items it waits for, each of which its menu can open.
  final List<FloorQueueWaitOn> waitsOn;
}

/// Items submitted together, two or more, as a filter and a row's tag.
@immutable
class FloorSet {
  const FloorSet({
    required this.host,
    required this.id,
    required this.title,
    required this.size,
    required this.open,
  });

  final String host;
  final String id;
  final String title;

  /// How many were submitted, and how many of them are still open.
  final int size;
  final int open;

  /// "1 of 2 still open".
  String get words => '$open of $size still open';
}

/// The sets with an open item among [orders], by title.
List<FloorSet> floorSetsOf(List<FloorOrderSummary> orders) {
  final byKey = <(String, String), ({String title, int size, int open})>{};
  for (final order in orders) {
    final submission = order.item.submission;
    if (submission == null || submission.size <= 1) continue;
    final title = submission.title.trim();
    if (title.isEmpty) continue;
    final key = (order.host, submission.id);
    final held = byKey[key];
    final open =
        !_isMerged(order.item) &&
        order.item.state != 'closed' &&
        order.item.state != 'discarded';
    byKey[key] = (
      title: title,
      size: submission.size,
      open: (held?.open ?? 0) + (open ? 1 : 0),
    );
  }
  final sets = [
    for (final MapEntry(key: key, value: value) in byKey.entries)
      if (value.open > 0)
        FloorSet(
          host: key.$1,
          id: key.$2,
          title: value.title,
          size: value.size,
          open: value.open,
        ),
  ];
  sets.sort((a, b) {
    final byTitle = a.title.toLowerCase().compareTo(b.title.toLowerCase());
    if (byTitle != 0) return byTitle;
    return a.id.compareTo(b.id);
  });
  return sets;
}

/// [groups] with the Queued group in the order it will run: the rows of
/// [FloorModel.queueNext] first, numbered, then the rest in rank order, then
/// rows the queue does not hold (another host's). Every other group is
/// returned as it is.
List<FloorListGroup> floorGroupsInRunOrder(
  List<FloorListGroup> groups,
  FloorModel model,
) => [
  for (final group in groups)
    if (group.key == floorQueuedGroupKey)
      _queuedInRunOrder(group, model)
    else
      group,
];

FloorListGroup _queuedInRunOrder(FloorListGroup group, FloorModel model) {
  final host = model.queueHost;
  final next = model.queueNext ?? const [];
  final blockedWaits = <String, List<FloorQueueWaitOn>>{
    for (final row in model.queueBlocked)
      row.itemID: List<FloorQueueWaitOn>.unmodifiable(row.waitsOn),
  };
  final queueRow = {for (final row in model.queue) row.itemID: row};
  final onHost = <FloorListRow>[];
  final others = <FloorListRow>[];
  for (final row in group.rows) {
    if (host == null || row.order.host != host) {
      others.add(row);
    } else {
      onHost.add(row);
    }
  }
  final byId = {for (final row in onHost) row.order.item.id: row};
  final taken = <FloorListRow>{};
  final ordered = <FloorListRow>[];
  // A queued row is rebuilt, so the group's stacks have to point at the
  // rebuilt row rather than the old one: identity keys would miss them, and
  // the box would vanish.
  final rebuilt = Map<FloorListRow, FloorListRow>.identity();
  var number = 0;
  for (final entry in next) {
    final row = byId[entry.itemID];
    if (row == null) continue;
    number++;
    taken.add(row);
    final draft = row.order.item.state == 'draft';
    final line = draft
        ? row.nowLine
        : entry.nextPass
        ? 'Starts next'
        : number == 1
        ? 'Starts next, when a lane frees'
        : 'Waits for a free lane';
    final queued = row.inQueue(
      FloorQueuePlace(
        number: number,
        tier:
            queueRow[entry.itemID]?.priority.effective ??
            entry.priority.effective,
        waitsOn: blockedWaits[entry.itemID] ?? const [],
      ),
      nowLine: line,
    );
    rebuilt[row] = queued;
    ordered.add(queued);
  }
  final rest =
      [
        for (final row in onHost)
          if (!taken.contains(row)) row,
      ]..sort((a, b) {
        final byRank = compareQueueRank(a.order, b.order);
        if (byRank != 0) return byRank;
        return a.order.item.id.compareTo(b.order.item.id);
      });
  for (final row in rest) {
    final queued = row.inQueue(
      FloorQueuePlace(
        number: null,
        tier:
            queueRow[row.order.item.id]?.priority.effective ??
            row.priority.effective,
        waitsOn: blockedWaits[row.order.item.id] ?? const [],
      ),
    );
    rebuilt[row] = queued;
    ordered.add(queued);
  }
  ordered.addAll(others);
  return FloorListGroup(
    key: group.key,
    title: group.title,
    rows: List.unmodifiable(ordered),
    unreadable: group.unreadable,
    blockerLine: group.blockerLine,
    progress: group.progress,
    mergedLine: group.mergedLine,
    stacks: List.unmodifiable([
      for (final stack in group.stacks)
        List<FloorListRow>.unmodifiable([
          for (final row in stack) rebuilt[row] ?? row,
        ]),
    ]),
    ownRows: List.unmodifiable([
      for (final row in group.ownRows) rebuilt[row] ?? row,
    ]),
  );
}

/// [groups] with the rows of [set] alone; a group left empty is dropped.
List<FloorListGroup> floorGroupsOfSet(
  List<FloorListGroup> groups,
  FloorSet set,
) => [for (final group in groups) ?_setGroup(group, set)];

FloorListGroup? _setGroup(FloorListGroup group, FloorSet set) {
  final kept = [
    for (final row in group.rows)
      if (row.order.host == set.host && row.order.item.submission?.id == set.id)
        row,
  ];
  if (kept.isEmpty) return null;
  if (kept.length == group.rows.length && group.unreadable.isEmpty) {
    return group;
  }
  return FloorListGroup(
    key: group.key,
    title: group.title,
    rows: List.unmodifiable(kept),
    unreadable: const [],
    blockerLine: group.blockerLine,
    progress: group.progress,
    mergedLine: group.mergedLine,
    stacks: [
      for (final stack in group.stacks)
        if (stack.any(kept.contains)) stack,
    ],
    ownRows: [
      for (final row in group.ownRows)
        if (kept.contains(row)) row,
    ],
  );
}

/// Who has an item's next move, as a group of the attention list (D3).
///
/// [ready] is an item whose pull request is reviewed and green and only waits
/// for the person to merge it: the person's move, but one with no decision to
/// answer, so it is its own group above [you].
///
/// [paused] is an item a person paused (state `stopped`): it is not running,
/// does not need the person and holds no lane, so it has its own muted group
/// after the queue, with Resume and Close as its moves.
enum FloorWaitGroup {
  ready,
  you,
  working,
  checks,
  queued,
  held,
  paused,
  merged,
}

/// One row of the attention list: a work item, the group it belongs to, and
/// the three lines the row draws.
@immutable
class FloorListRow {
  const FloorListRow({
    required this.order,
    required this.group,
    required this.forLabel,
    required this.nowLine,
    required this.programmeLine,
    this.action,
    this.since,
    this.priority = const PriorityInfo.normal(),
    this.blockedQueuedCount = 0,
    this.stopped = false,
    this.merge,
    this.queue,
  });

  /// Where this row stands in the queue of the host that runs it, or null for
  /// a row the queue does not hold or one that is not queued.
  final FloorQueuePlace? queue;

  /// This row with its place in the queue, and the line about starting, when
  /// one is given.
  FloorListRow inQueue(FloorQueuePlace place, {String? nowLine}) =>
      FloorListRow(
        order: order,
        group: group,
        forLabel: forLabel,
        nowLine: nowLine ?? this.nowLine,
        programmeLine: programmeLine,
        action: action,
        since: since,
        priority: priority,
        blockedQueuedCount: blockedQueuedCount,
        stopped: stopped,
        merge: merge,
        queue: place,
      );

  final FloorOrderSummary order;

  /// Whether the bridge gave the item a cause for stopping: the row draws it as
  /// stopped (failed), the way Now does, rather than as one more wait on you.
  final bool stopped;
  final FloorWaitGroup group;

  /// How far the item's merge has got, or null when none is to be said.
  final MergePhase? merge;

  /// How many distinct queued items transitively need this item, from the
  /// bridge's status (blast radius design D1, D2).
  final int blockedQueuedCount;

  /// "Blocking N queued items" while a stopped item holds queued work, or
  /// empty for every other item and when it blocks none.
  String get blockingQueuedLabel =>
      (order.item.state == 'needs_input' || order.item.state == 'recovering')
      ? blockingQueuedWords(blockedQueuedCount)
      : '';

  /// The item's priority as the bridge derived it (factory queue priority D2),
  /// read from the item's status or its own stored tier — never re-derived
  /// from `needs` here.
  final PriorityInfo priority;

  /// How long the item has waited on [group], e.g. "8h 23m", or a merge time.
  /// Empty when the bridge served no time: an age is never guessed.
  final String forLabel;

  /// What the item is doing now, in one line.
  final String nowLine;

  /// `"<programme> · <n of m> · #<pr>"`, parts left out when unknown.
  final String programmeLine;

  /// The row's primary action, only for items waiting on you or ready to
  /// merge: "Answer", "Review plans", "Retry", "Complete"…
  final String? action;

  /// When the item began waiting on [group], when the bridge said.
  final DateTime? since;
}

/// One group of the attention list: its heading, its rows, and — for a
/// programme — what the submission as a whole is doing.
@immutable
class FloorListGroup {
  const FloorListGroup({
    required this.key,
    required this.title,
    required this.rows,
    this.unreadable = const [],
    this.blockerLine,
    this.progress = const [],
    this.mergedLine,
    this.stacks = const [],
    this._ownRows,
  });

  /// The rows of [rows] that belong together as one stack, in merge order:
  /// ready items built on each other, and the items of a running stack.
  final List<List<FloorListRow>> stacks;

  /// [rows] that belong to this group by their own wait group: a row a stack
  /// brought in from another group is not one, so it does not colour the
  /// heading or count in it.
  final List<FloorListRow>? _ownRows;

  /// The rows this group counts as its own: [rows] unless a stack carried a
  /// row in from another group.
  List<FloorListRow> get ownRows => _ownRows ?? rows;

  /// A stable key for folding: "you", "queued", `programme:<id>` and so on.
  final String key;
  final String title;
  final List<FloorListRow> rows;

  /// The items the Studio could not decode, one row each, drawn in this group
  /// beside the readable rows.
  final List<FloorUnreadableRow> unreadable;

  /// For a programme: "Blocked on you: …", when it is.
  final String? blockerLine;

  /// For a programme: who each member waits on, in position order, so the
  /// progress dots colour by the party that has the next move rather than by
  /// the thread's own status (D4).
  final List<FloorWaitGroup> progress;

  /// For a programme: "{merged} of {size} merged".
  final String? mergedLine;

  /// Drops rows already reachable through the Floor's approval cards.
  FloorListGroup? withoutApprovalRows(Set<(String, String)> approvalRows) {
    final kept = [
      for (final row in rows)
        if (!approvalRows.contains((row.order.host, row.order.item.id))) row,
    ];
    if (kept.length == rows.length) return this;
    if (kept.isEmpty && unreadable.isEmpty) return null;
    return FloorListGroup(
      key: key,
      title: title,
      rows: kept,
      unreadable: unreadable,
      blockerLine: blockerLine,
      progress: progress,
      mergedLine: mergedLine,
      stacks: [
        for (final stack in stacks)
          if (stack.any(kept.contains)) stack,
      ],
      ownRows: [
        for (final row in ownRows)
          if (kept.contains(row)) row,
      ],
    );
  }

  /// How many items the group holds.
  int get count => ownRows.length + unreadable.length;
}

/// The Floor's one health line (D9): whether the factory is running, when
/// every lane is busy, and how much item time has been lost.
@immutable
class FloorHealthLine {
  const FloorHealthLine({
    required this.scheduler,
    required this.lostNow,
    required this.lanesBusy,
    required this.lanes,
    required this.lostRecent,
    this.lostRecentKnown = false,
    this.waits = const [],
  });

  /// Waits that end by themselves ("Checks resume at 02:51"), in the order they
  /// are said.
  final List<String> waits; // const []

  /// The scheduler's word: "running", "waiting", "stuck" or "stopped", or
  /// "unknown" when the bridge served no health at all. An absent answer is
  /// never drawn as health, exactly as the Factory health block does not.
  final String scheduler;

  final int lanesBusy;
  final int lanes;

  /// Items whose current span is lost.
  final int lostNow;

  /// Time lost over the last twelve hours, as far as it has been read. It is
  /// zero until a caller has read the item timelines, and the line leaves the
  /// phrase out rather than printing a number nobody measured.
  final Duration lostRecent;

  /// Whether every item's twelve-hour timeline was read, so [lostRecent] is a
  /// measurement rather than a floor. A partial sum is not shown: "Lost in 12h
  /// 40m" that left three items out would understate the night.
  final bool lostRecentKnown;

  /// Whether the bridge said anything about its scheduler.
  bool get schedulerKnown => scheduler != 'unknown';

  /// Whether lost time over the window is known, so the line may name it.
  /// Known and zero is still named: "Lost in 12h 0m" is the answer the person
  /// came for when nothing was lost.
  bool get hasLostRecent => lostRecentKnown;
}

/// Where this device keeps the list's folded groups.
const floorFoldedPreference = 'floor.folded';

/// The person's own folding choices as one preference value: `key:1` for a
/// group they folded, `key:0` for one they opened.
///
/// A choice is recorded only for the groups a person touched, so a group they
/// never touched keeps taking the width's and the grouping's own default
/// (D10) rather than being frozen by whatever was stored first.
String floorFoldedValue(Map<String, bool> overrides) => [
  for (final entry in overrides.entries) '${entry.key}:${entry.value ? 1 : 0}',
].join(',');

/// The person's own folding choices a stored [value] holds.
Map<String, bool> floorFoldedOf(String? value) {
  final overrides = <String, bool>{};
  if (value == null) return overrides;
  for (final part in value.split(',')) {
    final trimmed = part.trim();
    if (trimmed.isEmpty) continue;
    // The flag follows the last colon, because a key of its own may carry one
    //: "stage:queued" and "programme:<id>" both do.
    final split = trimmed.lastIndexOf(':');
    if (split <= 0) continue;
    final flag = trimmed.substring(split + 1).trim();
    if (flag != '1' && flag != '0') continue;
    overrides[trimmed.substring(0, split).trim()] = flag == '1';
  }
  return overrides;
}

/// The groups the list draws folded: each group's own default, unless the
/// person has said otherwise about that group.
///
/// This is why the defaults outlive a tap: folding one group changes that
/// group's answer alone, and a grouping or a width that brings a new group
/// into view still opens or folds it by its own rule (D10).
Set<String> resolvedFloorFolded(
  List<FloorListGroup> groups, {
  required bool narrow,
  Map<String, bool> overrides = const {},
}) {
  final defaults = defaultFloorFolded(groups, narrow: narrow);
  return {
    for (final key in groups.map((group) => group.key))
      if (overrides[key] ?? defaults.contains(key)) key,
  };
}

/// The groups a list starts folded (D10): the paused and the merged ones at
/// every width, and on a narrow list the programmes that block nobody.
///
/// A folded group is still counted in its heading, so the first screen is about
/// what needs the person rather than about how much there is.
Set<String> defaultFloorFolded(
  List<FloorListGroup> groups, {
  required bool narrow,
}) {
  return {
    for (final group in groups)
      if (_foldsByDefault(group, narrow: narrow)) group.key,
  };
}

bool _foldsByDefault(FloorListGroup group, {required bool narrow}) {
  if (group.key == floorPausedGroupKey || group.key == floorMergedGroupKey) {
    return true;
  }
  if (narrow && group.key.startsWith(programmeKeyPrefix)) {
    final blocked = (group.blockerLine ?? '').trim().isNotEmpty;
    return !blocked;
  }
  return false;
}

/// The keys the Waiting on grouping gives its groups, and the prefix a
/// programme's key carries.
const floorReadyGroupKey = 'ready';
const floorYouGroupKey = 'you';
const floorWorkingGroupKey = 'working';
const floorChecksGroupKey = 'checks';
const floorQueuedGroupKey = 'queued';
const floorMergedGroupKey = 'merged';
const floorPausedGroupKey = 'paused';
const floorHeldGroupKey = 'held';
const floorStoppedGroupKey = 'stopped';
const programmeKeyPrefix = 'programme:';
const otherWorkGroupKey = 'other';

/// What the Floor's row says for an item whose plan change waits for its
/// authorization (plan change review plan, task 2): the person's next move is
/// to decide the change, not to merge what the change would replace.
const planChangeWaitingLabel = 'Plan change waiting for you';

/// How many plan changes the Floor's card names before it counts the rest.
const planChangesShown = 5;

/// The Floor's orders and statuses as the attention list's groups.
///
/// [statuses] is what each host's bridge derived, keyed by host and item id; an
/// item it does not name falls back to the thread's own status and carries no
/// age. [now] is what an age is measured against.
///
/// [includeEarlierMerges] gives a row to an item that merged before today. The
/// attention list leaves those out — it says who has the next move, and a
/// finished item has none (D1) — but the Timeline's axis reaches back three
/// days, so its rows are built with this on (D8).
List<FloorListGroup> floorListGroups(
  List<FloorOrderSummary> orders,
  Map<(String, String), FactoryItemStatus> statuses,
  FloorGrouping grouping,
  DateTime now, {
  bool includeEarlierMerges = false,
  List<FloorUnreadableRow> unreadable = const [],
}) {
  final rows = _rows(
    orders,
    statuses,
    now,
    includeEarlierMerges: includeEarlierMerges,
  );
  final groups = switch (grouping) {
    FloorGrouping.waitingOn => _byWaitingOn(rows, unreadable),
    FloorGrouping.programme => _byProgramme(rows, unreadable),
  };
  return _withStacks(
    groups,
    orders,
    statuses,
    crossGroup: grouping == FloorGrouping.waitingOn,
  );
}

/// Fills each group's [FloorListGroup.stacks] and moves the rows of one stack
/// next to each other at the place of the first listed row. With [crossGroup]
/// a stack's rows stand together across groups, in the group that holds the
/// first listed row: a running stack's merged item and the next one stand
/// together, and ready items that build on each other stand together in *Ready
/// to merge*. Without it a stack keeps to its own group, so a programme
/// grouping (the Timeline, D4) never moves a row into another submission.
List<FloorListGroup> _withStacks(
  List<FloorListGroup> groups,
  List<FloorOrderSummary> orders,
  Map<(String, String), FactoryItemStatus> statuses, {
  required bool crossGroup,
}) {
  final allItems = [for (final order in orders) order.item];
  final runningIds = <String>{
    for (final item in allItems)
      if (_runningStackOf(item) case final running?) running.id,
  };
  final keyOf = <FloorListRow, String>{};
  final orderOf = <String, List<String>>{};
  for (final (groupIndex, group) in groups.indexed) {
    final scope = crossGroup ? '' : 'g$groupIndex|';
    for (final row in group.rows) {
      final item = row.order.item;
      final own = item.completion?.stack;
      if (own != null && runningIds.contains(own.id)) {
        final key = '${scope}run:${own.id}';
        keyOf[row] = key;
        orderOf.putIfAbsent(
          key,
          () => [for (final each in own.items) each.itemID],
        );
        continue;
      }
      if (row.group == FloorWaitGroup.ready) {
        final stack = readyStackOf(
          item,
          items: allItems,
          ready: (each) =>
              isListedReady(each, statuses[(row.order.host, each.id)]),
        );
        if (stack.length >= 2 && stack.any((each) => each.id == item.id)) {
          final key = '${scope}ready:${stack.map((each) => each.id).join(',')}';
          keyOf[row] = key;
          orderOf.putIfAbsent(key, () => [for (final each in stack) each.id]);
        }
      }
    }
  }
  final originalIndex = <FloorListRow, int>{};
  final originGroup = <FloorListRow, int>{};
  var at = 0;
  for (final (groupIndex, group) in groups.indexed) {
    for (final row in group.rows) {
      originalIndex[row] = at++;
      originGroup[row] = groupIndex;
    }
  }
  final clusterOf = <String, List<FloorListRow>>{};
  for (final row in originalIndex.keys) {
    final key = keyOf[row];
    if (key == null) continue;
    clusterOf.putIfAbsent(key, () => []).add(row);
  }
  // A cluster of one is no stack: keep the row where it was.
  final clusters = <String, List<FloorListRow>>{};
  for (final entry in clusterOf.entries) {
    if (entry.value.length < 2) continue;
    final ranks = orderOf[entry.key] ?? const <String>[];
    clusters[entry.key] = [...entry.value]
      ..sort((a, b) {
        final ai = ranks.indexOf(a.order.item.id);
        final bi = ranks.indexOf(b.order.item.id);
        if (ai >= 0 && bi >= 0 && ai != bi) return ai.compareTo(bi);
        if (ai >= 0 && bi < 0) return -1;
        if (ai < 0 && bi >= 0) return 1;
        return originalIndex[a]!.compareTo(originalIndex[b]!);
      });
  }
  if (clusters.isEmpty) return groups;
  final targetGroup = <String, int>{};
  for (final (index, group) in groups.indexed) {
    for (final row in group.rows) {
      final key = keyOf[row];
      if (key != null && clusters.containsKey(key)) {
        targetGroup.putIfAbsent(key, () => index);
      }
    }
  }
  final out = <FloorListGroup>[];
  for (final (index, group) in groups.indexed) {
    final rows = <FloorListRow>[];
    final emitted = <String>{};
    final stacks = <List<FloorListRow>>[];
    for (final row in group.rows) {
      final key = keyOf[row];
      if (key == null || !clusters.containsKey(key)) {
        rows.add(row);
        continue;
      }
      if (targetGroup[key] != index || !emitted.add(key)) continue;
      final cluster = clusters[key]!;
      rows.addAll(cluster);
      stacks.add(List<FloorListRow>.unmodifiable(cluster));
    }
    if (rows.isEmpty && group.unreadable.isEmpty && group.rows.isNotEmpty) {
      continue;
    }
    out.add(
      FloorListGroup(
        key: group.key,
        title: group.title,
        rows: List.unmodifiable(rows),
        unreadable: group.unreadable,
        blockerLine: group.blockerLine,
        progress: group.progress,
        mergedLine: group.mergedLine,
        stacks: List.unmodifiable(stacks),
        // A stack that crossed groups brings a row from another one in: the
        // heading counts and colours by the rows that belong here (M9).
        ownRows: List.unmodifiable([
          for (final row in rows)
            if (originGroup[row] == index) row,
        ]),
      ),
    );
  }
  return out;
}

FactoryStackMerge? _runningStackOf(FactoryItem item) {
  final stack = item.completion?.stack;
  if (stack == null) return null;
  if (stack.state == FactoryStackMergeState.factoryStackMergeWaiting ||
      stack.state == FactoryStackMergeState.factoryStackMergeMerging) {
    return stack;
  }
  return null;
}

/// The Floor's one health line (D9).
///
/// [scheduler] is the word the bridge serves for the host the Floor reads, or
/// null when it served no health at all — an older bridge — which reads as
/// "unknown" rather than as a healthy factory. [lanes] and [held] are the
/// queue's lane count and how many an item holds now, and [lostRecent] is the
/// lost time a caller has already summed from the item timelines;
/// [lostRecentKnown] says whether that sum covered every item, because a sum
/// that left some out is not the answer.
FloorHealthLine floorHealthLine({
  String? scheduler,
  List<FloorOrderSummary> orders = const [],
  Map<(String, String), FactoryItemStatus> statuses = const {},
  int lanes = 0,
  int held = 0,
  Duration lostRecent = Duration.zero,
  bool lostRecentKnown = false,
  List<String> waits = const [],
}) {
  final word = (scheduler ?? '').trim();
  return FloorHealthLine(
    scheduler: const {'running', 'waiting', 'stopped', 'stuck'}.contains(word)
        ? word
        : 'unknown',
    lostNow: orders.where(_isLostNow).length,
    lanesBusy: held,
    lanes: lanes,
    lostRecent: lostRecent,
    lostRecentKnown: lostRecentKnown,
    waits: waits,
  );
}

/// Whether the item's current span is one the factory could not account for:
/// its last effect has an uncertain outcome, or it waits on a recovery
/// decision.
bool _isLostNow(FloorOrderSummary order) {
  final item = order.item;
  if (item.decision?.kind == 'recovery') return true;
  if (item.effects.isEmpty) return false;
  return item.effects.last.status == 'uncertain';
}

/// Every row the list can draw, in the order the Floor gave them.
List<FloorListRow> _rows(
  List<FloorOrderSummary> orders,
  Map<(String, String), FactoryItemStatus> statuses,
  DateTime now, {
  bool includeEarlierMerges = false,
}) {
  final titles = <String, String>{
    for (final order in orders) order.item.id: _titleOf(order),
  };
  final rows = <FloorListRow>[];
  for (final order in orders) {
    final status = statuses[(order.host, order.item.id)];
    final merged = _isMerged(order.item);
    final mergedAt = merged ? _mergedAt(order.item) : null;
    final today = merged && mergedAt != null && _isToday(mergedAt, now);
    final group = _waitGroupOf(
      order,
      status,
      merged: merged,
      mergedToday: today,
      includeEarlierMerges: includeEarlierMerges,
    );
    // An item the bridge has nothing to say about, that is not merged today,
    // is left out: the list says who has the next move, and it does not know.
    if (group == null) continue;
    final merge = floorRowMergeOf(order);
    // A ready row keeps the time it has waited, and so its place, while its
    // status has moved on to the merge.
    final keepsPlace =
        group == FloorWaitGroup.ready &&
        (status?.waitingOn ?? '').trim() != 'person' &&
        (merge != null || _waitsOnAMerge(status?.waitingOn));
    final since = keepsPlace
        ? readySinceOf(order.item)
        : group == FloorWaitGroup.merged
        ? mergedAt
        : group == FloorWaitGroup.held
        ? holdTime(order.item.hold?.since)
        : group == FloorWaitGroup.paused
        ? (_sinceOf(status) ?? lastActiveOfItem(order.item))
        : _sinceOf(status);
    rows.add(
      FloorListRow(
        order: order,
        group: group,
        forLabel: _forLabel(group, since, now),
        nowLine: _nowLine(order, status, group, titles, now),
        programmeLine: _programmeLine(order),
        action: switch (group) {
          FloorWaitGroup.you => _actionOf(order),
          FloorWaitGroup.ready when merge == null => completeLabel,
          _ => null,
        },
        since: since,
        priority: rowPriorityOf(order, status, titles),
        blockedQueuedCount: status?.blockedQueuedCount ?? 0,
        stopped: merge?.holds != true && isStoppedByCause(order.item, status),
        merge: merge,
      ),
    );
  }
  return rows;
}

/// The priority a row about [order] shows: the bridge's derived [status] when
/// it has one, else the item's own tier. [titles] name the item that raised it.
PriorityInfo rowPriorityOf(
  FloorOrderSummary order,
  FactoryItemStatus? status,
  Map<String, String> titles,
) {
  final donor = (status?.inheritedFrom ?? '').trim();
  return PriorityInfo.fromWire(
    priority: status?.priority ?? order.item.priority,
    effectivePriority: status?.effectivePriority,
    inheritedFrom: status?.inheritedFrom,
    inheritedFromTitle: donor.isEmpty ? null : (titles[donor] ?? donor),
  );
}

String _titleOf(FloorOrderSummary order) {
  final title = order.item.title.trim();
  return title.isEmpty ? order.item.id : title;
}

/// The merge that holds [order] where it is, or null: [mergePhaseOf] with what
/// the store knows. A worker's request or a plan change is the person's to
/// answer and comes first.
MergePhase? floorMergeOf(FloorOrderSummary order) {
  if (order.workerAsk != null || order.planChange != null) return null;
  return mergePhaseOf(order.item, known: order.merge);
}

/// What a row about [order] says of its merge: the phase that holds it, or
/// that it has just arrived under Merged today.
MergePhase? floorRowMergeOf(FloorOrderSummary order) =>
    floorMergeOf(order) ??
    (order.merge == MergePhase.arrived ? MergePhase.arrived : null);

/// Whether [waitingOn] is what the bridge says of a ready item whose merge it
/// has begun or finished, when the item itself has not yet said so.
bool _waitsOnAMerge(String? waitingOn) {
  final word = (waitingOn ?? '').trim();
  return word == 'worker' || word == 'none';
}

/// Who has [order]'s next move, as a [FloorWaitGroup] (D2, D3): the grouping
/// plan 3's rows use, for a surface that has the order but not its row — the
/// item the Floor opened (D5).
///
/// [status] is the bridge's own answer when the caller has one; an order it
/// says nothing about falls back to the thread's status and carries no age,
/// as a row does. Null when the item belongs to no group at all (merged before
/// today, or merged, closed or draft with nothing to show).
FloorWaitGroup? floorWaitGroupOf(
  FloorOrderSummary order, {
  FactoryItemStatus? status,
  required DateTime now,
}) {
  final merged = _isMerged(order.item);
  final mergedAt = merged ? _mergedAt(order.item) : null;
  return _waitGroupOf(
    order,
    status,
    merged: merged,
    mergedToday: merged && mergedAt != null && _isToday(mergedAt, now),
  );
}

/// The one status line the Floor draws for [order], given the bridge's
/// [status] and measured against [now] (D6).
///
/// It is the `nowLine` a [FloorListRow] for this order carries: Now reuses it
/// for a stopped item so both surfaces word it the same way (Studio redesign
/// D2, D6). The row's grouping is derived the way the list derives it, so the
/// sentence matches the Floor's own.
String floorNowLine(
  FloorOrderSummary order,
  FactoryItemStatus? status,
  DateTime now,
) {
  final merged = _isMerged(order.item);
  final mergedAt = merged ? _mergedAt(order.item) : null;
  final group = _waitGroupOf(
    order,
    status,
    merged: merged,
    mergedToday: merged && mergedAt != null && _isToday(mergedAt, now),
  );
  final titles = <String, String>{order.item.id: _titleOf(order)};
  return _nowLine(order, status, group ?? FloorWaitGroup.queued, titles, now);
}

/// Who has [order]'s next move, as a group, or null when the list leaves it
/// out.
///
/// [includeEarlierMerges] keeps an item that merged before today in the merged
/// group instead of dropping it, for the Timeline's rows (D8).
FloorWaitGroup? _waitGroupOf(
  FloorOrderSummary order,
  FactoryItemStatus? status, {
  required bool merged,
  required bool mergedToday,
  bool includeEarlierMerges = false,
}) {
  bool finishedRow() => mergedToday || includeEarlierMerges;
  // A held item is someone's: it is its own group whatever it was doing (D8).
  if (!merged &&
      order.item.hold != null &&
      order.item.state != 'closed' &&
      order.item.state != 'discarded') {
    return FloorWaitGroup.held;
  }
  // A paused item is its own group, whatever the status says: it is not
  // running, does not need the person and holds no lane.
  if (order.item.state == 'stopped') return FloorWaitGroup.paused;
  // A merge asked for leaves the item where it was until it has settled.
  if (floorMergeOf(order) != null) return FloorWaitGroup.ready;
  if (mergeLanded(order.item)) {
    return finishedRow() ? FloorWaitGroup.merged : null;
  }
  if (mergeFailed(order.item)) return FloorWaitGroup.you;
  // A pause holds the item's next step until a person resumes the factory, so
  // the move is the person's. It lists under Needs you, where a folded
  // queue would hide the pause. An item with a decision or a worker's request
  // keeps the group those put it in.
  if (!merged &&
      order.pauseWords != null &&
      order.item.decision == null &&
      order.workerAsk == null) {
    return FloorWaitGroup.you;
  }
  final waiting = (status?.waitingOn ?? '').trim();
  if (waiting.isEmpty) {
    // No status: the thread's own status says who has the move, and the row
    // carries no time — the bridge never said when it started.
    if (merged) return finishedRow() ? FloorWaitGroup.merged : null;
    return switch (order.status) {
      ThreadStatus.needsYou => FloorWaitGroup.you,
      ThreadStatus.running
          when order.item.state == 'checking' ||
              waitsForChecksItself(order.item) =>
        FloorWaitGroup.checks,
      ThreadStatus.running => FloorWaitGroup.working,
      ThreadStatus.ready when _readyToMerge(order.item) => FloorWaitGroup.ready,
      _ => FloorWaitGroup.queued,
    };
  }
  if (waiting == 'none') {
    // Merged, closed or draft: the list shows today's merges and nothing else.
    return merged && finishedRow() ? FloorWaitGroup.merged : null;
  }
  if (!merged &&
      _waitsOnAMerge(waiting) &&
      order.workerAsk == null &&
      order.planChange == null &&
      _readyToMerge(order.item)) {
    return FloorWaitGroup.ready;
  }
  return switch (waiting) {
    // A ready item the bridge says waits on the person has no decision to
    // answer, only the finish ask; one that holds a decision, such as a failed
    // merge, is answered before it is merged, so it stays in Needs you.
    //
    // A worker parked on a request is the person's move of another kind: the
    // request is answered before anything is merged, so such an item stays in
    // Needs you however its pull request reads.
    //
    // A plan change waiting for its authorization is the person's move of a
    // third kind, and it comes before any merge: the change decides what the
    // work, so an item carrying one stays in Needs you (plan change
    // review plan, task 2).
    'person' =>
      _readyToMerge(order.item) &&
              order.workerAsk == null &&
              order.planChange == null
          ? FloorWaitGroup.ready
          : FloorWaitGroup.you,
    // The scheduler can report its next move before it prepares a worker.
    // Keep an approved order in the queue until its journal advances.
    'worker' when order.item.state == 'queued' => FloorWaitGroup.queued,
    'worker' => FloorWaitGroup.working,
    // D3 puts a forge the factory cannot read in Waiting on checks: the item
    // is waiting on the forge's answer like it waits on CI's.
    'checks' || 'forge' => FloorWaitGroup.checks,
    'need' || 'not_alongside' || 'lane' => FloorWaitGroup.queued,
    // A party a newer bridge named is shown as waiting on the scheduler rather
    // than dropped: an item that vanished would be work nobody can see.
    _ =>
      merged && finishedRow() ? FloorWaitGroup.merged : FloorWaitGroup.queued,
  };
}

/// Whether [item] is ready and nothing but the person's merge is left: no
/// decision to answer, no merge already running and none that failed.
bool _readyToMerge(FactoryItem item) =>
    item.state == 'ready' &&
    item.decision == null &&
    activeMergeOf(item) == null &&
    !mergeFailed(item);

/// When [status] says the item began waiting on its party, or null when it
/// said nothing: the bridge's zero time and an unreadable one are both "not
/// known", never "just now".
DateTime? _sinceOf(FactoryItemStatus? status) {
  final raw = (status?.waitingSince ?? '').trim();
  if (raw.isEmpty) return null;
  final at = DateTime.tryParse(raw);
  if (at == null) return null;
  if (at.year <= 1) return null;
  return at;
}

/// Whether [item] is merged: its merge batch completed, its pull request
/// merged, or its receipt says so.
bool _isMerged(FactoryItem item) => itemIsMerged(item);

/// When [item] merged, as far as its record says: the completion's own time,
/// else when the item last changed.
DateTime _mergedAt(FactoryItem item) {
  DateTime? latest;
  for (final record in item.completion?.records ?? const []) {
    final at = DateTime.tryParse(record.at);
    if (at == null) continue;
    if (latest == null || at.isAfter(latest)) latest = at;
  }
  return latest ?? lastActiveOfItem(item);
}

/// Whether [at] is on [now]'s own day: "today" is midnight in the clock the
/// screen is drawn against, so a test that pins the clock pins the window.
bool _isToday(DateTime at, DateTime now) {
  final zone = now.isUtc ? at.toUtc() : at.toLocal();
  final midnight = now.isUtc
      ? DateTime.utc(now.year, now.month, now.day)
      : DateTime(now.year, now.month, now.day);
  return !zone.isBefore(midnight);
}

/// How long the item has waited, in the design system's words: "45m",
/// "8h 23m", and "2d" once it is past two days.
String _forLabel(FloorWaitGroup group, DateTime? since, DateTime now) {
  if (group == FloorWaitGroup.merged) {
    return since == null ? '' : mergedClockLabel(since);
  }
  if (since == null) return '';
  final waited = now.difference(since);
  if (waited.inMinutes < 1) return 'now';
  if (waited.inHours < 1) return '${waited.inMinutes}m';
  if (waited.inHours < 48) {
    final minutes = waited.inMinutes.remainder(60);
    return minutes == 0
        ? '${waited.inHours}h'
        : '${waited.inHours}h ${minutes}m';
  }
  return '${waited.inDays}d';
}

/// The wall clock of [at] in the reader's own zone, "HH:mm".
///
/// [zone] converts the instant; only a test passes one, since a test host in
/// UTC cannot tell a local time from a UTC one.
@visibleForTesting
String mergedClockLabel(
  DateTime at, {
  DateTime Function(DateTime at) zone = deviceTime,
}) {
  final local = zone(at);
  String two(int value) => value.toString().padLeft(2, '0');
  return '${two(local.hour)}:${two(local.minute)}';
}

/// One line about what the item is doing now (D3).
String _nowLine(
  FloorOrderSummary order,
  FactoryItemStatus? status,
  FloorWaitGroup group,
  Map<String, String> titles,
  DateTime now,
) {
  final item = order.item;
  if (group == FloorWaitGroup.held) return holdRowWords(item.hold!, now);
  // A pause holds the item's next step, and the bridge's words say who paused
  // it and why. That replaces what the item was doing, but a decision or a
  // worker's request the person must answer keeps its own question.
  final paused = order.pauseWords;
  if (paused != null && item.decision == null && order.workerAsk == null) {
    return paused;
  }
  switch (group) {
    case FloorWaitGroup.held:
      return holdRowWords(item.hold!, now);
    case FloorWaitGroup.paused:
      return pausedWordsOf(item);
    case FloorWaitGroup.ready:
      final merge = floorMergeOf(order);
      if (merge != null) return merge.words;
      final need = _unmergedNeedOf(item);
      if (need == null) return 'Ready to merge';
      // The need is named by its short id, so the row is the same name the
      // item's own finish gives it and sorts below it (factory reliability 10).
      final short = shortItemID(need.itemID);
      final title = titles[need.itemID];
      return title == null
          ? 'Ready to merge after $short'
          : 'Ready to merge after ${_quoted(title)} ($short)';
    case FloorWaitGroup.you:
      // A plan change waiting for its authorization is what the person has to
      // answer, and the row says so rather than "Waits for you": the change
      // decides what the work is, so it comes before any merge the item also
      // waits for (plan change review plan, task 2).
      if (order.planChange != null) return planChangeWaitingLabel;
      if (mergeFailed(item)) return stoppedMergeOf(item)!.words;
      final decision = item.decision;
      final question = _firstLine(decision?.question ?? '');
      if (question.isNotEmpty) return question;
      final reason = localTimesIn(_firstLine(decision?.reason ?? ''));
      if (reason.isNotEmpty) return reason;
      // An item with no decision waits on its worker agent's own request when
      // the bridge's queue says so: the row says what is asked, in the words
      // the queue's reason uses.
      if ((order.workerAsk?.text ?? '').trim().isNotEmpty) {
        return workerAskReason(order.workerAsk);
      }
      final awaited = awaitedCheckWords(status);
      if (awaited != null) return awaited;
      return 'Waits for you';
    case FloorWaitGroup.working:
      // The bridge's own reason comes first: while the recovery pass is
      // collecting a live worker's turn that kept running through a restart,
      // the row says so rather than drawing the worker's last activity as if it
      // were running now. The bridge words a checks-answered reason beside
      // the same worker wait (design D6) too, and that one keeps the worker's
      // last activity: only the collecting reason's newest step is in flight
      // again. A reason beside any other party is a newer bridge's and is not
      // shown.
      final reason = _firstLine(status?.waitingReason ?? '');
      if (reason.isNotEmpty && _waitsOnWorker(status) && _stepInFlight(order)) {
        return reason;
      }
      // The worker's last activity, as the card already words it.
      final summary = _firstLine(order.summaryLabel);
      // A working line ends with the provider the turn runs on.
      final provider = providerOfModel(status?.route?.model ?? '');
      final words = summary.isEmpty ? 'A worker is running' : summary;
      return provider.isEmpty
          ? words
          : '$words \u00B7 ${providerDisplayName(provider)}';
    case FloorWaitGroup.queued:
      return _queuedNowLine(order, status, titles);
    case FloorWaitGroup.checks:
      // A forge the factory cannot read says so, and says it in D3's words:
      // "GitHub unreachable" is the item's Now, not an empty checks line.
      if (_forgeCannotRead(status)) {
        return "GitHub can't be read; the factory retries";
      }
      final optional = optionalCheckWords(status);
      if (optional != null) return optional;
      final words = _firstLine(order.summaryLabel);
      return words.isEmpty ? 'Waits for checks' : words;
    case FloorWaitGroup.merged:
      final receipt = completionReceiptOf(item);
      if (receipt != null) return receipt.title;
      final pr = item.pRs.where((pr) => pr.state == 'merged').lastOrNull;
      return pr == null ? 'Merged' : 'Merged #${pr.number}';
  }
}

/// What a paused item says: the bridge's own words for who paused it and why,
/// from the newest history event that records the stop, else just "Paused".
String pausedWordsOf(FactoryItem item) {
  for (final event in item.history.reversed) {
    final kind = event.kind.toLowerCase();
    if (!kind.contains('stop') && !kind.contains('paus')) continue;
    final words = _firstLine(event.message);
    final actor = (event.provenance?.actor?.name ?? '').trim();
    final by = actor.isEmpty ? '' : ' by $actor';
    if (words.isEmpty) return 'Paused$by';
    return words.toLowerCase().startsWith('paused')
        ? words
        : 'Paused$by · $words';
  }
  return 'Paused';
}

/// The first need [item] is stacked on that has not merged, or null when it
/// stands on none: the branch it has to wait for before it can merge.
FactoryStackNeed? _unmergedNeedOf(FactoryItem item) {
  for (final need in item.stack?.needs ?? const <FactoryStackNeed>[]) {
    if (need.merged != true) return need;
  }
  return null;
}

/// What a queued item waits for, in the bridge's own words (D3).
///
/// The line follows `waitingOn` rather than the item's `needs` list: "Waits for
/// a free lane" is said only when the bridge says the scheduler is holding a
/// lane. A need the Floor cannot name — another project's item, or a
/// not-alongside partner it does not list — is named as a need, so the row
/// never claims a lane the item is not waiting for.
String _queuedNowLine(
  FloorOrderSummary order,
  FactoryItemStatus? status,
  Map<String, String> titles,
) {
  if (order.item.state == 'draft') return 'Waits for its plan approval';
  final needs = order.item.needs ?? const <String>[];
  switch ((status?.waitingOn ?? '').trim()) {
    case 'lane':
      return 'Waits for a free lane';
    case 'disk':
      return 'Waits for disk';
    case 'provider':
      return 'Waits for its model provider';
    case 'not_alongside':
      // The bridge names the partners a not-alongside edge holds the item
      // against, so the row names the first and counts the rest (design D3).
      final partners = status?.waitingItems ?? const <String>[];
      final title = partners.isEmpty ? null : titles[partners.first];
      if (title == null) return 'Waiting for another work item to finish';
      final rest = partners.length - 1;
      final more = rest > 0 ? ' and $rest more' : '';
      return 'Waiting for ${_quoted(title)}$more to finish';
    case 'need':
      // The bridge names the holder of a held need (D9).
      final held = waitingOnHeldWords(status);
      if (held.isNotEmpty) return held;
      final title = _neededTitle(status, needs, titles);
      return title == null ? 'Waits for a need' : 'Waits for ${_quoted(title)}';
  }
  // No status, or a party a newer bridge named: the item's own needs are the
  // only evidence there is, and an absent one is not a free lane.
  final id = _neededId(null, needs);
  if (id == null) return 'Waits for its turn';
  final title = titles[id];
  return title == null ? 'Waits for a need' : 'Waits for ${_quoted(title)}';
}

/// Whether the item waits on its worker, the one party a reason beside the
/// running row's words belongs to: the bridge words its collecting reason
/// (fast restart, R2 decision 6) and its checks-answered reason (design D6)
/// under that wait.
bool _waitsOnWorker(FactoryItemStatus? status) =>
    (status?.waitingOn ?? '').trim() == 'worker';

/// Whether the item's newest step is in flight again, which is what the
/// collecting reason beside the worker wait names: the effect a restart left
/// is dispatched until its outcome is journalled (fast restart, R2 decision
/// 6). The checks-answered reason (design D6) has every step completed, so
/// the row keeps the worker's last activity for it.
bool _stepInFlight(FloorOrderSummary order) {
  final effects = order.item.effects;
  return effects.isNotEmpty && effects.last.status == 'dispatched';
}

/// Whether the factory cannot read the forge, so its row says so rather than
/// claiming the checks are pending.
///
/// Only the bridge's own status says it (D2's `forge`). The row never infers an
/// outage from prose: the bridge decides, and the Studio words what it was told.
bool _forgeCannotRead(FactoryItemStatus? status) =>
    (status?.waitingOn ?? '').trim() == 'forge';

String _firstLine(String text) {
  for (final line in text.split('\n')) {
    final trimmed = line.trim();
    if (trimmed.isNotEmpty) return trimmed;
  }
  return '';
}

/// A work item's title inside a sentence, as written and in quotes:
/// "Waits for “Claude's plan usage”".
String _quoted(String title) => '\u201C$title\u201D';

/// The id of the item a need wait names: the first of the status's
/// `waitingItems`, else the first of [needs]. Null when neither names one.
String? _neededId(FactoryItemStatus? status, List<String> needs) {
  final names = status?.waitingItems ?? const <String>[];
  if (names.isNotEmpty) return names.first;
  return needs.isEmpty ? null : needs.first;
}

/// The title of the item a need wait names: the first of the status's
/// `waitingItems`, else the first of [needs]. Null when neither names one, or
/// when [titles] does not hold it.
String? _neededTitle(
  FactoryItemStatus? status,
  List<String> needs,
  Map<String, String> titles,
) {
  final id = _neededId(status, needs);
  return id == null ? null : titles[id];
}

/// `"<programme> · <n of m> · #<pr>"`, parts left out when unknown.
///
/// A row draws it under its title and so does the item view's header, so the
/// same item never names its programme two ways.
String floorProgrammeLine(FloorOrderSummary order) => _programmeLine(order);

String _programmeLine(FloorOrderSummary order) {
  final parts = <String>[];
  final submission = order.item.submission;
  if (submission != null) {
    final title = submission.title.trim();
    if (title.isNotEmpty) parts.add(title);
    if (submission.size > 0) {
      parts.add('${submission.position} of ${submission.size}');
    }
  }
  final prs = order.item.pRs;
  if (prs.isNotEmpty) parts.add('#${prs.last.number}');
  return parts.join(' · ');
}

/// The row's one primary action, for an item waiting on you (D3).
String _actionOf(FloorOrderSummary order) {
  final item = order.item;
  if (item.state == 'draft') return 'Review plans';
  // A plan change waiting for its authorization is opened, not answered: the
  // comparison and the two choices live on the item's page (plan change review
  // plan, task 2). It comes before a decision's action for the same reason the
  // row's line does.
  if (order.planChange != null) return 'Open';
  final decision = item.decision;
  if (decision == null) return order.workerAsk == null ? 'Open' : 'Answer';
  if (decision.kind == 'question') return 'Answer';
  if (_retryable(decision.kind)) return 'Retry';
  return 'Open';
}

/// Whether a stop of [kind] is answered by a retry: a question is answered, a
/// delivery choice cannot be answered by this build, a wait is waited on, a
/// recovery is read again, and a need is dropped.
bool _retryable(String kind) => switch (kind) {
  'question' || 'ci_wait' || 'delivery_decision' || 'recovery' => false,
  final other => !isNeedDecision(other),
};

/// The Waiting on grouping (D3): you, agents working, checks, queued, merged.
List<FloorListGroup> _byWaitingOn(
  List<FloorListRow> rows,
  List<FloorUnreadableRow> unreadable,
) {
  const headings = [
    (FloorWaitGroup.ready, floorReadyGroupKey, 'Ready to merge'),
    (FloorWaitGroup.you, floorYouGroupKey, 'Needs you'),
    (FloorWaitGroup.working, floorWorkingGroupKey, 'Running'),
    (FloorWaitGroup.checks, floorChecksGroupKey, 'Waiting on checks'),
    (FloorWaitGroup.queued, floorQueuedGroupKey, 'Queued'),
    (FloorWaitGroup.held, floorHeldGroupKey, heldGroupTitle),
    (FloorWaitGroup.paused, floorPausedGroupKey, 'Paused'),
    (FloorWaitGroup.merged, floorMergedGroupKey, 'Merged today'),
  ];
  return [
    for (final (group, key, title) in headings)
      ..._groupOf(
        rows,
        group,
        key,
        title,
        unreadable: group == FloorWaitGroup.you
            ? unreadable
            : const <FloorUnreadableRow>[],
      ),
  ];
}

/// The Waiting on groups as the list column draws them (studio-work-layout
/// W3): Needs you, Stopped, Running, Ready to merge and Queued, then the
/// folded ones. It takes [floorListGroups]' groups and only re-cuts them, so
/// each row keeps the order it was given and each stack stays one box.
List<FloorListGroup> floorColumnGroups(List<FloorListGroup> groups) {
  final rows = [for (final group in groups) ...group.rows];
  final rowSet = Set<FloorListRow>.identity()..addAll(rows);
  final unreadable = [for (final group in groups) ...group.unreadable];
  String cutOfRow(FloorListRow row) => switch (row.group) {
    FloorWaitGroup.you => row.stopped ? floorStoppedGroupKey : floorYouGroupKey,
    FloorWaitGroup.working || FloorWaitGroup.checks => floorWorkingGroupKey,
    FloorWaitGroup.ready => floorReadyGroupKey,
    FloorWaitGroup.queued => floorQueuedGroupKey,
    FloorWaitGroup.held => floorHeldGroupKey,
    FloorWaitGroup.paused => floorPausedGroupKey,
    FloorWaitGroup.merged => floorMergedGroupKey,
  };
  final cutOf = <FloorListRow, String>{};
  final stackOf = <FloorListRow, List<FloorListRow>>{};
  for (final group in groups) {
    for (final stack in group.stacks) {
      if (stack.isEmpty) continue;
      for (final row in stack) {
        stackOf[row] = stack;
        cutOf[row] = cutOfRow(row);
      }
      // A stack stands whole where its first listed row that has not merged
      // is: a running stack's merged base would otherwise carry the box into
      // the folded *Merged today* group, away from the item now moving.
      final listed = stack.where(rowSet.contains).toList();
      final anchor =
          listed
              .where((row) => cutOfRow(row) != floorMergedGroupKey)
              .firstOrNull ??
          listed.firstOrNull;
      if (anchor != null) {
        final key = cutOfRow(anchor);
        for (final row in stack) {
          cutOf[row] = key;
        }
      }
    }
  }
  for (final row in rows) {
    cutOf.putIfAbsent(row, () => cutOfRow(row));
  }
  List<FloorListGroup> cut(
    String key,
    String title, {
    List<FloorUnreadableRow> unreadable = const [],
  }) {
    final held = <FloorListRow>[];
    final stacks = <List<FloorListRow>>[];
    final emitted = <List<FloorListRow>>{};
    for (final row in rows) {
      if (cutOf[row] != key) continue;
      final stack = stackOf[row];
      if (stack != null) {
        if (!emitted.add(stack)) continue;
        held.addAll(stack.where(rowSet.contains));
        stacks.add(stack);
      } else {
        held.add(row);
      }
    }
    if (held.isEmpty && unreadable.isEmpty) return const [];
    return [
      FloorListGroup(
        key: key,
        title: title,
        rows: List.unmodifiable(held),
        unreadable: unreadable,
        stacks: List.unmodifiable(stacks),
        // A stack's merged base carried into the working group is not one of
        // the group's own rows: it does not colour the heading or count in it.
        ownRows: List.unmodifiable([
          for (final row in held)
            if (cutOfRow(row) == key) row,
        ]),
      ),
    ];
  }

  return [
    ...cut(floorYouGroupKey, 'Needs you', unreadable: unreadable),
    ...cut(floorStoppedGroupKey, 'Stopped'),
    ...cut(floorWorkingGroupKey, 'Running'),
    ...cut(floorReadyGroupKey, 'Ready to merge'),
    ...cut(floorQueuedGroupKey, 'Queued'),
    ...cut(floorHeldGroupKey, heldGroupTitle),
    ...cut(floorPausedGroupKey, 'Paused'),
    ...cut(floorMergedGroupKey, 'Merged today'),
  ];
}

/// Which of the list column's groups are folded: Paused and Merged today
/// until a person says otherwise (W3: Queued starts open), and whatever they
/// folded.
Set<String> floorColumnFolded(
  List<FloorListGroup> groups,
  Map<String, bool> overrides,
) => {
  for (final group in groups)
    if (overrides[group.key] ??
        (group.key == floorPausedGroupKey || group.key == floorMergedGroupKey))
      group.key,
};

/// One Waiting on group, or nothing when no row belongs to it.
List<FloorListGroup> _groupOf(
  List<FloorListRow> rows,
  FloorWaitGroup group,
  String key,
  String title, {
  List<FloorUnreadableRow> unreadable = const [],
}) {
  final ordered = _ordered(rows.where((row) => row.group == group));
  if (ordered.isEmpty && unreadable.isEmpty) return const [];
  return [
    FloorListGroup(
      key: key,
      title: title,
      rows: ordered,
      unreadable: unreadable,
    ),
  ];
}

/// The rows of one group, in the order its kind is read in: the oldest wait
/// first, the queue's own rank for a queued item, and the newest merge first.
List<FloorListRow> _ordered(Iterable<FloorListRow> rows) {
  final list = rows.toList();
  if (list.isEmpty) return list;
  switch (list.first.group) {
    case FloorWaitGroup.ready:
      list.sort(_byOldestWait);
      return _afterNeeds(list);
    // Held items read longest held first.
    case FloorWaitGroup.held:
      list.sort(_byOldestWait);
    case FloorWaitGroup.queued:
      list.sort((a, b) {
        final byRank = compareQueueRank(a.order, b.order);
        if (byRank != 0) return byRank;
        return a.order.item.id.compareTo(b.order.item.id);
      });
    case FloorWaitGroup.merged:
      list.sort((a, b) {
        final at = a.since;
        final bt = b.since;
        if (at != null && bt != null && at != bt) return bt.compareTo(at);
        if (at == null && bt != null) return 1;
        if (at != null && bt == null) return -1;
        return a.order.item.id.compareTo(b.order.item.id);
      });
    case FloorWaitGroup.you:
      // The highest-leverage unblock first: a stop that freezes the most queued
      // work is read before one that freezes less, then the longest wait
      // (blast radius design D2).
      list.sort((a, b) {
        if (a.blockedQueuedCount != b.blockedQueuedCount) {
          return b.blockedQueuedCount.compareTo(a.blockedQueuedCount);
        }
        return _byOldestWait(a, b);
      });
    case FloorWaitGroup.working ||
        FloorWaitGroup.checks ||
        FloorWaitGroup.paused:
      list.sort(_byOldestWait);
  }
  return list;
}

/// The longest wait first. An item with no time cannot be said to be the
/// longest wait: it goes after the ones that can.
int _byOldestWait(FloorListRow a, FloorListRow b) {
  final at = _waitOrderTime(a);
  final bt = _waitOrderTime(b);
  if (at != null && bt != null && at != bt) return at.compareTo(bt);
  if (at == null && bt != null) return 1;
  if (at != null && bt == null) return -1;
  return a.order.item.id.compareTo(b.order.item.id);
}

// Use the journal to order the first list while status is loading. Displayed
// ages still come from the bridge because it can see gates and worker asks.
DateTime? _waitOrderTime(FloorListRow row) {
  if (row.since != null) return row.since;
  final item = row.order.item;
  final effect = item.effects.lastOrNull;
  final completed = item.history.reversed.where(
    (event) => event.kind == 'effect_completed',
  );
  final at = switch (row.group) {
    FloorWaitGroup.you => item.decision?.createdAt,
    FloorWaitGroup.working
        when effect != null &&
            (effect.status == 'prepared' || effect.status == 'dispatched') =>
      effect.createdAt,
    FloorWaitGroup.checks ||
    FloorWaitGroup.working => completed.firstOrNull?.at,
    FloorWaitGroup.ready =>
      completed.where((event) => event.message == 'set_ready').firstOrNull?.at,
    _ => null,
  };
  final parsed = DateTime.tryParse(at ?? '');
  return parsed != null && parsed.year > 1 ? parsed : null;
}

/// [rows], already oldest first, with each stacked item moved after the
/// unmerged need it stands on when that need is in the list too: the need has
/// to merge first, so it comes first even when it became ready later.
List<FloorListRow> _afterNeeds(List<FloorListRow> rows) {
  final byKey = {
    for (final row in rows) (row.order.host, row.order.item.id): row,
  };
  final placed = <FloorListRow>[];
  final seen = <FloorListRow>{};
  void place(FloorListRow row) {
    // A row seen is placed or being placed, so a cycle of needs ends here.
    if (!seen.add(row)) return;
    for (final need
        in row.order.item.stack?.needs ?? const <FactoryStackNeed>[]) {
      final before = byKey[(row.order.host, need.itemID)];
      // A need whose merge the list is still showing is still ahead.
      if (need.merged == true && before?.merge?.holds != true) continue;
      if (before != null) place(before);
    }
    placed.add(row);
  }

  rows.forEach(place);
  return placed;
}

/// The queue's own order between two items: the rank the scheduler holds, and
/// — for an item without one — approved time and id, exactly as the contract
/// documents.
int compareQueueRank(FloorOrderSummary a, FloorOrderSummary b) {
  final ar = a.item.rank;
  final br = b.item.rank;
  if (ar != null && br != null) {
    final byRank = ar.compareTo(br);
    if (byRank != 0) return byRank;
  } else if (ar != null) {
    return -1;
  } else if (br != null) {
    return 1;
  }
  final byApproved = a.item.approvedAt.compareTo(b.item.approvedAt);
  if (byApproved != 0) return byApproved;
  return a.item.id.compareTo(b.item.id);
}

/// The Programme grouping (D4): one group per submission, named by its title,
/// in the order the queue ranks each one's first open item; items with no
/// submission last, in *Other work items*.
List<FloorListGroup> _byProgramme(
  List<FloorListRow> rows,
  List<FloorUnreadableRow> unreadable,
) {
  final bySubmission = <String, List<FloorListRow>>{};
  final other = <FloorListRow>[];
  for (final row in rows) {
    final submission = row.order.item.submission;
    if (submission == null) {
      other.add(row);
      continue;
    }
    bySubmission.putIfAbsent(submission.id, () => []).add(row);
  }

  final groups = <({FloorListRow first, FloorListGroup group})>[];
  for (final MapEntry(key: id, value: members) in bySubmission.entries) {
    final ordered = [...members]
      ..sort((a, b) {
        final ap = a.order.item.submission?.position ?? 0;
        final bp = b.order.item.submission?.position ?? 0;
        if (ap != bp) return ap.compareTo(bp);
        return a.order.item.id.compareTo(b.order.item.id);
      });
    final first = ordered.first;
    final submission = first.order.item.submission!;
    final merged = ordered.where(_isMergedRow).length;
    // D4 ranks a programme by its first *open* item: a submission whose head
    // item has merged is ranked by the next one still moving.
    final open = ordered.where((row) => !_isMergedRow(row));
    final rankFirst = open.isEmpty ? first : open.first;
    groups.add((
      first: rankFirst,
      group: FloorListGroup(
        key: '$programmeKeyPrefix$id',
        title: submission.title.trim().isEmpty
            ? 'A programme'
            : submission.title.trim(),
        rows: List.unmodifiable(ordered),
        blockerLine: _blockerLineOf(ordered),
        progress: List.unmodifiable([for (final row in ordered) row.group]),
        mergedLine: '$merged of ${ordered.length} merged',
      ),
    ));
  }
  groups.sort((a, b) {
    final byRank = compareQueueRank(a.first.order, b.first.order);
    if (byRank != 0) return byRank;
    return a.group.title.compareTo(b.group.title);
  });

  return [
    for (final group in groups) group.group,
    ..._otherWork(other, unreadable),
  ];
}

/// The items with no submission, as the last group of the Programme grouping.
List<FloorListGroup> _otherWork(
  List<FloorListRow> rows,
  List<FloorUnreadableRow> unreadable,
) {
  final ordered = _orderedByRank(rows);
  if (ordered.isEmpty && unreadable.isEmpty) return const [];
  return [
    FloorListGroup(
      key: otherWorkGroupKey,
      title: 'Other work items',
      rows: ordered,
      unreadable: unreadable,
    ),
  ];
}

List<FloorListRow> _orderedByRank(List<FloorListRow> rows) {
  final ordered = [...rows]
    ..sort((a, b) {
      final byRank = compareQueueRank(a.order, b.order);
      if (byRank != 0) return byRank;
      return a.order.item.id.compareTo(b.order.item.id);
    });
  return ordered;
}

bool _isMergedRow(FloorListRow row) => _isMerged(row.order.item);

/// `"Blocked on you: <title> holds <n> more"`, when a member of the programme
/// waits on a person and other members need it (D4).
String? _blockerLineOf(List<FloorListRow> members) {
  for (final row in members) {
    if (row.group != FloorWaitGroup.you) continue;
    final id = row.order.item.id;
    final held = members
        .where((other) => (other.order.item.needs ?? const []).contains(id))
        .length;
    if (held == 0) continue;
    final title = _titleOf(row.order);
    return held == 1
        ? 'Blocked on you: $title holds 1 more'
        : 'Blocked on you: $title holds $held more';
  }
  return null;
}
