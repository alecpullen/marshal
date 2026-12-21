import 'dart:async';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';

/// The fleet stream, held to F1 decision 7: the parse, the resume, the
/// backoff, staleness, the terminal 401 and the replay gap.
///
/// Time is a [FakeClock] and the connection is a [ScriptedTransport], so no
/// test sleeps and none touches a socket.
void main() {
  late ScriptedTransport transport;
  late FakeClock clock;
  late EventStream stream;
  late List<StreamEvent> events;
  late List<void> gaps;

  setUp(() {
    transport = ScriptedTransport();
    clock = FakeClock(DateTime.utc(2026, 11, 17, 4));
    events = [];
    gaps = [];
    stream = EventStream(
      transport,
      '/api/events',
      now: clock.now,
      wait: clock.wait,
      jitter: 0,
      // The window this test advances the clock over, named rather than
      // inherited: the production default outlasts the bridge's 25s heartbeat.
      staleAfter: const Duration(seconds: 10),
    );
    stream.events.listen(events.add);
    stream.gaps.listen(gaps.add);
  });

  tearDown(() => stream.stop());

  /// Lets the stream's microtasks settle after a line, a clock advance or a
  /// transport event.
  Future<void> settle() => pumpEventQueue();

  test('parses multi-line data', () async {
    stream.start();
    await settle();
    expect(stream.state.value, StreamState.connecting);

    // A heartbeat first: contact, but no event.
    send(transport.last, ': hb\n\n');
    await settle();
    expect(events, isEmpty, reason: 'a heartbeat is not an event');
    expect(stream.state.value, StreamState.live);
    expect(stream.lastEventAt, clock.now());

    send(transport.last, 'id: 3\ndata: one\ndata: two\n\n');
    await settle();

    expect(events, hasLength(1));
    expect(events.single.id, 3);
    expect(events.single.data, 'one\ntwo');
    expect(stream.state.value, StreamState.live);
    expect(stream.lastEventAt, clock.now());
  });

  test('resumes from the last complete event', () async {
    stream.start();
    await settle();
    expect(transport.requests, hasLength(1));
    expect(transport.requests.single.query, isNot(contains('lastEventId')));

    send(transport.last, 'id: 7\ndata: {"kind":"activity"}\n\n');
    await settle();
    await transport.last.close();
    await settle();

    // The drop starts the backoff; the retry carries the id it reached.
    expect(clock.waits.last, const Duration(milliseconds: 500));
    clock.advance(const Duration(milliseconds: 500));
    await settle();

    expect(transport.requests, hasLength(2));
    expect(transport.requests.last.query['lastEventId'], '7');
  });

  test('backs off and caps', () async {
    stream.start();
    await settle();

    // 500 ms, doubling, to 30 s, and no further.
    const want = [
      Duration(milliseconds: 500),
      Duration(seconds: 1),
      Duration(seconds: 2),
      Duration(seconds: 4),
      Duration(seconds: 8),
      Duration(seconds: 16),
      Duration(seconds: 30),
      Duration(seconds: 30),
    ];
    for (final delay in want) {
      await transport.last.close();
      await settle();
      expect(clock.waits.last, delay, reason: 'the retry after a drop');
      clock.advance(delay);
      await settle();
    }
    expect(transport.requests, hasLength(want.length + 1));
  });

  test('contact resets the backoff', () async {
    stream.start();
    await settle();

    await transport.last.close();
    await settle();
    clock.advance(const Duration(milliseconds: 500));
    await settle();
    await transport.last.close();
    await settle();
    expect(clock.waits.last, const Duration(seconds: 1));
    clock.advance(const Duration(seconds: 1));
    await settle();

    // A heartbeat is contact, so the next drop is back at the first delay.
    send(transport.last, ': hb\n\n');
    await settle();
    expect(stream.state.value, StreamState.live);
    await transport.last.close();
    await settle();
    expect(clock.waits.last, const Duration(milliseconds: 500));
  });

  test('retries after silence before the first line', () async {
    stream.start();
    await settle();
    expect(transport.requests, hasLength(1));
    expect(transport.cancellations, isEmpty);
    expect(stream.lastEventAt, isNull);

    clock.advance(const Duration(seconds: 10));
    await settle();
    expect(stream.state.value, StreamState.stale);
    expect(transport.cancellations, hasLength(1));
    expect(transport.cancellations.single, same(transport.requests.first));
    expect(clock.waits.last, const Duration(milliseconds: 500));
    // Staleness survives the backoff: the retry announces itself only when it
    // actually starts.
    expect(stream.state.value, StreamState.stale);

    clock.advance(const Duration(milliseconds: 500));
    await settle();
    expect(transport.requests, hasLength(2));
    expect(transport.requests.last.query, isNot(contains('lastEventId')));
    expect(stream.state.value, StreamState.connecting);
  });

  test('retries after silence following a heartbeat', () async {
    stream.start();
    await settle();
    send(transport.last, ': hb\n\n');
    await settle();
    expect(stream.state.value, StreamState.live);

    clock.advance(const Duration(seconds: 10));
    await settle();
    expect(stream.state.value, StreamState.stale);
    expect(transport.cancellations, hasLength(1));
    expect(clock.waits.last, const Duration(milliseconds: 500));

    clock.advance(const Duration(milliseconds: 500));
    await settle();
    expect(transport.requests, hasLength(2));
    expect(transport.requests.last.query, isNot(contains('lastEventId')));
  });

  test('a heartbeat before the deadline restarts the watchdog', () async {
    stream.start();
    await settle();
    send(transport.last, ': hb\n\n');
    await settle();

    clock.advance(const Duration(seconds: 9));
    await settle();
    expect(stream.state.value, StreamState.live);
    expect(transport.requests, hasLength(1));

    send(transport.last, ': hb\n\n');
    await settle();
    expect(stream.lastEventAt, clock.now());

    // The deadline from the first heartbeat has passed; the new one has not.
    clock.advance(const Duration(seconds: 1));
    await settle();
    expect(stream.state.value, StreamState.live);
    expect(transport.cancellations, isEmpty);
    expect(transport.requests, hasLength(1));

    clock.advance(const Duration(seconds: 9));
    await settle();
    expect(stream.state.value, StreamState.stale);
    expect(transport.cancellations, hasLength(1));
  });

  test('reconnects after a truncated event', () async {
    stream.start();
    await settle();

    // An id and a data line without a blank line are not an event: neither
    // the payload nor the id belongs to the next attempt.
    send(transport.last, 'id: 7\ndata: half');
    await settle();
    expect(events, isEmpty);
    expect(stream.state.value, StreamState.live);

    clock.advance(const Duration(seconds: 10));
    await settle();
    expect(stream.state.value, StreamState.stale);
    expect(events, isEmpty);
    expect(transport.cancellations, hasLength(1));

    clock.advance(const Duration(milliseconds: 500));
    await settle();
    expect(transport.requests, hasLength(2));
    expect(transport.requests.last.query, isNot(contains('lastEventId')));

    send(transport.last, 'data: whole\n\n');
    await settle();
    expect(events, hasLength(1));
    expect(events.single.id, 0);
    expect(events.single.data, 'whole');
    expect(events.single.data, isNot(contains('half')));
  });

  test('EOF mid-frame discards the pending event', () async {
    stream.start();
    await settle();
    send(transport.last, 'id: 9\ndata: partial');
    await settle();
    expect(events, isEmpty);

    await transport.last.close();
    await settle();
    expect(events, isEmpty);
    expect(clock.waits.last, const Duration(milliseconds: 500));

    clock.advance(const Duration(milliseconds: 500));
    await settle();
    expect(transport.requests, hasLength(2));
    expect(transport.requests.last.query, isNot(contains('lastEventId')));

    send(transport.last, 'data: fresh\n\n');
    await settle();
    expect(events, hasLength(1));
    expect(events.single.id, 0);
    expect(events.single.data, 'fresh');
  });

  test('stop cancels the watchdog timer', () async {
    // The production wait uses a real timer, not this test's clock. A stream
    // that is stopped before its silence window must leave no timer behind.
    final production = EventStream(transport, '/api/events', jitter: 0);
    addTearDown(production.stop);
    production.start();
    await settle();
    expect(production.state.value, StreamState.connecting);

    production.stop();
    await settle();
    expect(production.state.value, StreamState.stopped);
    expect(transport.cancellations, hasLength(1));
  });

  test('stop while stalled does not retry', () async {
    stream.start();
    await settle();
    final attempt = transport.requests.single;

    stream.stop();
    await settle();
    expect(stream.state.value, StreamState.stopped);
    expect(transport.cancellations, hasLength(1));
    expect(transport.cancellations.single, same(attempt));

    clock.advance(const Duration(seconds: 10));
    clock.advance(const Duration(seconds: 1));
    await settle();
    expect(transport.requests, hasLength(1));
    expect(stream.state.value, StreamState.stopped);
    expect(clock.waits, hasLength(1), reason: 'no retry wait follows a stop');
  });

  test('stop/start while an old attempt unwinds keeps the new frame', () async {
    // The old reader is deliberately left unwinding: local completion, not a
    // prompt transport close, must end the attempt.
    transport.closeOnCancel = false;
    stream.start();
    await settle();
    final old = transport.last;
    final oldRequest = transport.requests.single;
    send(old, 'id: 4\ndata: old');
    await settle();
    expect(events, isEmpty);

    stream.stop();
    stream.start();
    await settle();
    expect(transport.requests, hasLength(2));
    expect(transport.cancellations, hasLength(1));
    expect(transport.cancellations.single, same(oldRequest));
    expect(transport.last, isNot(same(old)));

    send(transport.last, 'id: 5\ndata: new\n\n');
    await settle();
    expect(events, hasLength(1));
    expect(events.single.id, 5);
    expect(events.single.data, 'new');

    // The stale reader's late bytes cannot join the replacement's frame.
    old.add('data: late');
    await settle();
    expect(events, hasLength(1));
  });

  test(
    'an unauthorized answer from the current attempt stops at once',
    () async {
      stream.start();
      await settle();
      final attempt = transport.requests.single;

      transport.last.addError(Unauthorized());
      await settle();
      expect(stream.state.value, StreamState.stopped);
      expect(transport.requests, hasLength(1));
      expect(transport.cancellations, hasLength(1));
      expect(transport.cancellations.single, same(attempt));
      expect(
        clock.waits.where((d) => d == const Duration(milliseconds: 500)),
        isEmpty,
        reason: 'a 401 is not followed by a retry',
      );
    },
  );

  test('an old attempt\'s late error cannot stop a replacement run', () async {
    stream.start();
    await settle();
    final old = transport.last;

    stream.stop();
    stream.start();
    // Delivered before the old subscription finishes unwinding: its guard
    // must ignore a 401 that does not belong to the current attempt.
    old.addError(Unauthorized());
    await settle();

    expect(stream.state.value, isNot(StreamState.stopped));
    expect(transport.requests, hasLength(2));
    send(transport.last, ': hb\n\n');
    await settle();
    expect(stream.state.value, StreamState.live);
    expect(transport.requests, hasLength(2));
  });

  test('reports a replay gap', () async {
    stream.start();
    await settle();
    send(transport.last, 'id: 5\ndata: {"kind":"activity"}\n\n');
    await settle();
    expect(gaps, isEmpty);

    // The bridge cannot replay from 5: it nudges the client to refetch.
    send(transport.last, 'data: {"type":"replay_overflow"}\n\n');
    await settle();
    expect(gaps, hasLength(1));
    expect(events, hasLength(1), reason: 'the nudge is not an event');

    // The remembered id is reset, so the retry starts from the beginning.
    await transport.last.close();
    await settle();
    clock.advance(const Duration(milliseconds: 500));
    await settle();
    expect(transport.requests.last.query, isNot(contains('lastEventId')));
  });

  // The production watchdog is a real timer, not the injected clock. Stopping
  // a stream that has not said anything must release that timer with the read.
  test('stop cancels the production watchdog timer', () {
    fakeAsync((async) {
      final localTransport = ScriptedTransport();
      final localStream = EventStream(localTransport, '/api/events', jitter: 0);
      localStream.start();
      async.flushMicrotasks();
      expect(async.pendingTimers, hasLength(1));

      localStream.stop();
      async.flushMicrotasks();
      expect(async.pendingTimers, isEmpty);
      expect(localStream.state.value, StreamState.stopped);
    });
  });
}

