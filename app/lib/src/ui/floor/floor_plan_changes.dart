import '../../model/age.dart';
import '../../model/floor_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';
import '../kit/press.dart';

/// How many plan changes the Floor's card names before it counts the rest.
const planChangesShown = 5;

/// [orders] with the plan change that has waited longest first. One whose time
/// could not be read comes last.
List<FloorOrderSummary> planChangesOldestFirst(
  List<FloorOrderSummary> orders,
) => [...orders]
  ..sort((a, b) {
    final left = a.planChange?.createdAt;
    final right = b.planChange?.createdAt;
    if (left == null || right == null) {
      if (left == right) return a.item.id.compareTo(b.item.id);
      return left == null ? 1 : -1;
    }
    final byAge = left.compareTo(right);
    return byAge != 0 ? byAge : a.item.id.compareTo(b.item.id);
  });

/// The plan changes waiting for the person, at the top of the Floor beside the
/// drafts to approve: one card however many wait. It only opens an item;
/// authorizing stays on the item, where the comparison is.
class PlanChangesCard extends StatelessWidget {
  const PlanChangesCard({
    super.key,
    required this.orders,
    required this.now,
    required this.onOpen,
  });

  /// The orders whose plan change waits, oldest first; never empty.
  final List<FloorOrderSummary> orders;
  final DateTime now;
  final ValueChanged<FloorOrderSummary> onOpen;

  @override
  Widget build(BuildContext context) {
    final oldest = orders.first;
    final since = oldest.planChange?.createdAt;
    final waiting = since == null ? 'now' : relativeAge(since, now);
    final waitingSince = since == null ? null : exactTimeLabel(since);
    if (orders.length == 1) {
      final who = (oldest.planChange?.createdBy ?? '').trim();
      return AskCard(
        kind: AskKind.approval,
        title: 'Plan change to review: ${_titleOf(oldest)}',
        body: 'Proposed by ${who.isEmpty ? 'someone' : who}',
        waiting: waiting,
        waitingSince: waitingSince,
        actions: [
          AskAction(
            'Review the change',
            primary: true,
            onTap: () => onOpen(oldest),
          ),
        ],
      );
    }
    final e = Ember.of(context);
    final more = orders.length - planChangesShown;
    return AskCard(
      kind: AskKind.approval,
      title: '${orders.length} plan changes to review',
      waiting: waiting,
      waitingSince: waitingSince,
      detail: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final (index, order) in orders.take(planChangesShown).indexed)
            Padding(
              padding: EdgeInsets.only(top: index == 0 ? 0 : Space.s4),
              child: Press(
                onTap: () => onOpen(order),
                builder: (context, state) => Text(
                  _titleOf(order),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.small
                      .tint(e.accent)
                      .copyWith(decoration: TextDecoration.underline),
                ),
              ),
            ),
          if (more > 0) ...[
            const SizedBox(height: Space.s4),
            Text('and $more more', style: e.small.tint(e.muted)),
          ],
        ],
      ),
      actions: const [],
    );
  }

  static String _titleOf(FloorOrderSummary order) {
    final title = order.item.title.trim();
    return title.isEmpty ? order.code : title;
  }
}
