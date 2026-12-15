import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/transport.dart';

/// The host registry, held to F1 decision 8: a host's reach follows its fleet
/// stream, an unreachable host is kept with its last contact, and the proxy's
/// refusal is terminal.
void main() {
  late _ScriptedTransport transport;
  late _FakeClock clock;
  late HostRegistry registry;
  late Host host;

  setUp(() async {
    transport = _ScriptedTransport();
    clock = _FakeClock(DateTime.utc(2026, 11, 17, 4));
    registry = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'local',
          kind: HostKind.local,
          client: BridgeClient(transport),
        ),
      ],
      // The stream a host follows, with this test's clock and connection. The
      // staleness window is named because this test advances the clock over it.
      fleetFor: (client) => EventStream(
        transport,
        '/api/events',
        now: clock.now,
        wait: clock.wait,
        jitter: 0,
        staleAfter: const Duration(seconds: 10),
      ),
    );
    addTearDown(registry.dispose);
    await registry.discover();
    host = registry.hosts.single;
  });

  test('a host keeps the relay it was found through', () async {
    // A spec that names a relay is reached through that host: the registry
    // keeps the name, so a screen can say where the host is reached (D23).
    final relayed = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'laptop',
          kind: HostKind.server,
          client: BridgeClient(transport),
          via: 'hub',
        ),
      ],
      fleetFor: (client) => EventStream(
        transport,
        '/api/events',
        now: clock.now,
        wait: clock.wait,
        jitter: 0,
      ),
    );
    addTearDown(relayed.dispose);
    await relayed.discover();

    expect(relayed.hosts.single.via, 'hub');
    expect(
      host.via,
      isNull,
      reason: 'a host discovery found directly is reached on its own',
    );
  });

  test("a host keeps its spec's destination", () async {
    // A host the daemon reaches over ssh keeps the destination it was found
    // with, so a screen can say where it is reached (one-daemon D9).
    final overSsh = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'box',
          kind: HostKind.server,
          destination: 'me@box',
          client: BridgeClient(transport),
        ),
      ],
      fleetFor: (client) => EventStream(
        transport,
        '/api/events',
        now: clock.now,
        wait: clock.wait,
        jitter: 0,
      ),
    );
    addTearDown(overSsh.dispose);
    await overSsh.discover();

    expect(overSsh.hosts.single.destination, 'me@box');
    expect(
      host.destination,
      isNull,
      reason: 'the local daemon is reached here, over no ssh destination',
    );
  });

  test('a stopped daemon becomes stale then unreachable', () async {
    await pumpEventQueue();
    expect(host.reach, HostReach.connecting);
    expect(host.lastContact, isNull);

    // The daemon answers: a heartbeat is contact.
    send(transport.last, ': hb\n\n');
    await pumpEventQueue();
    expect(host.reach, HostReach.live);
    expect(host.lastContact, clock.now());

    // Then it goes quiet for the whole stale window.
    clock.advance(const Duration(seconds: 10));
    await pumpEventQueue();
    expect(host.reach, HostReach.stale);

    // The watchdog has already ended that connection. The host stays stale
    // through backoff, keeps the time it was last seen, and only reads
    // unreachable when the retry actually starts.
    await transport.last.close();
    await pumpEventQueue();
    expect(host.reach, HostReach.stale);
    expect(host.lastContact, clock.now().subtract(const Duration(seconds: 10)));

    clock.advance(const Duration(milliseconds: 500));
    await pumpEventQueue();
    expect(transport.requests, hasLength(2));
    expect(host.reach, HostReach.unreachable);
  });

  test('a returning daemon becomes live', () async {
    send(transport.last, ': hb\n\n');
    await pumpEventQueue();
    await transport.last.close();
    await pumpEventQueue();
    expect(host.reach, HostReach.unreachable);

    // The retry goes out after the first backoff, and the daemon answers.
    clock.advance(const Duration(milliseconds: 500));
    await pumpEventQueue();
    expect(transport.requests, hasLength(2));
    send(transport.last, ': hb\n\n');
    await pumpEventQueue();
    expect(host.reach, HostReach.live);
  });

  test('an unreachable host is kept', () async {
    send(transport.last, ': hb\n\n');
    await pumpEventQueue();
    await transport.last.close();
    await pumpEventQueue();
    expect(host.reach, HostReach.unreachable);
    final contact = host.lastContact;
    expect(contact, isNotNull);

    // Discovery runs again: the host is already known, so it is neither
    // duplicated nor forgotten for being down.
    await registry.discover();
    await pumpEventQueue();
    expect(registry.hosts, hasLength(1));
    expect(identical(registry.hosts.single, host), isTrue);
    expect(host.reach, HostReach.unreachable);
    expect(host.lastContact, contact);
  });

  test('a proxy refusal marks the host unauthorized', () async {
    await pumpEventQueue();
    transport.last.addError(Unauthorized());
    await pumpEventQueue();

    expect(host.reach, HostReach.unauthorized);
    expect(
      transport.requests,
      hasLength(1),
      reason: 'a refused request is never retried: a reload clears it (D13)',
    );
  });

  test('forget stops and drops a host', () async {
    var notified = 0;
    registry.addListener(() => notified++);
    // A name this fleet does not list is nothing to forget.
    registry.forget('nope');
    await pumpEventQueue();
    expect(registry.hosts, hasLength(1));
    expect(notified, 0);

    // The connection dies, so the stream is waiting to retry when the host is
    // forgotten.
    await transport.last.close();
    await pumpEventQueue();
    final requests = transport.requests.length;

    registry.forget('local');
    await pumpEventQueue();

    expect(registry.hosts, isEmpty);
    expect(notified, 1, reason: 'whatever lists the hosts is told');
    // Nothing is retried for a host the app has forgotten, however far the
    // clock runs on.
    clock.advance(const Duration(minutes: 5));
    await pumpEventQueue();
    expect(
      transport.requests,
      hasLength(requests),
      reason: 'a forgotten host is not retried',
    );
  });

  test('leaving run here drops what a daemon found, and keeps addresses', () async {
    // Choosing *connect* says this machine runs no daemon (native apps D3), so
    // a host reached down its socket is not one the app can reach: it goes,
    // while an address the person added is reached on its own and stays.
    final mixed = HostRegistry(
      discovery: () async => [
        HostSpec(
          name: 'local',
          kind: HostKind.local,
          client: BridgeClient(transport),
        ),
        HostSpec(
          name: 'laptop',
          kind: HostKind.server,
          destination: 'alec@laptop',
          client: BridgeClient(transport),
        ),
        HostSpec(
          name: 'strix',
          kind: HostKind.server,
          url: Uri.parse('https://box.tailnet.ts.net'),
          client: BridgeClient(transport),
        ),
      ],
      fleetFor: (client) => EventStream(
        transport,
        '/api/events',
        now: clock.now,
        wait: clock.wait,
        jitter: 0,
      ),
    );
    addTearDown(mixed.dispose);
    await mixed.discover();
    expect(mixed.hosts, hasLength(3));

    var notified = 0;
    mixed.addListener(() => notified++);
    mixed.forgetDaemonHosts();

    expect(mixed.hosts.map((host) => host.name), [
      'strix',
    ], reason: 'the daemon and its tunnelled hosts go; the address stays');
    expect(notified, 1, reason: 'whatever lists the hosts is told');

    // Nothing a daemon found is left, so a second pass is silent.
    mixed.forgetDaemonHosts();
    expect(notified, 1);
  });

  test('a reconnect dials the stream again', () async {
    // An app that was in the background has had its connection dropped under
    // it: the stream is stopped and started, so it dials at once rather than
    // waiting out a backoff on a socket the platform already closed (native
    // apps 3, task 2).
    await transport.last.close();
    await pumpEventQueue();
    final before = transport.requests.length;

    host.reconnect();
    await pumpEventQueue();

    expect(
      transport.requests,
      hasLength(before + 1),
      reason: 'one new connection, and still one stream',
    );
  });
}

