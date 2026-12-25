// Now's one list (Studio redesign D8, D9): everything that needs a person,
// has stopped, is running or is ready to merge, grouped and worded from the
// bridge's own strings. Pure model code: foundation only, no Flutter widgets.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_hold.dart';
import 'factory_priority.dart';
import 'floor_list_model.dart'
    show
        FloorGrouping,
        FloorWaitGroup,
        floorListGroups,
        floorMergeOf,
        floorRowMergeOf,
        floorNowLine,
        floorWaitGroupOf,
        rowPriorityOf;
import 'floor_model.dart' show FloorOrderSummary, awaitedCheckWords;
import 'inbox_model.dart' show Ask;
import 'merge_phase.dart';
import 'nav_model.dart' show projectName;
import 'thread_ref.dart' show ThreadKind;
import 'work_item_model.dart' show Stage, lastActiveOfItem, roundLineOf;

// `nowGroups` names the bridge's status in its signature: the screen reads it
// through the model, since `ui/` never imports `client/` (boundary_test).
export '../client/contract.g.dart' show FactoryItemStatus;

/// How Now's list is grouped (D9).
enum NowGroupKind { needsYou, stopped, running, ready, held, doneToday }

/// One row of Now: a work item, an ask or a stopped item (D6).
@immutable
class NowEntry {
  const NowEntry({
    required this.host,
    required this.id,
    required this.kind,
    required this.title,
    required this.sentence,
    this.where,
    this.since,
    this.ask,
    this.order,
    this.stage,
    this.stages = 5,
    this.round,
    this.blocking = false,
    this.item,
    this.priority = const PriorityInfo.normal(),
    this.merge,
  });

  /// The host whose fleet reported it.
  final String host;

  /// The item's id, or the ask's when it has no item.
  final String id;

  final NowGroupKind kind;

  /// One line, ellipsised.
  final String title;

  /// The bridge's words (D2), never composed here.
  final String sentence;

  /// "project · host", or null when none is known.
  final String? where;

  /// When it began waiting, or ran, or merged.
  final DateTime? since;

  /// The ask this row answers, if any.
  final Ask? ask;

  /// The order this row is, if it is an item.
  final FloorOrderSummary? order;

  /// The work item the row is about: [order], or the item an ask is on.
  final FloorOrderSummary? item;

  /// That item's priority, as the bridge derived it.
  final PriorityInfo priority;

  /// How far the item's merge has got (`merge_phase.dart`), or null.
  final MergePhase? merge;

  /// The 0-based current stage, or null when not an item.
  final int? stage;

  /// How many stage segments are drawn, normally five.
  final int stages;

  /// "Implement · round 1 of 3", the stage tooltip.
  final String? round;

  /// Blocks other work: sorts first in [NowGroupKind.needsYou].
  final bool blocking;

  /// This entry, listed under [kind], with [ask] attached when given.
  NowEntry _in(NowGroupKind kind, {Ask? ask}) => NowEntry(
    host: host,
    id: id,
    kind: kind,
    title: title,
    sentence: sentence,
    where: where,
    since: since,
    ask: ask ?? this.ask,
    order: order,
    item: item,
    priority: priority,
    merge: merge,
    stage: stage,
    stages: stages,
    round: round,
    blocking: blocking,
  );
}

/// One group of Now: its kind and its entries (D9).
@immutable
class NowGroup {
  const NowGroup(this.kind, this.entries);

  final NowGroupKind kind;
  final List<NowEntry> entries;
}

/// One stage's word for the stage tooltip.
String stageWordOf(Stage stage) => switch (stage) {
  Stage.plan => 'Plan',
  Stage.implement => 'Implement',
  Stage.checks => 'Checks',
  Stage.review => 'Review',
  Stage.ready => 'Ready',
};

