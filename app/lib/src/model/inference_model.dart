import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'age.dart';
import 'fleet_store.dart' show describeFailure;
import 'provider_usage_model.dart';
import 'provider_words.dart';

/// The share of a plan window past which the bar names its provider.
const inferenceWarnAt = 0.75;

/// How long what is routed where is trusted before it is read again.
const inferenceRoutingEvery = Duration(minutes: 5);

/// The provider profile a `<provider>/<model>` reference names, or "".
String providerOfModel(String reference) {
  final ref = reference.trim();
  final cut = ref.indexOf('/');
  return cut <= 0 ? '' : ref.substring(0, cut);
}

/// The model a `<provider>/<model>` reference names, or the whole of it.
String modelName(String reference) {
  final ref = reference.trim();
  final cut = ref.indexOf('/');
  return cut <= 0 ? ref : ref.substring(cut + 1);
}

/// Whether a provider's address is on the host itself.
bool isLocalAddress(String baseURL) {
  final host = Uri.tryParse(baseURL.trim())?.host ?? '';
  return const ['localhost', '127.0.0.1', '0.0.0.0', '::1'].contains(host);
}

/// A provider as a person reads it: "On this machine" for one that runs on the
/// host, and its own name otherwise.
String inferenceProviderName(String profile, ModelsConfig? models) {
  final view = models?.providers[profile];
  if (view != null && isLocalAddress(view.baseURL)) return 'On this machine';
  return providerDisplayName(profile);
}

/// What one host says is routed where: its factory settings, its model slots
/// and each project's factory defaults. A part that could not be read is null.
@immutable
class InferenceRouting {
  const InferenceRouting({
    this.settings,
    this.models,
    this.defaults = const {},
    this.unread = const [],
    this.error,
    this.fixtureMatches = const {},
  });

  final FactoryHostSettingsState? settings;
  final ModelsConfig? models;
  final Map<String, FactoryDefaultsView> defaults;

  /// Similar-model answers a screen fixture holds, so a group sheet drawn
  /// without a bridge can still show matches.
  final Map<String, ModelMatches> fixtureMatches;

  /// The projects whose factory defaults could not be read, so what they
  /// name is not known.
  final List<String> unread;

  /// Why something could not be read.
  final String? error;

  /// The pool names project defaults give [field]: `implementerPool` or
  /// `reviewerPool`.
  List<String> namedPools(String field) {
    final names = <String>{};
    for (final view in defaults.values) {
      final value = view.fields[field]?.value;
      if (value is String && value.trim().isNotEmpty) names.add(value.trim());
    }
    return names.toList()..sort();
  }

  /// Every provider profile something is routed to, or null when neither the
  /// settings nor the models could be read.
  Set<String>? get routed {
    if (settings == null && models == null) return null;
    final out = <String>{};
    void add(String? reference) {
      final profile = providerOfModel(reference ?? '');
      if (profile.isNotEmpty) out.add(profile);
    }

    for (final pool
        in settings?.settings.providerPools ?? const <FactoryProviderPool>[]) {
      final orders = pool.orders ?? const <String, List<String>>{};
      // A pool whose every tier states an order uses only the models they
      // name; any other uses all its routes.
      final ordered = const [
        'high',
        'normal',
        'low',
      ].every((tier) => (orders[tier] ?? const []).isNotEmpty);
      if (ordered) {
        orders.values.expand((o) => o).forEach(add);
      } else {
        pool.routes.map((r) => r.model).forEach(add);
      }
    }
    final slots = models?.models;
    if (slots != null) {
      for (final slot in [
        slots.default_,
        slots.fast,
        slots.reviewer,
        slots.marshal,
        slots.thread,
      ]) {
        add(slot);
      }
    }
    for (final view in defaults.values) {
      for (final field in const ['implementerRouting', 'reviewerRouting']) {
        final value = view.fields[field]?.value;
        if (value is Map) add(value['model'] as String?);
      }
    }
    return out;
  }
}

/// Reads what [client]'s host routes where, over its [projects].
Future<InferenceRouting> readInferenceRouting(
  BridgeClient client,
  List<String> projects,
) async {
  String? error;
  Future<T?> read<T>(Future<T> Function() call) async {
    try {
      return await call();
    } catch (failure) {
      error = describeFailure(failure);
      return null;
    }
  }

  final settings = read(client.factoryHostSettings);
  final models = read(client.models);
  final views = [
    for (final project in projects)
      read(() => client.factoryDefaults(project))
          .then((view) => (project, view)),
  ];
  final answers = await Future.wait(views);
  return InferenceRouting(
    settings: await settings,
    models: await models,
    defaults: {for (final (project, view) in answers) project: ?view},
    unread: [
      for (final (project, view) in answers)
        if (view == null) project,
    ],
    error: error,
  );
}

