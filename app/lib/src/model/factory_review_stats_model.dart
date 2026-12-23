import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

export '../client/contract.g.dart' show FactoryReviewStats;

/// The state the review-stats table draws.
enum FactoryReviewStatsState {
  loading,
  empty,
  stale,
  error,
  unavailable,
  unauthorized,
  planned,
}

/// The Settings › Factory review-stats table's state: the per reviewer model
/// statistics over a window, read-only from the bridge.
class FactoryReviewStatsModel extends ChangeNotifier {
  FactoryReviewStatsModel(this._client);

  /// A model already holding its state, for a test or the gallery.
  FactoryReviewStatsModel.fixture({
    List<FactoryReviewStats> stats = const [],
    FactoryReviewStatsState? state,
    String? error,
  }) : _client = null,
       _stats = List.unmodifiable(stats),
       _error = error {
    switch (state) {
      case FactoryReviewStatsState.loading:
        _loading = true;
      case FactoryReviewStatsState.empty:
        _loaded = true;
        _stats = const [];
      case FactoryReviewStatsState.error:
        _error = error ?? 'The review statistics could not be read.';
      case FactoryReviewStatsState.unavailable:
        _unavailable = true;
      case FactoryReviewStatsState.unauthorized:
        _unauthorized = true;
      case FactoryReviewStatsState.stale:
        _loaded = true;
        _stale = true;
      case FactoryReviewStatsState.planned:
        _loaded = true;
      case null:
        _loaded = true;
    }
  }

  final BridgeClient? _client;
  List<FactoryReviewStats> _stats = const [];
  bool _loading = false;
  bool _loaded = false;
  bool _unavailable = false;
  bool _unauthorized = false;
  bool _stale = false;
  String? _error;

  List<FactoryReviewStats> get stats => _stats;
  bool get loading => _loading;
  bool get loaded => _loaded;
  String? get error => _error;

  /// The state the table draws.
  FactoryReviewStatsState? get state {
    if (_loading) return FactoryReviewStatsState.loading;
    if (_error != null) return FactoryReviewStatsState.error;
    if (_unavailable) return FactoryReviewStatsState.unavailable;
    if (_unauthorized) return FactoryReviewStatsState.unauthorized;
    if (!_loaded) return FactoryReviewStatsState.loading;
    if (_stale) return FactoryReviewStatsState.stale;
    if (_stats.isEmpty) return FactoryReviewStatsState.empty;
    return null;
  }

  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    _error = null;
    _unavailable = false;
    notifyListeners();
    try {
      final client = _client;
      if (client != null) {
        _stats = List.unmodifiable(await client.factoryReviewStats());
      }
      _loaded = true;
      _stale = false;
    } on BridgeFailure catch (failure) {
      if (failure.status == 404) {
        _unavailable = true;
      } else {
        _error = describeFailure(failure);
      }
    } catch (failure) {
      _error = describeFailure(failure);
    } finally {
      _loading = false;
      notifyListeners();
    }
  }
}