/// The groups of Now in D9's order, with empty groups left out.
///
/// [asks] is the Inbox model's queue (every ask a person can answer);
/// [orders] is the Floor's orders; [statuses] is the bridge's derived status
/// for each host and item; [now] is the clock "today" is measured against.
///
/// A stopped item's sentence is the Floor's own status line (D2), so both
/// surfaces say the same thing; its ask, when it has one, moves out of Needs
/// you rather than showing twice. Queued work is not shown on Now: it belongs
/// to Work.
List<NowGroup> nowGroups({
  required List<Ask> asks,
  required List<FloorOrderSummary> orders,
  required Map<(String, String), FactoryItemStatus> statuses,
  required DateTime now,
}) {
  final needsYou = <NowEntry>[];
  final stopped = <NowEntry>[];
  final running = <NowEntry>[];
  final ready = <NowEntry>[];
  final held = <NowEntry>[];
  final doneToday = <NowEntry>[];

  // A stopped item carries its ask, which is then not also in Needs you.
  final consumedAsks = <String>{};
  final askList = List<Ask>.of(asks);
  final titles = <String, String>{
    for (final order in orders) order.item.id: _titleOf(order),
  };
  PriorityInfo priorityOf(FloorOrderSummary order) =>
      rowPriorityOf(order, statuses[(order.host, order.item.id)], titles);
  List<Ask> asksForOrder(FloorOrderSummary order) {
    final matched = <Ask>[];
    for (final ask in askList) {
      if (!askIsSubject(ask, order)) continue;
      matched.add(ask);
      consumedAsks.add(ask.key);
    }
    return matched;
  }

  for (final order in orders) {
    final status = statuses[(order.host, order.item.id)];
    final cause = (status?.cause ?? '').trim();
    final stageIndex = Stage.values.indexOf(order.stage);
    final where = _whereOf(order);
    final title = _titleOf(order);
    final since = lastActiveOfItem(order.item);
    final round = _roundTooltip(order);
    final id = order.item.id;

    final group = floorWaitGroupOf(order, status: status, now: now);
    if (group == FloorWaitGroup.held) {
      // A held item's questions stay on its page: no ask of it is listed (D8).
      asksForOrder(order);
      held.add(
        NowEntry(
          host: order.host,
          id: id,
          kind: NowGroupKind.held,
          title: title,
          sentence: floorNowLine(order, status, now),
          where: where,
          since: holdTime(order.item.hold?.since),
          order: order,
          item: order,
          priority: priorityOf(order),
          stage: stageIndex < 0 ? null : stageIndex,
          round: round,
        ),
      );
      continue;
    }

    final merge = floorMergeOf(order);
    // A merge asks nothing: its completion ask is not a thing that needs you.
    if (merge != null) asksForOrder(order);

    if (cause.isNotEmpty && merge == null) {
      final matched = asksForOrder(order);
      stopped.add(
        NowEntry(
          host: order.host,
          id: id,
          kind: NowGroupKind.stopped,
          title: title,
          sentence: floorNowLine(order, status, now),
          where: where,
          since: since,
          ask: matched.isEmpty ? null : matched.first,
          order: order,
          item: order,
          priority: priorityOf(order),
          stage: stageIndex < 0 ? null : stageIndex,
          round: round,
        ),
      );
      continue;
    }

    final entry = NowEntry(
      host: order.host,
      id: id,
      kind: NowGroupKind.running,
      title: title,
      sentence: floorNowLine(order, status, now),
      where: where,
      since: since,
      order: order,
      item: order,
      priority: priorityOf(order),
      merge: floorRowMergeOf(order),
      stage: stageIndex < 0 ? null : stageIndex,
      round: round,
    );
    switch (group) {
      case FloorWaitGroup.working || FloorWaitGroup.checks:
        running.add(entry);
      case FloorWaitGroup.ready:
        ready.add(entry._in(NowGroupKind.ready));
      case FloorWaitGroup.merged:
        doneToday.add(entry._in(NowGroupKind.doneToday));
      case FloorWaitGroup.you:
        // A check waiting for a person outside Marshal lists the item under
        // Needs you; any other person wait is shown through its ask only.
        if (awaitedCheckWords(status) != null) {
          // The item's own asks belong to this entry: listing them again in
          // Needs you would show the item twice and double the badge. The
          // first match is attached so it can still be answered inline.
          final matched = asksForOrder(order);
          needsYou.add(
            entry._in(
              NowGroupKind.needsYou,
              ask: matched.isEmpty ? null : matched.first,
            ),
          );
        }
      case FloorWaitGroup.queued ||
          FloorWaitGroup.working ||
          FloorWaitGroup.checks ||
          FloorWaitGroup.ready ||
          FloorWaitGroup.merged ||
          FloorWaitGroup.paused ||
          FloorWaitGroup.held ||
          null:
        // A person-wait item is shown through its ask; queued and unknown
        // orders are not Now's (D9).
        break;
    }
  }

  for (final ask in askList) {
    if (consumedAsks.contains(ask.key)) continue;
    final item = _itemNameOf(ask, orders);
    final about = orders.where((order) => askIsSubject(ask, order)).firstOrNull;
    needsYou.add(
      NowEntry(
        host: ask.host,
        id: ask.id,
        kind: NowGroupKind.needsYou,
        // A row about a work item is named by the item, and says what is
        // asked under it; any other ask is its own title.
        title: item ?? ask.title,
        sentence: item != null ? ask.title : _firstSentence(ask.body),
        where: _askWhere(ask),
        since: ask.since,
        ask: ask,
        blocking: ask.blocking,
        item: about,
        priority: about == null
            ? const PriorityInfo.normal()
            : priorityOf(about),
      ),
    );
  }

  // Run longest activity first (newest first).
  running.sort(_compareNewestActivity);

  // Ready to merge reads in Work's order, which a merge does not change.
  final places = <(String, String), int>{
    for (final (index, row) in floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    ).expand((group) => group.rows).indexed)
      (row.order.host, row.order.item.id): index,
  };
  ready.sort(
    (a, b) =>
        (places[(a.host, a.id)] ?? 0).compareTo(places[(b.host, b.id)] ?? 0),
  );

  // Needs you: blocking first, then oldest wait first.
  needsYou.sort((a, b) {
    if (a.blocking != b.blocking) return a.blocking ? -1 : 1;
    final at = a.since;
    final bt = b.since;
    if (at != null && bt != null && at != bt) return at.compareTo(bt);
    if (at == null && bt != null) return 1;
    if (at != null && bt == null) return -1;
    return a.title.compareTo(b.title);
  });

  final groups = <NowGroup>[
    for (final (kind, entries) in <(NowGroupKind, List<NowEntry>)>[
      (NowGroupKind.needsYou, needsYou),
      (NowGroupKind.stopped, stopped),
      (NowGroupKind.running, running),
      (NowGroupKind.ready, ready),
      (NowGroupKind.held, held),
      (NowGroupKind.doneToday, doneToday),
    ])
      if (entries.isNotEmpty) NowGroup(kind, List.unmodifiable(entries)),
  ];
  return List.unmodifiable(groups);
}

