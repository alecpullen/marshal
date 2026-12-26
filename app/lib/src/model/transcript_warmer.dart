import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'stack_store.dart';

/// Reads a conversation's transcript ahead of its page (spec F5). It asks the
/// saved read first, and the live one only when that says the session is open,
/// so it never starts an agent (D1).
class TranscriptWarmer {
  TranscriptWarmer({
    required this.cache,
    required this.saved,
    required this.stack,
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  final StackCache cache;
  final Future<SavedTranscript> Function(String host, String sessionId) saved;
  final Future<StackRead> Function(String host, String sessionId) stack;
  final DateTime Function() _now;

  /// How long a transcript is left alone after a try for it.
  static const _retryAfter = Duration(seconds: 30);

  final _running = <String>{};
  final _tried = <String, DateTime>{};

  /// Reads one transcript into [cache]. It does nothing when one is held, while
  /// another read is running, or within thirty seconds of the last try for the
  /// same transcript. A failure is dropped: the page reads for itself.
  Future<void> warm(String host, String sessionId) async {
    if (cache.holds(host, sessionId)) return;
    final key = '$host/$sessionId';
    if (_running.contains(key)) return;
    final tried = _tried[key];
    if (tried != null && _now().difference(tried) < _retryAfter) return;
    _running.add(key);
    final now = _now();
    // Drop tries whose retry window has passed so the map stays bounded by
    // the conversations touched in the last thirty seconds.
    _tried.removeWhere((_, at) => now.difference(at) >= _retryAfter);
    _tried[key] = now;
    try {
      final answer = await saved(host, sessionId);
      if (answer.state == 'saved') {
        final snapshot = answer.stack;
        if (snapshot != null) cache.keep(host, sessionId, snapshot);
        return;
      }
      if (answer.state != 'live') return;
      final read = await stack(host, sessionId);
      final snapshot = read.snapshot;
      if (snapshot != null) {
        cache.keep(host, sessionId, snapshot, etag: read.etag);
      }
    } catch (_) {
      // A failure is dropped: the page reads for itself.
    } finally {
      _running.remove(key);
    }
  }
}
