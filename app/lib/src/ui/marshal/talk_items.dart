import '../../model/age.dart';
import '../../model/floor_list_model.dart'
    show FloorWaitGroup, floorNowLine, floorWaitGroupOf;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/thread_ref.dart' show ThreadKind;
import '../../model/thread_progress.dart' show ThreadItem;
import '../../model/work_item_model.dart'
    show Stage, exactTimeLabel, isStoppedByCause, lastActiveOfItem;
import '../factory/hold_sheets.dart' show HoldCommands;
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../floor/floor_wait.dart' show waitStatus, waitWord;
import '../kit/kit.dart' hide ThreadKind;
import '../now/now_asks.dart';

/// What the Studio holds about work items, given to a thread so that it shows
/// its own as Now and Work do: the same orders, the same asks and the same
/// [NowAskDesk], so an ask answered in one place is gone from the other.
class TalkWork {
  const TalkWork({
    required this.desk,
    required this.itemAsksFor,
    required this.orders,
    required this.statuses,
    required this.asks,
    required this.now,
    required this.openItem,
    this.onAnswer,
    this.holdFor,
    this.draftFor,
  });

  final NowAskDesk desk;
  final NowItemAsks? itemAsksFor;

  /// Every order the Studio lists, paused ones included.
  final List<FloorOrderSummary> orders;
  final Map<(String, String), FactoryItemStatus> statuses;
  final List<inbox.Ask> asks;
  final DateTime now;

  /// Opens one work item's page.
  final void Function(String host, String itemID) openItem;
  final NowAnswer? onAnswer;
  final HoldCommands? Function(String host, String itemID)? holdFor;
  final WorkItemAskDraft Function(String host, String itemID)? draftFor;

  FloorOrderSummary? orderOf(String host, String id) {
    for (final order in orders) {
      if (order.host == host && order.item.id == id) return order;
    }
    return null;
  }

  /// The thread's items that wait on the person, one entry to an item and in
  /// the order Now lists them: what needs an answer, then what stopped, then
  /// what is ready to merge.
  List<NowEntry> waiting(String host, List<ThreadItem> items) {
    final ids = {for (final item in items) item.id};
    final groups = nowGroups(
      asks: [
        for (final ask in asks)
          if (ask.host == host &&
              ask.thread?.kind == ThreadKind.workItem &&
              ids.contains(ask.thread!.id))
            ask,
      ],
      orders: [
        for (final order in orders)
          if (order.host == host && ids.contains(order.item.id)) order,
      ],
      statuses: statuses,
      now: now,
    );
    final seen = <String>{};
    return [
      for (final kind in const [
        NowGroupKind.needsYou,
        NowGroupKind.stopped,
        NowGroupKind.ready,
      ])
        for (final group in groups)
          if (group.kind == kind)
            for (final entry in group.entries)
              if (seen.add(entry.item?.item.id ?? entry.id)) entry,
    ];
  }

  /// Gives the desk what this screen has, as Now and Work do before they ask
  /// it for a card.
  void configure(BuildContext context) => desk.configure(
    phone: MediaQuery.sizeOf(context).width < Layout.narrow ? context : null,
    pageOpen: false,
    draftFor: draftFor,
    holdFor: holdFor,
    itemAsksFor: itemAsksFor,
    orders: orders,
    statuses: statuses,
    asks: asks,
    now: now,
    onAnswer: onAnswer,
    onSelect: (entry) => openItem(entry.host, entry.item?.item.id ?? entry.id),
    onOpenFullPage: (entry) =>
        openItem(entry.host, entry.item?.item.id ?? entry.id),
    onOpenItem: openItem,
  );
}

/// Which of the four things a narrow row counts an item stands at, or that it
/// has finished.
enum _Stand { done, waitingOnYou, ready, running, queued }

/// The group's stand for the narrow row: checks run, a stopped item waits on
/// the person, and everything not yet merged is one of the four.
_Stand _standOf(FloorWaitGroup group, {required bool stopped}) {
  if (stopped) return _Stand.waitingOnYou;
  return switch (group) {
    FloorWaitGroup.merged => _Stand.done,
    FloorWaitGroup.you => _Stand.waitingOnYou,
    FloorWaitGroup.ready => _Stand.ready,
    FloorWaitGroup.working || FloorWaitGroup.checks => _Stand.running,
    FloorWaitGroup.queued ||
    FloorWaitGroup.held ||
    FloorWaitGroup.paused => _Stand.queued,
  };
}

