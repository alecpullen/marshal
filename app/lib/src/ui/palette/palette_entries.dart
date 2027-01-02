import 'package:flutter/foundation.dart'
    show TargetPlatform, defaultTargetPlatform;

import '../../model/factory_hold.dart' show heldGroupTitle;
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/nav_model.dart';
import '../../model/now_model.dart';
import '../../model/place.dart';
import '../factory/item_asks.dart' show nowItemAsks;
import '../kit/kit.dart';
import '../now/now_asks.dart';
import '../scope/studio_scope.dart';
import '../settings/settings_place.dart';
import '../shared/new_menu.dart';

/// [keys] on a Mac, where the shell binds them, and null elsewhere.
String? macShortcut(String keys) =>
    defaultTargetPlatform == TargetPlatform.macOS ? keys : null;

/// One item the palette lists, with the group it belongs to in words.
@immutable
class _PaletteItem {
  const _PaletteItem(this.entry, this.group);

  final NowEntry entry;
  final String group;
}

/// The work item [entry] is about, or null when it is about none. An entry made
/// from an ask carries no order and is keyed by the ask, where Work selects by
/// item.
String? _itemOf(NowEntry entry, List<FloorOrderSummary> orders) {
  final order = entry.order;
  if (order != null) return order.item.id;
  final ask = entry.ask;
  if (ask == null) return null;
  for (final each in orders) {
    if (askIsSubject(ask, each)) return each.item.id;
  }
  return null;
}

/// What the palette lists from at this moment: the same store data Now and
/// Work draw, gathered once.
class _Snapshot {
  _Snapshot({
    required this.services,
    required this.now,
    required this.orders,
    required this.statuses,
    required this.asks,
    required this.items,
  });

  final StudioServices services;
  final DateTime now;
  final List<FloorOrderSummary> orders;
  final Map<(String, String), FactoryItemStatus> statuses;
  final List<inbox.Ask> asks;
  final List<_PaletteItem> items;
}

_Snapshot _snapshot(StudioServices services) {
  final store = services.fleet.store;
  final factory = services.factory.factory;
  final inboxModel = services.attention.inbox;
  final gathered = [
    if (factory != null)
      for (final host in store.hosts)
        for (final item in factory.items(host: host.name))
          (host: host.name, item: item),
  ];
  final statuses = <(String, String), FactoryItemStatus>{
    for (final each in gathered)
      (each.host, each.item.id): ?factory?.statusOf(each.host, each.item.id),
  };
  final floor = buildFloorModel(
    items: gathered,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: inboxModel.asks.length,
    readyPullCount: services.attention.pulls?.readyCount ?? 0,
    statuses: statuses,
    merges: services.factory.factory?.mergePhases ?? const {},
    now: store.now,
  );
  final listed = [...floor.allOrders, ...floor.pausedOrders];
  final items = <_PaletteItem>[];
  final seen = <(String, String)>{};
  for (final group in nowGroups(
    asks: inboxModel.asks,
    orders: floor.allOrders,
    statuses: statuses,
    now: store.now,
  )) {
    for (final entry in group.entries) {
      items.add(_PaletteItem(entry, _groupLabel(group.kind)));
      seen.add((entry.host, _itemOf(entry, listed) ?? entry.id));
    }
  }
  // Work's queued and paused items are not in Now's groups (D9): they belong
  // to Work and are listed here from the same rows Work draws (R4, R7).
  for (final group in floorListGroups(
    listed,
    statuses,
    FloorGrouping.waitingOn,
    store.now,
  )) {
    for (final row in group.rows) {
      final label = switch (row.group) {
        FloorWaitGroup.queued => 'Queued',
        FloorWaitGroup.paused => 'Paused',
        _ => null,
      };
      if (label == null) continue;
      final key = (row.order.host, row.order.item.id);
      if (!seen.add(key)) continue;
      items.add(
        _PaletteItem(
          nowEntryOfOrder(
            row.order,
            kind: NowGroupKind.running,
            sentence: row.nowLine,
          ),
          label,
        ),
      );
    }
  }
  return _Snapshot(
    services: services,
    now: store.now,
    orders: listed,
    statuses: statuses,
    asks: inboxModel.asks,
    items: items,
  );
}

