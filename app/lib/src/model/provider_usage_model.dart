import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart'
    show ProviderUsage, ProviderUsageAnswer, UsageWindow;
import 'age.dart';
import 'fleet_store.dart' show describeFailure;

// The plan reading's own contract types, so a screen reads them from the
// model lane and never reaches into client/ (test/boundary_test.dart).
export '../client/contract.g.dart' show UsageBalance, UsageWindow;

/// Subscription-plan readings for the Studio (usage UI design U1, §2.6).
///
/// A reading is one provider's plan on one host: the windows it counts against,
/// the balances it holds, and when it was observed. The shell reads every host
/// in its scope on construction, on a one-minute timer, on a scope change and
/// when a view asks again, and keeps the last good answer when a read fails.
///
/// The bridge keeps no cache: the agent's one-minute hold per provider is the
/// rate limit, so the Studio asks no more often than a minute per host.

/// How long the model stands before it reads again.
const planUsageRefreshEvery = Duration(minutes: 1);

/// How old a reading may be before it is drawn as stale (design §3.3, §5.2).
///
/// Ten minutes is the plan's number: a reading older than that is shown as
/// stale, never hidden and never drawn as current.
const planUsageStaleAfter = Duration(minutes: 10);

/// The fraction of a window at or above which the indicator is a fault.
const planUsageFaultAt = 0.9;

/// The fullest window across the hosts in scope, and whether it is a fault.
@immutable
class PlanUsageFigure {
  const PlanUsageFigure({required this.fraction, required this.fault});

  /// How full the fullest window is, from 0 to 1.
  final double fraction;

  /// Whether that window is limited or at 90% or more.
  final bool fault;
}

/// One host's answer, or its failure sentence.
@immutable
class HostPlanUsage {
  const HostPlanUsage({required this.host, required this.answer, this.error});

  final String host;
  final ProviderUsageAnswer? answer;

  /// Why the last read of this host failed, when it did.
  final String? error;
}

/// The plan-usage readings the Studio holds, per host in the shell's scope.
class ProviderUsageModel extends ChangeNotifier {
  ProviderUsageModel({
    required this.clientFor,
    required this.allHosts,
    this.hostsChanged,
    String hostScope = '',
    this.every = planUsageRefreshEvery,
    DateTime Function()? now,
    Timer Function(Duration, void Function())? timer,
  }) : _fixtureHosts = const [],
       // ignore: prefer_initializing_formals
       _hostScope = hostScope,
       _now = now ?? DateTime.now,
       _timer = timer ?? _periodic {
    _arm();
    hostsChanged?.addListener(_readNewHosts);
    unawaited(read());
  }

  /// A model already holding [hosts], for a test or the gallery. It reads
  /// nothing and polls nothing: a fixture is the answer.
  ProviderUsageModel.fixture({
    List<HostPlanUsage> hosts = const [],
    DateTime Function()? now,
  }) : clientFor = null,
       allHosts = null,
       hostsChanged = null,
       every = planUsageRefreshEvery,
       _fixtureHosts = [for (final host in hosts) host.host],
       _hostScope = '',
       _now = now ?? DateTime.now,
       _timer = _periodic {
    for (final host in hosts) {
      final answer = host.answer;
      if (answer != null) _answers[host.host] = answer;
      if (host.error case final error?) _errors[host.host] = error;
    }
    if (_answers.isNotEmpty) _loaded = true;
  }

  static Timer _periodic(Duration every, void Function() tick) =>
      Timer.periodic(every, (_) => tick());

  final BridgeClient? Function(String host)? clientFor;
  final List<String> Function()? allHosts;

  /// Notifies when [allHosts] may have changed. The host list arrives after
  /// this model is made, so a host is read as soon as it is listed rather than
  /// at the next [every].
  final Listenable? hostsChanged;
  final List<String> _fixtureHosts;
  final DateTime Function() _now;
  final Duration every;
  final Timer Function(Duration, void Function()) _timer;

  String _hostScope;
  Timer? _timerHandle;
  bool _disposed = false;
  bool _loaded = false;
  String? _error;

  /// The last good answer of each host, by host name.
  final _answers = <String, ProviderUsageAnswer>{};

  /// The failure sentence of each host's last read, if it failed.
  final _errors = <String, String>{};

  /// Every host a read has asked, whatever it answered.
  final _asked = <String>{};

  /// The hosts in the current scope, in host order.
  List<String> get _scopeHosts => _hostScope.isNotEmpty
      ? [_hostScope]
      : (allHosts?.call() ?? _fixtureHosts);

  /// Every host in scope with its answer or failure, in host order. A host
  /// with neither has nothing to show and is left out.
  List<HostPlanUsage> get hosts => [
    for (final host in _scopeHosts)
      if (_answers.containsKey(host) || _errors.containsKey(host))
        HostPlanUsage(host: host, answer: _answers[host], error: _errors[host]),
  ];

  /// Whether an answer has arrived at least once.
  bool get loaded => _loaded;

  /// The last read's failure sentence when no host answered.
  String? get error => _error;

  /// Whether every answer is older than [planUsageStaleAfter].
  bool get stale {
    if (_answers.isEmpty) return false;
    final now = _now().toUtc();
    for (final answer in _answers.values) {
      final observed = _newestObserved(answer);
      if (observed == null) return false;
      if (now.difference(observed) < planUsageStaleAfter) return false;
    }
    return true;
  }

