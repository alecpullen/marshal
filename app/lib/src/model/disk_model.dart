import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

/// Bytes as the design system writes them: MB to one decimal, or GB.
String diskBytes(int count) {
  const mb = 1024 * 1024;
  const gb = 1024 * mb;
  if (count >= gb) return '${(count / gb).toStringAsFixed(1)} GB';
  return '${(count / mb).toStringAsFixed(1)} MB';
}

/// The disk a host's daemon uses, and the prune that frees it, for Settings'
/// Factory page.
class DiskModel extends ChangeNotifier {
  DiskModel(BridgeClient client) : _client = client;

  /// A model already holding its reading, for a test or the gallery.
  DiskModel.fixture({DiskStatus? status, this.error})
    : _client = null,
      // Dart has no private named parameter.
      // ignore: prefer_initializing_formals
      _status = status,
      loaded = true;

  final BridgeClient? _client;
  DiskStatus? _status;
  Timer? _timer;
  bool _disposed = false;

  bool loaded = false;
  String? error;
  bool pruning = false;

  /// What the last prune freed, or null before one ran.
  PruneResult? pruned;

  DiskStatus? get status => _status;

  /// How long to wait before asking again while the host is measuring.
  static const poll = Duration(seconds: 5);

  /// Reads the disk, and while the host says it is measuring, reads it again
  /// every [poll] until the measurement is current.
  Future<void> load() async {
    final client = _client;
    if (client == null) return;
    _timer?.cancel();
    try {
      final read = await client.disk();
      if (_disposed) return;
      _status = read;
      error = null;
      if (read.measuring == true) {
        _timer = Timer(poll, () => unawaited(load()));
      }
    } catch (failure) {
      if (_disposed) return;
      error = describeFailure(failure);
    }
    loaded = true;
    notifyListeners();
  }

  /// Prunes the unreferenced mirrors and orphaned work directories, and reads
  /// what is left.
  Future<void> prune() async {
    final client = _client;
    if (client == null || pruning) return;
    pruning = true;
    notifyListeners();
    try {
      pruned = await client.prune();
    } catch (failure) {
      if (_disposed) return;
      error = describeFailure(failure);
    }
    pruning = false;
    if (_disposed) return;
    notifyListeners();
    await load();
  }

  @override
  void dispose() {
    _disposed = true;
    _timer?.cancel();
    super.dispose();
  }
}
