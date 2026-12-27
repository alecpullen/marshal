import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

/// What "Where they went" is grouped by, with the usage route's own name for
/// each.
const usageSplits = <(String, String)>[
  ('model', 'Model'),
  ('project', 'Project'),
  ('item', 'Work'),
];

/// The windows the Usage tab shows, in days.
const usageWindows = <int>[7, 30];

/// One day of tokens.
@immutable
class UsageDay {
  const UsageDay({
    required this.label,
    required this.date,
    required this.tokens,
    required this.costUSD,
    required this.today,
  });

  final String label;
  final String date;
  final int tokens;
  final double costUSD;
  final bool today;
}

/// One part of where the tokens went.
@immutable
class UsageShare {
  const UsageShare({
    required this.name,
    required this.tokens,
    required this.fraction,
  });

  final String name;
  final int tokens;

  /// Against the largest part.
  final double fraction;
}

/// Tokens as a person reads them: "5.50 bn", "340 m", "12 k".
String shortTokens(int count) {
  if (count >= 1000000000) {
    return '${(count / 1000000000).toStringAsFixed(2)} bn';
  }
  if (count >= 1000000) return '${(count / 1000000).round()} m';
  if (count >= 1000) return '${(count / 1000).round()} k';
  return '$count';
}

/// The same, over a bar: "1.2bn", "340m".
String barTokens(int count) {
  if (count >= 1000000000) {
    return '${(count / 1000000000).toStringAsFixed(1)}bn';
  }
  if (count >= 1000000) return '${(count / 1000000).round()}m';
  if (count >= 1000) return '${(count / 1000).round()}k';
  return '$count';
}

/// The same, in a sentence: "8.4 billion".
String spokenTokens(int count) {
  if (count >= 1000000000) {
    return '${(count / 1000000000).toStringAsFixed(1)} billion';
  }
  if (count >= 1000000) return '${(count / 1000000).round()} million';
  return '$count';
}

const _days = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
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

/// The Usage tab's tokens: what a day took over a window, and where they went.
class UsageModel extends ChangeNotifier {
  UsageModel(BridgeClient client, {DateTime Function()? now})
    : _client = client,
      _now = now ?? DateTime.now;

  /// A model already holding its reports, for a test or the gallery.
  UsageModel.fixture({
    UsageReport? days,
    UsageReport? split,
    this.error,
    this.loading = false,
    this.stale = false,
    DateTime Function()? now,
  }) : _client = null,
       _now = now ?? DateTime.now,
       _dayReport = days,
       _splitReport = split;

  final BridgeClient? _client;
  final DateTime Function() _now;
  UsageReport? _dayReport;
  UsageReport? _splitReport;
  int _window = usageWindows.first;
  String _by = usageSplits.first.$1;
  int _generation = 0;
  bool _disposed = false;

  bool loading = false;
  String? error;

  /// Whether what is shown was read before the newest read failed.
  bool stale = false;

  int get window => _window;
  String get by => _by;

  Future<void> load() async {
    final client = _client;
    if (client == null) return;
    final generation = ++_generation;
    loading = _dayReport == null;
    notifyListeners();
    try {
      final read = await Future.wait([
        client.usage(
          range: '${_window}d',
          by: 'day',
          offsetMinutes: _now().timeZoneOffset.inMinutes,
        ),
        client.usage(range: '${_window}d', by: _by),
      ]);
      if (_disposed || generation != _generation) return;
      _dayReport = read[0];
      _splitReport = read[1];
      error = null;
      stale = false;
    } catch (failure) {
      if (_disposed || generation != _generation) return;
      error = describeFailure(failure);
      stale = _dayReport != null;
    }
    loading = false;
    notifyListeners();
  }

  Future<void> setWindow(int days) {
    if (days == _window) return Future.value();
    _window = days;
    notifyListeners();
    return load();
  }

  Future<void> splitBy(String by) {
    if (by == _by) return Future.value();
    _by = by;
    notifyListeners();
    return load();
  }

  int get totalTokens {
    final totals = _dayReport?.totals;
    return totals == null ? 0 : totals.promptTokens + totals.completionTokens;
  }

  /// What the window cost in money, which only paid providers do.
  double get paidUSD => _dayReport?.totals.costUSD ?? 0;

  List<UsageDay> get days {
    final series = _dayReport?.series ?? const <UsagePoint>[];
    // The days are the reader's days: the bridge groups them by the offset the
    // client sends, and it sends both ends of the range, so one more than the
    // window holds.
    final now = _now();
    final today =
        '${now.year}-${now.month.toString().padLeft(2, '0')}-'
        '${now.day.toString().padLeft(2, '0')}';
    return [
      for (final point in series.skip(
        series.length > _window ? series.length - _window : 0,
      ))
        UsageDay(
          label: _dayLabel(point.key, today),
          date: point.key,
          tokens: point.tokens,
          costUSD: point.costUSD,
          today: point.key == today,
        ),
    ];
  }

  String _dayLabel(String key, String today) {
    if (key == today) return 'Today';
    final at = DateTime.tryParse(key);
    if (at == null) return key;
    return _window <= 7
        ? _days[at.weekday - 1]
        : '${at.day} ${_months[at.month - 1]}';
  }

  /// Where the window's tokens went, the largest first.
  List<UsageShare> get shares {
    final series = [...?_splitReport?.series]
      ..sort((a, b) => b.tokens.compareTo(a.tokens));
    final most = series.isEmpty ? 0 : series.first.tokens;
    return [
      for (final point in series)
        if (point.tokens > 0)
          UsageShare(
            name: (point.label ?? point.key).isEmpty
                ? 'Not recorded'
                : point.label ?? point.key,
            tokens: point.tokens,
            fraction: point.tokens / most,
          ),
    ];
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