  static DateTime? _newestObserved(ProviderUsageAnswer answer) {
    DateTime? newest;
    for (final provider in answer.providers) {
      final at = _observed(provider);
      if (at != null && (newest == null || at.isAfter(newest))) newest = at;
    }
    return newest;
  }

  static DateTime? _observed(ProviderUsage provider) {
    final text = provider.observedAt;
    if (text == null || text.isEmpty) return null;
    return DateTime.tryParse(text)?.toUtc();
  }

  /// The fullest window across the hosts in scope: the window with the
  /// largest `used`. `fault` is true when that window is limited or at 90% or
  /// more. Null when no host carries a window.
  PlanUsageFigure? get fullest {
    double? fraction;
    var fault = false;
    for (final answer in _answers.values) {
      for (final provider in answer.providers) {
        for (final window in provider.windows ?? const <UsageWindow>[]) {
          if (fraction == null || window.used > fraction) {
            fraction = window.used;
            fault =
                (window.limited ?? false) || window.used >= planUsageFaultAt;
          }
        }
      }
    }
    if (fraction == null) return null;
    return PlanUsageFigure(fraction: fraction, fault: fault);
  }

  /// Reads every host in scope now. A host's failure leaves its last answer
  /// in place and sets its error; this never throws.
  Future<void> read() async {
    if (_disposed) return;
    final hosts = _scopeHosts;
    _asked.addAll(hosts);
    final answers = await Future.wait([for (final host in hosts) _read(host)]);
    if (_disposed) return;
    var answered = false;
    var failed = '';
    for (final (host, answer, error) in answers) {
      if (answer != null) {
        _answers[host] = answer;
        _errors.remove(host);
        answered = true;
      } else if (error != null) {
        _errors[host] = error;
        failed = error;
      }
    }
    if (answered) {
      _loaded = true;
      _error = null;
    } else if (failed.isNotEmpty) {
      _error = failed;
    }
    notifyListeners();
  }

  /// Reads when the scope holds a host no read has asked. The host list also
  /// notifies for changes that add none, and those read nothing.
  void _readNewHosts() {
    if (_scopeHosts.every(_asked.contains)) return;
    unawaited(read());
  }

  /// One host's answer, or why it gave none.
  Future<(String, ProviderUsageAnswer?, String?)> _read(String host) async {
    final client = clientFor?.call(host);
    if (client == null) return (host, null, null);
    try {
      return (host, await client.planUsage(), null);
    } catch (error) {
      return (host, null, describeFailure(error));
    }
  }

  /// What a reset time and an age are measured against.
  DateTime get now => _now();

  /// One host's answer, or null when it has none.
  ProviderUsageAnswer? answerFor(String host) => _answers[host];

  /// One host's entry as a screen draws it: its answer or its failure. Null
  /// when this host has neither.
  HostPlanUsage? usageFor(String host) =>
      _answers.containsKey(host) || _errors.containsKey(host)
      ? HostPlanUsage(host: host, answer: _answers[host], error: _errors[host])
      : null;

  /// How old [host]'s newest reading is, in words: "4m". Null when it has no
  /// reading, or one under a minute old.
  String? ageOf(String host) {
    final answer = _answers[host];
    if (answer == null) return null;
    final observed = _newestObserved(answer);
    if (observed == null) return null;
    final age = _now().toUtc().difference(observed);
    if (age.inMinutes < 1) return null;
    return relativeAge(observed.toLocal(), _now());
  }

  /// How old the oldest host's newest reading is, in words: "12m". Null when no
  /// host carries a reading.
  String? get oldestAge {
    Duration? oldest;
    final now = _now().toUtc();
    for (final answer in _answers.values) {
      final observed = _newestObserved(answer);
      if (observed == null) continue;
      final age = now.difference(observed);
      if (oldest == null || age > oldest) oldest = age;
    }
    if (oldest == null) return null;
    return '${oldest.inMinutes}m';
  }

  /// Sets the scope and reads again when it changed. An empty scope is every
  /// host in the shell.
  void setHostScope(String scope) {
    if (scope == _hostScope) return;
    _hostScope = scope;
    unawaited(read());
  }

  void _arm() {
    _timerHandle?.cancel();
    _timerHandle = _timer(every, () => unawaited(read()));
  }

  @override
  void dispose() {
    _disposed = true;
    hostsChanged?.removeListener(_readNewHosts);
    _timerHandle?.cancel();
    _timerHandle = null;
    super.dispose();
  }
}

/// A reset time as the design system writes times (design-system.md §8): a clock
/// time today, and the date when it is another day.
String planResetWords(DateTime at, DateTime now) {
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

/// A window's reset in words, from its RFC 3339 time; null when the provider
/// named none.
String? planResetAtWords(String? at, DateTime now) {
  if (at == null || at.isEmpty) return null;
  final parsed = DateTime.tryParse(at)?.toLocal();
  if (parsed == null) return null;
  return planResetWords(parsed, now);
}

/// One window's reset in words from its RFC 3339 time; null when it is absent.
String? planWindowReset(UsageWindow window, DateTime now) =>
    planResetAtWords(window.resetAt, now);

/// A reading's age in words from its RFC 3339 observation time; null when it
/// is absent or under a minute old.
String? planObservedAge(String? observedAt, DateTime now) {
  if (observedAt == null || observedAt.isEmpty) return null;
  final parsed = DateTime.tryParse(observedAt)?.toLocal();
  if (parsed == null) return null;
  if (now.difference(parsed).inMinutes < 1) return null;
  return relativeAge(parsed, now);
}
