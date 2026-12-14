import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';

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
}) => floorListGroups(model.allOrders, statuses, grouping, now);

/// One item's status as the bridge serves it, naming only who has its next
/// move and since when: every other field is the quietest value there is.
FactoryItemStatus factoryStatusOf(
  String id, {
  String? waitingOn,
  DateTime? since,
}) => FactoryItemStatus(
  itemID: id,
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '',
  waitingOn: waitingOn,
  // Go's zero time is "not known", which the model reads as no age at all.
  waitingSince: (since ?? DateTime.utc(1)).toIso8601String(),
);
