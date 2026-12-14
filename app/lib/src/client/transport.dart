import 'dart:async';
import 'dart:convert';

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
  BridgeFailure(
    this.status,
    this.message, {
    this.reason,
    this.field,
    this.stale = false,
    this.code,
  });

  final int status;

  /// The bridge's own words when it sent some, else what the status means.
  ///
  /// A factory refusal carries the bridge's composed reason, so this is the
  /// sentence a screen can show as it stands rather than a JSON body
  /// (factory-authoring 2 §D2).
  final String message;

  /// The refusal's reason when the bridge composed one separately from
  /// [message], else null. It is bridge-owned words: never a path, a remote's
  /// output or a credential name.
  final String? reason;

  /// The request field the refusal is about, as a JSON path into the request
  /// (`config.implementerRouting`, `plans[2].spec`), or null when the bridge
  /// named none. A sheet with an input for that field shows the reason under
  /// it instead of in its notice (factory-authoring 2 §D2).
  final String? field;

  /// Whether the bridge said the refusal was only the caller's version being
  /// behind. The reason of a stale conflict is a pair of version numbers, so a
  /// surface that can say what changed says that instead.
  final bool stale;

  /// The refusal's `code` member when the bridge sent one (`registry_changed`,
  /// `unsupported`, `conflict`), else null. It is how a surface tells one
  /// refusal from another without reading prose, and it is parsed here because
  /// only this lane reads a body.
  final String? code;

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
///
/// The body is read here and nowhere else (the boundary rules in AGENTS.md):
/// a factory refusal carries the reason it composed and, where there is one,
/// the field at fault, beside the `error` member older clients read
/// (factory-authoring 2 §D2). That reason becomes [BridgeFailure.message], so
/// a sheet shows the bridge's own sentence rather than a JSON body. A body
/// that names neither keeps today's behaviour: it is the message as sent.
BridgeFailure bridgeFailure(int status, String body) {
  final text = body.trim();
  if (status == 401) {
    return Unauthorized(text.isEmpty ? 'the bridge refused the token' : text);
  }
  String? reason;
  String? field;
  String? error;
  String? code;
  var stale = false;
  if (text.startsWith('{')) {
    try {
      final decoded = jsonDecode(text);
      if (decoded is Map<String, dynamic>) {
        reason = _wordsOf(decoded['reason']);
        field = _wordsOf(decoded['field']);
        error = _wordsOf(decoded['error']);
        code = _wordsOf(decoded['code']);
        stale = decoded['stale'] == true;
      }
    } catch (_) {
      // Not JSON after all: the body is the words, if it has any.
    }
  }
  return BridgeFailure(
    status,
    reason ??
        error ??
        (text.isEmpty ? 'the bridge answered HTTP $status' : text),
    reason: reason,
    field: field,
    stale: stale,
    code: code,
  );
}

/// A JSON member as words, or null when it is absent or blank.
String? _wordsOf(Object? value) {
  if (value is! String) return null;
  final words = value.trim();
  return words.isEmpty ? null : words;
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
