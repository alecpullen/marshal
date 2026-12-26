import 'package:flutter/foundation.dart';

import '../client/contract.g.dart' show FactoryHealth, FactoryItemStatus;
import 'floor_list_model.dart' show FloorWaitGroup, floorWaitGroupOf;
import 'floor_model.dart' show FloorOrderSummary;
import 'inference_model.dart' show InferenceProvider, balanceWords;
import 'now_model.dart' show NowEntry, NowGroup, NowGroupKind;
import 'place.dart';
import 'provider_usage_model.dart' show planUsageStaleAfter;

/// How many of what needs a person the menu lists before "N more…".
const trayNeedsShown = 10;

/// One thing that needs a person: its line and the place it opens.
@immutable
class TrayNeed {
  const TrayNeed({
    required this.host,
    required this.id,
    required this.label,
    required this.place,
  });

  final String host;
  final String id;
  final String label;
  final Place place;
}

/// One provider in use on one host, already worded.
@immutable
class TrayProviderLine {
  const TrayProviderLine({
    required this.id,
    required this.label,
    this.details = const [],
    this.full,
  });

  final String id;

  /// "OpenCode Go: 43% of the week, 4 working".
  final String label;

  /// The disabled lines it opens to.
  final List<String> details;

  /// What the icon says while it is at its limit ("Claude back 04:36"), or
  /// null when it is not.
  final String? full;
}

/// One host as the menu shows it.
@immutable
class TrayHostGlance {
  const TrayHostGlance({
    required this.name,
    required this.connected,
    required this.state,
    this.needs = const [],
    this.working = 0,
    this.waiting = 0,
    this.paused,
    this.providers = const [],
  });

  final String name;
  final bool connected;

  /// The reach in words: "connected", "stale", "unreachable", "signed out".
  final String state;
  final List<TrayNeed> needs;
  final int working;
  final int waiting;

  /// Whether the factory is paused; null when that is not known, or the host
  /// is not connected, and then no pause is offered.
  final bool? paused;

  /// Empty for a host that is not connected.
  final List<TrayProviderLine> providers;
}

/// A host as the caller knows it. A record, so `model/` needs nothing of
/// `menu/`.
typedef TrayHostState = ({String name, bool connected, String state});

/// Every host's glance, in [hosts]' order. [groups] is `nowGroups`' answer;
/// [orders] and [statuses] are what it was built from, for the queued count.
/// An entry on a host that [hosts] does not name is left out.
List<TrayHostGlance> trayGlances({
  required List<TrayHostState> hosts,
  required List<NowGroup> groups,
  required List<FloorOrderSummary> orders,
  required Map<(String, String), FactoryItemStatus> statuses,
  required List<InferenceProvider> Function(String host) providersOn,
  required FactoryHealth? Function(String host) healthOf,
  required DateTime now,
}) => [
  for (final host in hosts)
    _glanceOf(
      host,
      groups: groups,
      orders: orders,
      statuses: statuses,
      providersOn: providersOn,
      healthOf: healthOf,
      now: now,
    ),
];

TrayHostGlance _glanceOf(
  TrayHostState host, {
  required List<NowGroup> groups,
  required List<FloorOrderSummary> orders,
  required Map<(String, String), FactoryItemStatus> statuses,
  required List<InferenceProvider> Function(String host) providersOn,
  required FactoryHealth? Function(String host) healthOf,
  required DateTime now,
}) {
  final needs = <TrayNeed>[];
  for (final kind in const [
    NowGroupKind.needsYou,
    NowGroupKind.stopped,
    NowGroupKind.ready,
  ]) {
    for (final group in groups) {
      if (group.kind != kind) continue;
      for (final entry in group.entries) {
        if (entry.host != host.name) continue;
        needs.add(_needOf(entry));
      }
    }
  }
  var working = 0;
  for (final group in groups) {
    if (group.kind != NowGroupKind.running) continue;
    for (final entry in group.entries) {
      if (entry.host == host.name) working++;
    }
  }
  var waiting = 0;
  if (host.connected) {
    for (final order in orders) {
      if (order.host != host.name) continue;
      final group = floorWaitGroupOf(
        order,
        status: statuses[(order.host, order.item.id)],
        now: now,
      );
      if (group == FloorWaitGroup.queued) waiting++;
    }
  }
  bool? paused;
  var providers = const <TrayProviderLine>[];
  if (host.connected) {
    final health = healthOf(host.name);
    paused = health == null ? null : (health.pause?.paused ?? false);
    providers = [
      for (final provider in providersOn(host.name))
        if (provider.inUse) trayProviderLine(provider, now),
    ];
  } else {
    working = 0;
    waiting = 0;
  }
  return TrayHostGlance(
    name: host.name,
    connected: host.connected,
    state: host.state,
    needs: needs,
    working: working,
    waiting: waiting,
    paused: paused,
    providers: providers,
  );
}

