import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'transport.dart';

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

/// Reads a non-2xx answer and fails with it. A success is left to the caller.
Future<void> _check(HttpClientResponse response) async {
  if (response.statusCode >= 200 && response.statusCode < 300) {
    return;
  }
  final body = await response.transform(utf8.decoder).join();
  throw bridgeFailure(response.statusCode, body);
}

/// Reads a whole answer.
Future<Response> _read(HttpClientResponse response) async {
  await _check(response);
  return Response(
    status: response.statusCode,
    headers: _headers(response),
    body: await response.transform(utf8.decoder).join(),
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
    final httpRequest = await client.openUrl(
      request.method,
      _uri(_base, request),
    );
    return _writeBody(httpRequest, request).close();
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
    late final StreamController<String> controller;

    Future<void> pump() async {
      try {
        final response = await _open(client, request);
        await _check(response);
        await for (final line
            in response
                .transform(utf8.decoder)
                .transform(const LineSplitter())) {
          if (cancelled) return;
          controller.add(line);
        }
      } catch (error, stack) {
        if (cancelled || controller.isClosed) return;
        controller.addError(error, stack);
      } finally {
        client.close(force: true);
        if (!controller.isClosed) await controller.close();
      }
    }

    controller = StreamController<String>(
      onListen: () => unawaited(pump()),
      onCancel: () {
        // Closing the client aborts a connection still in flight, so a stopped
        // stream lets go at once rather than when the daemon next writes.
        cancelled = true;
        client.close(force: true);
      },
    );
    return controller.stream;
  }
}