String _groupLabel(NowGroupKind kind) => switch (kind) {
  NowGroupKind.needsYou => 'Needs you',
  NowGroupKind.stopped => 'Stopped',
  NowGroupKind.running => 'Running',
  NowGroupKind.ready => 'Ready to merge',
  NowGroupKind.held => heldGroupTitle,
  NowGroupKind.doneToday => 'Done today',
};

/// Every work item the palette lists: Now's groups, then Work's queued items.
List<NowEntry> paletteItemsOf(StudioServices services) => [
  for (final item in _snapshot(services).items) item.entry,
];

/// The entry [current] selects, when it names one the palette lists.
NowEntry? paletteSelectedEntry(StudioServices services, Place current) {
  final String? host;
  final String? id;
  if (current.kind == PlaceKind.now) {
    host = current.host;
    id = current.id;
  } else if (current.kind == PlaceKind.floor) {
    final item = current.floorItem;
    host = item?.host;
    id = item?.id;
  } else {
    return null;
  }
  if (host == null || id == null) return null;
  final snap = _snapshot(services);
  for (final item in snap.items) {
    final entry = item.entry;
    if (entry.host != host) continue;
    // Work names the item, where Now names its entry.
    if (entry.id == id ||
        (current.kind == PlaceKind.floor &&
            _itemOf(entry, snap.orders) == id)) {
      return entry;
    }
  }
  return null;
}

