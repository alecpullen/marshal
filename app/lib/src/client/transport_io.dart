import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'transport.dart';

// A native build reaches a daemon two ways: down the local daemon's unix
// socket, and over HTTPS at an address a proxy publishes (native apps D1). The
// second is a file of its own because it is a different way in — no socket, a
// real host, a certificate — and both answer the one interface.
export 'transport_https_io.dart' show httpsTransport;

/// The local daemon's transport: every request goes down [socketPath], whatever
/// host the base URL names (internal/daemon/client.go does the same).
Transport unixTransport(
  String socketPath, {
  Duration? connectTimeout = unixConnectTimeout,
}) => _UnixTransport(socketPath, connectTimeout);

/// The URI one request goes to.
Uri _uri(Uri base, Request request) => base.replace(
  path: request.path,
  queryParameters: request.query.isEmpty ? null : request.query,
);

/// Sets the headers and the body a request carries.
HttpClientRequest _writeBody(HttpClientRequest httpRequest, Request request) {
  // The route's own headers, after the transport's: a conditional write names
  // If-Match here, and it must survive a body being written too.
  for (final MapEntry(:key, :value) in request.headers.entries) {
    httpRequest.headers.set(key, value);
  }
  if (request.body != null) {
    httpRequest.headers.contentType = ContentType.json;
    for (final entry in request.headers.entries) {
      httpRequest.headers.set(entry.key, entry.value);
    }
    httpRequest.write(jsonEncode(request.body));
  }
  return httpRequest;
}

/// The answer's headers as a plain map, each name once.
Map<String, String> _headers(HttpClientResponse response) {
  final headers = <String, String>{};
  response.headers.forEach((name, values) {
    headers[name] = values.join(',');
  });
  return headers;
}

/// Reads a non-2xx answer and fails with it. A success is left to the caller,
/// and so is a 304: it answers a request that named a validator, and it says
/// the caller's copy is current, which is not a failure.
Future<void> _check(HttpClientResponse response) async {
  if (response.statusCode >= 200 && response.statusCode < 300 ||
      response.statusCode == HttpStatus.notModified) {
    return;
  }
  final body = await response.transform(utf8.decoder).join();
  throw bridgeFailure(response.statusCode, body);
}

/// Reads a whole answer. A picture's bytes are latin1-decoded into [Response.body]
/// so a binary answer survives the String the transport contract carries; every
/// text route keeps UTF-8.
Future<Response> _read(HttpClientResponse response) async {
  await _check(response);
  final headers = _headers(response);
  final bytes = await response.fold<List<int>>(
    <int>[],
    (all, chunk) => all..addAll(chunk),
  );
  final binary = (headers['content-type'] ?? '').startsWith('image/');
  return Response(
    status: response.statusCode,
    headers: headers,
    body: binary ? latin1.decode(bytes) : utf8.decode(bytes),
  );
}

class _UnixTransport implements Transport {
  _UnixTransport(this.socketPath, this.connectTimeout);

  final String socketPath;

  /// How long a connection may take to be made before it is given up on, or
  /// null to dial without a bound (see [unixConnectTimeout]).
  final Duration? connectTimeout;

  /// A client whose every connection is the unix socket.
  HttpClient _client() {
    final client = HttpClient()
      ..connectionFactory = (uri, proxyHost, proxyPort) => Socket.startConnect(
        InternetAddress(socketPath, type: InternetAddressType.unix),
        0,
      );
    // Left unset when the caller passed null: the platform's own timer cannot
    // be cancelled from here, so a test that owns a fake clock asks for none.
    final timeout = connectTimeout;
    if (timeout != null) client.connectionTimeout = timeout;
    return client;
  }

  /// The daemon serves one origin over the socket, so the host is arbitrary.
  Uri get _base => Uri.parse('http://localhost');

  Future<HttpClientResponse> _open(HttpClient client, Request request) async {
    try {
      final httpRequest = await client.openUrl(
        request.method,
        _uri(_base, request),
      );
      return await _writeBody(httpRequest, request).close();
    } on SocketException catch (error) {
      // The socket is not there, or refused the connection: no daemon answered.
      throw BridgeUnreachable(error);
    }
  }

  @override
  Future<Response> send(Request request) async {
    final client = _client();
    try {
      return await _read(await _open(client, request));
    } finally {
      client.close();
    }
  }

  @override
  Stream<String> lines(Request request) {
    // Owned rather than `async*`: when the consumer cancels, the connection is
    // torn down underneath a read that is still in flight, and that failure has
    // no reader left to reach. A generator would report it to the zone as an
    // uncaught error; here it is what the cancel asked for, and dropped.
    final client = _client();
    var cancelled = false;
    var closed = false;
    void closeClient({bool force = false}) {
      if (closed) return;
      closed = true;
      client.close(force: force);
    }

    // The request's own cancellation token ends a silent connect or a silent
    // body read before the bridge next writes (EventStream's stop and its
    // watchdog complete it). Subscription cancel does the same immediately.
    if (request.cancelled != null) {
      unawaited(
        request.cancelled!.then((_) {
          cancelled = true;
          closeClient(force: true);
        }, onError: (Object _) {}),
      );
    }

    late final StreamController<String> controller;

    Future<void> pump() async {
      try {
        final response = await _open(client, request);
        await _check(response);
        await for (final line
            in response
                .transform(utf8.decoder)
                .transform(const LineSplitter())) {
          if (cancelled || controller.isClosed) return;
          controller.add(line);
        }
      } catch (error, stack) {
        // A failure caused by our own cancel is what the cancel asked for; it
        // has no reader left to reach. A real failure reaches the stream.
        if (cancelled || controller.isClosed) return;
        controller.addError(error, stack);
      } finally {
        closeClient(force: true);
        if (!controller.isClosed) await controller.close();
      }
    }

    controller = StreamController<String>(
      onListen: () => unawaited(pump()),
      onCancel: () {
        // Closing the client aborts a connection still in flight, so a stopped
        // stream lets go at once rather than when the daemon next writes.
        cancelled = true;
        closeClient(force: true);
      },
    );
    return controller.stream;
  }
}
