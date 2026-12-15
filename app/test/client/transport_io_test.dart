import 'dart:async';
import 'dart:convert';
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

  test('a 304 to a named validator is an answer, not a failure', () async {
    fake.reply('GET', '/api/factory/items', const FakeReply(304));

    final response = await socket.transport.send(
      const Request(
        path: '/api/factory/items',
        query: {'view': 'summary'},
        headers: {'If-None-Match': 'W/"v1"'},
      ),
    );

    expect(response.notModified, isTrue);
    expect(response.ok, isFalse);
    expect(response.body, isEmpty);
    expect(fake.requests.single.headers['if-none-match'], 'W/"v1"');
    expect(fake.requests.single.uri, '/api/factory/items?view=summary');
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

  test('cancelling before the answer closes the peer connection', () async {
    // The peer writes no response at all: cancellation has to stop the
    // pending request, and the peer has to see the connection close.
    final server = await _PendingServer.start();
    final cancelled = Completer<void>();
    final lines = StreamIterator(
      server.transport.lines(
        Request(path: '/api/events', cancelled: cancelled.future),
      ),
    );
    addTearDown(lines.cancel);

    final pending = _endOf(lines);
    await server.connected.future.timeout(const Duration(seconds: 5));
    cancelled.complete();
    expect(await pending.timeout(const Duration(seconds: 5)), isNot('line'));
    await server.closed.future.timeout(const Duration(seconds: 5));
  });

  test('cancelling a pending body read closes the peer connection', () async {
    // Headers and one frame arrive; the next read is held open. Cancelling
    // then must end that read without the peer closing first.
    final server = await _PendingServer.start(sendHeaders: true);
    final cancelled = Completer<void>();
    final lines = StreamIterator(
      server.transport.lines(
        Request(path: '/api/events', cancelled: cancelled.future),
      ),
    );
    addTearDown(lines.cancel);

    const wait = Duration(seconds: 5);
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, 'data: still here');

    final pending = _endOf(lines);
    cancelled.complete();
    expect(await pending.timeout(wait), isNot('line'));
    await server.closed.future.timeout(wait);
  });
}

/// The result of waiting for a line that never came: either the stream ends,
/// or it fails because the client tore down its own connection.
Future<Object?> _endOf(StreamIterator<String> lines) =>
    lines.moveNext().then<Object?>((hasNext) {
      return hasNext ? 'line' : 'done';
    }, onError: (Object error, StackTrace _) => error);

/// A raw HTTP peer on a disposable unix socket that can hold a response open
/// and report when the client closes the connection.
class _PendingServer {
  _PendingServer._(this.socketPath, this.sendHeaders);

  final String socketPath;
  final bool sendHeaders;
  final Completer<void> connected = Completer<void>();
  final Completer<void> closed = Completer<void>();

  Socket? _peer;
  var _sent = false;

  Transport get transport => unixTransport(socketPath);

  static Future<_PendingServer> start({bool sendHeaders = false}) async {
    final path = '${socketDir().path}/pending.sock';
    final server = await ServerSocket.bind(
      InternetAddress(path, type: InternetAddressType.unix),
      0,
    );
    final fixture = _PendingServer._(path, sendHeaders);
    server.listen((socket) {
      fixture._peer = socket;
      var request = '';
      socket.listen(
        (data) {
          request += utf8.decode(data, allowMalformed: true);
          if (!request.contains('\r\n\r\n')) return;
          if (!fixture.connected.isCompleted) fixture.connected.complete();
          if (sendHeaders && !fixture._sent) {
            fixture._sent = true;
            // Chunked encoding keeps the body open after the headers and the
            // first frame are flushed to the client.
            socket.add(
              utf8.encode(
                'HTTP/1.1 200 OK\r\n'
                'Content-Type: text/event-stream\r\n'
                'Transfer-Encoding: chunked\r\n'
                '\r\n'
                '11\r\n'
                'data: still here\n'
                '\r\n',
              ),
            );
          }
        },
        onDone: () {
          if (!fixture.closed.isCompleted) fixture.closed.complete();
        },
        onError: (Object _) {
          if (!fixture.closed.isCompleted) fixture.closed.complete();
        },
      );
    });
    addTearDown(() async {
      fixture._peer?.destroy();
      await server.close();
    });
    return fixture;
  }
}
