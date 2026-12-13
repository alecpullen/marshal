import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';

import 'transport.dart';

/// The synthetic event web/bridge/sse.go sends when it can no longer replay
/// from the client's position (web/bridge/events.go). It is a nudge, not data:
/// the client fetches a fresh snapshot instead (F1 decision 7).
const overflowNudge = '{"type":"replay_overflow"}';

/// What one fleet stream is doing (F1 decision 7).
enum StreamState {
  /// A connection is being made, or a lost one is being retried.
  connecting,

  /// The bridge is talking: an event or a heartbeat arrived recently.
  live,

  /// The connection stands, but nothing has arrived for a while. The last data
  /// is shown, plainly marked with its age.
  stale,

  /// The stream will not be retried: the operator's proxy refused the request,
  /// so the page is signed out. Only a page load clears that (one-daemon D13).
  stopped,
}

/// One event from the fleet stream.
class StreamEvent {
  const StreamEvent({required this.id, required this.data});

  /// The bridge's sequence number; zero for an event it did not number.
  final int id;

  /// The event's JSON, verbatim.
  final String data;

  @override
  String toString() => 'StreamEvent($id)';
}

/// The fleet stream: server-sent events over a [Transport], resumed after a
/// drop, with a state a screen can trust.
///
/// Time is injected ([now] and [wait]) so a test advances a clock instead of
/// sleeping.
class EventStream {
  EventStream(
    this._transport,
    this.path, {
    DateTime Function()? now,
    Future<void> Function(Duration)? wait,
    this.query = const {},
    this.staleAfter = defaultStaleAfter,
    this.firstBackoff = const Duration(milliseconds: 500),
    this.maxBackoff = const Duration(seconds: 30),
    this.jitter = 0.2,
    Random? random,
  }) : _now = now ?? DateTime.now,
       _newWait = wait == null
           ? ((duration) => _TimerWaitHandle(duration))
           : ((duration) => _InjectedWaitHandle(wait(duration))),
       _random = random ?? Random() {
    _backoff = firstBackoff;
  }

  final Transport _transport;
  final String path;

  /// The query every connection carries, besides `lastEventId`.
  final Map<String, String> query;

  /// How long a live stream may stay silent before it is stale. A heartbeat
  /// counts as contact, so only a dead connection reaches it.
  ///
  /// It must outlast the bridge's heartbeat (25s, `HeartbeatInterval` in
  /// web/bridge/events.go): a window shorter than the beat marks a healthy
  /// idle stream stale between two of them.
  static const defaultStaleAfter = Duration(seconds: 35);

  final Duration staleAfter;

  /// The first retry's delay; each further retry doubles it, up to
  /// [maxBackoff].
  final Duration firstBackoff;
  final Duration maxBackoff;

  /// How much longer than the delay a retry may wait: up to [jitter] of it,
  /// so several clients do not retry in step.
  final double jitter;

  final DateTime Function() _now;
  final _WaitHandle Function(Duration) _newWait;
  final Random _random;

  // Production waits are real timers: stop and attempt exit must release them.
  // Injected waits are futures owned by a test clock and need no cancellation.
  _WaitHandle? _watchdogWait;
  int _watchdogAttempt = 0;
  _WaitHandle? _backoffWait;

  void _cancelWatchdog(int attempt) {
    if (_watchdogAttempt != attempt) return;
    final pending = _watchdogWait;
    _watchdogWait = null;
    _watchdogAttempt = 0;
    pending?.cancel();
  }

  void _cancelAllWaits() {
    final watchdog = _watchdogWait;
    _watchdogWait = null;
    _watchdogAttempt = 0;
    watchdog?.cancel();
    final backoff = _backoffWait;
    _backoffWait = null;
    backoff?.cancel();
  }

  final _events = StreamController<StreamEvent>.broadcast();
  final _gaps = StreamController<void>.broadcast();
  final _state = ValueNotifier<StreamState>(StreamState.stopped);

  /// The events the bridge sends, as they arrive.
  Stream<StreamEvent> get events => _events.stream;

  /// The bridge could not replay from the last event id, so what the client
  /// holds may have missed something: fetch a snapshot again.
  Stream<void> get gaps => _gaps.stream;

  /// What the stream is doing now.
  ValueListenable<StreamState> get state => _state;

  /// When the last event or heartbeat arrived, or null before the first.
  DateTime? get lastEventAt => _lastEventAt;
  DateTime? _lastEventAt;

  /// The last complete event the bridge sent, which a reconnect resumes from.
  /// Zero means the start of the stream.
  int _lastEventId = 0;

  /// The id and payload of the frame being read. Neither is committed until a
  /// complete frame arrives, and both are discarded when its attempt ends.
  int _eventId = 0;
  final _data = <String>[];

  /// The cancellation owned by the current attempt, when one is reading.
  Completer<void>? _cancelled;

  bool _running = false;
  late Duration _backoff;

