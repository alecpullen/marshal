import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart'
    show ProviderUsage, ProviderUsageList, UsageBalance, UsageWindow;
import 'age.dart';
import 'fleet_store.dart' show describeFailure;

/// Subscription-plan readings for the Studio (subscription usage design U1,
/// U5).
///
/// A reading is one provider's plan on one host: the windows it counts against,
/// the balances it holds, and when it was observed. The Studio holds the newest
/// reading per host and provider and draws it in Connections, in Settings' Usage
/// and, as a warning, on the Overview.
///
/// It reads only while a view is open ([watch]), and not more than once a minute
/// per host, which is what the bridge's own polling is built around: the agent
/// side asks the provider, and the Studio must not make it ask more often.

/// How old a reading may be before it is drawn as stale (U5).
///
/// Ten minutes is the plan's number: a reading older than that is shown as
/// stale, never hidden and never drawn as current.
const planUsageStaleAfter = Duration(minutes: 10);

/// How often an open view reads again (decision 1).
const planUsageRefreshEvery = Duration(minutes: 1);

/// The fraction of a window at or above which the Overview warns (U5).
const planUsageWarnAt = 0.9;

/// The view a caller gets when it names no owner: one shared view, so a caller
/// that watches and stops without an owner behaves as it did before owners
/// existed.
const _anonymous = Object();

/// One window of a plan: a limit the provider counts against.
@immutable
class PlanWindow {
  const PlanWindow({required this.label, required this.used, this.resetAt});

  /// The provider's own name for the window: "5 hours", "week", "month".
  final String label;

  /// How much is consumed, from 0 (nothing) to 1 (full).
  final double used;

  /// When the window resets, when the provider said.
  final DateTime? resetAt;

  /// The fraction used, clamped for a bar: a provider that reports more than
  /// is possible still draws a full bar rather than an overflowing one.
  double get fraction => used.clamp(0.0, 1.0);

  /// The reading in words: "72%".
  String get share => '${(fraction * 100).round()}%';

  /// Whether this window is at or above the threshold the Overview warns at.
  bool get warnAt => fraction >= planUsageWarnAt;

  /// The meter's label: the window's name and, when the provider said, its
  /// reset — "5 hours · resets 14:00" (decision 2).
  String meterLabel(DateTime now) {
    final at = resetAt;
    if (at == null) return label;
    return '$label · resets ${resetWords(at, now)}';
  }
}

/// One balance a plan holds: money left, and what it is out of when the
/// provider said.
@immutable
class PlanBalance {
  const PlanBalance({
    required this.label,
    required this.remaining,
    this.allowance,
    this.currency,
  });

  /// The provider's own name for the balance: "included", "purchased".
  final String label;
  final double remaining;
  final double? allowance;
  final String? currency;

  /// The line the Studio draws: "Included $72.50 of $100", or "Purchased $25"
  /// when the provider did not say what the balance is out of (decision 2).
  String get words {
    final name = label.isEmpty ? 'Balance' : _capitalised(label);
    final out = allowance;
    return '$name ${money(remaining)}'
        '${out == null ? '' : ' of ${money(out)}'}';
  }

  /// [amount] as the design system writes money: the currency's symbol when it
  /// is the one every provider reports, and the code otherwise.
  String money(double amount) {
    final rounded = amount == amount.roundToDouble()
        ? amount.toStringAsFixed(0)
        : amount.toStringAsFixed(2);
    final code = (currency ?? '').toUpperCase();
    if (code.isEmpty || code == 'USD') return '\$$rounded';
    return '$rounded $code';
  }

  static String _capitalised(String text) =>
      text[0].toUpperCase() + text.substring(1);
}

/// One provider's plan on one host, as a screen draws it.
@immutable
class PlanReading {
  const PlanReading({
    required this.host,
    required this.provider,
    this.plan,
    this.windows = const [],
    this.balances = const [],
    this.observedAt,
    this.source,
    this.error,
  });

  /// The host alias the reading came from.
  final String host;

  /// The provider's name in the user's config.
  final String provider;

  /// The plan the provider named, when it named one.
  final String? plan;

  final List<PlanWindow> windows;
  final List<PlanBalance> balances;

  /// When the provider observed this, as the Studio measures it.
  final DateTime? observedAt;

  /// Where the reading came from: `response` or `poll`.
  final String? source;

  /// The bridge's sentence for the newest attempt that failed beside this
  /// reading, if one did.
  final String? error;

  /// Whether there is anything to draw. A provider that reported no window and
  /// no balance has nothing to show, and the Studio never draws an empty meter
  /// for it (decision 5).
  bool get reports => windows.isNotEmpty || balances.isNotEmpty;

  /// How old the reading is, or null when the bridge did not say when it was
  /// observed.
  Duration? ageAt(DateTime now) {
    final at = observedAt;
    if (at == null) return null;
    return now.difference(at);
  }