/// Where one of a thread's items stands, in the Work page's words.
({Status status, String word, String line, _Stand? stand}) _standing(
  TalkWork? work,
  String host,
  ThreadItem item,
) {
  final outcome = item.outcome ?? '';
  final order = work?.orderOf(host, item.id);
  final status = order == null || work == null
      ? null
      : work.statuses[(host, item.id)];
  final group = order == null || work == null
      ? null
      : floorWaitGroupOf(order, status: status, now: work.now);
  if (outcome.isNotEmpty) {
    final word = outcome == 'merged' ? 'Merged' : 'Closed';
    return (
      status: outcome == 'merged' ? Status.ready : Status.idle,
      word: word,
      line: word,
      stand: _Stand.done,
    );
  }
  final said = (item.line ?? '').trim();
  if (order == null || work == null || group == null) {
    return (status: Status.idle, word: said, line: said, stand: null);
  }
  return (
    status: waitStatus(group),
    word: waitWord(group),
    line: floorNowLine(order, status, work.now),
    stand: _standOf(group, stopped: isStoppedByCause(order.item, status)),
  );
}

/// "1 work item", "12 work items".
String talkItemCount(List<ThreadItem> items) =>
    items.length == 1 ? '1 work item' : '${items.length} work items';

/// The thread's items in one short line for a narrow row: how many, and how
/// many stand at the first of these that any does — waiting on you, ready to
/// merge, running, queued. "all done" when every one has merged or closed.
String talkItemsWords(TalkWork? work, String host, List<ThreadItem> items) {
  final count = talkItemCount(items);
  if (work == null || items.isEmpty) return count;
  final counts = <_Stand, int>{};
  for (final item in items) {
    final stand = _standing(work, host, item).stand;
    if (stand != null) counts[stand] = (counts[stand] ?? 0) + 1;
  }
  if (counts.isEmpty) return count;
  if (counts[_Stand.done] == items.length) return '$count · all done';
  for (final (stand, words) in const [
    (_Stand.waitingOnYou, 'waiting on you'),
    (_Stand.ready, 'ready to merge'),
    (_Stand.running, 'running'),
    (_Stand.queued, 'queued'),
  ]) {
    final n = counts[stand];
    if (n != null && n > 0) return '$count · $n $words';
  }
  return count;
}

/// The thread's work items as Work draws them, each a link to its page.
class TalkItemList extends StatelessWidget {
  const TalkItemList({
    super.key,
    required this.host,
    required this.items,
    required this.work,
    required this.onOpen,
  });

  final String host;
  final List<ThreadItem> items;
  final TalkWork? work;
  final void Function(String itemID) onOpen;

  @override
  Widget build(BuildContext context) {
    final rows = <Widget>[];
    for (final item in items) {
      final standing = _standing(work, host, item);
      final (:status, :word, :line, stand: _) = standing;
      final order = work?.orderOf(host, item.id);
      final stage = order == null ? -1 : Stage.values.indexOf(order.stage);
      final at = order == null
          ? DateTime.tryParse(item.updatedAt)
          : lastActiveOfItem(order.item);
      if (rows.isNotEmpty) rows.add(const Hairline());
      rows.add(
        WorkRow(
          key: ValueKey('item/${item.id}'),
          status: status,
          statusTip: word.isEmpty ? null : word,
          title: item.title,
          sentence: line,
          stage: stage < 0
              ? null
              : StageMarker(
                  stages: Stage.values.length,
                  current: stage,
                  status: status,
                  tooltip: stageWordOf(order!.stage),
                ),
          age: at == null || work == null ? '' : relativeAge(at, work!.now),
          ageTip: at == null || work == null ? null : exactTimeLabel(at),
          onTap: () => onOpen(item.id),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: rows,
    );
  }
}

/// The asks of a thread's items, drawn in its talk (marshal-threads T33): each
/// is the card Now's pane draws for that item, from the same controller, so
/// merging is the same press with the same confirmation.
class TalkItemAsks extends StatelessWidget {
  const TalkItemAsks({
    super.key,
    required this.work,
    required this.entries,
    required this.all,
    required this.onShowAll,
    required this.onOpen,
  });

  /// How many cards are drawn before the rest are asked for, so that many
  /// items do not bury the talk.
  static const first = 2;

  final TalkWork work;
  final List<NowEntry> entries;
  final bool all;
  final VoidCallback onShowAll;
  final void Function(String host, String itemID) onOpen;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final cards = <Widget>[];
    final drawn = all ? entries : entries.take(first);
    for (final entry in drawn) {
      final card = work.desk.card(context, entry).card;
      if (card == null) continue;
      final id = entry.item?.item.id ?? entry.id;
      final order = work.orderOf(entry.host, id);
      final title = order == null || order.item.title.trim().isEmpty
          ? entry.title
          : order.item.title.trim();
      cards.add(
        Padding(
          key: ValueKey('item-ask/${entry.host}/$id'),
          padding: const EdgeInsets.only(bottom: Space.s16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(child: Text(title, style: e.bodyStrong)),
                  const SizedBox(width: Space.s8),
                  Btn('Open item', onTap: () => onOpen(entry.host, id)),
                ],
              ),
              const SizedBox(height: Space.s8),
              card,
            ],
          ),
        ),
      );
    }
    final rest = entries.length - drawn.length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ...cards,
        if (rest > 0)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s16),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Btn('Show $rest more waiting on you', onTap: onShowAll),
            ),
          ),
      ],
    );
  }
}