  /// Counts watchdog deadlines: the newest one is the only one that fires.
  int _watchGeneration = 0;

  /// Counts attempts. A stop/start can leave an old read unwinding; its
  /// callbacks and cleanup must not touch the replacement attempt.
  int _attemptGeneration = 0;

  /// Counts runs of [_run]. It is separate from [_watchGeneration] because a
  /// line arriving supersedes the watchdog on every event, and a reader must
  /// not mistake that for its run being superseded.
  int _runGeneration = 0;

  /// Connects, and keeps the connection: after a drop it retries with backoff
  /// until [stop], or until the proxy refuses the request (one-daemon D13).
  void start() {
    if (_running) return;
    _running = true;
    // A new run owns the stream from here. `retry` is stop-then-start, and the
    // stop cannot cancel a reader parked on its connection, so the generation
    // is what tells that reader to let go: without it the old loop sees
    // `_running` true again and goes on delivering alongside the new one.
    _runGeneration++;
    _state.value = StreamState.connecting;
    unawaited(_run(_runGeneration));
  }

  /// Stops the stream for good; a stopped stream does not retry.
  void stop() {
    _running = false;
    _runGeneration++;
    _watchGeneration++;
    _cancelAllWaits();
    final pending = _cancelled;
    _cancelled = null;
    // A stopped attempt cannot hand a half-read frame to a later start.
    _eventId = 0;
    _data.clear();
    // Complete the attempt before changing the state: a reader parked in a
    // transport must be released even when the wrapper unwinds slowly.
    if (pending != null && !pending.isCompleted) pending.complete();
    if (_state.value != StreamState.stopped) {
      _state.value = StreamState.stopped;
    }
  }

  /// The loop: connect, read until the connection ends, back off, repeat.
  Future<void> _run(int generation) async {
    while (_running && generation == _runGeneration) {
      _state.value = StreamState.connecting;
      try {
        await _consume(generation);
      } on Unauthorized {
        // The proxy refused the request, so the page is signed out: nothing a
        // retry does clears that (one-daemon D13), so this is terminal rather
        // than a retry on a timer. An older attempt's refusal is not ours.
        if (!_running || generation != _runGeneration) return;
        stop();
        return;
      } catch (_) {
        // A dropped connection, a refused route, a dead socket: every one is
        // retried below, with backoff. A stale attempt stays stale through
        // the wait; the next loop announces the new connection.
      }
      if (!_running || generation != _runGeneration) return;
      if (_state.value != StreamState.stale) {
        _state.value = StreamState.connecting;
      }
      final backoff = _newWait(_nextBackoff());
      _backoffWait = backoff;
      try {
        await backoff.future;
      } finally {
        if (identical(_backoffWait, backoff)) _backoffWait = null;
      }
      if (!_running || generation != _runGeneration) return;
    }
  }

  /// Reads one connection's lines until it ends.
  ///
  /// The completion future is finished by a line error, EOF, watchdog expiry
  /// or [stop], never by the transport unwinding on its own. The transport's
  /// subscription is cancelled without awaiting its cleanup, so a slow fake
  /// cannot hold a run open after the attempt has ended.
  Future<void> _consume(int generation) async {
    final attempt = ++_attemptGeneration;
    final cancel = Completer<void>();
    _cancelled = cancel;
    final request = Request(
      path: path,
      query: {...query, if (_lastEventId > 0) 'lastEventId': '$_lastEventId'},
      cancelled: cancel.future,
    );

    final attemptDone = Completer<void>();
    var active = true;
    Object? attemptError;
    StreamSubscription<String>? subscription;

    void endAttempt() {
      if (!attemptDone.isCompleted) attemptDone.complete();
    }

    // Registered once, before the stream is listened to: the watchdog and a
    // stop both end this attempt locally, whether or not the read unwinds.
    unawaited(
      cancel.future.then((_) {
        active = false;
        endAttempt();
      }),
    );

    // Armed before subscribing, so silence before the first line is covered.
    _restartWatchdog(attempt, generation, cancel);
    subscription = _transport
        .lines(request)
        .listen(
          (line) {
            if (!active ||
                !_running ||
                attempt != _attemptGeneration ||
                generation != _runGeneration) {
              return;
            }
            _touch(attempt, generation, cancel);
            _parse(line);
          },
          onError: (Object error, StackTrace _) {
            if (!active ||
                attempt != _attemptGeneration ||
                generation != _runGeneration) {
              return;
            }
            attemptError = error;
            active = false;
            endAttempt();
          },
          onDone: () {
            if (!active ||
                attempt != _attemptGeneration ||
                generation != _runGeneration) {
              return;
            }
            active = false;
            endAttempt();
          },
        );

    try {
      await attemptDone.future;
    } finally {
      active = false;
      _watchGeneration++;
      if (identical(_cancelled, cancel)) _cancelled = null;
      if (!cancel.isCompleted) cancel.complete();
      unawaited(subscription.cancel().then((_) {}, onError: (Object _) {}));
      // A half-read frame belongs to this attempt only. A replacement may
      // already own the pending fields, in which case it must keep them.
      if (attempt == _attemptGeneration) {
        _cancelWatchdog(attempt);
        _eventId = 0;
        _data.clear();
      }
    }

    final error = attemptError;
    if (error != null &&
        attempt == _attemptGeneration &&
        generation == _runGeneration &&
        _running) {
      throw error;
    }
  }

