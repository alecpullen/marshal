import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'session_overview.dart';
import 'stack_store.dart';

// The wire type a screen's fetch returns, re-exported so `ui/` need not reach
// into `client/` (test/boundary_test.dart).
export '../client/contract.g.dart' show FactoryWorkerTranscript;

/// What a parked worker's transcript read has.
enum ParkedTranscriptStatus {
  /// The first read is in flight and nothing is held.
  loading,

  /// A stored transcript is held.
  ready,

  /// A stored transcript is held and it has no rows to draw: the worker was
  /// parked before it said anything.
  empty,

  /// A stored transcript is held and the last read to refresh it failed: the
  /// held one is still shown, plainly marked with its age.
  stale,

  /// The first read failed and nothing is held.
  error,

  /// The bridge answered that it has no stored transcript to give, and
  /// [ParkedTranscriptStore.reason] says why: a worker in a container, a
  /// database that is gone, an older daemon.
  unavailable,

  /// The operator's proxy refused the request.
  unauthorized,

  /// The worker has a running agent after all, so it is read as any live
  /// session is.
  live,
}

/// A factory worker's stored transcript, read without a runtime.
///
/// This is the read for a worker that is parked or otherwise not running: the
/// bridge answers it from the session's stored history and starts, resumes and
/// attaches nothing. It holds one snapshot — a parked worker's transcript does
/// not move — and re-reads only when asked.
class ParkedTranscriptStore extends ChangeNotifier {
  ParkedTranscriptStore(this._fetch, {DateTime Function()? now})
    : _now = now ?? DateTime.now;

  /// A store already in [status], for a fixture that must show a state without
  /// waiting on a read. A read it is asked for answers [fetch], which by
  /// default never does.
  // The named parameters are public; the fields they fill are private.
  // ignore_for_file: prefer_initializing_formals
  @visibleForTesting
  ParkedTranscriptStore.preset({
    required ParkedTranscriptStatus status,
    StackSnapshot? snapshot,
    String reason = '',
    DateTime? readAt,
    Future<FactoryWorkerTranscript> Function()? fetch,
  }) : _fetch = fetch ?? (() => Completer<FactoryWorkerTranscript>().future),
       _now = DateTime.now,
       _status = status,
       _stack = snapshot == null ? null : StackStore.seeded(snapshot),
       _reason = reason,
       _readAt = readAt;

  final Future<FactoryWorkerTranscript> Function() _fetch;
  final DateTime Function() _now;

  ParkedTranscriptStatus _status = ParkedTranscriptStatus.loading;
  StackStore? _stack;
  SessionOverview? _overview;
  String _reason = '';
  DateTime? _readAt;
  Future<void>? _inflight;
  bool _disposed = false;

  ParkedTranscriptStatus get status => _status;

  /// The stored transcript as a tree the transcript widget draws, or null
  /// when none is held.
  StackStore? get stack => _stack;

  /// The held transcript as the shared supervision projection draws it, or
  /// null when none is held.
  ///
  /// It is projected from the retained stack in historical mode (D5): the
  /// recorded plan, the children with their retained reports and timings, and
  /// no live claim — nothing is derived from a clock, a recorded running row
  /// is never running now, and nothing a person could steer, stop or drill
  /// from it. It is read once per held snapshot: a parked transcript does
  /// not move.
  SessionOverview? get overview {
    final stack = _stack;
    if (stack == null) return null;
    return _overview ??= SessionOverview.fromStack(stack, historical: true);
  }

  /// The bridge's words for [ParkedTranscriptStatus.unavailable] and
  /// [ParkedTranscriptStatus.error]; empty otherwise.
  String get reason => _reason;

  /// When the bridge read the held transcript.
  DateTime? get readAt => _readAt;

  /// Reads the transcript. A read while one is in flight joins it.
  Future<void> load() => _inflight ??= _read().whenComplete(() {
    _inflight = null;
  });

  Future<void> _read() async {
    if (_stack == null) _set(ParkedTranscriptStatus.loading);
    final FactoryWorkerTranscript answer;
    try {
      answer = await _fetch();
    } on Unauthorized {
      if (_disposed) return;
      _reason = '';
      _set(ParkedTranscriptStatus.unauthorized);
      return;
    } on BridgeFailure catch (failure) {
      if (_disposed) return;
      if (failure.status == 404) {
        _drop();
        _reason = 'The factory does not know this worker.';
        _set(ParkedTranscriptStatus.unavailable);
        return;
      }
      _failed(describeFailure(failure));
      return;
    } catch (error) {
      if (_disposed) return;
      _failed(describeFailure(error));
      return;
    }
    if (_disposed) return;
    switch (answer.state) {
      case 'live':
        _reason = '';
        _set(ParkedTranscriptStatus.live);
      case 'parked':
        final snapshot = answer.stack;
        if (snapshot == null) {
          _drop();
          _reason = 'The bridge sent no transcript.';
          _set(ParkedTranscriptStatus.unavailable);
          return;
        }
        _adopt(snapshot, DateTime.tryParse(answer.readAt ?? '') ?? _now());
      default:
        // `unavailable`, and a state this build does not know: neither is a
        // transcript, and the bridge's words say why.
        _drop();
        final said = (answer.reason ?? '').trim();
        _reason = said.isNotEmpty
            ? said
            : 'The bridge has no saved transcript.';
        _set(ParkedTranscriptStatus.unavailable);
    }
  }

  void _adopt(StackSnapshot snapshot, DateTime readAt) {
    final old = _stack;
    _stack = StackStore.seeded(snapshot);
    _overview = null;
    _readAt = readAt;
    _reason = '';
    old?.dispose();
    _set(
      _hasRows(snapshot)
          ? ParkedTranscriptStatus.ready
          : ParkedTranscriptStatus.empty,
    );
  }

  /// Whether the transcript has anything beyond its empty turn and its band.
  static bool _hasRows(StackSnapshot snapshot) =>
      snapshot.nodes.any((node) => node.kind != 'turn' && node.kind != 'band');

  /// A failed read keeps a transcript already held, marked stale; only a store
  /// that holds nothing reports an error.
  void _failed(String message) {
    if (_stack != null) {
      _reason = message;
      _set(ParkedTranscriptStatus.stale);
      return;
    }
    _reason = message;
    _set(ParkedTranscriptStatus.error);
  }

  void _drop() {
    _stack?.dispose();
    _stack = null;
    _overview = null;
    _readAt = null;
  }

  void _set(ParkedTranscriptStatus status) {
    _status = status;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _stack?.dispose();
    super.dispose();
  }
}