/// Every entry the palette offers at this moment, in group order: Actions
/// (for the selected item), Items (visible on Now and Work), Places, then
/// "New work item" and "Search agents for …" (R7).
///
/// [go], [openItem], [newWork], [newWorkItem] and [searchConversations] are what running an
/// entry does, supplied by the shell that shows the palette. [desk] is the
/// screen's one `NowAskDesk`, so an item's action pressed from the palette is
/// its own controller's — its confirmation, form and refusal included.
List<PaletteEntry> paletteEntries(
  BuildContext context, {
  required StudioServices services,
  required Place current,
  NowEntry? selected,
  void Function(Place place)? go,
  void Function(String host, String id)? openItem,
  VoidCallback? newWork,
  VoidCallback? newThread,
  VoidCallback? newWorkItem,
  void Function(String query)? searchConversations,
  NowAskDesk? desk,
}) {
  final snap = _snapshot(services);

  void open(Place place) => go?.call(place);
  void openEntry(NowEntry entry) {
    final openItemHere = openItem;
    if (openItemHere != null) {
      // Now selects its entry; everywhere else opens the item on Work, where
      // an ask with no item has no row, so Now shows it.
      final item = _itemOf(entry, snap.orders);
      if (current.kind != PlaceKind.now && item == null) {
        open(Place.now(host: entry.host, id: entry.id));
        return;
      }
      openItemHere(
        entry.host,
        current.kind == PlaceKind.now ? entry.id : item!,
      );
      return;
    }
    open(
      current.kind == PlaceKind.now
          ? Place.now(host: entry.host, id: entry.id)
          : Place.work(host: entry.host, id: _itemOf(entry, snap.orders)),
    );
  }

  final entries = <PaletteEntry>[];

  // 1. Actions for the selected item.
  if (selected != null) {
    final useDesk = desk ?? _configuredDesk(context, snap, openEntry);
    final actions = useDesk.allActions(context, selected);
    final ranked = [
      for (final (index, action) in actions.indexed) (index, action),
    ];
    // Answers first, then retries, then the rest; destructive actions last,
    // so the one that ends or approves work is never the entry Enter lands on
    // when the palette opens.
    int rank(AskAction action) =>
        action.destructive ? 2 : (action.primary ? 0 : 1);
    ranked.sort((a, b) {
      final byRank = rank(a.$2).compareTo(rank(b.$2));
      return byRank != 0 ? byRank : a.$1.compareTo(b.$1);
    });
    for (final (_, action) in ranked) {
      final tap = action.onTap;
      if (tap == null) continue;
      entries.add(
        PaletteEntry(
          action.label,
          subtitle: selected.title,
          group: 'Actions',
          onRun: tap,
        ),
      );
    }
  }

  // 2. Items: Now's entries and Work's queued items.
  for (final item in snap.items) {
    final entry = item.entry;
    final sentence = entry.sentence.trim();
    entries.add(
      PaletteEntry(
        entry.title,
        subtitle: sentence.isEmpty ? item.group : '${item.group} · $sentence',
        group: 'Items',
        onRun: () => openEntry(entry),
      ),
    );
  }

  // 3. Places: the fixed places, every Settings section, and every project.
  PaletteEntry placeEntry(String title, Place place, {String? shortcut}) =>
      PaletteEntry(
        title,
        subtitle: formatPlace(place),
        group: 'Places',
        shortcut: shortcut,
        onRun: () => open(place),
      );
  entries
    ..add(placeEntry('Now', const Place.now(), shortcut: macShortcut('⌘1')))
    ..add(placeEntry('Work', const Place.floor(), shortcut: macShortcut('⌘2')))
    ..add(
      placeEntry(
        'Pull requests',
        const Place(PlaceKind.pulls),
        shortcut: macShortcut('⌘3'),
      ),
    )
    ..add(placeEntry('Agents', const Place(PlaceKind.chats)))
    ..add(placeEntry('Marshal', const Place.marshal()))
    ..add(placeEntry('Automations', const Place(PlaceKind.automations)))
    ..add(placeEntry('Library', const Place(PlaceKind.library)));
  for (final (index, kind) in SettingsSectionKind.values.indexed) {
    if (index >= settingsSections.length) break;
    entries.add(
      placeEntry(
        kind.label,
        Place(PlaceKind.settings, section: settingsSections[index]),
      ),
    );
  }
  final nav = buildNavModel(
    current,
    services.fleet.store,
    pullsReady: services.attention.pulls?.readyCount ?? 0,
    factory: services.factory.factory,
  );
  for (final project in nav.projects) {
    entries.add(placeEntry(project.name, project.conversation));
  }

  // 4. The commands at the foot: starting an agent or a work item, each
  // omitted when the screen cannot do it, and searching agents.
  final agentFirst = newStartsAgent(current.kind) || newThread == null;
  if (newThread != null) {
    entries.add(
      PaletteEntry(
        'New thread',
        subtitle: 'Talk a feature through with Marshal',
        group: 'Commands',
        shortcut: agentFirst ? null : macShortcut('⌘N'),
        onRun: newThread,
      ),
    );
  }
  if (newWork != null) {
    entries.add(
      PaletteEntry(
        'New agent',
        subtitle: 'A coding agent working in a project',
        group: 'Commands',
        shortcut: agentFirst ? macShortcut('⌘N') : null,
        onRun: newWork,
      ),
    );
  }
  if (newWorkItem != null) {
    entries.add(
      PaletteEntry(
        'New work item',
        subtitle: 'Hand a plan to the factory',
        group: 'Commands',
        onRun: newWorkItem,
      ),
    );
  }
  entries.add(
    PaletteEntry(
      'Search agents for …',
      subtitle: 'Find an agent, project, work item or worker',
      group: 'Commands',
      titleFor: (query) => query.trim().isEmpty
          ? 'Search agents for …'
          : 'Search agents for “${query.trim()}”',
      onRun: () => searchConversations?.call(''),
      onRunQuery: (query) => searchConversations?.call(query),
    ),
  );

  return entries;
}

/// A desk over the same store wiring and ask rules Now answers through, for a
/// caller that holds none of its own (a unit test, or a palette opened before
/// any place configured one). It is never used to reconfigure a caller's desk.
NowAskDesk _configuredDesk(
  BuildContext context,
  _Snapshot snap,
  void Function(NowEntry entry) onSelect,
) {
  final factory = snap.services.factory.factory;
  final desk = NowAskDesk(onChanged: () {});
  desk.configure(
    itemAsksFor: factory == null
        ? null
        : (view, {required command, error}) => nowItemAsks(
            factory,
            view,
            context: context,
            now: snap.now,
            command: command,
            error: error,
          ),
    orders: snap.orders,
    statuses: snap.statuses,
    now: snap.now,
    onAnswer: (ask, action, {reply, answers}) => snap.services.attention.inbox
        .answer(ask, action, reply: reply, answers: answers),
    onSelect: onSelect,
  );
  return desk;
}
