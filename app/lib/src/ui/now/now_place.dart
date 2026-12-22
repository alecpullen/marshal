import '../../client/contract.g.dart' show FactoryItemStatus;
import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import 'now_list.dart';

/// Now (Studio redesign D3, D8, D10): the start page list and its states.
///
/// The groups come from the same pure model the tests pin (`nowGroups`); the
/// screen draws what it is given and never reads a store itself.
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
    return NowList(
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