/// One plan window as a screen reads it.
@immutable
class InferenceWindow {
  const InferenceWindow({
    required this.label,
    required this.used,
    this.resets,
    this.limited = false,
  });

  final String label;
  final double used;
  final DateTime? resets;
  final bool limited;

  bool get atLimit => limited || used >= 1;
  bool get nearLimit => used > inferenceWarnAt;
}

/// One provider on one host: what it has spent of its plan, what it is doing
/// and whether anything is routed to it.
@immutable
class InferenceProvider {
  const InferenceProvider({
    required this.host,
    required this.id,
    required this.name,
    required this.inUse,
    this.plan = '',
    this.windows = const [],
    this.balances = const [],
    this.working = 0,
    this.lanes = 0,
    this.unlimited = false,
    this.pausedUntil,
    this.error,
    this.observedAt,
    this.day,
  });

  final String host;
  final String id;
  final String name;
  final bool inUse;
  final String plan;
  final List<InferenceWindow> windows;
  final List<UsageBalance> balances;

  /// Turns running on it now.
  final int working;

  /// Its full-speed lanes, when it has no quota.
  final int lanes;
  final bool unlimited;
  final DateTime? pausedUntil;
  final String? error;
  final DateTime? observedAt;

  /// How its week or month is spread over the days; null when it reports none.
  final ProviderDay? day;

  /// Whether the share is on, not ignored, and not on its last day.
  bool get sharing {
    final d = day;
    if (d == null || !d.on) return false;
    if (d.ignored ?? false) return false;
    return d.daysLeft > 1;
  }

  /// Whether today's share is used.
  bool get shareUsed => day?.used ?? false;

  bool get atLimit => pausedUntil != null || windows.any((w) => w.atLimit);

  /// When a provider at its limit is back, when it said.
  DateTime? get backAt {
    var at = pausedUntil;
    for (final window in windows) {
      final resets = window.resets;
      if (window.atLimit && resets != null) {
        if (at == null || resets.isAfter(at)) at = resets;
      }
    }
    return at;
  }

  InferenceWindow? get fullest {
    InferenceWindow? out;
    for (final window in windows) {
      if (out == null || window.used > out.used) out = window;
    }
    return out;
  }

  /// "3 working", or else the plan's name.
  String get tag {
    if (working > 0) return '$working working';
    if (plan.isEmpty) return '';
    return '${plan[0].toUpperCase()}${plan.substring(1)}';
  }

  /// The quiet lines under its bars.
  List<String> notes(DateTime now) {
    final out = <String>[];
    final until = pausedUntil;
    if (until != null) out.add('Paused until ${localClockLabel(until, now)}');
    final resets = <String>[];
    for (final window in windows) {
      final at = window.resets;
      if (at == null) continue;
      final when = resetWhen(at, now);
      final label = window.label.toLowerCase();
      if (resets.isEmpty) {
        resets.add('${_capital(window.label)} resets $when');
      } else {
        final article = RegExp(r'^\d').hasMatch(label) ? '' : 'the ';
        resets.add('$article$label $when');
      }
    }
    if (resets.isNotEmpty) {
      final share = shareWords(this, now);
      out.add(share.isNotEmpty ? share : resets.join(', '));
    }
    if (unlimited) {
      final slower = lanes > 0 ? working - lanes : 0;
      out.add(
        slower > 0
            ? 'No usage limit. $slower running slower'
            : 'No usage limit',
      );
    }
    for (final balance in balances) {
      final words = balanceWords(balance);
      if (words != null) out.add(words);
    }
    return out;
  }

  /// The one fact said of a provider nothing is routed to.
  String get unusedFact {
    final window = fullest;
    if (window != null) {
      return '${(window.used.clamp(0.0, 1.0) * 100).round()}% of the '
          '${window.label.toLowerCase()}';
    }
    return tag;
  }

  static String _capital(String text) =>
      text.isEmpty ? text : '${text[0].toUpperCase()}${text.substring(1)}';
}

