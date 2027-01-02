import 'dart:async';

import '../../model/inference_model.dart';
import '../../model/order_model.dart';
import '../kit/kit.dart';
import 'order_add_sheet.dart';

/// Opens one priority's order: its rows, with move, remove, add, change and
/// *Next*, and the Builds/Reviews switch above them.
Future<void> showOrderTierSheet(
  BuildContext context, {
  required OrderModel order,
  required InferenceModel model,
  required String tier,
}) => Sheet.showLive<void>(
  context,
  listenable: order,
  build: (context) =>
      orderTierSheet(context, order: order, model: model, tier: tier),
);

/// The sheet one tier's order is drawn in, for a screen fixture too.
Sheet orderTierSheet(
  BuildContext context, {
  required OrderModel order,
  required InferenceModel model,
  required String tier,
}) {
  final (name, hint) = switch (tier) {
    'high' => ('High', 'Work you want soonest'),
    'normal' => ('Normal', 'Most work'),
    _ => ('Low', 'No hurry'),
  };
  return Sheet(
    title: name,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          hint,
          style: Ember.of(context).small.tint(Ember.of(context).muted),
        ),
        const SizedBox(height: Space.s12),
        if (order.hasSides) ...[
          Segmented(
            labels: const ['Builds', 'Reviews'],
            index: order.side == OrderSide.reviews ? 1 : 0,
            onChanged: (i) =>
                order.chooseSide(i == 1 ? OrderSide.reviews : OrderSide.builds),
          ),
          const SizedBox(height: Space.s12),
        ],
        if (order.pools.choices.isNotEmpty) ...[
          Wrap(
            spacing: Space.s12,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text(
                'Pool',
                style: Ember.of(context).small.tint(Ember.of(context).muted),
              ),
              Segmented(
                labels: order.pools.choices,
                index: order.pools.choices.indexOf(order.pools.shown!.name),
                onChanged: (i) => order.choosePool(order.pools.choices[i]),
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
        ],
        _OrderTierList(order: order, model: model, tier: tier, name: name),
      ],
    ),
  );
}

class _OrderTierList extends StatelessWidget {
  const _OrderTierList({
    required this.order,
    required this.model,
    required this.tier,
    required this.name,
  });

  final OrderModel order;
  final InferenceModel model;
  final String tier;
  final String name;

  Future<void> _add(BuildContext context) async {
    final picked = await showOrderSheet(
      context,
      list: name,
      side: order.side,
      additions: order.additions(tier, model),
    );
    if (picked == null) return;
    await order.addRoute(tier, picked.model, picked.thinking);
  }

  Future<void> _change(BuildContext context, String reference) async {
    final picked = await showOrderSheet(
      context,
      list: name,
      side: order.side,
      additions: const [],
      editing: order.changing(reference),
    );
    if (picked == null) return;
    await order.changeRoute(reference, picked.model, picked.thinking);
  }

  @override
  Widget build(BuildContext context) {
    final busy = order.saving;
    final rows = order.rows(tier, model);
    return OrderList(
      name: name,
      items: [
        for (final row in rows)
          OrderItem(
            id: row.model,
            title: row.provider,
            detail: row.detail,
            state: row.state,
            tight: row.tight,
            next: row.next,
          ),
      ],
      onMove: busy ? null : (from, to) => unawaited(order.move(tier, from, to)),
      onRemove: busy ? null : (i) => unawaited(order.remove(tier, i)),
      onChange: busy ? null : (i) => unawaited(_change(context, rows[i].model)),
      onAdd: busy ? null : () => unawaited(_add(context)),
    );
  }
}
