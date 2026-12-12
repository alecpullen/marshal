import 'dart:async';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// The native transport against an in-process fake bridge: every request goes
/// down a unix socket, the way the local daemon and each host's own end of its
/// tunnel are reached.
void main() {
  late SocketBridge socket;
  late FakeBridge fake;

  setUp(() async {
    // flutter_test's binding answers every HttpClient with 400 (see
    // flutter_test_config.dart, which initializes it). These tests talk to a
    // fake bridge on this machine, so they want the real client back.
    HttpOverrides.global = null;
    socket = await socketBridge();
    fake = socket.bridge;
  });

  test('unix socket request round trips', () async {
    socket.bridge.reply(
      'GET',
      '/api/daemon',
      const FakeReply(
        200,
        headers: {'content-type': 'application/json'},
        body: '{"version":"0.9.1"}',
      ),
    );

    final response = await socket.transport.send(
      const Request(path: '/api/daemon'),
    );

    expect(response.status, 200);
    expect(response.body, '{"version":"0.9.1"}');
    expect(response.ok, isTrue);
    expect(socket.bridge.requests, hasLength(1));
    expect(socket.bridge.requests.single.method, 'GET');
    expect(socket.bridge.requests.single.uri, '/api/daemon');
  });

  // The fixture dials with no bound so a fake clock can own its timers (see
  // support/sockets.dart); this is the shape the app itself builds, so the
  // default bound reaches a real connection here. A bound short enough to
  // break a working dial would fail, which is what applying it means.
  test('the app’s own connect bound still reaches a live bridge', () async {
    expect(unixConnectTimeout, greaterThan(Duration.zero));
    final transport = unixTransport(socket.socketPath);
    fake.reply(
      'GET',
      '/api/daemon',
      const FakeReply(200, body: '{"version":"0.9.1"}'),
    );

    final response = await transport.send(const Request(path: '/api/daemon'));

    expect(response.status, 200);
    expect(response.body, '{"version":"0.9.1"}');
  });

  test('error body becomes BridgeFailure message', () async {
    fake.reply(
      'POST',
      '/api/agents',
      const FakeReply(500, body: 'the bridge is out of room'),
    );

    final failure = await socket.transport
        .send(
          const Request(
            method: 'POST',
            path: '/api/agents',
            body: {'project': '/home/u/src/marshal'},
          ),
        )
        .then<Object?>((_) => null, onError: (Object error) => error);

    expect(failure, isA<BridgeFailure>());
    final bridgeFailure = failure! as BridgeFailure;
    expect(bridgeFailure.status, 500);
    expect(bridgeFailure.message, contains('out of room'));
    expect(bridgeFailure, isNot(isA<Unauthorized>()));
    // The body the request carried is JSON on the wire.
    expect(fake.requests.single.body, '{"project":"/home/u/src/marshal"}');
  });

  test('a route header reaches the daemon over the unix socket', () async {
    // A conditional write names If-Match on the request, not on the transport,
    // so a transport that dropped it would turn the write unconditional and
    // defeat the stale-save protection the project page advertises
    // (web/bridge/projects.go).
    final settings = await socketBridge('settings.sock');
    settings.bridge.reply(
      'PUT',
      '/api/projects/settings',
      const FakeReply(200, body: '{}'),
    );

    final response = await settings.transport.send(
      const Request(
        method: 'PUT',
        path: '/api/projects/settings',
        headers: {'If-Match': '"0123"'},
      ),
    );

    expect(response.status, 200);
    expect(settings.bridge.requests.single.headers['if-match'], '"0123"');
  });

  test('a route header survives a request that carries a body', () async {
    // The body path sets its own Content-Type after the route's headers; it
    // must not replace them.
    fake.reply(
      'PUT',
      '/api/projects/settings',
      const FakeReply(200, body: '{}'),
    );

    final response = await socket.transport.send(
      const Request(
        method: 'PUT',
        path: '/api/projects/settings',
        body: {'workspace': 'alpha'},
        headers: {'If-Match': '"4567"'},
      ),
    );

    expect(response.status, 200);
    final put = fake.requests.single;
    expect(put.headers['if-match'], '"4567"');
    expect(put.headers['content-type'], contains('application/json'));
  });

  test('lines yields one element per line as they arrive', () async {
    fake.reply('GET', '/api/agents', const FakeReply(200, body: '[]'));
    final frames = fake.stream('GET', '/api/events');
    final lines = StreamIterator(
      socket.transport.lines(const Request(path: '/api/events')),
    );
    addTearDown(lines.cancel);

    // Nothing has ended the body yet, so a transport that buffered the whole
    // answer would never answer these.
    frames.write('id: 1\n');
    frames.write('data: one\n');
    frames.write('\n');

    const wait = Duration(seconds: 5);
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, 'id: 1');
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, 'data: one');
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, '');

    // A clean end finishes the stream rather than failing it.
    await frames.end();
    expect(await lines.moveNext().timeout(wait), isFalse);
  });
}