/// "Purchased $4.20", or null for a balance that is as good as zero.
String? balanceWords(UsageBalance balance) {
  if (balance.remaining.abs() < 0.005) return null;
  final code = (balance.currency ?? '').toUpperCase();
  final amount = balance.remaining.toStringAsFixed(2);
  final money = code.isEmpty || code == 'USD' ? '\$$amount' : '$amount $code';
  return '${InferenceProvider._capital(balance.label.isEmpty ? 'balance' : balance.label)} '
      '$money';
}

const _weekdays = [
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
  'Sunday',
];

const _shortWeekdays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];

/// The reset of the window [day] belongs to, read from the provider's own
/// windows; null when the reading carries none for it.
DateTime? _shareReset(InferenceProvider provider, ProviderDay day) {
  final window = day.window.trim().toLowerCase();
  for (final w in provider.windows) {
    if (w.label.trim().toLowerCase() != window) continue;
    final reset = w.resets;
    if (reset != null) return reset;
  }
  return null;
}

/// The day [reset] falls on, without its preposition: "Monday", "26 Jan".
String _resetDayWords(DateTime reset, DateTime now) {
  final local = reset.toLocal();
  final ahead = local.difference(now.toLocal());
  if (ahead < const Duration(days: 7)) {
    return _weekdays[local.weekday - 1];
  }
  return planResetWords(
    DateTime(local.year, local.month, local.day),
    now,
  ).split(' ').take(2).join(' ');
}

/// The reset of the window [day] belongs to, worded without its preposition:
/// "Monday", "26 Jan". Null when the reading names no reset for that window.
String? _shareResetDay(
  InferenceProvider provider,
  ProviderDay day,
  DateTime now,
) {
  final reset = _shareReset(provider, day);
  return reset == null ? null : _resetDayWords(reset, now);
}

/// What an action after "Ignore until" says for [provider]'s share: the day
/// the window resets ("Monday", "26 Jan"), or the window itself ("the week
/// resets") when the reading names no reset for it.
String shareUntilWords(InferenceProvider provider, DateTime now) {
  final day = provider.day;
  if (day == null) return 'the reset';
  final when = _shareResetDay(provider, day, now);
  return when ?? 'the ${day.window.toLowerCase()} resets';
}

/// The one sentence under a provider with a share, "" when it is off.
String shareWords(InferenceProvider provider, DateTime now) {
  final day = provider.day;
  if (day == null || !day.on) return '';
  final window = day.window.toLowerCase();
  final when = _shareResetDay(provider, day, now);
  if (day.ignored ?? false) {
    return when == null
        ? 'No daily share until the $window resets'
        : 'No daily share until the $window resets on $when';
  }
  if (day.daysLeft <= 1) {
    return 'Last day before the reset, so all that is left can be used';
  }
  if (day.used) {
    return 'Today\u2019s share is used. New work goes to the next provider '
        'until midnight.';
  }
  final added = day.added ?? 0;
  if (added > 0) {
    final pct = (day.later.clamp(0.0, 1.0) * 100).round();
    final days = added == 1
        ? 'One more day\u2019s share'
        : '$added more days\u2019 shares';
    return '$days added. That leaves about $pct% a day until '
        '${when ?? 'the $window resets'}.';
  }
  final pct = (day.share.clamp(0.0, 1.0) * 100).round();
  return 'Today\u2019s share is $pct% of the $window. What you do not use moves '
      'to later days.';
}

/// One day as the model states it, which the widget layer turns into a
/// ShareDay.
typedef ShareDayFigure = ({
  String label,
  double value,
  String tip,
  bool today,
  bool later,
  double? limit,
});

/// The days [ShareWeek] draws, or none for a month: thirty bars do not fit.
List<ShareDayFigure> shareDays(ProviderDay day, DateTime now) {
  if (day.window.toLowerCase() != 'week') return const [];
  final local = now.toLocal();
  final today = DateTime(local.year, local.month, local.day);
  final window = day.window.toLowerCase();
  String pct(double value) => '${(value.clamp(0.0, 1.0) * 100).round()}%';
  String short(DateTime at) => _shortWeekdays[at.weekday - 1];
  String dateWords(DateTime at) => '${at.day} ${_months[at.month - 1]}';
  final out = <ShareDayFigure>[];
  for (final use in day.past ?? const <ProviderDayUse>[]) {
    if (use.used <= 0) continue;
    final at = DateTime.tryParse(use.date);
    if (at == null) continue;
    final label = short(at);
    out.add((
      label: label,
      value: use.used,
      tip: '$label ${dateWords(at)}: ${pct(use.used)} of the $window',
      today: false,
      later: false,
      limit: null,
    ));
  }
  out.add((
    label: 'Today',
    value: day.today,
    tip:
        'Today: ${pct(day.today)} of the $window, ${pct(day.room)} is '
        'today\u2019s share',
    today: true,
    later: false,
    limit: day.room,
  ));
  for (var i = 1; i < day.daysLeft; i++) {
    final at = DateTime(today.year, today.month, today.day + i);
    final label = short(at);
    out.add((
      label: label,
      value: day.later,
      tip:
          '$label ${dateWords(at)}: about ${pct(day.later)} of the $window '
          'left',
      today: false,
      later: true,
      limit: null,
    ));
  }
  return out;
}