/// Feeds one server-sent-event frame to a scripted connection the way a
/// transport delivers it: one element per line, and no trailing empty element
/// for the frame's final newline.
void send(StreamController<String> connection, String frame) {
  final lines = frame.split('\n');
  if (lines.isNotEmpty && lines.last.isEmpty) {
    lines.removeLast();
  }
  for (final line in lines) {
    connection.add(line);
  }
}

/// A [Transport] whose every connection is a stream the test writes to. A
/// cancellation ends that connection without needing test-written data.
class ScriptedTransport implements Transport {
  /// One request per connection attempted, in order.
  final requests = <Request>[];

  final connections = <StreamController<String>>[];

  /// The requests whose cancellation was observed, in order.
  final cancellations = <Request>[];

  /// Whether cancellation closes the scripted connection. A test that leaves
  /// an old reader unwinding can turn this off.
  bool closeOnCancel = true;

  /// The newest connection.
  StreamController<String> get last => connections.last;

  @override
  Future<Response> send(Request request) =>
      throw UnimplementedError('ScriptedTransport has no send');

  @override
  Stream<String> lines(Request request) {
    requests.add(request);
    final connection = StreamController<String>();
    connections.add(connection);
    final cancellation = request.cancelled;
    if (cancellation != null) {
      unawaited(
        cancellation.then((_) {
          cancellations.add(request);
          if (closeOnCancel && !connection.isClosed) connection.close();
        }),
      );
    }
    return connection.stream;
  }
}

/// A clock a test advances, so a backoff or a stale deadline passes at once.
class FakeClock {
  FakeClock(this._now);

  DateTime _now;

  /// The durations every wait asked for, in order.
  final waits = <Duration>[];

  final _pending = <_Wait>[];

  DateTime now() => _now;

  Future<void> wait(Duration duration) {
    waits.add(duration);
    final wait = _Wait(_now.add(duration), Completer<void>());
    _pending.add(wait);
    return wait.completer.future;
  }

  /// Moves time on, completing every wait that is now due and letting the
  /// stream run until it waits again.
  void advance(Duration duration) {
    _now = _now.add(duration);
    final due = [
      for (final wait in _pending)
        if (!wait.deadline.isAfter(_now)) wait,
    ];
    due.sort((a, b) => a.deadline.compareTo(b.deadline));
    for (final wait in due) {
      _pending.remove(wait);
      wait.completer.complete();
    }
  }
}

class _Wait {
  _Wait(this.deadline, this.completer);

  final DateTime deadline;
  final Completer<void> completer;
}