TrayNeed _needOf(NowEntry entry) {
  final title = trayCut(entry.title, 48);
  final String why;
  switch (entry.kind) {
    case NowGroupKind.stopped:
      why = 'stopped';
    case NowGroupKind.ready:
      why = 'ready to merge';
    default:
      var sentence = trayCut(entry.sentence.trim(), 40);
      if (sentence.endsWith('.')) {
        sentence = sentence.substring(0, sentence.length - 1);
      }
      why = sentence;
  }
  final label = why.isEmpty ? title : '$title: $why';
  return TrayNeed(
    host: entry.host,
    id: entry.id,
    label: label,
    place: Place.now(host: entry.host, id: entry.id),
  );
}

/// One provider's line and details (spec M3).
TrayProviderLine trayProviderLine(InferenceProvider provider, DateTime now) {
  final windows = provider.windows;
  final lanes = provider.lanes;
  final working = provider.working;
  final fullest = provider.fullest;
  final String headline;
  if (provider.atLimit) {
    final back = provider.backAt;
    headline = back == null ? 'full' : 'full, back ${trayWhen(back, now)}';
  } else if (lanes > 0) {
    final busy = working < lanes ? working : lanes;
    final slower = working > lanes ? working - lanes : 0;
    headline = '$busy of $lanes lanes${slower > 0 ? ', $slower slower' : ''}';
  } else if (fullest != null) {
    final percent = (fullest.used.clamp(0.0, 1.0) * 100).round();
    headline =
        '$percent% of the ${fullest.label.toLowerCase()}'
        '${working > 0 ? ', $working working' : ''}';
  } else if (working > 0) {
    headline = '$working working';
  } else {
    headline = 'nothing running';
  }
  final details = <String>[];
  for (final window in windows) {
    final percent = (window.used.clamp(0.0, 1.0) * 100).round();
    final reset = window.resets;
    final resets = reset == null ? '' : ', resets ${trayWhen(reset, now)}';
    details.add('${_capitalize(window.label)}: $percent%$resets');
  }
  if (lanes > 0) {
    final busy = working < lanes ? working : lanes;
    details.add('Lanes: $busy of $lanes busy');
  }
  for (final balance in provider.balances) {
    final words = balanceWords(balance);
    if (words != null) details.add(words);
  }
  if (working > 0) details.add('$working working');
  final observed = provider.observedAt;
  if (observed != null && now.difference(observed) > planUsageStaleAfter) {
    final local = observed.toLocal();
    details.add('Read at ${_two(local.hour)}:${_two(local.minute)}');
  }
  final error = provider.error ?? '';
  if (error.isNotEmpty) details.add('The last read failed');
  String? full;
  if (provider.atLimit) {
    final back = provider.backAt;
    full = back == null
        ? '${provider.name} full'
        : '${provider.name} back ${trayWhen(back, now, bare: true)}';
  }
  return TrayProviderLine(
    id: provider.id,
    label: '${provider.name}: $headline',
    details: details,
    full: full,
  );
}

String _capitalize(String text) =>
    text.isEmpty ? text : '${text[0].toUpperCase()}${text.substring(1)}';

String _two(int value) => value.toString().padLeft(2, '0');

const _weekdays = [
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
  'Sunday',
];

const _months = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

/// When something resets (spec M4): "at 04:36", "Monday 11:00", "26 January".
/// [bare] drops the "at" of a clock time, for the words beside the icon.
String trayWhen(DateTime at, DateTime now, {bool bare = false}) {
  final local = at.toLocal();
  final ahead = local.difference(now);
  final clock = '${_two(local.hour)}:${_two(local.minute)}';
  if (ahead < const Duration(hours: 24)) {
    return bare ? clock : 'at $clock';
  }
  if (ahead < const Duration(days: 7)) {
    final day = _weekdays[local.weekday - 1];
    return bare ? day : '$day $clock';
  }
  return '${local.day} ${_months[local.month - 1]}';
}

/// [text] cut to [max] characters, the last one an ellipsis when it was cut.
String trayCut(String text, int max) {
  if (max <= 0) return '';
  if (text.length <= max) return text;
  if (max == 1) return '…';
  return '${text.substring(0, max - 1)}…';
}
