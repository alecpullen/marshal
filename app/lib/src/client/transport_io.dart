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
Transport unixTransport(String socketPath) => _UnixTransport(socketPath);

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

/// Reads a whole answer.
Future<Response> _read(HttpClientResponse response) async {
  await _check(response);
  return Response(
    status: response.statusCode,
    headers: _headers(response),
    body: await response.transform(utf8.decoder).join(),
  );
}

/// Reads an answer one line at a time, as its bytes arrive.
Stream<String> _readLines(HttpClientResponse response) async* {
  await _check(response);
  yield* response.transform(utf8.decoder).transform(const LineSplitter());
}

class _UnixTransport implements Transport {
  _UnixTransport(this.socketPath);

  final String socketPath;

  /// A client whose every connection is the unix socket.
  HttpClient _client() => HttpClient()
    ..connectionFactory = (uri, proxyHost, proxyPort) => Socket.startConnect(
      InternetAddress(socketPath, type: InternetAddressType.unix),
      0,
    );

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
  Stream<String> lines(Request request) async* {
    final client = _client();
    var active = true;
    var closed = false;
    void closeClient({bool force = false}) {
      if (closed) return;
      closed = true;
      client.close(force: force);
    }

    if (request.cancelled != null) {
      // Armed before the request opens: a silent connect and a silent body
      // read both end when the owner completes the attempt's cancellation.
      request.cancelled!.then((_) {
        if (active) closeClient(force: true);
      });
    }
    try {
      yield* _readLines(await _open(client, request));
    } finally {
      active = false;
      closeClient();
    }
  }
}