/// The device's choice of Now's view on a phone: 'list' (the default) or
/// 'triage'.
const nowModePreference = 'now.mode';

/// The entry [id] on [host] names: by the entry's own id first, then by the
/// work item its order or its ask's thread is. Null when no group holds it.
NowEntry? nowEntryNamed(List<NowGroup> groups, String host, String id) {
  NowEntry? byItem;
  for (final group in groups) {
    for (final entry in group.entries) {
      if (entry.host != host) continue;
      if (entry.id == id) return entry;
      if (byItem == null &&
          (entry.order?.item.id == id || entry.ask?.thread?.id == id)) {
        byItem = entry;
      }
    }
  }
  return byItem;
}

/// "3 need you · 1 stopped · 4 running · 1 ready to merge"; a zero is left
/// out. Done today is not counted (D5).
String nowSummary(List<NowGroup> groups) {
  int countOf(NowGroupKind kind) {
    var total = 0;
    for (final group in groups) {
      if (group.kind == kind) total += group.entries.length;
    }
    return total;
  }

  final needs = countOf(NowGroupKind.needsYou);
  final stopped = countOf(NowGroupKind.stopped);
  final running = countOf(NowGroupKind.running);
  final ready = countOf(NowGroupKind.ready);
  return [
    if (needs > 0) '$needs need you',
    if (stopped > 0) '$stopped stopped',
    if (running > 0) '$running running',
    if (ready > 0) '$ready ready to merge',
  ].join(' · ');
}

int _compareNewestActivity(NowEntry a, NowEntry b) {
  final at = a.since;
  final bt = b.since;
  if (at != null && bt != null && at != bt) return bt.compareTo(at);
  if (at == null && bt != null) return 1;
  if (at != null && bt == null) return -1;
  return a.title.compareTo(b.title);
}

