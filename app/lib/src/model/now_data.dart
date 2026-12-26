import '../client/contract.g.dart' show FactoryItemStatus;
import 'factory_store.dart';
import 'fleet_store.dart';
import 'floor_model.dart';
import 'inbox_model.dart';

/// The factory's items and their statuses as Now draws them, over every host
/// [store] knows. The shell's Now badge and the tray's menu both read this, so
/// they never count different things. An absent [factory] is no items.
({FloorModel floor, Map<(String, String), FactoryItemStatus> statuses})
nowDataOf({
  required FleetStore store,
  required InboxModel inbox,
  FactoryStore? factory,
  int readyPulls = 0,
}) {
  final items = [
    if (factory != null)
      for (final host in store.hosts)
        for (final item in factory.items(host: host.name))
          (host: host.name, item: item),
  ];
  final statuses = {
    for (final entry in items)
      (entry.host, entry.item.id): ?factory?.statusOf(
        entry.host,
        entry.item.id,
      ),
  };
  final floor = buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: inbox.asks.length,
    readyPullCount: readyPulls,
    statuses: statuses,
    merges: factory?.mergePhases ?? const {},
    itemSignals: {
      for (final entry in items)
        (entry.host, entry.item.id):
            factory?.signalsOf(entry.host, entry.item.id) ?? const [],
    },
    now: store.now,
  );
  return (floor: floor, statuses: statuses);
}