const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// When a window resets: a clock time within a day, the weekday within a week,
/// and the date past that.
String resetWhen(DateTime at, DateTime now) {
  final local = at.toLocal();
  final ahead = local.difference(now.toLocal());
  if (ahead < const Duration(hours: 24)) {
    String two(int v) => v.toString().padLeft(2, '0');
    return 'at ${two(local.hour)}:${two(local.minute)}';
  }
  if (ahead < const Duration(days: 7)) {
    return 'on ${_weekdays[local.weekday - 1]}';
  }
  return 'on ${planResetWords(DateTime(local.year, local.month, local.day), now).split(' ').take(2).join(' ')}';
}

/// What the bar says about the providers in use, when it says anything.
@immutable
class InferenceWarning {
  const InferenceWarning(this.text, {required this.fault});

  final String text;

  /// The provider is at its limit, rather than nearly.
  final bool fault;
}

/// The warning for [providers]: one at its limit first, with when it is back,
/// else the fullest past [inferenceWarnAt]. A provider nothing is routed to is
/// never named.
InferenceWarning? inferenceWarning(
  Iterable<InferenceProvider> providers,
  DateTime now,
) {
  final used = [
    for (final p in providers)
      if (p.inUse) p,
  ];
  for (final p in used) {
    if (!p.atLimit) continue;
    final back = p.backAt;
    return InferenceWarning(
      back == null
          ? '${p.name} at its limit'
          : '${p.name} back ${resetWhen(back, now)}',
      fault: true,
    );
  }
  for (final p in used) {
    if (!p.shareUsed) continue;
    return InferenceWarning('${p.name}: today\u2019s share used', fault: false);
  }
  InferenceProvider? worst;
  for (final p in used) {
    final window = p.fullest;
    if (window == null || !window.nearLimit) continue;
    if (worst == null || window.used > worst.fullest!.used) worst = p;
  }
  if (worst == null) return null;
  return InferenceWarning(
    '${worst.name} ${(worst.fullest!.used * 100).round()}%',
    fault: false,
  );
}

/// A paused provider, in the one line above the Work list: until when, and
/// where its work goes meanwhile when the host's pools say.
String pausedProviderLine(
  String profile,
  DateTime until,
  DateTime now,
  InferenceRouting? routing,
  Set<String> paused,
) {
  final models = routing?.models;
  final line =
      '${inferenceProviderName(profile, models)} is paused until '
      '${localClockLabel(until, now)}.';
  final pools =
      routing?.settings?.settings.providerPools ??
      const <FactoryProviderPool>[];
  final named = routing?.namedPools('implementerPool') ?? const <String>[];
  for (final pool in pools) {
    if (named.isNotEmpty && !named.contains(pool.name)) continue;
    final profiles = [
      for (final route in pool.routes) providerOfModel(route.model),
    ];
    if (!profiles.contains(profile)) continue;
    final order = pool.orders?['normal'] ?? const <String>[];
    for (final next in [...order.map(providerOfModel), ...profiles]) {
      if (next.isEmpty || next == profile || paused.contains(next)) continue;
      return '$line Its work is going to '
          '${inferenceProviderName(next, models)}.';
    }
  }
  return line;
}

