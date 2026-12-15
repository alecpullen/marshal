import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';

/// The address transport against a server on this machine: a daemon a proxy
/// publishes, reached as a browser reaches it — over its own address, with no
/// credential of its own (native apps D1, D2).
///
/// The server is a real [HttpServer] because the two things this transport owes
/// a caller are wire facts: a body is JSON, and a stream's lines arrive as they
/// are written rather than when the body ends.
void main() {
  setUp(() {
    // flutter_test's binding answers every HttpClient request with 400 (see
    // flutter_test_config.dart). These tests talk to a server this process
    // starts, so they want the real client back.
    HttpOverrides.global = null;
  });

  late HttpServer server;
  late Uri base;

  /// Starts a server answering with [handle], on a port this machine holds.
  Future<void> serve(
    FutureOr<void> Function(HttpRequest request) handle,
  ) async {
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(() => server.close(force: true));
    server.listen((request) async {
      try {
        await handle(request);
      } on Object {
        // A test's own failure, reported by the expectations, not by an
        // unhandled error in the server's zone.
      }
    });
    base = Uri.parse('http://127.0.0.1:${server.port}');
  }

  test('a request and its JSON body reach the address', () async {
    late String method;
    late String path;
    late String query;
    late String contentType;
    late String body;
    await serve((request) async {
      method = request.method;
      path = request.uri.path;
      query = request.uri.query;
      contentType = request.headers.contentType?.mimeType ?? '';
      body = await utf8.decodeStream(request);
      request.response.headers.contentType = ContentType.json;
      request.response.write('{"agents":[]}');
      await request.response.close();
    });

    final response = await httpsTransport(base).send(
      const Request(
        method: 'POST',
        path: '/api/projects',
        query: {'root': '/home/u/a'},
        body: {'project': '/home/u/a'},
      ),
    );

    expect(method, 'POST');
    expect(path, '/api/projects');
    expect(query, 'root=%2Fhome%2Fu%2Fa');
    expect(contentType, 'application/json');
    expect(jsonDecode(body), {'project': '/home/u/a'});
    expect(response.status, 200);
    expect(response.body, '{"agents":[]}');
  });

  test('a route header survives the body being written', () async {
    // A conditional write names If-Match on the request; a transport that
    // dropped it would turn the write unconditional.
    late String ifMatch;
    late String contentType;
    await serve((request) async {
      ifMatch = request.headers.value('if-match') ?? '';
      contentType = request.headers.contentType?.mimeType ?? '';
      request.response.write('{}');
      await request.response.close();
    });

    await httpsTransport(base).send(
      const Request(
        method: 'PUT',
        path: '/api/projects/settings',
        body: {'workspace': 'alpha'},
        headers: {'If-Match': '"0123"'},
      ),
    );

    expect(ifMatch, '"0123"');
    expect(contentType, 'application/json');
  });

  test('lines yields one element per line as it arrives', () async {
    final frames = Completer<HttpResponse>();
    await serve((request) async {
      final response = request.response;
      response.bufferOutput = false;
      response.headers.contentType = ContentType('text', 'event-stream');
      frames.complete(response);
    });

    final lines = StreamIterator(
      httpsTransport(base).lines(const Request(path: '/api/events')),
    );
    addTearDown(lines.cancel);

    // The read starts the request: a StreamIterator opens nothing until its
    // first moveNext, and the server has nothing to answer before that.
    final first = lines.moveNext();

    final response = await frames.future;
    response.write('id: 1\n');
    response.write('data: one\n');
    await response.flush();

    const wait = Duration(seconds: 5);
    // Nothing has ended the body, so a transport that buffered the whole
    // answer would never answer these.
    expect(await first.timeout(wait), isTrue);
    expect(lines.current, 'id: 1');
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, 'data: one');

    response.write('\n');
    await response.flush();
    expect(await lines.moveNext().timeout(wait), isTrue);
    expect(lines.current, isEmpty);

    await response.close();
    expect(await lines.moveNext().timeout(wait), isFalse);
  });

  test('a non-2xx answer is the failure the other transports raise', () async {
    await serve((request) async {
      request.response.statusCode = 500;
      request.response.write('the bridge is out of room');
      await request.response.close();
    });

    final failure = await httpsTransport(base)
        .send(const Request(path: '/api/agents'))
        .then<Object?>((_) => null, onError: (Object error) => error);

    expect(failure, isA<BridgeFailure>());
    expect((failure! as BridgeFailure).status, 500);
    expect((failure as BridgeFailure).message, 'the bridge is out of room');
  });

  test('a 401 is Unauthorized, and a 304 is an answer', () async {
    var status = 401;
    await serve((request) async {
      request.response.statusCode = status;
      if (status == 304) {
        request.response.headers.set('etag', 'W/"v1"');
      } else {
        request.response.write('the proxy refused the request');
      }
      await request.response.close();
    });

    await expectLater(
      httpsTransport(base).send(const Request(path: '/api/agents')),
      throwsA(isA<Unauthorized>()),
    );

    status = 304;
    final response = await httpsTransport(base).send(
      const Request(
        path: '/api/factory/items',
        headers: {'If-None-Match': 'W/"v1"'},
      ),
    );
    expect(response.notModified, isTrue);
    expect(response.body, isEmpty);
  });

  test(
    'a redirect is the sign-in this app cannot do, and is not followed',
    () async {
      var requests = 0;
      await serve((request) async {
        requests++;
        request.response.statusCode = 302;
        request.response.headers.set(
          'location',
          'https://authentik.example.com/outpost.goauthentik.io/start',
        );
        request.response.write('<html>sign in</html>');
        await request.response.close();
      });

      final failure = await httpsTransport(base)
          .send(const Request(path: '/api/daemon'))
          .then<Object?>((_) => null, onError: (Object error) => error);

      expect(failure, isA<SignInRequired>());
      expect(
        failure,
        isA<Unauthorized>(),
        reason: 'it is the terminal refusal a browser reads its redirect as',
      );
      final signIn = failure! as SignInRequired;
      expect(signIn.message, contains('asks for a browser sign-in'));
      expect(
        signIn.message,
        contains('this app cannot do yet'),
        reason: 'the words say what is missing, not that the daemon is down',
      );
      expect(
        signIn.location,
        Uri.parse('https://authentik.example.com/outpost.goauthentik.io/start'),
        reason: 'where it was sent is kept for a reader',
      );
      expect(
        requests,
        1,
        reason:
            'the sign-in page is never fetched: this app shows no login page',
      );
      await expectLater(
        httpsTransport(base).lines(const Request(path: '/api/events')),
        emitsError(isA<SignInRequired>()),
      );
    },
  );

  test(
    'a certificate this device refuses is unreachable, not a sign-out',
    () async {
      // A server speaking plain HTTP under an https: address: the TLS handshake
      // fails, which is what a self-signed or expired certificate does to this
      // client. It is nothing answering — every retry fails the same way — and
      // never a sign-out, which would tell a reader to reload a page.
      await serve((request) async {
        request.response.write('{}');
        await request.response.close();
      });
      final address = base.replace(scheme: 'https');

      final failure = await httpsTransport(address)
          .send(const Request(path: '/api/daemon'))
          .then<Object?>((_) => null, onError: (Object error) => error);

      expect(failure, isA<CertificateProblem>());
      expect(failure, isA<BridgeUnreachable>());
      expect(
        failure,
        isNot(isA<Unauthorized>()),
        reason: 'a refused certificate is not a signed-out app',
      );
      expect(
        (failure! as CertificateProblem).reason,
        isNotEmpty,
        reason: 'what the platform said about the certificate is kept',
      );
    },
  );

  test('a connection that drops after the headers is unreachable', () async {
    // The answer's headers arrive and the body never finishes: the server
    // promises 4096 bytes, writes a fragment, and the connection goes away. A
    // request that got headers is not an answer — the same nothing-answered
    // the browser transport reports for a body it could not read. It must not
    // be the engine's own words: a form branches on the typed failures and
    // would otherwise print a `SocketException`/`HttpException` at a reader.
    //
    // A raw socket, because this is a wire fact: an [HttpServer] would rather
    // finish the body it promised than abandon it.
    final raw = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(raw.close);
    raw.listen((socket) async {
      socket.write(
        'HTTP/1.1 200 OK\r\n'
        'Content-Type: application/json\r\n'
        'Content-Length: 4096\r\n'
        '\r\n'
        '{"version":',
      );
      await socket.flush();
      socket.destroy();
    });

    final failure =
        await httpsTransport(Uri.parse('http://127.0.0.1:${raw.port}'))
            .send(const Request(path: '/api/daemon'))
            .then<Object?>((_) => null, onError: (Object error) => error);

    expect(failure, isA<BridgeUnreachable>());
    expect(
      failure,
      isNot(isA<BridgeFailure>()),
      reason: 'a dropped connection is not an HTTP answer',
    );
    expect(
      failure,
      isNot(isA<CertificateProblem>()),
      reason: 'the certificate was accepted; the body was cut off',
    );
  });

  test('a dropped stream reconnects and delivers what follows', () async {
    // The event stream the fleet rows follow, over this transport: the first
    // connection ends after one event, and the reconnect carries the next. It
    // is how a host that stops answering is noticed and then read again
    // (host.dart maps the stream's state).
    var connections = 0;
    await serve((request) async {
      final nth = ++connections;
      final response = request.response;
      response.bufferOutput = false;
      response.headers.contentType = ContentType('text', 'event-stream');
      response.write('id: $nth\ndata: event-$nth\n\n');
      await response.flush();
      if (nth > 1) return;
      await response.close();
    });

    final stream = EventStream(
      httpsTransport(base),
      '/api/events',
      firstBackoff: Duration.zero,
      jitter: 0,
    );
    addTearDown(stream.stop);
    final events = <String>[];
    final got = Completer<void>();
    stream.events.listen((event) {
      events.add(event.data);
      if (events.length == 2 && !got.isCompleted) got.complete();
    });
    stream.start();

    await got.future.timeout(const Duration(seconds: 5));
    expect(events, ['event-1', 'event-2']);
    expect(connections, greaterThanOrEqualTo(2));
    expect(stream.lastEventAt, isNotNull);
  });
}