  /// Whether this reading is old enough to be drawn as stale (U5).
  bool staleAt(DateTime now) {
    final age = ageAt(now);
    return age != null && age >= planUsageStaleAfter;
  }

  /// The windows at or above the warning threshold.
  List<PlanWindow> get nearLimit => [
    for (final window in windows)
      if (window.warnAt) window,
  ];

  /// The same reading with [error] beside it, keeping the last good numbers.
  PlanReading withError(String? error) => PlanReading(
    host: host,
    provider: provider,
    plan: plan,
    windows: windows,
    balances: balances,
    observedAt: observedAt,
    source: source,
    error: error,
  );
}

/// One window at or above the threshold, with the reading it belongs to: what
/// the Overview warns about (decision 4).
@immutable
class PlanWarning {
  const PlanWarning({required this.reading, required this.window});

  final PlanReading reading;
  final PlanWindow window;
}

/// The plan readings the Studio holds, per host and provider (decision 1).
///
/// It reads [BridgeClient.providerUsage] for the hosts in [watch]'s scope — the
/// ones a view is showing — and again each minute while that scope stays open.
/// Nothing is read while no view is open.
class PlanUsageModel extends ChangeNotifier {
  PlanUsageModel(
    this._clientFor, {
    DateTime Function()? now,
    this.pollEvery = planUsageRefreshEvery,
  }) : _now = now ?? DateTime.now;

  /// A model already holding [readings], for a test or the gallery. It reads
  /// nothing and polls nothing: a fixture is the answer.
  PlanUsageModel.fixture({
    List<PlanReading> readings = const [],
    DateTime Function()? now,
  }) : _clientFor = null,
       _now = now ?? DateTime.now,
       pollEvery = planUsageRefreshEvery {
    for (final reading in readings) {
      _holdings.putIfAbsent(reading.host, () => []).add(reading);
    }
  }

  final BridgeClient? Function(String host)? _clientFor;
  final DateTime Function() _now;

  /// How often an open view reads again.
  final Duration pollEvery;

  /// The readings held, by host, in the order the bridge sent them.
  final _holdings = <String, List<PlanReading>>{};

  /// Why the last read of each host failed, in the bridge's own words. The
  /// readings beside it stay: a failure is never a reason to forget the last
  /// good numbers (decision 2).
  final _failures = <String, String>{};

  /// Every view that is showing readings, by owner, and the hosts it shows.
  ///
  /// The scope is the union: two views open at once — a place leaving while the
  /// next is built — keep each other's reads alive, and closing the last one
  /// stops them.
  final _views = <Object, Set<String>>{};

  /// The hosts some view is showing now.
  Set<String> get _scope {
    final all = <String>{};
    for (final hosts in _views.values) {
      all.addAll(hosts);
    }
    return all;
  }

  Timer? _poll;
  bool _loading = false;
  bool _disposed = false;

  /// What a relative age is measured against.
  DateTime get now => _now();

  /// The first read of the current scope is in flight.
  bool get loading => _loading;

  /// The hosts whose readings are held, in name order.
  List<String> get hosts => _holdings.keys.toList()..sort();

  /// Every reading held, host by host, provider by provider.
  List<PlanReading> get readings => [
    for (final host in hosts)
      for (final reading in _holdings[host]!) _asDrawn(host, reading),
  ];

  /// What is held for [host], in the bridge's provider order.
  List<PlanReading> on(String host) => [
    for (final reading in _holdings[host] ?? const <PlanReading>[])
      _asDrawn(host, reading),
  ];

  /// [reading] as a screen draws it: with the failure that stops this host
  /// being read when there is one, and otherwise with the bridge's own sentence
  /// beside it — the last attempt at that one provider failing while its last
  /// good numbers stand (decision 2). A host that answered keeps each
  /// provider's error; a host that did not answer speaks for all of them.
  PlanReading _asDrawn(String host, PlanReading reading) =>
      reading.withError(_failures[host] ?? reading.error);

  /// One provider's reading on one host, or null when nothing reports for it.
  PlanReading? forProvider(String host, String provider) {
    for (final reading in on(host)) {
      if (reading.provider == provider) return reading;
    }
    return null;
  }

  /// Every window at or above the warning threshold, across the hosts held
  /// (decision 4). It comes from the readings, never from the bridge's
  /// attention feed.
  List<PlanWarning> get warnings => [
    for (final reading in readings)
      for (final window in reading.nearLimit)
        PlanWarning(reading: reading, window: window),
  ];

