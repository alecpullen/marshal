import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'session_overview.dart';
import 'stack_store.dart';

// The wire type a screen's fetch returns, re-exported so `ui/` need not reach
// into `client/` (test/boundary_test.dart).
export '../client/contract.g.dart' show FactoryWorkerTranscript;

/// Where a worker's transcript can be read now (supervisor design D4, plan
/// 07-blocker task 2).
enum MarshalWorkerAvailability {
  /// A runtime is running: the transcript is read through its session.
  live,

  /// The worker gave its item back with its checkout kept: the stored
  /// transcript is read without a runtime.
  parked,

  /// Its last turn finished; its stored transcript is read without a runtime.
  finished,

  /// Its last turn failed; its stored transcript is read without a runtime.
  failed,

  /// The host the worker runs on cannot be reached: only recorded evidence
  /// and the last stored transcript remain.
  lost,

  /// The record does not say which of these holds.
  unknown,
}

/// One selected worker as the supervisor's read-only worker detail draws it:
/// the worker's host-qualified identity, its owner, route, availability and
/// the report it recorded.
@immutable
class MarshalWorkerRef {
  const MarshalWorkerRef({
    required this.host,
    required this.agentId,
    required this.sessionId,
    required this.role,
    required this.itemId,
    this.itemTitle = '',
    this.projectRoot = '',
    this.availability = MarshalWorkerAvailability.unknown,
    this.route = '',
    this.recordedReport = '',
    this.unreachableHost = '',
    this.stale = false,
  });

  /// The host alias whose daemon owns the worker: display and the one host an
  /// action names.
  final String host;

  /// The worker's agent id on that host.
  final String agentId;

  /// The worker's session id on that host; the live transcript is its own.
  final String sessionId;

  /// The worker's role, as its item recorded it.
  final String role;

  /// The Factory item that owns the worker, and its title when one is known.
  final String itemId;
  final String itemTitle;
  final String projectRoot;

  /// Where its transcript can be read now.
  final MarshalWorkerAvailability availability;

  /// The model route the worker runs on, in one line, or empty when unknown.
  final String route;

  /// The report the worker recorded, or empty when it recorded none.
  final String recordedReport;

  /// The placed host the home cannot reach, when that is why the stored
  /// transcript is shown and marked stale.
  final String unreachableHost;

  /// Whether the worker came from an earlier approval revision than its item.
  final bool stale;

  /// What makes two selected workers one: its host, owner and agent id.
  /// Availability is display state, not identity: a worker still running on
  /// the same host and item is the same worker.
  String get key => '$host\u0000$itemId\u0000$agentId';

  /// The work item that owns the worker, in words.
  String get owner => itemTitle.trim().isEmpty ? itemId : itemTitle.trim();

  /// The session a full conversation opens: the worker's session when it has
  /// one, else its agent.
  String get conversationId =>
      sessionId.trim().isNotEmpty ? sessionId.trim() : agentId.trim();

  /// Whether a full conversation can be opened on its host.
  bool get canOpenConversation =>
      host.trim().isNotEmpty && conversationId.isNotEmpty;

  /// The role in the design's words: "implementer" is Implementer.
  String get roleWord {
    final trimmed = role.trim();
    if (trimmed.isEmpty) return 'Worker';
    return '${trimmed[0].toUpperCase()}${trimmed.substring(1)}';
  }

  /// Where the worker stands, in one line.
  String get availabilityWords => switch (availability) {
    MarshalWorkerAvailability.live => 'Live',
    MarshalWorkerAvailability.parked => 'Parked',
    MarshalWorkerAvailability.finished => 'Finished',
    MarshalWorkerAvailability.failed => 'Failed',
    MarshalWorkerAvailability.lost => 'Host unreachable',
    MarshalWorkerAvailability.unknown => 'Unknown',
  };

  /// Whether the transcript can be drilled into now: a live worker's session,
  /// or a parked or finished worker's stored transcript.
  bool get drillable => switch (availability) {
    MarshalWorkerAvailability.live ||
    MarshalWorkerAvailability.parked ||
    MarshalWorkerAvailability.finished => true,
    _ => false,
  };

  /// Whether only recorded evidence remains: the host is lost, the worker
  /// failed, or the record says nothing about its availability.
  bool get recordedOnly => !drillable;

  @override
  String toString() =>
      'MarshalWorkerRef($host $itemId/$agentId, ${availability.name})';
}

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

  Future<FactoryWorkerTranscript> Function() _fetch;
  final DateTime Function() _now;

  ParkedTranscriptStatus _status = ParkedTranscriptStatus.loading;
  StackStore? _stack;
  String _encoded = '';
  SessionOverview? _overview;
  String _reason = '';
  DateTime? _readAt;
  Future<void>? _inflight;
  bool _disposed = false;

  /// Which worker this store reads: retargeting moves it, so an answer for
  /// the worker it replaced is discarded instead of drawn for the new one.
  int _generation = 0;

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
  Future<void> load() => _start(quiet: false);

  /// Reads again because the worker may have moved: it started, parked or
  /// finished. What is drawn stays drawn until the answer says otherwise, and
  /// a read already in flight is followed by one more.
  Future<void> reload() {
    final held = _inflight;
    if (held == null) return _start(quiet: true);
    return held.then((_) => _disposed ? null : _start(quiet: true));
  }

  Future<void> _start({required bool quiet}) {
    final held = _inflight;
    if (held != null) return held;
    late final Future<void> reading;
    reading = _read(quiet: quiet).whenComplete(() {
      if (identical(_inflight, reading)) _inflight = null;
    });
    _inflight = reading;
    return reading;
  }

  /// Points this store at another worker's read and forgets the transcript it
  /// held. An answer for the worker it replaced is discarded: switching from
  /// A to B never draws A's late answer for B.
  void retarget(Future<FactoryWorkerTranscript> Function() fetch) {
    if (_disposed) return;
    _generation++;
    _fetch = fetch;
    _inflight = null;
    _drop();
    _reason = '';
    _set(ParkedTranscriptStatus.loading);
  }

  Future<void> _read({required bool quiet}) async {
    final generation = _generation;
    if (!quiet && _stack == null && _status != ParkedTranscriptStatus.loading) {
      _set(ParkedTranscriptStatus.loading);
    }
    final FactoryWorkerTranscript answer;
    try {
      answer = await _fetch();
    } on Unauthorized {
      if (_disposed || generation != _generation) return;
      _reason = '';
      _set(ParkedTranscriptStatus.unauthorized);
      return;
    } on BridgeFailure catch (failure) {
      if (_disposed || generation != _generation) return;
      if (failure.status == 404) {
        _drop();
        _reason = 'The factory does not know this worker.';
        _set(ParkedTranscriptStatus.unavailable);
        return;
      }
      _failed(describeFailure(failure));
      return;
    } catch (error) {
      if (_disposed || generation != _generation) return;
      _failed(describeFailure(error));
      return;
    }
    if (_disposed || generation != _generation) return;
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
    final encoded = jsonEncode(snapshot.toJson());
    _readAt = readAt;
    _reason = '';
    // The same words as before keep the same tree, so the person's place in
    // it is not disturbed by a re-read.
    if (_stack == null || encoded != _encoded) {
      final old = _stack;
      _stack = StackStore.seeded(snapshot);
      _overview = null;
      _encoded = encoded;
      old?.dispose();
    }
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
    // A live conversation reports its own failures; a missed re-read of the
    // route does not take it off the screen.
    if (_status == ParkedTranscriptStatus.live) return;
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
