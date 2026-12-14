import 'dart:async';

// The implementation is chosen when the app is compiled, not at run time: a
// native build gets the unix socket transport, and a platform without one gets
// the stub that refuses it.
import 'transport_stub.dart' if (dart.library.io) 'transport_io.dart' as impl;

/// One request to a bridge route.
class Request {
  const Request({
    this.method = 'GET',
    required this.path,
    this.query = const {},
    this.body,
    this.headers = const {},
    this.cancelled,
  });

  final String method;

  /// The route, from the root: `/api/agents`.
  final String path;

  final Map<String, String> query;

  /// The body, encoded as JSON when it is not null.
  final Object? body;

  /// Headers the route reads in addition to the transport's own: a
  /// conditional write names `If-Match` here. A transport sets them after the
  /// ones it needs itself, so a bearer token is never dropped.
  final Map<String, String> headers;

  /// For streaming requests: completing this future normally stops the
  /// attempt's pending request or body read. Buffered [Transport.send] calls
  /// leave it unset.
  final Future<void>? cancelled;
}

/// One answer from a bridge.
class Response {
  const Response({
    required this.status,
    this.headers = const {},
    this.body = '',
  });

  final int status;
  final Map<String, String> headers;
  final String body;

  /// Whether the status is a success.
  bool get ok => status >= 200 && status < 300;

  /// Whether the bridge says the copy the request's `If-None-Match` named is
  /// still current: a 304, with no body.
  bool get notModified => status == 304;
}

/// A bridge answered with a failure status.
class BridgeFailure implements Exception {
  BridgeFailure(this.status, this.message);

  final int status;

  /// The bridge's own words when it sent some, else what the status means.
  final String message;

  @override
  String toString() => 'HTTP $status: $message';
}

/// No bridge answered: the request never got a response, because the network
/// dropped it, the connection was refused or reset, or a relay on the way lost
/// it. It is not [BridgeFailure], which is a bridge that did answer with a
/// failure status.
///
/// A browser reports all of these the same way — a bare `TypeError: Failed to
/// fetch` — so the browser transport raises this for any request its `fetch`
/// rejected that the caller did not abort itself, and a model can word it
/// ("could not reach the daemon") rather than print the engine's message.
class BridgeUnreachable implements Exception {
  const BridgeUnreachable([this.cause]);

  /// What the platform said, kept for a log or a test and never for a reader.
  final Object? cause;

  @override
  String toString() => 'BridgeUnreachable: ${cause ?? 'no answer'}';
}

/// The bridge refused the request's credentials. It is terminal: the same
/// token cannot start working, so a stream stops rather than reconnecting
/// (F1 decision 6).
class Unauthorized extends BridgeFailure {
  Unauthorized([String message = 'the bridge refused the token'])
    : super(401, message);
}

/// The failure one non-2xx answer becomes.
BridgeFailure bridgeFailure(int status, String body) {
  final message = body.trim();
  if (status == 401) {
    return Unauthorized(
      message.isEmpty ? 'the bridge refused the token' : message,
    );
  }
  return BridgeFailure(
    status,
    message.isEmpty ? 'the bridge answered HTTP $status' : message,
  );
}

/// A transport reaches one bridge. Nothing outside `client/` knows which one
/// is in use.
abstract interface class Transport {
  /// Sends a request and reads its whole answer.
  Future<Response> send(Request request);

  /// Sends a request and answers one element per line of the body, as the
  /// lines arrive rather than once the body is complete. A non-2xx answer
  /// fails the stream with a [BridgeFailure].
  Stream<String> lines(Request request);
}

/// Opens the transport that reaches a local daemon over its unix socket.
Transport unixTransport(String socketPath) => impl.unixTransport(socketPath);