  /// [owner] is showing the plan readings of [hosts], and keeps them read once
  /// a minute while it does.
  ///
  /// The owner is what makes two views coexist: a place leaving while the next
  /// is built keeps the readings alive, and the last one to close stops them.
  /// An empty scope reads nothing — a Studio with no view of the plans makes no
  /// request at all (decision 1).
  void watch(Set<String> hosts, {Object owner = _anonymous}) {
    final next = {...hosts};
    final held = _views[owner];
    if (held != null && setEquals(next, held)) return;
    if (next.isEmpty) {
      _views.remove(owner);
    } else {
      _views[owner] = next;
    }
    _restart();
  }

  /// [owner] is no longer showing anything: nothing is read for it from here on.
  void stop({Object owner = _anonymous}) => watch(const {}, owner: owner);

  /// Starts the poll over the whole scope, or stops it when nothing is in scope.
  void _restart() {
    _poll?.cancel();
    _poll = null;
    final clientFor = _clientFor;
    final scope = _scope;
    if (clientFor == null || !scope.any((host) => clientFor(host) != null)) {
      return;
    }
    // A read that is still outstanding is the answer this tick would ask for:
    // a host slower than a minute is read once, not twice over.
    _poll = Timer.periodic(pollEvery, (_) {
      if (!_loading) unawaited(refresh());
    });
    unawaited(refresh());
  }

  /// Reads every host in scope now. A host that fails keeps its last reading,
  /// with the bridge's sentence beside it.
  Future<void> refresh() async {
    final hosts = _scope.toList()..sort();
    final clientFor = _clientFor;
    if (_disposed || hosts.isEmpty || clientFor == null) return;
    _loading = true;
    // Announcing the read must not land inside the frame that mounted the view
    // asking for it: the shell rebuilds on this model as well, and a rebuild
    // asked for while widgets are being built is refused. One microtask later
    // the frame is over.
    scheduleMicrotask(() {
      if (!_disposed) notifyListeners();
    });
    final answers = await Future.wait([
      for (final host in hosts) _read(clientFor(host), host),
    ]);
    if (_disposed) return;
    for (final (host, answer, error) in answers) {
      if (answer != null) {
        _holdings[host] = _readingsOf(host, answer);
        _failures.remove(host);
      } else if (error != null) {
        _failures[host] = error;
      }
    }
    _loading = false;
    notifyListeners();
  }

  /// One host's answer, or why it gave none.
  Future<(String, ProviderUsageList?, String?)> _read(
    BridgeClient? client,
    String host,
  ) async {
    if (client == null) return (host, null, null);
    try {
      return (host, await client.providerUsage(), null);
    } catch (error) {
      return (host, null, describeFailure(error));
    }
  }

  /// The readings [answer] reports for [host]. A provider that reports nothing
  /// to draw is left out: the Studio draws no meter it did not read.
  List<PlanReading> _readingsOf(String host, ProviderUsageList answer) => [
    for (final provider in answer.providers)
      if (_readingOf(host, provider) case final reading when reading.reports)
        reading,
  ];

  PlanReading _readingOf(String host, ProviderUsage provider) => PlanReading(
    host: host,
    provider: provider.provider,
    plan: provider.plan,
    windows: [
      for (final window in provider.windows ?? const <UsageWindow>[])
        PlanWindow(
          label: window.label,
          used: window.used,
          resetAt: _time(window.resetAt),
        ),
    ],
    balances: [
      for (final balance in provider.balances ?? const <UsageBalance>[])
        PlanBalance(
          label: balance.label,
          remaining: balance.remaining,
          allowance: balance.allowance,
          currency: balance.currency,
        ),
    ],
    // The bridge measures the age; the Studio keeps the moment it was observed
    // so the age it draws grows while the view stays open.
    observedAt: _now().subtract(Duration(seconds: provider.ageSeconds)),
    source: provider.source,
    error: provider.error,
  );

  static DateTime? _time(String? at) =>
      at == null ? null : DateTime.tryParse(at)?.toLocal();

  @override
  void dispose() {
    _disposed = true;
    _poll?.cancel();
    _poll = null;
    super.dispose();
  }
}

/// A reset time in the design system's words (design-system.md §8): a clock
/// time today, and the date when it is another day.
String resetWords(DateTime at, DateTime now) {
  final local = at.toLocal();
  final today =
      local.year == now.year &&
      local.month == now.month &&
      local.day == now.day;
  if (today) return _clock(local);
  return '${local.day} ${_months[local.month - 1]} ${_clock(local)}';
}

String _clock(DateTime at) =>
    '${at.hour.toString().padLeft(2, '0')}:'
    '${at.minute.toString().padLeft(2, '0')}';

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

/// How long a reading has been held, in the design system's words, or null
/// when it is under a minute and needs no age beside it (decision 2).
String? planAgeWords(PlanReading reading, DateTime now) {
  final age = reading.ageAt(now);
  if (age == null || age.inMinutes < 1) return null;
  return relativeAge(reading.observedAt!, now);
}