  /// Records contact: a line arrived, so the stream is live, and the silence
  /// that makes it stale starts again from now.
  void _touch(int attempt, int generation, Completer<void> cancel) {
    _lastEventAt = _now();
    if (_state.value != StreamState.live) {
      // A line proves the connection works, so the next drop starts at the
      // first delay again, and a stale stream is live once more.
      _backoff = firstBackoff;
      _state.value = StreamState.live;
    }
    _restartWatchdog(attempt, generation, cancel);
  }

  /// Declares the attempt stale when nothing arrives for [staleAfter]. Each
  /// call supersedes the last, so only the newest deadline counts, and only
  /// the attempt and run that armed it may act on its expiry.
  void _restartWatchdog(int attempt, int generation, Completer<void> cancel) {
    final watch = ++_watchGeneration;
    // A heartbeat re-arms the deadline: release the previous production timer
    // instead of leaving it pending until its original duration expires.
    _cancelWatchdog(attempt);
    final pending = _newWait(staleAfter);
    _watchdogWait = pending;
    _watchdogAttempt = attempt;
    unawaited(
      pending.future.then((_) {
        if (identical(_watchdogWait, pending)) {
          _watchdogWait = null;
          _watchdogAttempt = 0;
        }
        if (attempt != _attemptGeneration ||
            generation != _runGeneration ||
            !_running ||
            watch != _watchGeneration) {
          return;
        }
        _state.value = StreamState.stale;
        if (!cancel.isCompleted) cancel.complete();
      }, onError: (Object _) {}),
    );
  }

  /// Reads one server-sent-event line (web/bridge/sse.go writes the frames).
  void _parse(String line) {
    if (line.isEmpty) {
      _flush();
      return;
    }
    if (line.startsWith(':')) {
      // A comment: the bridge's heartbeat. `_touch` has already counted it as
      // contact; a comment carries no id or data.
      return;
    }
    if (line.startsWith('id:')) {
      final id = int.tryParse(line.substring(3).trim());
      if (id != null && id > 0) {
        // Only the pending frame owns this id; the resume cursor advances in
        // [_flush] when the frame is complete.
        _eventId = id;
      }
      return;
    }
    if (line.startsWith('data:')) {
      var value = line.substring(5);
      // One space after the colon is punctuation, not data.
      if (value.startsWith(' ')) value = value.substring(1);
      _data.add(value);
    }
    // Any other field is ignored, as the protocol says.
  }

  /// Ends one event: a blank line. A frame cut off by an attempt ending is
  /// discarded, not pushed into its replacement.
  void _flush() {
    final id = _eventId;
    _eventId = 0;
    if (_data.isEmpty) return;
    final data = _data.join('\n');
    _data.clear();
    if (data == overflowNudge) {
      // The bridge cannot replay from where this client was, so it cannot be
      // resumed from there either: start over and refetch.
      _lastEventId = 0;
      _gaps.add(null);
      return;
    }
    if (id > 0) _lastEventId = id;
    _events.add(StreamEvent(id: id, data: data));
  }

  /// The next retry's delay: [firstBackoff], doubling to [maxBackoff], plus up
  /// to [jitter] of it.
  Duration _nextBackoff() {
    final base = _backoff;
    final doubled = base * 2;
    _backoff = doubled > maxBackoff ? maxBackoff : doubled;
    if (jitter <= 0) return base;
    final factor = 1 + _random.nextDouble() * jitter;
    return Duration(microseconds: (base.inMicroseconds * factor).round());
  }
}

/// A wait owned by the stream. Production waits are timers so a stop can
/// release them; injected waits stay futures owned by a test clock.
abstract class _WaitHandle {
  Future<void> get future;

  void cancel();
}

class _InjectedWaitHandle implements _WaitHandle {
  _InjectedWaitHandle(this.future);

  @override
  final Future<void> future;

  @override
  void cancel() {}
}

class _TimerWaitHandle implements _WaitHandle {
  _TimerWaitHandle(Duration duration) {
    _timer = Timer(duration, () {
      if (!_completer.isCompleted) _completer.complete();
    });
  }

  final Completer<void> _completer = Completer<void>();
  late final Timer _timer;

  @override
  Future<void> get future => _completer.future;

  @override
  void cancel() {
    _timer.cancel();
    if (!_completer.isCompleted) _completer.complete();
  }
}
