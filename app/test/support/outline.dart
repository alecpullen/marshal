import 'dart:async';

import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';

/// A [FactoryStore] that answers overview reads from a handler and records
/// every read, for the outline's reader and the screens that draw it.
class OutlineTestFactory extends FactoryStore {
  OutlineTestFactory(this.held)
    : super(HostRegistry(discovery: () async => const []));

  final Map<(String, String), FactoryItem> held;

  /// One entry per overview read, in call order.
  final reads = <(String, String)>[];

  /// Answers a read; null is a host that does not serve overviews.
  Future<FactoryItemOverview?> Function(String host, String id)? onRead;

  @override
  FactoryItem? byId(String host, String id) => held[(host, id)];

  @override
  Future<FactoryItemOverview?> readOverview(String host, String id) {
    reads.add((host, id));
    return onRead?.call(host, id) ?? Future.value(null);
  }
}

/// One item's overview as a test writes one: its goal, steps and rounds.
FactoryItemOverview outlineOverview({
  String itemID = 'item-1',
  String? goal = 'Ship the outline',
  List<Map<String, Object?>> steps = const [],
  List<Map<String, Object?>> rounds = const [],
}) => FactoryItemOverview.fromJson({
  'itemId': itemID,
  'goal': ?goal,
  'now': {
    'kind': 'working',
    'title': 'Building',
    'since': '2026-11-17T09:00:00Z',
  },
  'steps': steps,
  'rounds': rounds,
  'workers': <Object?>[],
  'decisionsChange': false,
});

Map<String, Object?> outlineStep(int number, String title, String state) => {
  'number': number,
  'title': title,
  'state': state,
};

Map<String, Object?> outlineRound(
  int number, {
  String endedAt = '2026-11-17T09:20:00Z',
  String? line,
}) => {
  'number': number,
  'startedAt': '2026-11-17T09:00:00Z',
  'endedAt': endedAt,
  'buildSeconds': 60,
  'checksSeconds': 10,
  'reviewSeconds': 30,
  'personSeconds': 0,
  'line': ?line,
};

/// An [OutlineReader] over [factory] with an injected clock.
OutlineReader outlineReader(
  OutlineTestFactory factory, {
  DateTime Function()? now,
}) => OutlineReader(factory: factory, now: now);
