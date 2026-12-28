/// What one work item's Overview reads: `GET /api/factory/items/{id}/overview`
/// for the page that is open (work-item-overview O1–O12).
library;

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'age.dart';
import 'factory_store.dart';
import 'fleet_store.dart' show describeFailure;

// The wire types the page draws, re-exported so `ui/` need not reach into
// `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        FactoryItemOverview,
        FactoryOverviewChanged,
        FactoryOverviewCrew,
        FactoryOverviewRole,
        FactoryOverviewNow,
        FactoryOverviewReview,
        FactoryOverviewRound,
        FactoryOverviewStep,
        FactoryOverviewWorker;

/// Where the page's overview stands.
enum ItemOverviewStatus {
  /// The first read is in flight and nothing is held.
  loading,

  /// An answer is held.
  ready,

  /// An answer is held and the last read to refresh it failed.
  stale,

  /// The first read failed and nothing is held.
  error,

  /// The daemon does not serve the route.
  unsupported,
}

/// The overview as the page draws it.
@immutable
class ItemOverviewView {
  const ItemOverviewView({
    required this.status,
    this.data,
    this.staleAge,
    this.failure,
    this.onRetry,
  });

  final ItemOverviewStatus status;
  final FactoryItemOverview? data;

  /// How old the held answer is, in words, when [status] is stale.
  final String? staleAge;

  /// The bridge's words for an error or a stale answer.
  final String? failure;

  /// Reads again.
  final VoidCallback? onRetry;
}

/// When a wire time says something: null for the zero time the daemon sends
/// when its records do not say.
DateTime? overviewTime(String wire) {
  final at = DateTime.tryParse(wire);
  return at == null || at.year <= 1 ? null : at;
}

/// Holds one item's overview while its page is open: read when the page opens,
/// again when the item moves, and at a modest interval. A read that answers
/// the same as the last one tells nobody, and a failed one keeps the last
/// answer, so the page neither flickers nor loses the person's place.
class ItemOverviewStore extends ChangeNotifier {
  ItemOverviewStore({
    required this.host,
    required this.id,
    required this.factory,
    this.every = const Duration(seconds: 10),
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  final String host;
  final String id;
  final FactoryStore factory;
  final Duration every;
  final DateTime Function() _now;

  FactoryItemOverview? _data;
  String _encoded = '';
  String? _failure;
  DateTime? _readAt;
  bool _unsupported = false;
  bool _reading = false;
  bool _again = false;
  bool _disposed = false;
  Timer? _timer;
  String _seen = '';

  ItemOverviewStatus get status {
    if (_unsupported) return ItemOverviewStatus.unsupported;
    if (_data == null) {
      return _failure == null
          ? ItemOverviewStatus.loading
          : ItemOverviewStatus.error;
    }
    return _failure == null
        ? ItemOverviewStatus.ready
        : ItemOverviewStatus.stale;
  }

  ItemOverviewView get view {
    final readAt = _readAt;
    return ItemOverviewView(
      status: status,
      data: _data,
      failure: _failure,
      staleAge: _failure != null && readAt != null
          ? relativeAge(readAt, _now())
          : null,
      onRetry: () => unawaited(load()),
    );
  }

  /// What of the item's record moving means the overview may have.
  String get _signature {
    final item = factory.byId(host, id);
    return item == null ? '' : '${item.version}|${item.updatedAt}';
  }

  void start() {
    _seen = _signature;
    factory.addListener(_moved);
    _timer = Timer.periodic(every, (_) {
      // A finished item moves no more; a change to its record still reads.
      if (_data?.now.kind == 'over' && _failure == null) return;
      unawaited(load());
    });
    unawaited(load());
  }

  void _moved() {
    final signature = _signature;
    if (signature == _seen) return;
    _seen = signature;
    unawaited(load());
  }

  /// Reads the overview. A read asked for while one is in flight runs once
  /// after it.
  Future<void> load() async {
    if (_disposed || _unsupported) return;
    if (_reading) {
      _again = true;
      return;
    }
    _reading = true;
    do {
      _again = false;
      await _read();
    } while (_again && !_disposed && !_unsupported);
    _reading = false;
  }

  Future<void> _read() async {
    try {
      final answer = await factory.readOverview(host, id);
      if (_disposed) return;
      if (answer == null) {
        _unsupported = true;
        _timer?.cancel();
        notifyListeners();
        return;
      }
      final encoded = jsonEncode(answer.toJson());
      final changed = encoded != _encoded || _failure != null;
      _data = answer;
      _encoded = encoded;
      _failure = null;
      _readAt = _now();
      if (changed) notifyListeners();
    } catch (error) {
      if (_disposed) return;
      final words = describeFailure(error);
      final changed = words != _failure;
      _failure = words;
      if (changed) notifyListeners();
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _timer?.cancel();
    factory.removeListener(_moved);
    super.dispose();
  }
}