/// Feeds one server-sent-event frame the way a transport delivers it: one
/// element per line, and no trailing empty element for the final newline.
void send(StreamController<String> connection, String frame) {
  final lines = frame.split('\n');
  if (lines.isNotEmpty && lines.last.isEmpty) {
    lines.removeLast();
  }
  for (final line in lines) {
    connection.add(line);
  }
}

/// A [Transport] whose every connection is a stream the test writes to.
class _ScriptedTransport implements Transport {
  final requests = <Request>[];
  final connections = <StreamController<String>>[];

  StreamController<String> get last => connections.last;

  @override
  Future<Response> send(Request request) async =>
      const Response(status: 200, body: '{}');

  @override
  Stream<String> lines(Request request) {
    requests.add(request);
    final connection = StreamController<String>();
    connections.add(connection);
    return connection.stream;
  }
}

/// A clock a test advances, so a backoff or a stale deadline passes at once.
class _FakeClock {
  _FakeClock(this._now);

  DateTime _now;
  final _pending = <_Wait>[];

  DateTime now() => _now;

  Future<void> wait(Duration duration) {
    final wait = _Wait(_now.add(duration), Completer<void>());
    _pending.add(wait);
    return wait.completer.future;
  }

  /// Moves time on, completing every wait that is now due.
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