/// The providers of every host in scope, as the gauge button, the *Inference*
/// panel and the Usage tab show them: the plan readings, the factory's live
/// count of turns, and what is routed where.
class InferenceModel extends ChangeNotifier {
  InferenceModel({
    required this.usage,
    required this.healthFor,
    required this.projectsFor,
    required this.clientFor,
    required this.hosts,
    this.changes,
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now {
    usage.addListener(_usageChanged);
    changes?.addListener(_factsChanged);
    unawaited(refresh());
  }

  /// A model holding what it shows, for a test or the gallery.
  InferenceModel.fixture({
    required this.usage,
    Map<String, InferenceRouting> routing = const {},
    Map<String, FactoryHealth> health = const {},
    DateTime Function()? now,
  }) : healthFor = ((host) => health[host]),
       projectsFor = null,
       clientFor = null,
       hosts = (() => routing.keys.toList()),
       changes = null,
       _now = now ?? DateTime.now {
    _routing.addAll(routing);
  }

  final ProviderUsageModel usage;
  final FactoryHealth? Function(String host) healthFor;
  final List<String> Function(String host)? projectsFor;
  final BridgeClient? Function(String host)? clientFor;
  final List<String> Function() hosts;

  /// Notifies when the hosts, their projects or the factory's health may have
  /// changed.
  final Listenable? changes;
  final DateTime Function() _now;

  final _routing = <String, InferenceRouting>{};
  final _readAt = <String, DateTime>{};
  final _reading = <String>{};

  /// The projects whose defaults the last read of a host covered.
  final _readProjects = <String, String>{};
  String _scope = '';
  bool _disposed = false;

  /// The Inference page's open tab: 0 is Usage, 1 is Order.
  final tab = ValueNotifier<int>(0);

  DateTime get now => _now();

  InferenceRouting? routingFor(String host) => _routing[host];

  List<String> get _scopeHosts => _scope.isNotEmpty ? [_scope] : hosts();

  void setHostScope(String scope) {
    if (scope == _scope) return;
    _scope = scope;
    notifyListeners();
    unawaited(refresh());
  }

  /// Reads again what is routed where on every host in scope that was not read
  /// within [inferenceRoutingEvery], or on all of them when [force].
  Future<void> refresh({bool force = false}) async {
    final build = clientFor;
    if (build == null || _disposed) return;
    await Future.wait([
      for (final host in _scopeHosts)
        if (!_reading.contains(host) &&
            (force ||
                _readAt[host] == null ||
                _projectsChanged(host) ||
                now.difference(_readAt[host]!) >= inferenceRoutingEvery))
          if (build(host) case final client?) _read(host, client),
    ]);
  }

  bool _projectsChanged(String host) =>
      _readProjects[host] != (projectsFor?.call(host) ?? const []).join('\n');

  Future<void> _read(String host, BridgeClient client) async {
    _reading.add(host);
    _readAt[host] = now;
    final projects = projectsFor?.call(host) ?? const <String>[];
    _readProjects[host] = projects.join('\n');
    final read = await readInferenceRouting(client, projects);
    _reading.remove(host);
    if (_disposed) return;
    // A part that failed this time keeps what was read before.
    final held = _routing[host];
    _routing[host] = InferenceRouting(
      settings: read.settings ?? held?.settings,
      models: read.models ?? held?.models,
      defaults: {
        for (final project in projects)
          project: ?(read.defaults[project] ?? held?.defaults[project]),
      },
      unread: read.unread,
      error: read.error,
    );
    // A host that answered nothing is asked again at the next chance.
    if (read.settings == null && read.models == null) _readAt.remove(host);
    notifyListeners();
    // The projects may have arrived while this read was on its way.
    if (_projectsChanged(host)) unawaited(refresh());
  }

  /// Takes what an edit on the Order tab just stored.
  void adopt(String host, InferenceRouting routing) {
    _routing[host] = routing;
    notifyListeners();
  }

  void _usageChanged() {
    notifyListeners();
    unawaited(refresh());
  }

  void _factsChanged() {
    notifyListeners();
    // Only a host never asked is read at once; the rest wait their turn.
    if (_scopeHosts.any(
      (h) => !_readAt.containsKey(h) || _projectsChanged(h),
    )) {
      unawaited(refresh());
    }
  }

  /// One host's providers: those routed to first, in the first pool's order,
  /// then by name.
  List<InferenceProvider> providersOn(String host) {
    final routing = _routing[host];
    final health = healthFor(host);
    final readings = usage.usageFor(host);
    final routed = routing?.routed;
    final statuses = {
      for (final s
          in health?.providerPools ?? const <FactoryProviderPoolStatus>[])
        s.provider: s,
    };
    final paused = <String, DateTime>{};
    for (final pause
        in health?.providerPauses ?? const <FactoryProviderPause>[]) {
      final until = DateTime.tryParse(pause.until);
      if (until != null && until.isAfter(now)) paused[pause.provider] = until;
    }
    final read = {
      for (final p in readings?.answer?.providers ?? const <ProviderUsage>[])
        p.provider: p,
    };
    final settings = routing?.settings?.settings;
    final budgets =
        settings?.providerBudgets ?? const <String, FactoryProviderBudget>{};
    final order = <String>[
      for (final pool
          in settings?.providerPools ?? const <FactoryProviderPool>[])
        for (final route in pool.routes) providerOfModel(route.model),
    ];
    final ids = <String>{...order, ...?routed, ...statuses.keys, ...read.keys}
      ..remove('');
    final out = <InferenceProvider>[];
    for (final id in ids) {
      final status = statuses[id];
      final reading = read[id];
      final budget = budgets[id];
      final working =
          (status?.reserved ?? 0) + ((status?.marshalTurn ?? false) ? 1 : 0);
      final unlimited = budget?.kind == 'unlimited';
      final full = budget?.fullSpeedTurns ?? 0;
      out.add(
        InferenceProvider(
          host: host,
          id: id,
          name: inferenceProviderName(id, routing?.models),
          inUse:
              routed == null ||
              routed.contains(id) ||
              working > 0 ||
              id.startsWith('agent:'),
          plan: reading?.plan ?? '',
          windows: [
            for (final w in reading?.windows ?? const <UsageWindow>[])
              InferenceWindow(
                label: w.label,
                used: w.used,
                resets: DateTime.tryParse(w.resetAt ?? ''),
                limited: w.limited ?? false,
              ),
          ],
          balances: reading?.balances ?? const [],
          working: working,
          unlimited: unlimited,
          lanes: unlimited ? (full > 0 ? full : budget?.turns ?? 0) : 0,
          pausedUntil: paused[id],
          error: reading?.error,
          observedAt: DateTime.tryParse(reading?.observedAt ?? ''),
          day: reading?.day,
        ),
      );
    }
    int rank(InferenceProvider p) {
      final at = order.indexOf(p.id);
      return at < 0 ? order.length : at;
    }

    out.sort((a, b) {
      final by = rank(a).compareTo(rank(b));
      return by != 0 ? by : a.name.compareTo(b.name);
    });
    return out;
  }

  /// Every host's providers in scope.
  List<InferenceProvider> get providers => [
    for (final host in _scopeHosts) ...providersOn(host),
  ];

  InferenceWarning? get warning => inferenceWarning(providers, now);

  /// The line for each provider paused on [host].
  List<String> pausedLines(String host) {
    final pauses = <String, DateTime>{};
    for (final pause
        in healthFor(host)?.providerPauses ?? const <FactoryProviderPause>[]) {
      final until = DateTime.tryParse(pause.until);
      if (until != null && until.isAfter(now)) pauses[pause.provider] = until;
    }
    return [
      for (final entry in pauses.entries)
        pausedProviderLine(
          entry.key,
          entry.value,
          now,
          _routing[host],
          pauses.keys.toSet(),
        ),
    ];
  }

  /// "Updated just now", from the newest reading in scope.
  String? get updatedWords {
    DateTime? newest;
    for (final p in providers) {
      final at = p.observedAt;
      if (at != null && (newest == null || at.isAfter(newest))) newest = at;
    }
    if (newest == null) return null;
    final age = now.difference(newest);
    if (age.inMinutes < 1) return 'Updated just now';
    return 'Updated ${relativeAge(newest.toLocal(), now)} ago';
  }

  /// Reads the plans and the routing now, for a panel being opened.
  Future<void> open() async {
    await Future.wait([usage.read(), refresh(force: true)]);
  }

  /// Applies a person's choice about today's share and reads the plans again.
  /// It answers why it failed, or null.
  Future<String?> chooseShare(
    String host,
    String provider,
    String action,
  ) async {
    final client = clientFor?.call(host);
    if (client == null) return 'This host cannot be reached right now.';
    try {
      await client.chooseProviderShare(
        ProviderShareRequest(provider: provider, action: action),
      );
    } catch (failure) {
      return describeFailure(failure);
    }
    await usage.read();
    return null;
  }

  @override
  void dispose() {
    _disposed = true;
    usage.removeListener(_usageChanged);
    changes?.removeListener(_factsChanged);
    tab.dispose();
    super.dispose();
  }
}
