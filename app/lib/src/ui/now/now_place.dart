import '../../client/contract.g.dart' show FactoryItemStatus;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show WorkItemView;
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import 'now_detail.dart';
import 'now_list.dart';

/// Now (Studio redesign D3, D8, D10): the start page list and its states,
/// with the selected entry's detail beside it at or above `Layout.medium` and
/// as a sheet from the right edge below it.
///
/// The groups come from the same pure model the tests pin (`nowGroups`) and the
/// item's data from `WorkItemView.of`: the screen draws what it is given and
/// never reads a store itself.
class NowPlace extends StatelessWidget {
  const NowPlace({
    super.key,
    required this.asks,
    required this.orders,
    required this.statuses,
    required this.now,
    this.host,
    this.id,
    this.showNeeds = false,
    this.spendToday,
    this.state,
    this.onSelect,
    this.onAnswer,
    this.onNewWork,
    this.onRetry,
    this.onOpenFullPage,
    this.onOpenActivity,
    this.modelFor,
    this.spendFor,
  });

  /// The Inbox model's queue (every ask a person can answer).
  final List<inbox.Ask> asks;

  /// The Floor's orders.
  final List<FloorOrderSummary> orders;

  /// The bridge's derived status for each host and item.
  final Map<(String, String), FactoryItemStatus> statuses;

  /// What a relative age is measured against.
  final DateTime now;

  /// The selected row's host and id, from `/now/<host>/<id>`, or null.
  final String? host;
  final String? id;

  /// Whether `/now?show=needs` asks for *Needs you* alone.
  final bool showNeeds;

  /// Today's spend, formatted ("$4.20 today"), or null when no host reported
  /// one.
  final String? spendToday;

  /// The fleet's data state, when it is not ready (§7).
  final StateKind? state;

  final ValueChanged<NowEntry>? onSelect;
  final AnswerAsk? onAnswer;
  final VoidCallback? onNewWork;
  final VoidCallback? onRetry;

  /// Opens the selected entry's work-item page (*Open full page ↗*).
  final ValueChanged<NowEntry>? onOpenFullPage;

  /// Opens the selected entry's whole activity (*All activity →*).
  final ValueChanged<NowEntry>? onOpenActivity;

  /// The model to show in the detail pane's properties, when known.
  final String? Function(NowEntry entry)? modelFor;

  /// Today's spend for one item, formatted ("$0.62"), when known.
  final String? Function(NowEntry entry)? spendFor;

  @override
  Widget build(BuildContext context) {
    final all = nowGroups(
      asks: asks,
      orders: orders,
      statuses: statuses,
      now: now,
    );
    final state = this.state;
    if (state != null && state != StateKind.stale && state != StateKind.empty) {
      return PageBody(title: 'Now', children: [_stateMessage(state)]);
    }
    // The empty state says *Nothing needs you* and shows running and ready
    // work below it when there is any (§5.4).
    final groups = state == StateKind.empty
        ? [
            for (final group in all)
              if (group.kind == NowGroupKind.running ||
                  group.kind == NowGroupKind.ready)
                group,
          ]
        : all;
    final list = NowList(
      groups: groups,
      now: now,
      selectedHost: host,
      selectedId: id,
      showNeeds: showNeeds,
      empty: state == StateKind.empty,
      staleAge: state == StateKind.stale ? 'now' : null,
      spendToday: spendToday,
      onSelect: onSelect,
      onAnswer: onAnswer,
      onNewWork: onNewWork,
    );
    final selected = _selected(groups);
    if (selected == null) return list;
    final detail = NowDetail(
      key: ValueKey('${selected.host}/${selected.id}'),
      entry: selected,
      now: now,
      view: _viewFor(selected),
      model: modelFor?.call(selected),
      spend: spendFor?.call(selected),
      onAnswer: onAnswer,
      onAnswered: () => _selectNext(groups, selected),
      onOpenFullPage: onOpenFullPage == null
          ? null
          : () => onOpenFullPage!(selected),
      onOpenActivity: onOpenActivity == null
          ? null
          : () => onOpenActivity!(selected),
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.maxWidth >= Layout.medium) {
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(child: list),
              AnimatedSwitcher(
                duration: Motion.of(context, Motion.fast),
                child: detail,
              ),
            ],
          );
        }
        // Below `Layout.medium` the pane opens as a sheet from the right
        // edge over the list.
        return Stack(
          children: [
            Positioned.fill(child: list),
            Positioned(
              top: 0,
              bottom: 0,
              right: 0,
              child: SizedBox(
                width: Layout.inspector,
                child: Sheet(
                  title: selected.title,
                  maxWidth: Layout.inspector,
                  scrollable: false,
                  child: detail,
                ),
              ),
            ),
          ],
        );
      },
    );
  }

  /// The entry the URL selects, when it is among [groups].
  NowEntry? _selected(List<NowGroup> groups) {
    final host = this.host;
    final id = this.id;
    if (host == null || id == null) return null;
    for (final group in groups) {
      for (final entry in group.entries) {
        if (entry.host == host && entry.id == id) return entry;
      }
    }
    return null;
  }

  /// The item's data, as `WorkItemView.of` builds it for the work-item
  /// screen: from the stopped or running order, or the order an ask's thread
  /// names.
  WorkItemView? _viewFor(NowEntry entry) {
    final order = entry.order ?? _orderForAsk(entry.ask);
    if (order == null) return null;
    final status = statuses[(order.host, order.item.id)];
    return WorkItemView.of(
      order.host,
      order.item,
      items: [for (final each in orders) each.item],
      held: status?.held != null,
      hold: status?.held,
      status: status,
      now: now,
    );
  }

  /// The order whose item an ask's thread is, when the fleet lists it.
  FloorOrderSummary? _orderForAsk(inbox.Ask? ask) {
    final thread = ask?.thread;
    if (thread == null) return null;
    for (final order in orders) {
      if (order.item.id == thread.id) return order;
    }
    return null;
  }

  /// Selects the next entry in the same group, or the next group's first
  /// entry when that group is empty, after an answer is sent.
  void _selectNext(List<NowGroup> groups, NowEntry selected) {
    final select = onSelect;
    if (select == null) return;
    var groupIndex = -1;
    var entryIndex = -1;
    for (var g = 0; g < groups.length && groupIndex < 0; g++) {
      for (var e = 0; e < groups[g].entries.length; e++) {
        final entry = groups[g].entries[e];
        if (entry.host == selected.host && entry.id == selected.id) {
          groupIndex = g;
          entryIndex = e;
          break;
        }
      }
    }
    if (groupIndex < 0) return;
    final group = groups[groupIndex].entries;
    if (entryIndex + 1 < group.length) {
      select(group[entryIndex + 1]);
      return;
    }
    for (var g = groupIndex + 1; g < groups.length; g++) {
      if (groups[g].entries.isNotEmpty) {
        select(groups[g].entries.first);
        return;
      }
    }
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction('Read the fleet again', onTap: onRetry ?? () {});
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(message: 'Nothing needs you'),
      StateKind.error => StateMessage.error(
        message: 'Now could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'The daemon',
        action: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.stale => StateMessage.stale(
        age: 'now',
        detail: 'The fleet has not answered; this is what it last said.',
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Now',
        note: 'Not built yet',
      ),
    };
  }
}