/// The name of the work item [ask] is about, or null when it is about none.
String? _itemNameOf(Ask ask, List<FloorOrderSummary> orders) {
  for (final order in orders) {
    if (askIsSubject(ask, order)) return _titleOf(order);
  }
  final thread = ask.thread;
  if (thread?.kind != ThreadKind.workItem) return null;
  final title = thread!.title.trim();
  return title.isEmpty ? null : title;
}

/// Whether [ask]'s subject is [order]'s item: a work item's own ask, or a
/// worker's parked request on it.
bool askIsSubject(Ask ask, FloorOrderSummary order) {
  if (ask.host != order.host) return false;
  if (ask.thread?.id == order.item.id) return true;
  if (ask.id.startsWith('${order.item.id}:')) return true;
  final worker = order.workerAsk;
  if (worker != null && ask.id == worker.requestID) return true;
  return false;
}

String _titleOf(FloorOrderSummary order) {
  final title = order.item.title.trim();
  return title.isEmpty ? order.item.id : title;
}

String? _whereOf(FloorOrderSummary order) {
  final project = order.projectName.trim();
  final host = order.host.trim();
  if (project.isEmpty && host.isEmpty) return null;
  if (project.isEmpty) return host;
  if (host.isEmpty) return project;
  return '$project · $host';
}

String? _askWhere(Ask ask) {
  // The project's name, not its path on the host.
  final root = ask.project.trim();
  final project = root.isEmpty ? '' : projectName(root);
  final host = ask.host.trim();
  if (project.isEmpty && host.isEmpty) return null;
  if (project.isEmpty) return host;
  if (host.isEmpty) return project;
  return '$project · $host';
}

/// The entry Work's pane shows for [order]: the same shape a Now row has, built
/// from the order and the words Work's own row says ([sentence]), so the
/// detail pane Now draws can be drawn beside Work's list.
///
/// [kind] is the group the pane words the item under, and [ask] the inbox ask
/// whose subject is the item, when there is one.
NowEntry nowEntryOfOrder(
  FloorOrderSummary order, {
  required NowGroupKind kind,
  required String sentence,
  Ask? ask,
}) {
  final stageIndex = Stage.values.indexOf(order.stage);
  return NowEntry(
    host: order.host,
    id: order.item.id,
    kind: kind,
    title: _titleOf(order),
    sentence: sentence,
    where: _whereOf(order),
    since: lastActiveOfItem(order.item),
    ask: ask,
    order: order,
    merge: floorRowMergeOf(order),
    stage: stageIndex < 0 ? null : stageIndex,
    round: _roundTooltip(order),
  );
}

/// The stage tooltip: "Implement · round 1 of 3", or the stage word alone
/// when no rounds are recorded.
String? _roundTooltip(FloorOrderSummary order) {
  final word = stageWordOf(order.stage);
  final line = roundLineOf(order.item);
  if (line != null && line.isNotEmpty) return '$word · $line';
  final rounds = order.item.rounds.length;
  final approval = order.item.approvals.isEmpty
      ? null
      : order.item.approvals.last;
  final config = approval?.config ?? order.item.draft.config;
  final max = config.maxRounds;
  if (rounds <= 0 || max <= 0) return null;
  return '$word · round $rounds of $max';
}

/// The first sentence of [text], including its closing punctuation, or the
/// whole text when it holds no sentence break.
String _firstSentence(String text) {
  final trimmed = text.trim();
  if (trimmed.isEmpty) return '';
  final match = RegExp(r'^(.*?[.!?])(?:\s|$)').firstMatch(trimmed);
  return match?.group(1) ?? trimmed;
}

/// [groups] narrowed to one project, by its name (studio-work-layout S3). An
/// entry with no order names its project first in its where line.
List<NowGroup> nowGroupsOfProject(List<NowGroup> groups, String project) => [
  for (final group in groups)
    if ([
          for (final entry in group.entries)
            if ((entry.order?.projectName ??
                    (entry.where ?? '').split(' · ').first) ==
                project)
              entry,
        ]
        case final kept when kept.isNotEmpty)
      NowGroup(group.kind, kept),
];
