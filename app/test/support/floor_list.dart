import 'package:flutter/widgets.dart';

import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';

/// The item view for [order] with the display choices a fixture leaves at their
/// defaults: one column, not pinned, not scrolled to its ask, showing its own
/// title, and opening nothing.
///
/// The Floor itself always passes all of them; this is for a fixture that draws
/// the item on its own, as the sheet or the modal does.
Widget floorItemFor(
  FloorOrderSummary order, {
  required DateTime now,
  List<FactoryItem> items = const [],
  FactoryItemStatus? status,
  ValueChanged<FactoryPriority>? onSetPriority,
  bool twoColumns = false,
  bool pinned = false,
  String? conflict,
  String? outcome,
  Future<void> Function()? onComplete,
  void Function(String host, String id)? onOpenItem,
  VoidCallback? onTogglePin,
  VoidCallback? onClose,
}) => FloorItemView(
  order: order,
  status: floorWaitGroupOf(order, now: now) ?? FloorWaitGroup.queued,
  now: now,
  pinned: pinned,
  twoColumns: twoColumns,
  itemView: WorkItemView.of(
    order.host,
    order.item,
    items: items,
    held: order.held,
    status: status,
  ),
  conflict: conflict,
  outcome: outcome,
  onOpenItem: onOpenItem,
  onSetPriority: onSetPriority,
  onTogglePin: onTogglePin,
  onClose: onClose,
  onComplete: onComplete,
  onOpenFullPage: () {},
);

/// The builder a Floor fixture passes as `itemBuilder`: the real item view over
/// the order (floor-attention D5), with whatever the test wires and nothing
/// else. It is what the shell supplies, so a fixture exercises the same widget
/// the app draws rather than a stand-in.
FloorItemWidgetBuilder floorItemBuilder({
  required DateTime now,
  List<FactoryItem> items = const [],
  FactoryItemStatus? Function(FloorOrderSummary order)? statusFor,
  ValueChanged<FactoryPriority>? onSetPriority,
  String? conflict,
  String? outcome,
  Future<void> Function()? onComplete,
}) =>
    (
      order, {
      required status,
      required pinned,
      required twoColumns,
      required scrollToAsk,
      required showTitle,
      required onOpenItem,
      onTogglePin,
      onClose,
      planChangeThreadTitle,
      onOpenPlanChangeThread,
      insideThreadID,
    }) => FloorItemView(
      order: order,
      status: status,
      now: now,
      pinned: pinned,
      twoColumns: twoColumns,
      scrollToAsk: scrollToAsk,
      showTitle: showTitle,
      planChangeThreadTitle: planChangeThreadTitle,
      onOpenPlanChangeThread: onOpenPlanChangeThread,
      insideThreadID: insideThreadID,
      itemView: WorkItemView.of(
        order.host,
        order.item,
        items: items,
        held: order.held,
        status: statusFor?.call(order),
      ),
      conflict: conflict,
      outcome: outcome,
      onOpenItem: onOpenItem,
      onSetPriority: onSetPriority,
      onTogglePin: onTogglePin,
      onClose: onClose,
      onComplete: onComplete,
      onOpenFullPage: () {},
    );

/// The attention list's groups for one Floor fixture: what the shell passes the
/// screen, worked out by the same model function.
///
/// A fixture that names no [statuses] leaves every row falling back to its
/// thread's own status and carrying no age, which is exactly what a bridge
/// that served no status gives — the fixture never invents a party or a time.
List<FloorListGroup> floorGroupsOf(
  FloorModel model,
  DateTime now, {
  Map<(String, String), FactoryItemStatus> statuses = const {},
  FloorGrouping grouping = FloorGrouping.waitingOn,
}) => floorListGroups(
  model.allOrders,
  statuses,
  grouping,
  now,
  unreadable: model.unreadable,
);

/// One item's status as the bridge serves it, naming only who has its next
/// move and since when: every other field is the quietest value there is.
///
/// [priority], [effectivePriority] and [inheritedFrom] carry the bridge's
/// derived priority fields (factory queue priority D2) when a test needs them.
FactoryItemStatus factoryStatusOf(
  String id, {
  String? waitingOn,
  String? waitingReason,
  DateTime? since,
  String? cause,
  String? priority,
  String? effectivePriority,
  String? inheritedFrom,
  int? blockedQueuedCount,
}) => FactoryItemStatus(
  itemID: id,
  cause: cause,
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '',
  waitingOn: waitingOn,
  waitingReason: waitingReason,
  // Go's zero time is "not known", which the model reads as no age at all.
  waitingSince: (since ?? DateTime.utc(1)).toIso8601String(),
  priority: priority,
  effectivePriority: effectivePriority,
  inheritedFrom: inheritedFrom,
  blockedQueuedCount: blockedQueuedCount,
);
